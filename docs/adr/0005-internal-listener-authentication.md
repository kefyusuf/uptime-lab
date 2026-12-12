# ADR-0005: Dedicated authenticated internal listener

## Status

Accepted

## Context

The Go Control Plane originally served public `/monitors/*` routes and internal `/internal/checks/*` execution routes on one listener, separated only by path prefix. Isolation relied entirely on external ingress filtering, and neither side had credentials. In the canonical Compose topology the API port is unpublished, which limited exposure, but the binary itself bound all interfaces with no authentication.

## Decision

- The internal execution routes are served on a dedicated listener (`UPTIME_LAB_INTERNAL_HTTP_ADDR`, default `:8081`), separate from the public listener (`UPTIME_LAB_HTTP_ADDR`, default `:8080`).
- When `UPTIME_LAB_INTERNAL_AUTH_TOKEN` is set (minimum 16 characters), the internal listener requires `Authorization: Bearer <token>` verified in constant time; failures return a generic `401 problem+json`.
- Configuration fails closed: a non-loopback internal bind without a token is rejected at startup. Loopback-bound local runs may omit the token.
- The Rust Checker sends the same bearer token from configuration; the token type redacts itself in debug output and is never logged.
- The public API remains unauthenticated for the Path-A local topology (single operator, loopback same-origin gateway). Public authN/authZ, TLS ingress, and mTLS remain explicit release gates before any non-loopback exposure (see the audit backlog classification).

## Alternatives Considered

### mTLS between Checker and Control Plane now

Rejected for the local phase: certificate issuance/rotation in Compose is disproportionate to the single-host private-network topology. A shared bearer token on the unpublished internal listener is the interim control; TLS/mTLS stays a documented Path-B requirement.

### Keep one listener with path-based filtering

Rejected because listener separation is cheap, removes a whole class of routing mistakes, and lets platform middleware (metrics endpoint) attach to the internal surface only.

## Consequences

Benefits:

- execution-plane compromise no longer follows from reaching the public port;
- direct binary runs fail closed on wildcard internal binds;
- the internal surface can evolve its own middleware (auth, metrics) independently.

Costs:

- operators must provision the shared token for container-network deployments (Compose provides a documented local-development default);
- bearer credentials travel over the private container network in cleartext until TLS lands.

## Amendment (2026-12-11, issue #108)

The two Path-B gates recorded above have since been implemented on the same
listener split; this amendment supersedes only the "remains a gate" statements:

- **Internal transport TLS/mTLS (opt-in):** `UPTIME_LAB_INTERNAL_TLS_CERT_FILE`
  + `UPTIME_LAB_INTERNAL_TLS_KEY_FILE` enable TLS 1.2+ on the internal
  listener. Adding `UPTIME_LAB_INTERNAL_TLS_CLIENT_CA_FILE` switches it to
  require-and-verify client certificates. The Rust Checker consumes the
  matching `UPTIME_LAB_CONTROL_PLANE_TLS_*_FILE` settings with an
  `https://` control-plane URL; TLS files against an `http://` URL fail
  closed at startup. Bearer authentication remains required in both modes
  (defense in depth). The plaintext default stays for the single-host
  private-network topology only.
- **Public API authentication:** the public listener requires
  `Authorization: Bearer <token>` (`UPTIME_LAB_PUBLIC_AUTH_TOKEN`, minimum 32
  characters) whenever it is bound beyond loopback; configuration fails
  closed otherwise. Liveness/readiness probes stay unauthenticated for
  container healthchecks; `/metrics` requires the same credential. The web
  gateway injects the token server-side (`UPTIME_LAB_PUBLIC_API_TOKEN`) so
  the browser never holds it. The public OpenAPI declares
  `components.securitySchemes.bearerAuth` and per-operation `security`.

Implementation note (2026-12-12): the gateway no longer injects this
machine token for browser traffic. Browsers carry the operator session
cookie instead (ADR-0010, login UI in #150); the machine bearer remains
for scripts, CI harnesses, and recovery, resolving to an admin-equivalent
identity. A presented session cookie must validate — there is no bearer
fallback.

## Related Documentation

- [Container View](../architecture/container-view.md)
- [Go Control Plane guide](../backend/go-control-plane.md)
- [Rust Checker guide](../checker/rust-checker.md)
- [ADR-0002 — Control Plane and Execution Plane separation](0002-control-plane-and-execution-plane.md)
