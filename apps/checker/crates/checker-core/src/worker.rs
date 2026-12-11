use std::{
    panic::{AssertUnwindSafe, catch_unwind},
    sync::{
        Arc,
        atomic::{AtomicU64, Ordering},
        mpsc,
    },
    thread,
    time::{Duration, Instant, SystemTime, UNIX_EPOCH},
};

use crate::{ClaimError, ControlPlane, Probe, ProbeOutcome, ShutdownToken, SubmitError, WorkItem};

const MAX_ACTIVE_PROBES: usize = 4;
const NO_WORK_DELAY: Duration = Duration::from_secs(1);
const AMBIGUOUS_CLAIM_PAUSE: Duration = Duration::from_secs(20);
const CLAIM_BACKOFF: [Duration; 3] = [
    Duration::from_millis(250),
    Duration::from_millis(500),
    Duration::from_secs(1),
];
const RESULT_RETRY_BACKOFF: [Duration; 2] =
    [Duration::from_millis(250), Duration::from_millis(500)];
const COMPLETION_POLL: Duration = Duration::from_millis(10);
const SHUTDOWN_DRAIN_TIMEOUT: Duration = Duration::from_secs(15);
const MAX_RETRY_AFTER_WAIT: Duration = Duration::from_secs(30);

/// Equal jitter: returns a duration in [base/2, base]. Derived from a
/// process-local counter mixed with wall-clock nanos — enough to decorrelate
/// retries across workers/replicas without a randomness dependency.
fn jittered(base: Duration) -> Duration {
    static COUNTER: AtomicU64 = AtomicU64::new(0);
    let sequence = COUNTER.fetch_add(1, Ordering::Relaxed);
    let nanos = SystemTime::now()
        .duration_since(UNIX_EPOCH)
        .map(|elapsed| elapsed.as_nanos() as u64)
        .unwrap_or(0);
    let mixed =
        sequence.wrapping_mul(0x9E37_79B9_7F4A_7C15) ^ nanos.wrapping_mul(0xBF58_476D_1CE4_E5B9);
    let millis = base.as_millis() as u64;
    if millis == 0 {
        return base;
    }
    let half = millis / 2;
    let spread = millis - half;
    Duration::from_millis(half + mixed % (spread + 1))
}

fn retry_after_wait(retry_after: Option<Duration>) -> Duration {
    retry_after.unwrap_or_default().min(MAX_RETRY_AFTER_WAIT)
}

pub trait Sleeper: Send + Sync {
    fn sleep(&self, duration: Duration, shutdown: &ShutdownToken) -> bool;
}

#[derive(Clone, Copy, Debug, Default)]
pub struct ThreadSleeper;

impl Sleeper for ThreadSleeper {
    fn sleep(&self, duration: Duration, shutdown: &ShutdownToken) -> bool {
        let deadline = Instant::now() + duration;
        while !shutdown.is_cancelled() {
            let Some(remaining) = deadline.checked_duration_since(Instant::now()) else {
                return true;
            };
            if remaining.is_zero() {
                return true;
            }
            thread::sleep(remaining.min(Duration::from_millis(25)));
        }
        false
    }
}

#[derive(Clone, Debug, Eq, PartialEq)]
pub struct WorkerEvent {
    pub event: &'static str,
    pub check_id: Option<String>,
    pub monitor_id: Option<String>,
    pub result_kind: Option<String>,
    pub duration_ms: Option<u64>,
}

pub trait EventSink: Send + Sync {
    fn emit(&self, event: WorkerEvent);
}

#[derive(Clone, Copy, Debug, Default)]
pub struct NoopEventSink;

impl EventSink for NoopEventSink {
    fn emit(&self, _event: WorkerEvent) {}
}

pub struct Worker<C, P, S, E>
where
    C: ControlPlane + Send + Sync,
    P: Probe + Send + Sync,
    S: Sleeper,
    E: EventSink,
{
    control_plane: Arc<C>,
    probe: Arc<P>,
    sleeper: Arc<S>,
    events: Arc<E>,
}

impl<C, P, S, E> Worker<C, P, S, E>
where
    C: ControlPlane + Send + Sync,
    P: Probe + Send + Sync,
    S: Sleeper,
    E: EventSink,
{
    pub const fn new(
        control_plane: Arc<C>,
        probe: Arc<P>,
        sleeper: Arc<S>,
        events: Arc<E>,
    ) -> Self {
        Self {
            control_plane,
            probe,
            sleeper,
            events,
        }
    }

    pub fn run(&self, shutdown: &ShutdownToken) {
        self.events.emit(WorkerEvent {
            event: "worker_started",
            check_id: None,
            monitor_id: None,
            result_kind: None,
            duration_ms: None,
        });

        thread::scope(|scope| {
            let (completed_tx, completed_rx) = mpsc::channel::<()>();
            let mut active = 0_usize;
            let mut claim_backoff_index = 0_usize;

            while !shutdown.is_cancelled() {
                while completed_rx.try_recv().is_ok() {
                    active = active.saturating_sub(1);
                }

                if active >= MAX_ACTIVE_PROBES {
                    match completed_rx.recv_timeout(COMPLETION_POLL) {
                        Ok(()) => active = active.saturating_sub(1),
                        Err(mpsc::RecvTimeoutError::Timeout) => {}
                        Err(mpsc::RecvTimeoutError::Disconnected) => break,
                    }
                    continue;
                }

                match self.control_plane.claim(shutdown) {
                    Ok(Some(work)) => {
                        claim_backoff_index = 0;
                        active += 1;

                        let control_plane = Arc::clone(&self.control_plane);
                        let probe = Arc::clone(&self.probe);
                        let sleeper = Arc::clone(&self.sleeper);
                        let events = Arc::clone(&self.events);
                        let completed_tx = completed_tx.clone();
                        let shutdown = shutdown.clone();

                        events.emit(WorkerEvent {
                            event: "check_claimed",
                            check_id: Some(work.id().to_string()),
                            monitor_id: work.monitor_id().map(str::to_string),
                            result_kind: None,
                            duration_ms: None,
                        });
                        let panic_check_id = work.id().to_string();
                        let panic_monitor_id = work.monitor_id().map(str::to_string);

                        scope.spawn(move || {
                            // The guard releases the concurrency slot on every
                            // exit path, including panics that unwind through
                            // execute_work; catch_unwind then keeps the worker
                            // process alive instead of wedging at the cap.
                            struct CompletionGuard {
                                sender: mpsc::Sender<()>,
                            }
                            impl Drop for CompletionGuard {
                                fn drop(&mut self) {
                                    let _ = self.sender.send(());
                                }
                            }
                            let _guard = CompletionGuard {
                                sender: completed_tx,
                            };

                            let completed = catch_unwind(AssertUnwindSafe(|| {
                                execute_work(
                                    control_plane.as_ref(),
                                    probe.as_ref(),
                                    sleeper.as_ref(),
                                    events.as_ref(),
                                    &shutdown,
                                    work,
                                );
                            }));
                            if completed.is_err() {
                                events.emit(WorkerEvent {
                                    event: "worker_panic",
                                    check_id: Some(panic_check_id),
                                    monitor_id: panic_monitor_id,
                                    result_kind: None,
                                    duration_ms: None,
                                });
                            }
                        });
                    }
                    Ok(None) => {
                        claim_backoff_index = 0;
                        self.events.emit(WorkerEvent {
                            event: "claim_no_work",
                            check_id: None,
                            monitor_id: None,
                            result_kind: None,
                            duration_ms: None,
                        });
                        if !self.sleeper.sleep(jittered(NO_WORK_DELAY), shutdown) {
                            break;
                        }
                    }
                    Err(ClaimError::AmbiguousTransport | ClaimError::Deadline) => {
                        if shutdown.is_cancelled() {
                            break;
                        }
                        claim_backoff_index = 0;
                        self.events.emit(WorkerEvent {
                            event: "claim_ambiguous_pause",
                            check_id: None,
                            monitor_id: None,
                            result_kind: None,
                            duration_ms: None,
                        });
                        if !self.sleeper.sleep(AMBIGUOUS_CLAIM_PAUSE, shutdown) {
                            break;
                        }
                    }
                    Err(ClaimError::Cancelled) if shutdown.is_cancelled() => break,
                    Err(error) => {
                        if shutdown.is_cancelled() {
                            break;
                        }
                        let base_delay =
                            CLAIM_BACKOFF[claim_backoff_index.min(CLAIM_BACKOFF.len() - 1)];
                        claim_backoff_index =
                            (claim_backoff_index + 1).min(CLAIM_BACKOFF.len() - 1);
                        let retry_after = match error {
                            ClaimError::RetryableRejected { retry_after } => {
                                retry_after_wait(retry_after)
                            }
                            _ => Duration::ZERO,
                        };
                        let delay = jittered(base_delay).max(retry_after);
                        self.events.emit(WorkerEvent {
                            event: "claim_backoff",
                            check_id: None,
                            monitor_id: None,
                            result_kind: None,
                            duration_ms: None,
                        });
                        if !self.sleeper.sleep(delay, shutdown) {
                            break;
                        }
                    }
                }
            }

            drop(completed_tx);
            let drain_deadline = Instant::now() + SHUTDOWN_DRAIN_TIMEOUT;
            while active > 0 {
                if Instant::now() >= drain_deadline {
                    break;
                }
                match completed_rx.recv_timeout(COMPLETION_POLL) {
                    Ok(()) => active = active.saturating_sub(1),
                    Err(mpsc::RecvTimeoutError::Timeout) => {}
                    Err(mpsc::RecvTimeoutError::Disconnected) => break,
                }
            }
        });
    }
}

fn execute_work<C, P, S, E>(
    control_plane: &C,
    probe: &P,
    sleeper: &S,
    events: &E,
    shutdown: &ShutdownToken,
    work: WorkItem,
) where
    C: ControlPlane + Send + Sync,
    P: Probe + Send + Sync,
    S: Sleeper,
    E: EventSink,
{
    let started = Instant::now();
    let outcome = match probe.probe(&work) {
        Ok(outcome) => outcome,
        Err(_) => ProbeOutcome::Failure {
            duration_ms: u64::try_from(started.elapsed().as_millis())
                .unwrap_or(u64::MAX)
                .min(20_000),
            category: "internal_error".to_string(),
        },
    };

    let (result_kind, duration_ms) = outcome_fields(&outcome);
    events.emit(WorkerEvent {
        event: "probe_completed",
        check_id: Some(work.id().to_string()),
        monitor_id: work.monitor_id().map(str::to_string),
        result_kind: Some(result_kind.to_string()),
        duration_ms: Some(duration_ms),
    });

    let prepared = match control_plane.prepare_result(work.id(), &outcome) {
        Ok(prepared) => prepared,
        Err(_) => {
            events.emit(WorkerEvent {
                event: "result_prepare_failed",
                check_id: Some(work.id().to_string()),
                monitor_id: work.monitor_id().map(str::to_string),
                result_kind: Some(result_kind.to_string()),
                duration_ms: Some(duration_ms),
            });
            return;
        }
    };

    let mut retry_delays = RESULT_RETRY_BACKOFF.into_iter();
    loop {
        if shutdown.is_cancelled() {
            return;
        }

        match control_plane.submit_prepared(&prepared, shutdown) {
            Ok(()) => {
                events.emit(WorkerEvent {
                    event: "result_delivered",
                    check_id: Some(work.id().to_string()),
                    monitor_id: work.monitor_id().map(str::to_string),
                    result_kind: Some(result_kind.to_string()),
                    duration_ms: Some(duration_ms),
                });
                return;
            }
            Err(SubmitError::Cancelled) if shutdown.is_cancelled() => return,
            Err(
                error @ (SubmitError::Transport
                | SubmitError::Deadline
                | SubmitError::RetryableRejected { .. }),
            ) => {
                let retry_after = match error {
                    SubmitError::RetryableRejected { retry_after } => retry_after_wait(retry_after),
                    _ => Duration::ZERO,
                };
                let Some(base_delay) = retry_delays.next() else {
                    events.emit(WorkerEvent {
                        event: "result_delivery_failed",
                        check_id: Some(work.id().to_string()),
                        monitor_id: work.monitor_id().map(str::to_string),
                        result_kind: Some(result_kind.to_string()),
                        duration_ms: Some(duration_ms),
                    });
                    return;
                };
                let delay = jittered(base_delay).max(retry_after);
                events.emit(WorkerEvent {
                    event: "result_retry",
                    check_id: Some(work.id().to_string()),
                    monitor_id: work.monitor_id().map(str::to_string),
                    result_kind: Some(result_kind.to_string()),
                    duration_ms: Some(duration_ms),
                });
                if !sleeper.sleep(delay, shutdown) {
                    return;
                }
            }
            Err(_) => {
                events.emit(WorkerEvent {
                    event: "result_delivery_failed",
                    check_id: Some(work.id().to_string()),
                    monitor_id: work.monitor_id().map(str::to_string),
                    result_kind: Some(result_kind.to_string()),
                    duration_ms: Some(duration_ms),
                });
                return;
            }
        }
    }
}

fn outcome_fields(outcome: &ProbeOutcome) -> (&str, u64) {
    match outcome {
        ProbeOutcome::HttpResponse { duration_ms, .. } => ("http_response", *duration_ms),
        ProbeOutcome::Failure {
            duration_ms,
            category,
        } => (category.as_str(), *duration_ms),
    }
}
