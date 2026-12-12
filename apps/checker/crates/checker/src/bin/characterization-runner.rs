//! Characterization runner: the production worker/control-plane/probe stack
//! with one deliberate difference — the destination policy allows
//! private/loopback addresses so package-owned local targets can be probed
//! (see docs/testing/scheduler-detection-characterization.md).
//!
//! This binary is test infrastructure. It is never shipped in the canonical
//! checker image and must never be pointed at non-local targets.

#![forbid(unsafe_code)]

use std::{env, error::Error, path::PathBuf, process, sync::Arc};

use checker::{
    CONTROL_PLANE_AUTH_TOKEN_ENV, CONTROL_PLANE_TLS_CA_FILE_ENV,
    CONTROL_PLANE_TLS_CLIENT_CERT_FILE_ENV, CONTROL_PLANE_TLS_CLIENT_KEY_FILE_ENV,
    CONTROL_PLANE_URL_ENV, CheckerConfig, LifecycleEventSink,
};
use checker_core::{ShutdownToken, ThreadSleeper, Worker};
use control_plane_client::ControlPlaneClient;
use probe_http::HttpProbe;

fn main() {
    if let Err(error) = run() {
        eprintln!("event=characterization_startup_failed error={error}");
        process::exit(1);
    }
}

fn run() -> Result<(), Box<dyn Error>> {
    eprintln!(
        "event=characterization_runner_started characterization_mode=true \
         warning=characterization-only-test-runner-never-for-production-targets"
    );
    let raw_control_plane = env::var(CONTROL_PLANE_URL_ENV).ok();
    let raw_token = env::var(CONTROL_PLANE_AUTH_TOKEN_ENV)
        .ok()
        .filter(|value| !value.is_empty());
    let env_file = |name: &str| env::var(name).ok().filter(|value| !value.is_empty());
    let config = CheckerConfig::parse(raw_control_plane.as_deref())?
        .with_auth_token(raw_token)?
        .with_tls_files(
            env_file(CONTROL_PLANE_TLS_CA_FILE_ENV),
            env_file(CONTROL_PLANE_TLS_CLIENT_CERT_FILE_ENV),
            env_file(CONTROL_PLANE_TLS_CLIENT_KEY_FILE_ENV),
        )?;

    let control_plane = Arc::new(if config.has_tls_files() {
        ControlPlaneClient::connect_with_tls_files(
            config.control_plane_base_url(),
            config.control_plane_auth_token().cloned(),
            config.tls_ca_file().map(PathBuf::as_path),
            config.tls_client_cert_file().map(PathBuf::as_path),
            config.tls_client_key_file().map(PathBuf::as_path),
        )?
    } else {
        ControlPlaneClient::connect_with_auth_token(
            config.control_plane_base_url(),
            config.control_plane_auth_token().cloned(),
        )?
    });
    let probe = Arc::new(HttpProbe::with_characterization_mode(true));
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

/// Wire SIGTERM/SIGINT to the cooperative shutdown token (mirrors the
/// production checker binary).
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
