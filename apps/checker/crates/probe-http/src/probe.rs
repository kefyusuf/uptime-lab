use std::{
    io::{self, Read, Write},
    net::{IpAddr, SocketAddr, TcpStream, ToSocketAddrs},
    sync::{Arc, mpsc},
    thread,
    time::{Duration, Instant},
};

use checker_core::{BoxError, Probe, ProbeOutcome, WorkItem};
use rustls::{ClientConfig, ClientConnection, RootCertStore, StreamOwned, pki_types::ServerName};

use crate::{DestinationError, DestinationPolicy, ResolveError, Resolver, ValidatedDestination};

const OVERALL_TIMEOUT: Duration = Duration::from_secs(10);
const MAX_HEADER_BYTES: usize = 64 * 1024;
const EXPECTED_TIMEOUT_MS: u64 = 10_000;
const EXPECTED_MAX_REDIRECTS: u8 = 3;

#[derive(Clone, Copy, Debug, Eq, PartialEq)]
pub enum ProbeFailureKind {
    DnsError,
    PolicyRejected,
    Timeout,
    ConnectError,
    TlsError,
    ProtocolError,
    InternalError,
}

impl ProbeFailureKind {
    pub const fn as_str(self) -> &'static str {
        match self {
            Self::DnsError => "dns_error",
            Self::PolicyRejected => "policy_rejected",
            Self::Timeout => "timeout",
            Self::ConnectError => "connect_error",
            Self::TlsError => "tls_error",
            Self::ProtocolError => "protocol_error",
            Self::InternalError => "internal_error",
        }
    }
}

#[derive(Clone, Debug, Eq, PartialEq)]
pub enum ProbeResult {
    HttpResponse {
        duration_ms: u64,
        status: u16,
    },
    Failure {
        duration_ms: u64,
        kind: ProbeFailureKind,
    },
}

#[derive(Clone, Copy, Debug, Default)]
pub struct SystemResolver;

impl Resolver for SystemResolver {
    fn resolve(&self, host: &str, deadline: Instant) -> Result<Vec<IpAddr>, ResolveError> {
        // `to_socket_addrs` is blocking with no cancellation API, so run it on
        // a side thread and bound only the caller's wait. A timed-out thread
        // stays blocked inside the OS resolver until it returns; the caller
        // (and the probe deadline) never waits on it.
        let owned_host = host.to_string();
        let (sender, receiver) = mpsc::channel();
        thread::spawn(move || {
            let result = (owned_host.as_str(), 0).to_socket_addrs().map(|addresses| {
                addresses
                    .map(|address| address.ip())
                    .collect::<Vec<IpAddr>>()
            });
            let _ = sender.send(result);
        });
        let remaining = deadline
            .checked_duration_since(Instant::now())
            .filter(|remaining| !remaining.is_zero())
            .ok_or(ResolveError)?;
        match receiver.recv_timeout(remaining) {
            Ok(Ok(addresses)) => Ok(addresses),
            _ => Err(ResolveError),
        }
    }
}

pub struct HttpProbe<R = SystemResolver>
where
    R: Resolver,
{
    engine: ProbeEngine<DestinationPolicy<R>, DirectConnector>,
}

impl HttpProbe<SystemResolver> {
    pub fn new() -> Self {
        Self::with_resolver(SystemResolver)
    }

    /// Probe with the characterization destination policy. Measurement
    /// harnesses only; production uses `Self::new`.
    pub fn with_characterization_mode(enabled: bool) -> Self {
        Self::with_resolver_and_characterization_mode(SystemResolver, enabled)
    }
}

impl Default for HttpProbe<SystemResolver> {
    fn default() -> Self {
        Self::new()
    }
}

impl<R> HttpProbe<R>
where
    R: Resolver,
{
    pub fn with_resolver(resolver: R) -> Self {
        Self {
            engine: ProbeEngine::new(
                DestinationPolicy::new(resolver),
                DirectConnector,
                production_tls_config(),
                OVERALL_TIMEOUT,
            ),
        }
    }

    pub fn with_resolver_and_characterization_mode(resolver: R, enabled: bool) -> Self {
        Self {
            engine: ProbeEngine::new(
                DestinationPolicy::with_characterization_mode(resolver, enabled),
                DirectConnector,
                production_tls_config(),
                OVERALL_TIMEOUT,
            ),
        }
    }

    pub fn execute(&self, target: &str) -> ProbeResult {
        self.engine.execute(target)
    }
}

impl<R> Probe for HttpProbe<R>
where
    R: Resolver,
{
    fn probe(&self, work: &WorkItem) -> Result<ProbeOutcome, BoxError> {
        let result = if work.timeout_ms() != EXPECTED_TIMEOUT_MS
            || work.max_redirects() != EXPECTED_MAX_REDIRECTS
        {
            ProbeResult::Failure {
                duration_ms: 0,
                kind: ProbeFailureKind::InternalError,
            }
        } else {
            self.execute(work.target())
        };

        Ok(match result {
            ProbeResult::HttpResponse {
                duration_ms,
                status,
            } => ProbeOutcome::HttpResponse {
                duration_ms,
                status,
            },
            ProbeResult::Failure { duration_ms, kind } => ProbeOutcome::Failure {
                duration_ms,
                category: kind.as_str().to_string(),
            },
        })
    }
}

pub(crate) trait HopPolicy {
    fn validate(
        &self,
        target: &str,
        deadline: Instant,
    ) -> Result<ValidatedDestination, DestinationError>;

    fn validate_redirect(
        &self,
        current: &ValidatedDestination,
        location: &str,
        redirects_followed: u8,
        deadline: Instant,
    ) -> Result<ValidatedDestination, DestinationError>;
}

impl<R> HopPolicy for DestinationPolicy<R>
where
    R: Resolver,
{
    fn validate(
        &self,
        target: &str,
        deadline: Instant,
    ) -> Result<ValidatedDestination, DestinationError> {
        DestinationPolicy::validate(self, target, deadline)
    }

    fn validate_redirect(
        &self,
        current: &ValidatedDestination,
        location: &str,
        redirects_followed: u8,
        deadline: Instant,
    ) -> Result<ValidatedDestination, DestinationError> {
        DestinationPolicy::validate_redirect(self, current, location, redirects_followed, deadline)
    }
}

pub(crate) trait ManagedStream: Read + Write + Send {
    fn set_timeout(&self, remaining: Duration) -> io::Result<()>;
}

impl ManagedStream for TcpStream {
    fn set_timeout(&self, remaining: Duration) -> io::Result<()> {
        self.set_read_timeout(Some(remaining))?;
        self.set_write_timeout(Some(remaining))
    }
}

pub(crate) trait Connector {
    fn connect(
        &self,
        address: SocketAddr,
        remaining: Duration,
    ) -> io::Result<Box<dyn ManagedStream>>;
}

#[derive(Clone, Copy, Debug, Default)]
pub(crate) struct DirectConnector;

impl Connector for DirectConnector {
    fn connect(
        &self,
        address: SocketAddr,
        remaining: Duration,
    ) -> io::Result<Box<dyn ManagedStream>> {
        let stream = TcpStream::connect_timeout(&address, remaining)?;
        stream.set_nodelay(true)?;
        stream.set_read_timeout(Some(remaining))?;
        stream.set_write_timeout(Some(remaining))?;
        Ok(Box::new(stream))
    }
}

pub(crate) struct ProbeEngine<P, C> {
    policy: P,
    connector: C,
    tls_config: Arc<ClientConfig>,
    timeout: Duration,
}

impl<P, C> ProbeEngine<P, C>
where
    P: HopPolicy,
    C: Connector,
{
    pub(crate) const fn new(
        policy: P,
        connector: C,
        tls_config: Arc<ClientConfig>,
        timeout: Duration,
    ) -> Self {
        Self {
            policy,
            connector,
            tls_config,
            timeout,
        }
    }

    pub(crate) fn execute(&self, target: &str) -> ProbeResult {
        let started = Instant::now();
        let deadline = started + self.timeout;

        let mut destination = match self.policy.validate(target, deadline) {
            Ok(destination) => destination,
            Err(error) => return destination_failure(started, error),
        };
        let mut redirects_followed = 0_u8;

        loop {
            let head = match self.execute_hop(&destination, deadline) {
                Ok(head) => head,
                Err(error) => return hop_failure(started, error),
            };

            if is_redirect_status(head.status)
                && let Some(location) = head.location.as_deref()
            {
                destination = match self.policy.validate_redirect(
                    &destination,
                    location,
                    redirects_followed,
                    deadline,
                ) {
                    Ok(destination) => destination,
                    Err(error) => return destination_failure(started, error),
                };
                redirects_followed = redirects_followed.saturating_add(1);
                continue;
            }

            return ProbeResult::HttpResponse {
                duration_ms: elapsed_ms(started),
                status: head.status,
            };
        }
    }

    fn execute_hop(
        &self,
        destination: &ValidatedDestination,
        deadline: Instant,
    ) -> Result<ResponseHead, HopError> {
        let stream = self.connect_serial(destination, deadline)?;

        match destination.scheme() {
            "http" => send_request_and_read_head(stream, destination, deadline),
            "https" => {
                let server_name = ServerName::try_from(destination.server_name())
                    .map_err(|_| HopError::Internal)?;
                let mut connection =
                    ClientConnection::new(Arc::clone(&self.tls_config), server_name)
                        .map_err(|_| HopError::Internal)?;
                let mut stream = stream;

                while connection.is_handshaking() {
                    connection
                        .complete_io(&mut stream)
                        .map_err(|error| classify_tls_io(error, deadline))?;
                }

                let tls_stream = StreamOwned::new(connection, stream);
                send_request_and_read_head(tls_stream, destination, deadline)
            }
            _ => Err(HopError::Internal),
        }
    }

    fn connect_serial(
        &self,
        destination: &ValidatedDestination,
        deadline: Instant,
    ) -> Result<DeadlineStream, HopError> {
        let mut saw_timeout = false;
        let addresses = destination.addresses();

        for (index, address) in addresses.iter().enumerate() {
            let total_remaining = remaining(deadline).map_err(|_| HopError::Timeout)?;
            // Fair-share the remaining budget across untried addresses so a
            // blackholed first address cannot consume the whole deadline
            // before later addresses are attempted.
            let attempts_left = u32::try_from(addresses.len() - index).unwrap_or(u32::MAX);
            let remaining = total_remaining / attempts_left.max(1);
            let socket = SocketAddr::new(*address, destination.port());

            match self.connector.connect(socket, remaining) {
                Ok(stream) => return Ok(DeadlineStream::new(stream, deadline)),
                Err(error) if is_timeout_error(&error) => {
                    saw_timeout = true;
                    if Instant::now() >= deadline {
                        return Err(HopError::Timeout);
                    }
                }
                Err(_) => {}
            }
        }

        if saw_timeout && Instant::now() >= deadline {
            Err(HopError::Timeout)
        } else {
            Err(HopError::Connect)
        }
    }
}

struct DeadlineStream {
    inner: Box<dyn ManagedStream>,
    deadline: Instant,
}

impl DeadlineStream {
    const fn new(inner: Box<dyn ManagedStream>, deadline: Instant) -> Self {
        Self { inner, deadline }
    }

    fn prepare(&self) -> io::Result<()> {
        self.inner.set_timeout(remaining(self.deadline)?)
    }
}

impl Read for DeadlineStream {
    fn read(&mut self, buffer: &mut [u8]) -> io::Result<usize> {
        self.prepare()?;
        self.inner.read(buffer)
    }
}

impl Write for DeadlineStream {
    fn write(&mut self, buffer: &[u8]) -> io::Result<usize> {
        self.prepare()?;
        self.inner.write(buffer)
    }

    fn flush(&mut self) -> io::Result<()> {
        self.prepare()?;
        self.inner.flush()
    }
}

#[derive(Clone, Debug, Eq, PartialEq)]
struct ResponseHead {
    status: u16,
    location: Option<String>,
}

#[derive(Clone, Copy, Debug, Eq, PartialEq)]
enum HopError {
    Timeout,
    Connect,
    Tls,
    Protocol,
    Internal,
}

fn send_request_and_read_head(
    mut stream: impl Read + Write,
    destination: &ValidatedDestination,
    deadline: Instant,
) -> Result<ResponseHead, HopError> {
    let request = format!(
        "GET {} HTTP/1.1\r\nHost: {}\r\nConnection: close\r\nAccept: */*\r\nUser-Agent: uptime-lab-checker/0.1\r\n\r\n",
        destination.request_target(),
        destination.authority(),
    );

    stream
        .write_all(request.as_bytes())
        .map_err(|error| classify_protocol_io(error, deadline))?;
    stream
        .flush()
        .map_err(|error| classify_protocol_io(error, deadline))?;

    let mut reader = HeadReader::default();
    let mut interim_seen = 0_u32;
    loop {
        let head = reader.read_head(&mut stream, deadline)?;
        match head.status {
            101 => return Err(HopError::Protocol),
            100..=199 => {
                // Interim responses (e.g. 103 Early Hints) precede the final
                // response on the same connection; keep reading heads within
                // the same cumulative header budget.
                interim_seen += 1;
                if interim_seen > MAX_INTERIM_HEADS {
                    return Err(HopError::Protocol);
                }
            }
            _ => return Ok(head),
        }
    }
}

const MAX_INTERIM_HEADS: u32 = 4;

/// Buffered response-head reader: fills 8 KiB at a time and carries bytes
/// past one head over to the next, so interim heads and the final head share
/// one connection without 1-byte reads or lost bytes.
#[derive(Default)]
struct HeadReader {
    carry: Vec<u8>,
    total_head_bytes: usize,
}

impl HeadReader {
    fn read_head(
        &mut self,
        stream: &mut impl Read,
        deadline: Instant,
    ) -> Result<ResponseHead, HopError> {
        let mut buffer = [0_u8; 8192];
        loop {
            if let Some(end) = find_header_end(&self.carry) {
                let head_len = end + 4;
                self.total_head_bytes += head_len;
                if self.total_head_bytes > MAX_HEADER_BYTES {
                    return Err(HopError::Protocol);
                }
                let head: Vec<u8> = self.carry.drain(..head_len).collect();
                return parse_response_head(&head);
            }
            if self.total_head_bytes + self.carry.len() >= MAX_HEADER_BYTES {
                return Err(HopError::Protocol);
            }

            remaining(deadline).map_err(|_| HopError::Timeout)?;
            let read = stream
                .read(&mut buffer)
                .map_err(|error| classify_protocol_io(error, deadline))?;
            if read == 0 {
                return Err(HopError::Protocol);
            }
            self.carry.extend_from_slice(&buffer[..read]);
        }
    }
}

fn find_header_end(bytes: &[u8]) -> Option<usize> {
    bytes.windows(4).position(|window| window == b"\r\n\r\n")
}

fn parse_response_head(bytes: &[u8]) -> Result<ResponseHead, HopError> {
    let head = std::str::from_utf8(bytes).map_err(|_| HopError::Protocol)?;
    let mut lines = head.split("\r\n");
    let status_line = lines.next().ok_or(HopError::Protocol)?;
    let mut status_parts = status_line.split_whitespace();

    let version = status_parts.next().ok_or(HopError::Protocol)?;
    if version != "HTTP/1.0" && version != "HTTP/1.1" {
        return Err(HopError::Protocol);
    }

    let raw_status = status_parts.next().ok_or(HopError::Protocol)?;
    if raw_status.len() != 3 || !raw_status.bytes().all(|byte| byte.is_ascii_digit()) {
        return Err(HopError::Protocol);
    }
    let status = raw_status.parse::<u16>().map_err(|_| HopError::Protocol)?;
    if !(100..=599).contains(&status) {
        return Err(HopError::Protocol);
    }

    let mut location = None;
    for line in lines {
        if line.is_empty() {
            break;
        }
        if line.starts_with(' ') || line.starts_with('\t') {
            return Err(HopError::Protocol);
        }

        let (name, value) = line.split_once(':').ok_or(HopError::Protocol)?;
        if name.is_empty()
            || !name
                .bytes()
                .all(|byte| byte.is_ascii_alphanumeric() || byte == b'-')
        {
            return Err(HopError::Protocol);
        }

        if name.eq_ignore_ascii_case("location") {
            if location.is_some() {
                return Err(HopError::Protocol);
            }
            location = Some(value.trim_matches([' ', '\t']).to_string());
        }
    }

    Ok(ResponseHead { status, location })
}

fn production_tls_config() -> Arc<ClientConfig> {
    let roots = RootCertStore::from_iter(webpki_roots::TLS_SERVER_ROOTS.iter().cloned());
    #[allow(deprecated)]
    let provider = Arc::new(rustls::crypto::ring::default_provider());
    Arc::new(
        ClientConfig::builder_with_provider(provider)
            .with_safe_default_protocol_versions()
            .expect("ring default provider supports safe default TLS protocol versions")
            .with_root_certificates(roots)
            .with_no_client_auth(),
    )
}

fn remaining(deadline: Instant) -> io::Result<Duration> {
    deadline
        .checked_duration_since(Instant::now())
        .filter(|remaining| !remaining.is_zero())
        .ok_or_else(|| io::Error::new(io::ErrorKind::TimedOut, "probe deadline elapsed"))
}

fn is_timeout_error(error: &io::Error) -> bool {
    matches!(
        error.kind(),
        io::ErrorKind::TimedOut | io::ErrorKind::WouldBlock
    )
}

fn classify_tls_io(error: io::Error, deadline: Instant) -> HopError {
    if is_timeout_error(&error) || Instant::now() >= deadline {
        HopError::Timeout
    } else {
        HopError::Tls
    }
}

fn classify_protocol_io(error: io::Error, deadline: Instant) -> HopError {
    if is_timeout_error(&error) || Instant::now() >= deadline {
        HopError::Timeout
    } else {
        HopError::Protocol
    }
}

fn destination_failure(started: Instant, error: DestinationError) -> ProbeResult {
    let kind = match error {
        DestinationError::DnsFailure => ProbeFailureKind::DnsError,
        DestinationError::PolicyRejected | DestinationError::InvalidUrl => {
            ProbeFailureKind::PolicyRejected
        }
    };
    ProbeResult::Failure {
        duration_ms: elapsed_ms(started),
        kind,
    }
}

fn hop_failure(started: Instant, error: HopError) -> ProbeResult {
    let kind = match error {
        HopError::Timeout => ProbeFailureKind::Timeout,
        HopError::Connect => ProbeFailureKind::ConnectError,
        HopError::Tls => ProbeFailureKind::TlsError,
        HopError::Protocol => ProbeFailureKind::ProtocolError,
        HopError::Internal => ProbeFailureKind::InternalError,
    };
    ProbeResult::Failure {
        duration_ms: elapsed_ms(started),
        kind,
    }
}

fn elapsed_ms(started: Instant) -> u64 {
    u64::try_from(started.elapsed().as_millis())
        .unwrap_or(u64::MAX)
        .min(20_000)
}

fn is_redirect_status(status: u16) -> bool {
    matches!(status, 301 | 302 | 303 | 307 | 308)
}
