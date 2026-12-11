#![forbid(unsafe_code)]

use std::{
    error::Error,
    fmt, fs,
    path::PathBuf,
    sync::{
        Mutex,
        atomic::{AtomicBool, Ordering},
    },
    time::{Duration, Instant, SystemTime, UNIX_EPOCH},
};

use checker_core::{EventSink, WorkerEvent};
use control_plane_client::AuthToken;

pub const READY_MARKER_PATH: &str = "/run/uptime-lab/ready";
pub const CONTROL_PLANE_URL_ENV: &str = "UPTIME_LAB_CONTROL_PLANE_URL";
pub const CONTROL_PLANE_AUTH_TOKEN_ENV: &str = "UPTIME_LAB_INTERNAL_AUTH_TOKEN";
pub const CONTROL_PLANE_TLS_CA_FILE_ENV: &str = "UPTIME_LAB_CONTROL_PLANE_TLS_CA_FILE";
pub const CONTROL_PLANE_TLS_CLIENT_CERT_FILE_ENV: &str =
    "UPTIME_LAB_CONTROL_PLANE_TLS_CLIENT_CERT_FILE";
pub const CONTROL_PLANE_TLS_CLIENT_KEY_FILE_ENV: &str =
    "UPTIME_LAB_CONTROL_PLANE_TLS_CLIENT_KEY_FILE";

const MIN_AUTH_TOKEN_LENGTH: usize = 16;

#[derive(Clone, Eq, PartialEq)]
pub struct CheckerConfig {
    control_plane_base_url: String,
    control_plane_auth_token: Option<AuthToken>,
    tls_ca_file: Option<PathBuf>,
    tls_client_cert_file: Option<PathBuf>,
    tls_client_key_file: Option<PathBuf>,
}

impl fmt::Debug for CheckerConfig {
    fn fmt(&self, formatter: &mut fmt::Formatter<'_>) -> fmt::Result {
        formatter
            .debug_struct("CheckerConfig")
            .field("control_plane_base_url", &self.control_plane_base_url)
            .field("control_plane_auth_token", &self.control_plane_auth_token)
            .field("tls_ca_file", &self.tls_ca_file)
            .field("tls_client_cert_file", &self.tls_client_cert_file)
            .field("tls_client_key_file", &self.tls_client_key_file)
            .finish()
    }
}

impl CheckerConfig {
    pub fn parse(raw: Option<&str>) -> Result<Self, ConfigError> {
        let value = raw.ok_or(ConfigError::MissingControlPlaneUrl)?;
        if value.is_empty()
            || value.trim() != value
            || !(value.starts_with("http://") || value.starts_with("https://"))
            || value.contains(char::is_whitespace)
        {
            return Err(ConfigError::InvalidControlPlaneUrl);
        }

        Ok(Self {
            control_plane_base_url: value.to_string(),
            control_plane_auth_token: None,
            tls_ca_file: None,
            tls_client_cert_file: None,
            tls_client_key_file: None,
        })
    }

    /// Attach optional TLS PEM file paths. Fails closed when the client
    /// cert/key are unpaired, a path is blank, or TLS files accompany a
    /// plaintext `http://` URL (which would silently downgrade transport
    /// security for the bearer credential).
    pub fn with_tls_files(
        mut self,
        ca_file: Option<String>,
        client_cert_file: Option<String>,
        client_key_file: Option<String>,
    ) -> Result<Self, ConfigError> {
        let convert = |raw: Option<String>| -> Result<Option<PathBuf>, ConfigError> {
            match raw {
                None => Ok(None),
                Some(value) if value.is_empty() || value.trim() != value => {
                    Err(ConfigError::InvalidTlsFiles)
                }
                Some(value) => Ok(Some(PathBuf::from(value))),
            }
        };
        self.tls_ca_file = convert(ca_file)?;
        self.tls_client_cert_file = convert(client_cert_file)?;
        self.tls_client_key_file = convert(client_key_file)?;

        if self.tls_client_cert_file.is_some() != self.tls_client_key_file.is_some() {
            return Err(ConfigError::InvalidTlsFiles);
        }
        let has_tls_files = self.tls_ca_file.is_some()
            || self.tls_client_cert_file.is_some()
            || self.tls_client_key_file.is_some();
        if has_tls_files && !self.control_plane_base_url.starts_with("https://") {
            return Err(ConfigError::InvalidTlsFiles);
        }
        Ok(self)
    }

    pub fn tls_ca_file(&self) -> Option<&PathBuf> {
        self.tls_ca_file.as_ref()
    }

    pub fn tls_client_cert_file(&self) -> Option<&PathBuf> {
        self.tls_client_cert_file.as_ref()
    }

    pub fn tls_client_key_file(&self) -> Option<&PathBuf> {
        self.tls_client_key_file.as_ref()
    }

    pub fn has_tls_files(&self) -> bool {
        self.tls_ca_file.is_some()
            || self.tls_client_cert_file.is_some()
            || self.tls_client_key_file.is_some()
    }

    pub fn with_auth_token(mut self, raw: Option<String>) -> Result<Self, ConfigError> {
        if let Some(token) = raw {
            if token.len() < MIN_AUTH_TOKEN_LENGTH
                || token.trim() != token
                || token.chars().any(|c| c.is_whitespace() || c.is_control())
            {
                return Err(ConfigError::InvalidAuthToken);
            }
            self.control_plane_auth_token = Some(AuthToken::new(token));
        }
        Ok(self)
    }

    pub fn control_plane_base_url(&self) -> &str {
        &self.control_plane_base_url
    }

    pub fn control_plane_auth_token(&self) -> Option<&AuthToken> {
        self.control_plane_auth_token.as_ref()
    }
}

#[derive(Clone, Copy, Debug, Eq, PartialEq)]
pub enum ConfigError {
    MissingControlPlaneUrl,
    InvalidControlPlaneUrl,
    InvalidAuthToken,
    InvalidTlsFiles,
}

impl fmt::Display for ConfigError {
    fn fmt(&self, formatter: &mut fmt::Formatter<'_>) -> fmt::Result {
        formatter.write_str(match self {
            Self::MissingControlPlaneUrl => "control-plane base URL is required",
            Self::InvalidControlPlaneUrl => "control-plane base URL is invalid",
            Self::InvalidAuthToken => "control-plane auth token is invalid",
            Self::InvalidTlsFiles => "control-plane TLS file configuration is invalid",
        })
    }
}

impl Error for ConfigError {}

const READY_REFRESH_INTERVAL: Duration = Duration::from_secs(1);

#[derive(Debug)]
pub struct LifecycleEventSink {
    ready_path: PathBuf,
    started: AtomicBool,
    last_refresh: Mutex<Option<Instant>>,
}

impl LifecycleEventSink {
    pub fn new() -> Self {
        Self::with_ready_path(READY_MARKER_PATH)
    }

    pub fn with_ready_path(path: impl Into<PathBuf>) -> Self {
        Self {
            ready_path: path.into(),
            started: AtomicBool::new(false),
            last_refresh: Mutex::new(None),
        }
    }

    fn mark_ready(&self) -> std::io::Result<()> {
        if let Some(parent) = self.ready_path.parent() {
            fs::create_dir_all(parent)?;
        }
        fs::write(&self.ready_path, b"ready\n")
    }

    /// Remove the readiness marker (shutdown path). Missing files are fine.
    pub fn clear_ready(&self) {
        match fs::remove_file(&self.ready_path) {
            Ok(()) => {}
            Err(error) if error.kind() == std::io::ErrorKind::NotFound => {}
            Err(error) => {
                eprintln!(
                    "event=readiness_marker_failed error_kind={:?}",
                    error.kind()
                );
            }
        }
        self.started.store(false, Ordering::SeqCst);
    }

    fn refresh_ready_if_due(&self) {
        let due = {
            let guard = self
                .last_refresh
                .lock()
                .unwrap_or_else(|poisoned| poisoned.into_inner());
            guard
                .map(|last| last.elapsed() >= READY_REFRESH_INTERVAL)
                .unwrap_or(true)
        };
        if due {
            if let Err(error) = self.mark_ready() {
                eprintln!(
                    "event=readiness_marker_failed error_kind={:?}",
                    error.kind()
                );
            }
            let mut guard = self
                .last_refresh
                .lock()
                .unwrap_or_else(|poisoned| poisoned.into_inner());
            *guard = Some(Instant::now());
        }
    }
}

impl Default for LifecycleEventSink {
    fn default() -> Self {
        Self::new()
    }
}

impl EventSink for LifecycleEventSink {
    fn emit(&self, event: WorkerEvent) {
        if event.event == "worker_started" {
            if let Err(error) = self.mark_ready() {
                eprintln!(
                    "event=readiness_marker_failed error_kind={:?}",
                    error.kind()
                );
            }
            self.started.store(true, Ordering::SeqCst);
            let mut guard = self
                .last_refresh
                .lock()
                .unwrap_or_else(|poisoned| poisoned.into_inner());
            *guard = Some(Instant::now());
        } else if self.started.load(Ordering::SeqCst) {
            // Heartbeat: worker-loop events refresh the marker, so a wedged
            // loop stops refreshing and freshness healthchecks fail.
            self.refresh_ready_if_due();
        }

        eprintln!("{}", format_event(&event));
    }
}

fn event_level(event: &str) -> &'static str {
    match event {
        "worker_panic" | "result_delivery_failed" | "result_prepare_failed" => "error",
        "claim_backoff" | "claim_ambiguous_pause" | "result_retry" => "warn",
        _ => "info",
    }
}

pub fn format_event(event: &WorkerEvent) -> String {
    let timestamp_ms = SystemTime::now()
        .duration_since(UNIX_EPOCH)
        .map(|elapsed| elapsed.as_millis())
        .unwrap_or(0);
    let mut fields = vec![
        format!("ts={timestamp_ms}"),
        format!("level={}", event_level(event.event)),
        format!("worker_id={:?}", std::thread::current().id()),
        format!("event={}", event.event),
    ];

    if let Some(check_id) = event.check_id.as_deref() {
        fields.push(format!("check_id={check_id}"));
    }
    if let Some(monitor_id) = event.monitor_id.as_deref() {
        fields.push(format!("monitor_id={monitor_id}"));
    }
    if let Some(result_kind) = event.result_kind.as_deref() {
        fields.push(format!("result_kind={result_kind}"));
    }
    if let Some(duration_ms) = event.duration_ms {
        fields.push(format!("duration_ms={duration_ms}"));
    }

    fields.join(" ")
}
