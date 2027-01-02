//! Loopback TLS integration tests for the control-plane transport.
//!
//! The PEM fixtures are synthetic, self-signed, throwaway credentials
//! (see `.gitleaks.toml` allowlist) generated only for these tests.

use std::{
    io::{Read, Write},
    net::TcpListener,
    path::PathBuf,
    sync::{Arc, mpsc},
    thread,
    time::Duration,
};

use checker_core::{ClaimError, ShutdownToken};
use control_plane_client::{AuthToken, ClientConfigError, ControlPlaneClient, StdHttpTransport};
use rustls::{
    RootCertStore, ServerConfig, StreamOwned,
    pki_types::{CertificateDer, PrivateKeyDer},
    server::{ServerConnection, WebPkiClientVerifier},
};

const TOKEN: &str = "tls-test-token-0123456789abcdef";

fn fixture(name: &str) -> PathBuf {
    PathBuf::from(env!("CARGO_MANIFEST_DIR"))
        .join("tests/fixtures")
        .join(name)
}

/// Minimal PEM reader for the test fixtures (mirrors the strictness the
/// production decoder needs: exact labels, no partial trust decisions).
fn pem_blocks(pem: &str, label: &str) -> Vec<Vec<u8>> {
    let begin = format!("-----BEGIN {label}-----");
    let end = format!("-----END {label}-----");
    let mut blocks = Vec::new();
    let mut rest = pem;
    while let Some(start) = rest.find(&begin) {
        let after = &rest[start + begin.len()..];
        let end_at = after.find(&end).expect("PEM end marker");
        let body: String = after[..end_at]
            .chars()
            .filter(|c| !c.is_whitespace())
            .collect();
        blocks.push(base64_decode(&body));
        rest = &after[end_at + end.len()..];
    }
    blocks
}

fn base64_decode(input: &str) -> Vec<u8> {
    let mut table = [255_u8; 256];
    for (index, byte) in b"ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789+/"
        .iter()
        .enumerate()
    {
        table[*byte as usize] = index as u8;
    }
    let bytes: Vec<u8> = input.bytes().filter(|b| *b != b'=').collect();
    let mut out = Vec::new();
    for chunk in bytes.chunks(4) {
        let mut values = [0_u32; 4];
        for (index, byte) in chunk.iter().enumerate() {
            values[index] = u32::from(table[*byte as usize]);
        }
        let triple = values[0] << 18 | values[1] << 12 | values[2] << 6 | values[3];
        out.push((triple >> 16) as u8);
        if chunk.len() > 2 {
            out.push((triple >> 8) as u8);
        }
        if chunk.len() > 3 {
            out.push(triple as u8);
        }
    }
    out
}

fn fixture_certs(name: &str) -> Vec<CertificateDer<'static>> {
    let pem = std::fs::read_to_string(fixture(name)).expect("fixture cert");
    pem_blocks(&pem, "CERTIFICATE")
        .into_iter()
        .map(CertificateDer::from)
        .collect()
}

fn fixture_key() -> PrivateKeyDer<'static> {
    let pem = std::fs::read_to_string(fixture("tls_key.pem")).expect("fixture key");
    let block = pem_blocks(&pem, "PRIVATE KEY")
        .into_iter()
        .next()
        .expect("fixture key block");
    PrivateKeyDer::Pkcs8(block.into())
}

fn server_config(require_client_cert: bool) -> Arc<ServerConfig> {
    let certs = fixture_certs("tls_cert.pem");
    let key = fixture_key();
    #[allow(deprecated)]
    let provider = Arc::new(rustls::crypto::ring::default_provider());
    let builder = ServerConfig::builder_with_provider(Arc::clone(&provider))
        .with_safe_default_protocol_versions()
        .expect("server protocol versions");
    let builder = if require_client_cert {
        let mut roots = RootCertStore::empty();
        roots.add_parsable_certificates(fixture_certs("tls_ca.pem"));
        let verifier = WebPkiClientVerifier::builder_with_provider(Arc::new(roots), provider)
            .build()
            .expect("client verifier");
        builder.with_client_cert_verifier(verifier)
    } else {
        builder.with_no_client_auth()
    };
    Arc::new(builder.with_single_cert(certs, key).expect("server config"))
}

struct Observed {
    request_head: String,
    peer_certificates: usize,
}

/// Serves a single TLS connection: captures the request head, replies 204.
fn serve_once(config: Arc<ServerConfig>) -> (String, mpsc::Receiver<Observed>) {
    let listener = TcpListener::bind("127.0.0.1:0").expect("bind test listener");
    let addr = listener.local_addr().expect("listener addr").to_string();
    let (sender, receiver) = mpsc::channel();
    thread::spawn(move || {
        let Ok((stream, _)) = listener.accept() else {
            return;
        };
        let _ = stream.set_read_timeout(Some(Duration::from_secs(10)));
        let _ = stream.set_write_timeout(Some(Duration::from_secs(10)));
        let Ok(connection) = ServerConnection::new(config) else {
            return;
        };
        let mut stream = StreamOwned::new(connection, stream);
        let mut buffer = [0_u8; 1024];
        let mut request = Vec::new();
        loop {
            match stream.read(&mut buffer) {
                Ok(0) => break,
                Ok(read) => {
                    request.extend_from_slice(&buffer[..read]);
                    if request.windows(4).any(|w| w == b"\r\n\r\n") {
                        break;
                    }
                }
                Err(_) => return,
            }
        }
        let _ = stream.write_all(
            b"HTTP/1.1 204 No Content\r\nContent-Length: 0\r\nConnection: close\r\n\r\n",
        );
        let _ = stream.flush();
        let (connection, _socket) = stream.into_parts();
        let peer_certificates = connection
            .peer_certificates()
            .map(|certs| certs.len())
            .unwrap_or(0);
        let _ = sender.send(Observed {
            request_head: String::from_utf8_lossy(&request).into_owned(),
            peer_certificates,
        });
    });
    (addr, receiver)
}

#[test]
fn https_claim_roundtrip_with_server_auth() {
    let (addr, observed) = serve_once(server_config(false));
    let client = ControlPlaneClient::connect_with_tls_files(
        &format!("https://{addr}"),
        Some(AuthToken::new(TOKEN)),
        Some(fixture("tls_ca.pem").as_path()),
        None,
        None,
    )
    .expect("TLS client should connect");

    let result = client.claim(&ShutdownToken::new());
    assert_eq!(result, Ok(None));

    let observed = observed
        .recv_timeout(Duration::from_secs(10))
        .expect("server observation");
    assert!(
        observed
            .request_head
            .contains("POST /internal/checks/claim"),
        "{}",
        observed.request_head
    );
    assert!(
        observed
            .request_head
            .to_ascii_lowercase()
            .contains(&format!("authorization: bearer {TOKEN}")),
        "bearer token must travel inside TLS: {}",
        observed.request_head
    );
    assert!(
        observed
            .request_head
            .to_ascii_lowercase()
            .contains("x-request-id:"),
        "correlation id must be present: {}",
        observed.request_head
    );
}

#[test]
fn https_claim_roundtrip_with_mtls_client_certificate() {
    let (addr, observed) = serve_once(server_config(true));
    let client = ControlPlaneClient::connect_with_tls_files(
        &format!("https://{addr}"),
        Some(AuthToken::new(TOKEN)),
        Some(fixture("tls_ca.pem").as_path()),
        Some(fixture("tls_cert.pem").as_path()),
        Some(fixture("tls_key.pem").as_path()),
    )
    .expect("mTLS client should connect");

    let result = client.claim(&ShutdownToken::new());
    assert_eq!(result, Ok(None));

    let observed = observed
        .recv_timeout(Duration::from_secs(10))
        .expect("server observation");
    assert_eq!(
        observed.peer_certificates, 1,
        "server must receive exactly the client certificate"
    );
}

#[test]
fn https_with_untrusted_ca_fails_closed() {
    let (_addr, _observed) = serve_once(server_config(false));
    let client = ControlPlaneClient::connect_with_tls_files(
        &format!("https://{}", _addr),
        Some(AuthToken::new(TOKEN)),
        Some(fixture("tls_other_ca.pem").as_path()),
        None,
        None,
    )
    .expect("client construction should succeed");

    let result = client.claim(&ShutdownToken::new());
    assert!(
        matches!(
            result,
            Err(ClaimError::Transport | ClaimError::AmbiguousTransport)
        ),
        "untrusted CA must fail the claim, got {result:?}"
    );
}

#[test]
fn tls_configuration_errors_are_fail_closed() {
    // TLS files against a plaintext URL would silently downgrade.
    assert_eq!(
        StdHttpTransport::connect_with_tls_files(
            "http://127.0.0.1:8081",
            None,
            Some(fixture("tls_ca.pem").as_path()),
            None,
            None,
        )
        .err(),
        Some(ClientConfigError::InvalidTlsConfig)
    );
    // Missing CA file.
    assert_eq!(
        StdHttpTransport::connect_with_tls_files(
            "https://127.0.0.1:8081",
            None,
            Some(fixture("does-not-exist.pem").as_path()),
            None,
            None,
        )
        .err(),
        Some(ClientConfigError::InvalidTlsConfig)
    );
    // Client certificate without its key (and vice versa).
    assert_eq!(
        StdHttpTransport::connect_with_tls_files(
            "https://127.0.0.1:8081",
            None,
            Some(fixture("tls_ca.pem").as_path()),
            Some(fixture("tls_cert.pem").as_path()),
            None,
        )
        .err(),
        Some(ClientConfigError::InvalidTlsConfig)
    );
    assert_eq!(
        StdHttpTransport::connect_with_tls_files(
            "https://127.0.0.1:8081",
            None,
            Some(fixture("tls_ca.pem").as_path()),
            None,
            Some(fixture("tls_key.pem").as_path()),
        )
        .err(),
        Some(ClientConfigError::InvalidTlsConfig)
    );
}
