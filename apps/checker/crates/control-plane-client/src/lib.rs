#![forbid(unsafe_code)]

mod json;
mod transport;

use std::{
    collections::BTreeMap,
    sync::atomic::{AtomicU64, Ordering},
    time::{Duration, SystemTime, UNIX_EPOCH},
};

use checker_core::{ClaimError, ControlPlane, ProbeOutcome, ShutdownToken, SubmitError, WorkItem};

use json::{Value, parse_flat_object};
pub use transport::{
    AuthToken, ClientConfigError, HttpRequest, HttpResponse, StdHttpTransport, TlsOptions,
    Transport, TransportError,
};

const OPERATION_TIMEOUT: Duration = Duration::from_secs(5);
const CLAIM_PATH: &str = "/internal/checks/claim";
const RESULT_PREFIX: &str = "/internal/checks/";
const RESULT_SUFFIX: &str = "/result";
const JSON_CONTENT_TYPE: &str = "application/json";
const REQUEST_ID_HEADER: &str = "x-request-id";

static REQUEST_SEQUENCE: AtomicU64 = AtomicU64::new(0);

fn splitmix64(mut value: u64) -> u64 {
    value = value.wrapping_add(0x9E37_79B9_7F4A_7C15);
    value = (value ^ (value >> 30)).wrapping_mul(0xBF58_476D_1CE4_E5B9);
    value = (value ^ (value >> 27)).wrapping_mul(0x94D0_49BB_1331_11EB);
    value ^ (value >> 31)
}

/// Originates a fresh 32-hex correlation ID for one control-plane operation.
/// The format matches the Go API's generated IDs so a single ID can be
/// traced across Checker logs and API access logs. Uniqueness within the
/// process comes from the sequence counter; the time/pid mix decorrelates
/// restarts and replicas. It is a correlation handle, not a secret.
fn new_request_id() -> String {
    let sequence = REQUEST_SEQUENCE.fetch_add(1, Ordering::Relaxed);
    let nanos = SystemTime::now()
        .duration_since(UNIX_EPOCH)
        .map(|elapsed| elapsed.as_nanos() as u64)
        .unwrap_or(0);
    let pid = u64::from(std::process::id());
    let high =
        splitmix64(sequence ^ nanos.rotate_left(21) ^ pid.wrapping_mul(0xD1B5_4A32_D192_ED03));
    let low = splitmix64(high ^ sequence.wrapping_add(0x9E37_79B9_7F4A_7C15) ^ nanos);
    format!("{high:016x}{low:016x}")
}

#[derive(Clone, Debug, Eq, PartialEq)]
pub struct PreparedResult {
    path: String,
    body: Vec<u8>,
}

impl PreparedResult {
    pub fn body(&self) -> &[u8] {
        &self.body
    }

    pub fn path(&self) -> &str {
        &self.path
    }
}

pub struct ControlPlaneClient<T = StdHttpTransport> {
    transport: T,
}

impl ControlPlaneClient<StdHttpTransport> {
    pub fn connect(base_url: &str) -> Result<Self, ClientConfigError> {
        Self::connect_with_auth_token(base_url, None)
    }

    pub fn connect_with_auth_token(
        base_url: &str,
        auth_token: Option<AuthToken>,
    ) -> Result<Self, ClientConfigError> {
        Ok(Self {
            transport: StdHttpTransport::connect_with_auth_token(base_url, auth_token)?,
        })
    }

    pub fn connect_with_tls_files(
        base_url: &str,
        auth_token: Option<AuthToken>,
        ca_file: Option<&std::path::Path>,
        client_cert_file: Option<&std::path::Path>,
        client_key_file: Option<&std::path::Path>,
    ) -> Result<Self, ClientConfigError> {
        Ok(Self {
            transport: StdHttpTransport::connect_with_tls_files(
                base_url,
                auth_token,
                ca_file,
                client_cert_file,
                client_key_file,
            )?,
        })
    }
}

impl<T> ControlPlaneClient<T>
where
    T: Transport,
{
    pub const fn from_transport(transport: T) -> Self {
        Self { transport }
    }

    pub fn claim(&self, shutdown: &ShutdownToken) -> Result<Option<WorkItem>, ClaimError> {
        self.claim_inner(shutdown)
    }

    pub fn prepare_result(
        &self,
        work_id: &str,
        outcome: &ProbeOutcome,
    ) -> Result<PreparedResult, SubmitError> {
        prepare_result(work_id, outcome)
    }

    pub fn submit_prepared(
        &self,
        result: &PreparedResult,
        shutdown: &ShutdownToken,
    ) -> Result<(), SubmitError> {
        self.submit_inner(result, shutdown)
    }

    fn claim_inner(&self, shutdown: &ShutdownToken) -> Result<Option<WorkItem>, ClaimError> {
        let request = HttpRequest {
            method: "POST",
            path: CLAIM_PATH.to_string(),
            headers: vec![(REQUEST_ID_HEADER.to_string(), new_request_id())],
            body: Vec::new(),
        };

        let response = self
            .transport
            .execute(&request, OPERATION_TIMEOUT, shutdown)
            .map_err(map_claim_transport)?;

        match response.status {
            204 if response.body.is_empty() => Ok(None),
            200 => decode_work(response).map(Some),
            400..=599 if is_retryable_status(response.status) => {
                Err(ClaimError::RetryableRejected {
                    retry_after: parse_retry_after(&response.headers),
                })
            }
            400..=599 => Err(ClaimError::Rejected),
            _ => Err(ClaimError::InvalidResponse),
        }
    }

    fn submit_inner(
        &self,
        result: &PreparedResult,
        shutdown: &ShutdownToken,
    ) -> Result<(), SubmitError> {
        let request = HttpRequest {
            method: "PUT",
            path: result.path.clone(),
            headers: vec![
                ("content-type".to_string(), JSON_CONTENT_TYPE.to_string()),
                (REQUEST_ID_HEADER.to_string(), new_request_id()),
            ],
            body: result.body.clone(),
        };

        let response = self
            .transport
            .execute(&request, OPERATION_TIMEOUT, shutdown)
            .map_err(map_submit_transport)?;

        match response.status {
            204 if response.body.is_empty() => Ok(()),
            400..=599 if is_retryable_status(response.status) => {
                Err(SubmitError::RetryableRejected {
                    retry_after: parse_retry_after(&response.headers),
                })
            }
            400..=599 => Err(SubmitError::Rejected),
            _ => Err(SubmitError::InvalidResponse),
        }
    }
}

impl<T> ControlPlane for ControlPlaneClient<T>
where
    T: Transport,
{
    type PreparedResult = PreparedResult;

    fn claim(&self, shutdown: &ShutdownToken) -> Result<Option<WorkItem>, ClaimError> {
        self.claim_inner(shutdown)
    }

    fn prepare_result(
        &self,
        work_id: &str,
        outcome: &ProbeOutcome,
    ) -> Result<Self::PreparedResult, SubmitError> {
        prepare_result(work_id, outcome)
    }

    fn submit_prepared(
        &self,
        result: &Self::PreparedResult,
        shutdown: &ShutdownToken,
    ) -> Result<(), SubmitError> {
        self.submit_inner(result, shutdown)
    }
}

pub const CORE_ROLE: &str = checker_core::CRATE_ROLE;

fn decode_work(response: HttpResponse) -> Result<WorkItem, ClaimError> {
    if !is_json_content_type(&response.headers) {
        return Err(ClaimError::InvalidResponse);
    }

    let mut object = parse_flat_object(&response.body).map_err(|_| ClaimError::InvalidResponse)?;
    if object.len() != 5 {
        return Err(ClaimError::InvalidResponse);
    }

    let check_id = take_string(&mut object, "checkId").ok_or(ClaimError::InvalidResponse)?;
    let monitor_id = take_string(&mut object, "monitorId").ok_or(ClaimError::InvalidResponse)?;
    let target_url = take_string(&mut object, "targetUrl").ok_or(ClaimError::InvalidResponse)?;
    let timeout_ms = take_integer(&mut object, "timeoutMs").ok_or(ClaimError::InvalidResponse)?;
    let max_redirects =
        take_integer(&mut object, "maxRedirects").ok_or(ClaimError::InvalidResponse)?;

    if !object.is_empty()
        || !is_uuid(&check_id)
        || !is_uuid(&monitor_id)
        || timeout_ms != 10_000
        || max_redirects != 3
    {
        return Err(ClaimError::InvalidResponse);
    }

    let max_redirects = u8::try_from(max_redirects).map_err(|_| ClaimError::InvalidResponse)?;
    Ok(WorkItem::new(check_id, target_url, timeout_ms, max_redirects).with_monitor_id(monitor_id))
}

fn prepare_result(work_id: &str, outcome: &ProbeOutcome) -> Result<PreparedResult, SubmitError> {
    if !is_uuid(work_id) {
        return Err(SubmitError::InvalidResult);
    }

    let body = match outcome {
        ProbeOutcome::HttpResponse {
            duration_ms,
            status,
        } => {
            if *duration_ms > 20_000 || !(100..=599).contains(status) {
                return Err(SubmitError::InvalidResult);
            }
            format!(
                "{{\"kind\":\"http_response\",\"durationMs\":{duration_ms},\"httpStatus\":{status}}}"
            )
            .into_bytes()
        }
        ProbeOutcome::Failure {
            duration_ms,
            category,
        } => {
            if *duration_ms > 20_000 || !is_rust_failure_kind(category) {
                return Err(SubmitError::InvalidResult);
            }
            format!("{{\"kind\":\"{category}\",\"durationMs\":{duration_ms}}}").into_bytes()
        }
    };

    Ok(PreparedResult {
        path: format!("{RESULT_PREFIX}{work_id}{RESULT_SUFFIX}"),
        body,
    })
}

const MAX_RETRY_AFTER: Duration = Duration::from_secs(30);

fn is_retryable_status(status: u16) -> bool {
    matches!(status, 408 | 429 | 500..=599)
}

fn parse_retry_after(headers: &[(String, String)]) -> Option<Duration> {
    let raw = transport::header(headers, "retry-after")?;
    let seconds = raw.trim().parse::<u64>().ok()?;
    Some(Duration::from_secs(seconds).min(MAX_RETRY_AFTER))
}

fn map_claim_transport(error: TransportError) -> ClaimError {
    match error {
        TransportError::BeforeSend => ClaimError::Transport,
        TransportError::AfterSend => ClaimError::AmbiguousTransport,
        TransportError::Deadline => ClaimError::Deadline,
        TransportError::Cancelled => ClaimError::Cancelled,
        TransportError::Protocol => ClaimError::InvalidResponse,
    }
}

fn map_submit_transport(error: TransportError) -> SubmitError {
    match error {
        TransportError::BeforeSend | TransportError::AfterSend => SubmitError::Transport,
        TransportError::Deadline => SubmitError::Deadline,
        TransportError::Cancelled => SubmitError::Cancelled,
        TransportError::Protocol => SubmitError::InvalidResponse,
    }
}

fn is_json_content_type(headers: &[(String, String)]) -> bool {
    let Some(value) = headers
        .iter()
        .find(|(name, _)| name.eq_ignore_ascii_case("content-type"))
        .map(|(_, value)| value.as_str())
    else {
        return false;
    };

    value
        .split(';')
        .next()
        .is_some_and(|media_type| media_type.trim().eq_ignore_ascii_case(JSON_CONTENT_TYPE))
}

fn take_string(object: &mut BTreeMap<String, Value>, name: &str) -> Option<String> {
    match object.remove(name)? {
        Value::String(value) => Some(value),
        Value::Integer(_) => None,
    }
}

fn take_integer(object: &mut BTreeMap<String, Value>, name: &str) -> Option<u64> {
    match object.remove(name)? {
        Value::Integer(value) => Some(value),
        Value::String(_) => None,
    }
}

fn is_uuid(value: &str) -> bool {
    if value.len() != 36 {
        return false;
    }

    value.bytes().enumerate().all(|(index, byte)| match index {
        8 | 13 | 18 | 23 => byte == b'-',
        _ => byte.is_ascii_hexdigit(),
    })
}

fn is_rust_failure_kind(value: &str) -> bool {
    matches!(
        value,
        "dns_error"
            | "policy_rejected"
            | "timeout"
            | "connect_error"
            | "tls_error"
            | "protocol_error"
            | "internal_error"
    )
}
