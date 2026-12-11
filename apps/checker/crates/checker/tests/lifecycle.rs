use std::{
    fs,
    path::PathBuf,
    time::{SystemTime, UNIX_EPOCH},
};

use checker::{CheckerConfig, LifecycleEventSink, READY_MARKER_PATH, format_event};
use checker_core::{EventSink, WorkerEvent};

fn temp_marker() -> PathBuf {
    let nonce = SystemTime::now()
        .duration_since(UNIX_EPOCH)
        .expect("system clock")
        .as_nanos();
    std::env::temp_dir().join(format!("uptime-lab-checker-ready-{nonce}"))
}

#[test]
fn config_requires_only_control_plane_base_url() {
    let config = CheckerConfig::parse(Some("http://api:8080"))
        .expect("valid control-plane base URL should be accepted");
    assert_eq!(config.control_plane_base_url(), "http://api:8080");

    assert!(CheckerConfig::parse(None).is_err());
    assert!(CheckerConfig::parse(Some("")).is_err());
    assert!(CheckerConfig::parse(Some(" https://api:8080 ")).is_err());
}

#[test]
fn config_auth_token_is_validated_and_never_debug_printed() {
    let token = "0123456789abcdef0123456789abcdef";
    let config = CheckerConfig::parse(Some("http://api:8081"))
        .expect("valid control-plane base URL should be accepted")
        .with_auth_token(Some(token.to_string()))
        .expect("valid auth token should be accepted");

    let rendered = format!("{config:?}");
    assert!(
        !rendered.contains(token),
        "debug output leaked token: {rendered}"
    );
    assert!(
        rendered.contains("[redacted]"),
        "debug output should redact token: {rendered}"
    );

    let header = config
        .control_plane_auth_token()
        .expect("token should be configured")
        .header_value();
    assert_eq!(header, format!("Bearer {token}"));

    for invalid in [
        "short".to_string(),
        "has space in the middle".to_string(),
        " leading-space-token-0123456789".to_string(),
    ] {
        assert!(
            CheckerConfig::parse(Some("http://api:8081"))
                .expect("valid URL")
                .with_auth_token(Some(invalid))
                .is_err()
        );
    }
}

#[test]
fn config_accepts_https_and_validates_tls_files() {
    let https = CheckerConfig::parse(Some("https://api:8081"))
        .expect("https control-plane URL should be accepted");
    assert!(https.tls_ca_file().is_none());

    let configured = CheckerConfig::parse(Some("https://api:8081"))
        .expect("https control-plane URL should be accepted")
        .with_tls_files(
            Some("/run/secrets/tls/ca.pem".to_string()),
            Some("/run/secrets/tls/client.pem".to_string()),
            Some("/run/secrets/tls/client-key.pem".to_string()),
        )
        .expect("paired TLS files should be accepted");
    assert!(configured.has_tls_files());
    assert_eq!(
        configured
            .tls_ca_file()
            .map(|p| p.to_string_lossy().into_owned()),
        Some("/run/secrets/tls/ca.pem".to_string())
    );

    // Unpaired client cert/key.
    assert!(
        CheckerConfig::parse(Some("https://api:8081"))
            .expect("https URL")
            .with_tls_files(None, Some("/run/secrets/tls/client.pem".to_string()), None)
            .is_err()
    );
    // TLS files against a plaintext URL must fail closed.
    assert!(
        CheckerConfig::parse(Some("http://api:8081"))
            .expect("http URL")
            .with_tls_files(Some("/run/secrets/tls/ca.pem".to_string()), None, None)
            .is_err()
    );
    // Blank paths are rejected.
    assert!(
        CheckerConfig::parse(Some("https://api:8081"))
            .expect("https URL")
            .with_tls_files(Some(" ".to_string()), None, None)
            .is_err()
    );
}

#[test]
fn readiness_marker_is_created_only_after_worker_started_event() {
    let marker = temp_marker();
    let sink = LifecycleEventSink::with_ready_path(marker.clone());

    sink.emit(WorkerEvent {
        event: "claim_no_work",
        check_id: None,
        monitor_id: None,
        result_kind: None,
        duration_ms: None,
    });
    assert!(!marker.exists());

    sink.emit(WorkerEvent {
        event: "worker_started",
        check_id: None,
        monitor_id: None,
        result_kind: None,
        duration_ms: None,
    });
    assert!(marker.is_file());

    fs::remove_file(marker).expect("remove readiness marker");
}

#[test]
fn readiness_marker_matches_existing_container_contract() {
    assert_eq!(READY_MARKER_PATH, "/run/uptime-lab/ready");
}

#[test]
fn log_format_contains_only_stable_worker_fields() {
    let line = format_event(&WorkerEvent {
        event: "probe_completed",
        check_id: Some("check-1".to_string()),
        monitor_id: Some("monitor-1".to_string()),
        result_kind: Some("timeout".to_string()),
        duration_ms: Some(123),
    });

    assert!(line.contains("event=probe_completed"));
    assert!(line.contains("check_id=check-1"));
    assert!(line.contains("monitor_id=monitor-1"));
    assert!(line.contains("result_kind=timeout"));
    assert!(line.contains("duration_ms=123"));
    assert!(line.contains("level=info"), "line: {line}");
    assert!(line.contains("worker_id="), "line: {line}");
    assert!(line.contains("ts="), "line: {line}");
    assert!(!line.contains("target"));
    assert!(!line.contains("password"));
}

#[test]
fn clear_ready_removes_marker_and_is_idempotent() {
    let marker = temp_marker();
    let sink = LifecycleEventSink::with_ready_path(marker.clone());

    sink.emit(WorkerEvent {
        event: "worker_started",
        check_id: None,
        monitor_id: None,
        result_kind: None,
        duration_ms: None,
    });
    assert!(marker.is_file());

    sink.clear_ready();
    assert!(!marker.exists());

    // Second clear on a missing marker must not panic or log an error.
    sink.clear_ready();
    assert!(!marker.exists());
}
