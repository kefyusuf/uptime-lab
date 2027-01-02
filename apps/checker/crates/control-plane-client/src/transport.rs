use std::{
    error::Error,
    fmt, fs,
    io::{self, Read, Write},
    net::{SocketAddr, TcpStream, ToSocketAddrs},
    path::Path,
    sync::Arc,
    thread,
    time::{Duration, Instant},
};

use checker_core::ShutdownToken;
use rustls::{
    ClientConfig, ClientConnection, RootCertStore, StreamOwned,
    pki_types::{CertificateDer, PrivateKeyDer, ServerName},
};

const IO_SLICE: Duration = Duration::from_millis(50);
const MAX_RESPONSE_HEAD: usize = 32 * 1024;
const MAX_RESPONSE_BODY: usize = 64 * 1024;
// Chunked framing overhead bound: 1-byte chunks need ~9 bytes of framing
// each, so raw chunked input may legitimately reach several times the
// decoded cap. Decoding still enforces MAX_RESPONSE_BODY on the output.
const MAX_CHUNKED_RAW: usize = MAX_RESPONSE_BODY * 8;
const MAX_INTERIM_HEADS: u32 = 4;
const STARTUP_RESOLVE_TIMEOUT: Duration = Duration::from_secs(5);

#[derive(Clone, Debug, Eq, PartialEq)]
pub struct HttpRequest {
    pub method: &'static str,
    pub path: String,
    pub headers: Vec<(String, String)>,
    pub body: Vec<u8>,
}

#[derive(Clone, Debug, Eq, PartialEq)]
pub struct HttpResponse {
    pub status: u16,
    pub headers: Vec<(String, String)>,
    pub body: Vec<u8>,
}

#[derive(Clone, Copy, Debug, Eq, PartialEq)]
pub enum TransportError {
    BeforeSend,
    AfterSend,
    Deadline,
    Cancelled,
    Protocol,
}

pub trait Transport: Send + Sync {
    fn execute(
        &self,
        request: &HttpRequest,
        timeout: Duration,
        shutdown: &ShutdownToken,
    ) -> Result<HttpResponse, TransportError>;
}

impl<T> Transport for Arc<T>
where
    T: Transport + ?Sized,
{
    fn execute(
        &self,
        request: &HttpRequest,
        timeout: Duration,
        shutdown: &ShutdownToken,
    ) -> Result<HttpResponse, TransportError> {
        (**self).execute(request, timeout, shutdown)
    }
}

#[derive(Clone, Copy, Debug, Eq, PartialEq)]
pub enum ClientConfigError {
    InvalidBaseUrl,
    Resolve,
    InvalidTlsConfig,
}

impl fmt::Display for ClientConfigError {
    fn fmt(&self, formatter: &mut fmt::Formatter<'_>) -> fmt::Result {
        formatter.write_str(match self {
            Self::InvalidBaseUrl => "invalid control-plane base URL",
            Self::Resolve => "control-plane address resolution failed",
            Self::InvalidTlsConfig => "invalid control-plane TLS configuration",
        })
    }
}

impl Error for ClientConfigError {}

/// Bearer credential for the internal control-plane listener. Its `Debug`
/// representation is always redacted so the secret cannot leak into logs.
#[derive(Clone, Eq, PartialEq)]
pub struct AuthToken(String);

impl AuthToken {
    pub fn new(value: impl Into<String>) -> Self {
        Self(value.into())
    }

    pub fn header_value(&self) -> String {
        format!("Bearer {}", self.0)
    }
}

impl fmt::Debug for AuthToken {
    fn fmt(&self, formatter: &mut fmt::Formatter<'_>) -> fmt::Result {
        formatter.write_str("[redacted]")
    }
}

/// Optional TLS material for `https://` control-plane URLs. PEM bytes are
/// held in memory only; the file-based constructor reads them once at
/// startup. A `ca_certificate_pem` replaces the public WebPKI roots (use it
/// for the internal listener's private CA); client certificate and key must
/// be supplied together for mTLS.
#[derive(Clone, Default)]
pub struct TlsOptions {
    pub ca_certificate_pem: Option<Vec<u8>>,
    pub client_certificate_pem: Option<Vec<u8>>,
    pub client_private_key_pem: Option<Vec<u8>>,
}

impl TlsOptions {
    fn is_empty(&self) -> bool {
        self.ca_certificate_pem.is_none()
            && self.client_certificate_pem.is_none()
            && self.client_private_key_pem.is_none()
    }
}

#[derive(Clone, Copy, Debug, Eq, PartialEq)]
enum Scheme {
    Http,
    Https,
}

#[derive(Clone)]
pub struct StdHttpTransport {
    host: String,
    port: u16,
    host_header: String,
    auth_token: Option<AuthToken>,
    scheme: Scheme,
    tls_config: Option<Arc<ClientConfig>>,
    server_name: Option<ServerName<'static>>,
}

impl fmt::Debug for StdHttpTransport {
    fn fmt(&self, formatter: &mut fmt::Formatter<'_>) -> fmt::Result {
        formatter
            .debug_struct("StdHttpTransport")
            .field("host", &self.host)
            .field("port", &self.port)
            .field("scheme", &self.scheme)
            .field("tls", &self.tls_config.is_some())
            .field("auth_token", &self.auth_token)
            .finish()
    }
}

impl StdHttpTransport {
    pub fn connect(base_url: &str) -> Result<Self, ClientConfigError> {
        Self::connect_with_auth_token(base_url, None)
    }

    pub fn connect_with_auth_token(
        base_url: &str,
        auth_token: Option<AuthToken>,
    ) -> Result<Self, ClientConfigError> {
        Self::connect_with_options(base_url, auth_token, TlsOptions::default())
    }

    /// Connect reading TLS PEM material from files. Any unreadable or
    /// malformed file fails closed with `InvalidTlsConfig`.
    pub fn connect_with_tls_files(
        base_url: &str,
        auth_token: Option<AuthToken>,
        ca_file: Option<&Path>,
        client_cert_file: Option<&Path>,
        client_key_file: Option<&Path>,
    ) -> Result<Self, ClientConfigError> {
        let read = |path: &Path| -> Result<Vec<u8>, ClientConfigError> {
            fs::read(path).map_err(|_| ClientConfigError::InvalidTlsConfig)
        };
        let options = TlsOptions {
            ca_certificate_pem: ca_file.map(read).transpose()?,
            client_certificate_pem: client_cert_file.map(read).transpose()?,
            client_private_key_pem: client_key_file.map(read).transpose()?,
        };
        Self::connect_with_options(base_url, auth_token, options)
    }

    pub fn connect_with_options(
        base_url: &str,
        auth_token: Option<AuthToken>,
        tls_options: TlsOptions,
    ) -> Result<Self, ClientConfigError> {
        let (scheme, authority) = if let Some(authority) = base_url.strip_prefix("https://") {
            (Scheme::Https, authority)
        } else if let Some(authority) = base_url.strip_prefix("http://") {
            (Scheme::Http, authority)
        } else {
            return Err(ClientConfigError::InvalidBaseUrl);
        };
        if scheme == Scheme::Http && !tls_options.is_empty() {
            // TLS material against a plaintext URL would silently downgrade
            // the credential; fail closed instead.
            return Err(ClientConfigError::InvalidTlsConfig);
        }

        let authority = authority.strip_suffix('/').unwrap_or(authority);
        if authority.is_empty()
            || authority.contains('/')
            || authority.contains('?')
            || authority.contains('#')
            || authority.contains('@')
            || authority.chars().any(char::is_whitespace)
        {
            return Err(ClientConfigError::InvalidBaseUrl);
        }

        let default_port = match scheme {
            Scheme::Http => 80,
            Scheme::Https => 443,
        };
        let (host, port, host_header) = parse_authority(authority, default_port)?;

        let (tls_config, server_name) = if scheme == Scheme::Https {
            let config = build_client_config(&tls_options)?;
            let server_name = ServerName::try_from(host.clone())
                .map_err(|_| ClientConfigError::InvalidBaseUrl)?;
            (Some(config), Some(server_name))
        } else {
            (None, None)
        };

        let resolve_deadline = Instant::now() + STARTUP_RESOLVE_TIMEOUT;
        let addresses = resolve_addresses(&host, port, resolve_deadline)
            .map_err(|_| ClientConfigError::Resolve)?;
        if addresses.is_empty() {
            return Err(ClientConfigError::Resolve);
        }

        Ok(Self {
            host,
            port,
            host_header,
            auth_token,
            scheme,
            tls_config,
            server_name,
        })
    }
}

fn build_client_config(options: &TlsOptions) -> Result<Arc<ClientConfig>, ClientConfigError> {
    let mut roots = RootCertStore::empty();
    match &options.ca_certificate_pem {
        Some(pem) => {
            let certs = pem_certificates(pem)?;
            if certs.is_empty() {
                return Err(ClientConfigError::InvalidTlsConfig);
            }
            roots.add_parsable_certificates(certs);
        }
        None => {
            roots = RootCertStore::from_iter(webpki_roots::TLS_SERVER_ROOTS.iter().cloned());
        }
    }

    #[allow(deprecated)]
    let provider = Arc::new(rustls::crypto::ring::default_provider());
    let builder = ClientConfig::builder_with_provider(provider)
        .with_safe_default_protocol_versions()
        .map_err(|_| ClientConfigError::InvalidTlsConfig)?
        .with_root_certificates(roots);
    let config = match (
        &options.client_certificate_pem,
        &options.client_private_key_pem,
    ) {
        (None, None) => builder.with_no_client_auth(),
        (Some(cert_pem), Some(key_pem)) => {
            let certs = pem_certificates(cert_pem)?;
            if certs.is_empty() {
                return Err(ClientConfigError::InvalidTlsConfig);
            }
            let key = pem_private_key(key_pem)?;
            builder
                .with_client_auth_cert(certs, key)
                .map_err(|_| ClientConfigError::InvalidTlsConfig)?
        }
        _ => return Err(ClientConfigError::InvalidTlsConfig),
    };
    Ok(Arc::new(config))
}

fn pem_certificates(pem: &[u8]) -> Result<Vec<CertificateDer<'static>>, ClientConfigError> {
    pem_blocks(pem, "CERTIFICATE")
        .map(|blocks| blocks.into_iter().map(CertificateDer::from).collect())
}

fn pem_private_key(pem: &[u8]) -> Result<PrivateKeyDer<'static>, ClientConfigError> {
    let first_block = |label: &str| {
        pem_blocks(pem, label)
            .ok()
            .and_then(|blocks| blocks.into_iter().next())
    };
    if let Some(block) = first_block("PRIVATE KEY") {
        return Ok(PrivateKeyDer::Pkcs8(block.into()));
    }
    if let Some(block) = first_block("RSA PRIVATE KEY") {
        return Ok(PrivateKeyDer::Pkcs1(block.into()));
    }
    if let Some(block) = first_block("EC PRIVATE KEY") {
        return Ok(PrivateKeyDer::Sec1(block.into()));
    }
    Err(ClientConfigError::InvalidTlsConfig)
}

/// Minimal PEM scanner: extracts the base64 body of every block with the
/// given label. Deliberately strict — malformed input is an error, never a
/// partial trust decision.
fn pem_blocks(pem: &[u8], label: &str) -> Result<Vec<Vec<u8>>, ClientConfigError> {
    let text = std::str::from_utf8(pem).map_err(|_| ClientConfigError::InvalidTlsConfig)?;
    let begin = format!("-----BEGIN {label}-----");
    let end = format!("-----END {label}-----");
    let mut blocks = Vec::new();
    let mut rest = text;
    while let Some(start) = rest.find(&begin) {
        let after_begin = &rest[start + begin.len()..];
        let Some(end_at) = after_begin.find(&end) else {
            return Err(ClientConfigError::InvalidTlsConfig);
        };
        let body: String = after_begin[..end_at]
            .chars()
            .filter(|ch| !ch.is_whitespace())
            .collect();
        blocks.push(base64_decode(&body)?);
        rest = &after_begin[end_at + end.len()..];
    }
    Ok(blocks)
}

fn base64_decode(input: &str) -> Result<Vec<u8>, ClientConfigError> {
    fn value(byte: u8) -> Result<u8, ClientConfigError> {
        match byte {
            b'A'..=b'Z' => Ok(byte - b'A'),
            b'a'..=b'z' => Ok(byte - b'a' + 26),
            b'0'..=b'9' => Ok(byte - b'0' + 52),
            b'+' => Ok(62),
            b'/' => Ok(63),
            _ => Err(ClientConfigError::InvalidTlsConfig),
        }
    }
    let bytes = input.as_bytes();
    if bytes.is_empty() || !bytes.len().is_multiple_of(4) {
        return Err(ClientConfigError::InvalidTlsConfig);
    }
    let mut out = Vec::with_capacity(bytes.len() / 4 * 3);
    for chunk in bytes.chunks(4) {
        let padding = chunk.iter().filter(|byte| **byte == b'=').count();
        if padding > 2 {
            return Err(ClientConfigError::InvalidTlsConfig);
        }
        let mut sextets = [0_u8; 4];
        for (index, byte) in chunk.iter().enumerate() {
            if *byte != b'=' {
                sextets[index] = value(*byte)?;
            }
        }
        let triple = u32::from(sextets[0]) << 18
            | u32::from(sextets[1]) << 12
            | u32::from(sextets[2]) << 6
            | u32::from(sextets[3]);
        out.push((triple >> 16) as u8);
        if padding < 2 {
            out.push((triple >> 8) as u8);
        }
        if padding < 1 {
            out.push(triple as u8);
        }
    }
    Ok(out)
}

impl Transport for StdHttpTransport {
    fn execute(
        &self,
        request: &HttpRequest,
        timeout: Duration,
        shutdown: &ShutdownToken,
    ) -> Result<HttpResponse, TransportError> {
        if shutdown.is_cancelled() {
            return Err(TransportError::Cancelled);
        }

        let deadline = Instant::now()
            .checked_add(timeout)
            .ok_or(TransportError::Deadline)?;
        let mut stream = self.connect_stream(deadline, shutdown)?;

        let effective_request;
        let request = if let Some(token) = &self.auth_token {
            let mut owned = request.clone();
            owned
                .headers
                .push(("authorization".to_string(), token.header_value()));
            effective_request = owned;
            &effective_request
        } else {
            request
        };
        let bytes = encode_request(request, &self.host_header);
        let sent = write_with_deadline(&mut stream, &bytes, deadline, shutdown)?;
        let (mut head, mut body_prefix) = read_response_head(&mut stream, &[], deadline, shutdown)
            .map_err(|error| after_send(error, sent))?;
        let mut parsed = parse_response_head(&head).map_err(|_| TransportError::Protocol)?;
        let mut interim_seen = 0_u32;
        while (100..=199).contains(&parsed.status) {
            if parsed.status == 101 {
                return Err(TransportError::Protocol);
            }
            interim_seen += 1;
            if interim_seen > MAX_INTERIM_HEADS {
                return Err(TransportError::Protocol);
            }
            let (next_head, next_prefix) =
                read_response_head(&mut stream, &body_prefix, deadline, shutdown)
                    .map_err(|error| after_send(error, sent))?;
            head = next_head;
            body_prefix = next_prefix;
            parsed = parse_response_head(&head).map_err(|_| TransportError::Protocol)?;
        }

        let body = if parsed.status == 200 {
            read_response_body(
                &mut stream,
                body_prefix,
                &parsed.headers,
                deadline,
                shutdown,
            )
            .map_err(|error| after_send(error, true))?
        } else {
            Vec::new()
        };

        Ok(HttpResponse {
            status: parsed.status,
            headers: parsed.headers,
            body,
        })
    }
}

/// A connected byte stream (plaintext TCP or rustls-wrapped TCP) with
/// deadline timeouts applied to the underlying socket. Keeping this surface
/// minimal lets the existing HTTP framing code stay scheme-agnostic.
trait StreamIo: Read + Write + Send {
    fn apply_timeouts(&self, read: Option<Duration>, write: Option<Duration>) -> io::Result<()>;
}

impl StreamIo for TcpStream {
    fn apply_timeouts(&self, read: Option<Duration>, write: Option<Duration>) -> io::Result<()> {
        if let Some(read) = read {
            self.set_read_timeout(Some(read))?;
        }
        if let Some(write) = write {
            self.set_write_timeout(Some(write))?;
        }
        Ok(())
    }
}

impl<T> StreamIo for Box<T>
where
    T: StreamIo + ?Sized,
{
    fn apply_timeouts(&self, read: Option<Duration>, write: Option<Duration>) -> io::Result<()> {
        (**self).apply_timeouts(read, write)
    }
}

impl StreamIo for StreamOwned<ClientConnection, TcpStream> {
    fn apply_timeouts(&self, read: Option<Duration>, write: Option<Duration>) -> io::Result<()> {
        self.get_ref().apply_timeouts(read, write)
    }
}

impl StdHttpTransport {
    fn connect_stream(
        &self,
        deadline: Instant,
        shutdown: &ShutdownToken,
    ) -> Result<Box<dyn StreamIo>, TransportError> {
        let addresses = resolve_addresses(&self.host, self.port, deadline)
            .map_err(|_| TransportError::BeforeSend)?;
        if addresses.is_empty() {
            return Err(TransportError::BeforeSend);
        }

        let mut saw_timeout = false;

        loop {
            for (index, address) in addresses.iter().enumerate() {
                if shutdown.is_cancelled() {
                    return Err(TransportError::Cancelled);
                }
                let total_remaining = remaining(deadline)?;
                // Fair-share the remaining budget across untried addresses.
                // Slicing a single handshake at 50 ms (the previous behavior)
                // aborted every connect on paths with RTT above the slice.
                let attempts_left = u32::try_from(addresses.len() - index).unwrap_or(u32::MAX);
                let slice = total_remaining / attempts_left.max(1);

                match TcpStream::connect_timeout(address, slice) {
                    Ok(stream) => {
                        stream
                            .set_nodelay(true)
                            .map_err(|_| TransportError::BeforeSend)?;
                        if let (Some(config), Some(server_name)) =
                            (&self.tls_config, &self.server_name)
                        {
                            let connection =
                                ClientConnection::new(Arc::clone(config), server_name.clone())
                                    .map_err(|_| TransportError::BeforeSend)?;
                            return Ok(Box::new(StreamOwned::new(connection, stream)));
                        }
                        return Ok(Box::new(stream));
                    }
                    Err(error) if is_timeout(&error) => {
                        saw_timeout = true;
                    }
                    Err(_) => {}
                }
            }

            if Instant::now() >= deadline {
                return Err(TransportError::Deadline);
            }
            if !saw_timeout {
                return Err(TransportError::BeforeSend);
            }
        }
    }
}

fn resolve_addresses(host: &str, port: u16, deadline: Instant) -> io::Result<Vec<SocketAddr>> {
    // Blocking DNS has no cancellation API: run it on a side thread and
    // bound the caller's wait by the operation deadline (see probe-http).
    let owned_host = host.to_string();
    let (sender, receiver) = std::sync::mpsc::channel();
    thread::spawn(move || {
        let result = (owned_host.as_str(), port)
            .to_socket_addrs()
            .map(|addresses| addresses.collect::<Vec<SocketAddr>>());
        let _ = sender.send(result);
    });
    let wait = deadline
        .checked_duration_since(Instant::now())
        .filter(|wait| !wait.is_zero())
        .ok_or_else(|| io::Error::new(io::ErrorKind::TimedOut, "DNS deadline elapsed"))?;
    let resolved = receiver
        .recv_timeout(wait)
        .map_err(|_| io::Error::new(io::ErrorKind::TimedOut, "DNS deadline elapsed"))??;

    let mut addresses = Vec::new();
    for address in resolved {
        if !addresses.contains(&address) {
            addresses.push(address);
        }
    }
    Ok(addresses)
}

fn parse_authority(
    authority: &str,
    default_port: u16,
) -> Result<(String, u16, String), ClientConfigError> {
    if authority.starts_with('[') {
        let closing = authority
            .find(']')
            .ok_or(ClientConfigError::InvalidBaseUrl)?;
        let host = &authority[1..closing];
        if host.is_empty() {
            return Err(ClientConfigError::InvalidBaseUrl);
        }
        host.parse::<std::net::Ipv6Addr>()
            .map_err(|_| ClientConfigError::InvalidBaseUrl)?;

        let remainder = &authority[closing + 1..];
        let port = if remainder.is_empty() {
            default_port
        } else {
            parse_port(
                remainder
                    .strip_prefix(':')
                    .ok_or(ClientConfigError::InvalidBaseUrl)?,
            )?
        };
        let host_header = if port == default_port {
            format!("[{host}]")
        } else {
            format!("[{host}]:{port}")
        };
        return Ok((host.to_string(), port, host_header));
    }

    if authority.contains('[') || authority.contains(']') {
        return Err(ClientConfigError::InvalidBaseUrl);
    }

    let colon_count = authority.bytes().filter(|byte| *byte == b':').count();
    if colon_count > 1 {
        return Err(ClientConfigError::InvalidBaseUrl);
    }

    let (host, port) = if colon_count == 1 {
        let (host, raw_port) = authority
            .rsplit_once(':')
            .ok_or(ClientConfigError::InvalidBaseUrl)?;
        (host, parse_port(raw_port)?)
    } else {
        (authority, default_port)
    };
    if host.is_empty() {
        return Err(ClientConfigError::InvalidBaseUrl);
    }

    let host_header = if port == default_port {
        host.to_string()
    } else {
        format!("{host}:{port}")
    };
    Ok((host.to_string(), port, host_header))
}

fn parse_port(raw: &str) -> Result<u16, ClientConfigError> {
    if raw.is_empty() || !raw.bytes().all(|byte| byte.is_ascii_digit()) {
        return Err(ClientConfigError::InvalidBaseUrl);
    }
    raw.parse::<u16>()
        .map_err(|_| ClientConfigError::InvalidBaseUrl)
}

fn encode_request(request: &HttpRequest, host_header: &str) -> Vec<u8> {
    let mut encoded = format!(
        "{} {} HTTP/1.1\r\nHost: {}\r\nConnection: close\r\nContent-Length: {}\r\n",
        request.method,
        request.path,
        host_header,
        request.body.len(),
    )
    .into_bytes();

    for (name, value) in &request.headers {
        encoded.extend_from_slice(name.as_bytes());
        encoded.extend_from_slice(b": ");
        encoded.extend_from_slice(value.as_bytes());
        encoded.extend_from_slice(b"\r\n");
    }
    encoded.extend_from_slice(b"\r\n");
    encoded.extend_from_slice(&request.body);
    encoded
}

fn write_with_deadline(
    stream: &mut dyn StreamIo,
    bytes: &[u8],
    deadline: Instant,
    shutdown: &ShutdownToken,
) -> Result<bool, TransportError> {
    let mut offset = 0;
    while offset < bytes.len() {
        if shutdown.is_cancelled() {
            return Err(TransportError::Cancelled);
        }
        stream
            .apply_timeouts(None, Some(remaining(deadline)?.min(IO_SLICE)))
            .map_err(|_| transport_for_progress(offset))?;

        match stream.write(&bytes[offset..]) {
            Ok(0) => return Err(transport_for_progress(offset)),
            Ok(written) => offset += written,
            Err(error) if is_timeout(&error) => continue,
            Err(_) => return Err(transport_for_progress(offset)),
        }
    }
    stream.flush().map_err(|_| transport_for_progress(offset))?;
    Ok(!bytes.is_empty())
}

fn read_response_head(
    stream: &mut dyn StreamIo,
    initial: &[u8],
    deadline: Instant,
    shutdown: &ShutdownToken,
) -> Result<(Vec<u8>, Vec<u8>), TransportError> {
    let mut bytes = Vec::with_capacity(1024);
    bytes.extend_from_slice(initial);
    let mut buffer = [0_u8; 1024];

    loop {
        if shutdown.is_cancelled() {
            return Err(TransportError::Cancelled);
        }
        if bytes.len() > MAX_RESPONSE_HEAD {
            return Err(TransportError::Protocol);
        }
        if let Some(end) = find_header_end(&bytes) {
            if end + 4 > MAX_RESPONSE_HEAD {
                return Err(TransportError::Protocol);
            }
            let body = bytes.split_off(end + 4);
            bytes.truncate(end + 4);
            return Ok((bytes, body));
        }
        if bytes.len() >= MAX_RESPONSE_HEAD {
            return Err(TransportError::Protocol);
        }

        stream
            .apply_timeouts(Some(remaining(deadline)?.min(IO_SLICE)), None)
            .map_err(|_| TransportError::AfterSend)?;

        match stream.read(&mut buffer) {
            Ok(0) => return Err(TransportError::Protocol),
            Ok(read) => {
                bytes.extend_from_slice(&buffer[..read]);
                if let Some(end) = find_header_end(&bytes) {
                    let body = bytes.split_off(end + 4);
                    bytes.truncate(end + 4);
                    return Ok((bytes, body));
                }
            }
            Err(error) if is_timeout(&error) => continue,
            Err(_) => return Err(TransportError::AfterSend),
        }
    }
}

fn read_response_body(
    stream: &mut dyn StreamIo,
    mut body: Vec<u8>,
    headers: &[(String, String)],
    deadline: Instant,
    shutdown: &ShutdownToken,
) -> Result<Vec<u8>, TransportError> {
    // Transfer-Encoding takes precedence over Content-Length (RFC 9112 §6.1);
    // a chunked body must be decoded, and any other final coding (or chunked
    // in a non-final position) is a protocol error.
    let transfer_codings: Vec<String> = headers
        .iter()
        .filter(|(name, _)| name.eq_ignore_ascii_case("transfer-encoding"))
        .flat_map(|(_, value)| value.split(','))
        .map(|token| token.trim().to_ascii_lowercase())
        .filter(|token| !token.is_empty())
        .collect();
    if !transfer_codings.is_empty() {
        if transfer_codings
            .iter()
            .take(transfer_codings.len() - 1)
            .any(|coding| coding == "chunked")
            || transfer_codings.last().map(String::as_str) != Some("chunked")
        {
            return Err(TransportError::Protocol);
        }
        let raw = read_to_eof(stream, body, MAX_CHUNKED_RAW, deadline, shutdown)?;
        return decode_chunked(&raw);
    }

    let content_length = header(headers, "content-length")
        .map(|value| value.parse::<usize>().map_err(|_| TransportError::Protocol))
        .transpose()?;

    if let Some(expected) = content_length {
        if expected > MAX_RESPONSE_BODY || body.len() > expected {
            return Err(TransportError::Protocol);
        }

        let mut buffer = [0_u8; 1024];
        while body.len() < expected {
            if shutdown.is_cancelled() {
                return Err(TransportError::Cancelled);
            }
            stream
                .apply_timeouts(Some(remaining(deadline)?.min(IO_SLICE)), None)
                .map_err(|_| TransportError::AfterSend)?;
            match stream.read(&mut buffer) {
                Ok(0) => return Err(TransportError::Protocol),
                Ok(read) => {
                    let remaining_bytes = expected - body.len();
                    body.extend_from_slice(&buffer[..read.min(remaining_bytes)]);
                }
                Err(error) if is_timeout(&error) => continue,
                Err(_) => return Err(TransportError::AfterSend),
            }
        }
        return Ok(body);
    }

    read_to_eof(stream, body, MAX_RESPONSE_BODY, deadline, shutdown)
}

fn read_to_eof(
    stream: &mut dyn StreamIo,
    mut body: Vec<u8>,
    cap: usize,
    deadline: Instant,
    shutdown: &ShutdownToken,
) -> Result<Vec<u8>, TransportError> {
    let mut buffer = [0_u8; 1024];
    loop {
        if shutdown.is_cancelled() {
            return Err(TransportError::Cancelled);
        }
        if body.len() > cap {
            return Err(TransportError::Protocol);
        }

        stream
            .apply_timeouts(Some(remaining(deadline)?.min(IO_SLICE)), None)
            .map_err(|_| TransportError::AfterSend)?;
        match stream.read(&mut buffer) {
            Ok(0) => return Ok(body),
            Ok(read) => {
                body.extend_from_slice(&buffer[..read]);
                if body.len() > cap {
                    return Err(TransportError::Protocol);
                }
            }
            Err(error) if is_timeout(&error) => continue,
            Err(_) => return Err(TransportError::AfterSend),
        }
    }
}

/// Decode a `Transfer-Encoding: chunked` body: hex chunk-size lines with
/// optional extensions, exact chunk bytes followed by CRLF, and a trailer
/// section terminated by an empty line. Output is capped at
/// MAX_RESPONSE_BODY.
fn decode_chunked(raw: &[u8]) -> Result<Vec<u8>, TransportError> {
    let mut output = Vec::new();
    let mut position = 0_usize;

    loop {
        let line_end = find_crlf(&raw[position..]).ok_or(TransportError::Protocol)? + position;
        let size_line =
            std::str::from_utf8(&raw[position..line_end]).map_err(|_| TransportError::Protocol)?;
        let size_token = size_line.split(';').next().unwrap_or("").trim();
        if size_token.is_empty() || !size_token.bytes().all(|byte| byte.is_ascii_hexdigit()) {
            return Err(TransportError::Protocol);
        }
        let chunk_size =
            usize::from_str_radix(size_token, 16).map_err(|_| TransportError::Protocol)?;
        position = line_end + 2;

        if chunk_size == 0 {
            // Optional trailer lines until the empty line.
            loop {
                let trailer_end =
                    find_crlf(&raw[position..]).ok_or(TransportError::Protocol)? + position;
                if trailer_end == position {
                    return Ok(output);
                }
                position = trailer_end + 2;
            }
        }

        if output.len() + chunk_size > MAX_RESPONSE_BODY || position + chunk_size + 2 > raw.len() {
            return Err(TransportError::Protocol);
        }
        output.extend_from_slice(&raw[position..position + chunk_size]);
        position += chunk_size;
        if &raw[position..position + 2] != b"\r\n" {
            return Err(TransportError::Protocol);
        }
        position += 2;
    }
}

fn find_crlf(bytes: &[u8]) -> Option<usize> {
    bytes.windows(2).position(|window| window == b"\r\n")
}

struct ParsedResponseHead {
    status: u16,
    headers: Vec<(String, String)>,
}

fn parse_response_head(bytes: &[u8]) -> Result<ParsedResponseHead, ()> {
    let head = std::str::from_utf8(bytes).map_err(|_| ())?;
    let mut lines = head.split("\r\n");
    let status_line = lines.next().ok_or(())?;
    let mut parts = status_line.split_whitespace();
    let version = parts.next().ok_or(())?;
    if version != "HTTP/1.0" && version != "HTTP/1.1" {
        return Err(());
    }

    let raw_status = parts.next().ok_or(())?;
    if raw_status.len() != 3 || !raw_status.bytes().all(|byte| byte.is_ascii_digit()) {
        return Err(());
    }
    let status = raw_status.parse::<u16>().map_err(|_| ())?;
    if !(100..=599).contains(&status) {
        return Err(());
    }

    let mut headers = Vec::new();
    for line in lines {
        if line.is_empty() {
            break;
        }
        if line.starts_with(' ') || line.starts_with('\t') {
            return Err(());
        }
        let (name, value) = line.split_once(':').ok_or(())?;
        if name.is_empty()
            || !name
                .bytes()
                .all(|byte| byte.is_ascii_alphanumeric() || byte == b'-')
        {
            return Err(());
        }
        headers.push((name.to_ascii_lowercase(), value.trim().to_string()));
    }

    Ok(ParsedResponseHead { status, headers })
}

pub(crate) fn header<'a>(headers: &'a [(String, String)], name: &str) -> Option<&'a str> {
    headers
        .iter()
        .find(|(header_name, _)| header_name.eq_ignore_ascii_case(name))
        .map(|(_, value)| value.as_str())
}

fn find_header_end(bytes: &[u8]) -> Option<usize> {
    bytes.windows(4).position(|window| window == b"\r\n\r\n")
}

fn remaining(deadline: Instant) -> Result<Duration, TransportError> {
    deadline
        .checked_duration_since(Instant::now())
        .filter(|duration| !duration.is_zero())
        .ok_or(TransportError::Deadline)
}

fn is_timeout(error: &io::Error) -> bool {
    matches!(
        error.kind(),
        io::ErrorKind::TimedOut | io::ErrorKind::WouldBlock
    )
}

fn transport_for_progress(bytes_written: usize) -> TransportError {
    if bytes_written == 0 {
        TransportError::BeforeSend
    } else {
        TransportError::AfterSend
    }
}

fn after_send(error: TransportError, sent: bool) -> TransportError {
    match error {
        TransportError::BeforeSend if sent => TransportError::AfterSend,
        other => other,
    }
}
