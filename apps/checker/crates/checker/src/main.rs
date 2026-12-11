#![forbid(unsafe_code)]

use std::{env, error::Error, process, sync::Arc};

use checker::{
    CONTROL_PLANE_AUTH_TOKEN_ENV, CONTROL_PLANE_URL_ENV, CheckerConfig, LifecycleEventSink,
};
use checker_core::{ShutdownToken, ThreadSleeper, Worker};
use control_plane_client::ControlPlaneClient;
use probe_http::HttpProbe;

fn main() {
    if let Err(error) = run() {
        eprintln!("event=checker_startup_failed error={error}");
        process::exit(1);
    }
}

fn run() -> Result<(), Box<dyn Error>> {
    let raw_control_plane = env::var(CONTROL_PLANE_URL_ENV).ok();
    let raw_token = env::var(CONTROL_PLANE_AUTH_TOKEN_ENV)
        .ok()
        .filter(|value| !value.is_empty());
    let config = CheckerConfig::parse(raw_control_plane.as_deref())?.with_auth_token(raw_token)?;

    let control_plane = Arc::new(ControlPlaneClient::connect_with_auth_token(
        config.control_plane_base_url(),
        config.control_plane_auth_token().cloned(),
    )?);
    let probe = Arc::new(HttpProbe::new());
    let sleeper = Arc::new(ThreadSleeper);
    let events = Arc::new(LifecycleEventSink::new());
    let shutdown = ShutdownToken::new();

    install_signal_handler(&shutdown)?;

    let worker = Worker::new(control_plane, probe, sleeper, Arc::clone(&events));
    worker.run(&shutdown);
    let stats = worker.stats();
    eprintln!(
        "event=worker_stats claim_no_work={} claim_ambiguous_pauses={} claim_backoffs={} \
         checks_claimed={} probes_completed={} results_delivered={} results_failed={} \
         result_retries={} worker_panics={} active_probes={} drain_timeouts={}",
        stats.claim_no_work,
        stats.claim_ambiguous_pauses,
        stats.claim_backoffs,
        stats.checks_claimed,
        stats.probes_completed,
        stats.results_delivered,
        stats.results_failed,
        stats.result_retries,
        stats.worker_panics,
        stats.active_probes,
        stats.drain_timeouts,
    );
    events.clear_ready();

    Ok(())
}

/// Wire SIGTERM/SIGINT to the cooperative shutdown token so orchestrator
/// termination drains in-flight work instead of killing the process. The
/// handler thread stays parked for the process lifetime.
#[cfg(unix)]
fn install_signal_handler(shutdown: &ShutdownToken) -> Result<(), Box<dyn Error>> {
    use signal_hook::{consts::SIGINT, consts::SIGTERM, iterator::Signals};

    let mut signals = Signals::new([SIGTERM, SIGINT])?;
    let signal_shutdown = shutdown.clone();
    std::thread::spawn(move || {
        if signals.wait().next().is_some() {
            signal_shutdown.cancel();
        }
    });
    Ok(())
}

#[cfg(not(unix))]
fn install_signal_handler(_shutdown: &ShutdownToken) -> Result<(), Box<dyn Error>> {
    Ok(())
}
