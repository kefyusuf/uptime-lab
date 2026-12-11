# ADR-0010: Embedded operator identity with role-based access control

## Status

Accepted

## Context

The panel assumed a single operator: the public API was guarded by one shared
bearer token injected by the web gateway, and the internal listener by a
second shared token. That matched the Path-A local-evaluation scope, but it
cannot express who may *do* what (read-only viewing vs. operating monitors
vs. administering users), and every browser on the gateway shared one
credential. Issue #147 asked for a normal RBAC structure; nothing in the
topology (single Go binary + PostgreSQL + gateway) prevents embedding
identity in the existing stack instead of operating an external IdP.

## Decision

- **Embedded identity store:** a `users` table (username, PBKDF2-HMAC-SHA256
  password hash, one role of `admin`/`operator`/`viewer`, disabled flag) and
  a `sessions` table (SHA-256 hash of the opaque session token, expiry) in
  PostgreSQL, owned by a new `identity` module mirroring the monitoring
  module's layering.
- **Sessions, not bearer tokens, for browsers:** login issues an opaque
  server-side session as an `HttpOnly` `uptime_lab_session` cookie
  (`SameSite=Lax`, `Path=/`, 12-hour unbracketed expiry; `Secure` is opt-in
  via `UPTIME_LAB_SESSION_COOKIE_SECURE` for TLS deployments). The gateway
  forwards the cookie and the single `Set-Cookie` response header; it no
  longer injects the shared token for browser traffic once the web login UI
  lands (follow-up issue).
- **Roles are hierarchical:** `viewer` may read, `operator` additionally
  mutates monitoring resources, `admin` additionally manages users. The
  monitoring adapter enforces operator-or-above for writes; the identity
  adapter enforces admin for user administration. The server is always the
  enforcement point — UI gating is cosmetic.
- **Machine credential retained:** the shared public bearer token remains as
  a break-glass/script credential resolving to an `admin`-equivalent
  identity, so scripts, CI harnesses, and recovery access keep working. The
  internal checker listener is unchanged (machine bearer / mTLS).
- **Bootstrap:** when the users table is empty and
  `UPTIME_LAB_BOOTSTRAP_ADMIN_USERNAME`/`_PASSWORD` are set, the API creates
  that single admin at startup (hashing the password in memory) and logs a
  secret-free event. With no users and no bootstrap configuration, login is
  impossible (fail-closed).
- **Safety guards:** generic login errors (no user enumeration), a dummy
  hash verification for unknown users, per-username+IP login throttling,
  last-admin protection (the final enabled admin cannot be deleted,
  disabled, or demoted), and no self-deletion.

## Alternatives Considered

### External OIDC provider (Keycloak or equivalent)

Rejected for now: a separate IdP service, realm/client provisioning, and
redirect/session plumbing are disproportionate for a single-binary local
deployment. If a multi-instance or federated deployment is ever approved,
OIDC can replace the session issuer behind the same role model.

### JWT access tokens

Rejected for v1: revocation (logout, password change, disabling a user) is
immediate with server-side sessions and awkward with stateless tokens; at
this scale the per-request session lookup is irrelevant.

### Keep the shared token only

Rejected: it cannot express read-only vs. operator access, which is the
point of introducing identity.

## Consequences

Benefits:

- least-privilege operator access (viewer/operator/admin) with auditable
  usernames in the identity context;
- immediate revocation via session deletion and the disabled flag;
- no new runtime service to operate.

Costs:

- authentication becomes a documented attack surface of the public API:
  login throttling, cookie flags, and password hashing must be maintained;
- one more migration and a second bounded module to keep contract-clean;
- browser session support in the gateway (cookie forwarding) is required
  before the login UI can replace token injection.

## Implementation note (web login UI)

The browser login/session UI landed subsequently: the gateway no longer
injects the shared machine token for browser traffic, fetches send cookies
same-origin, and the app guards routes behind `GET /auth/me` resolution
with a `/login` page and sidebar identity block. The machine bearer remains
for scripts and CI direct-API calls.

## Related Documentation

- [ADR-0005 — Dedicated authenticated internal listener](0005-internal-listener-authentication.md)
- [Audit backlog classification](../roadmap/2026-12-11-audit-backlog-classification.md)
- [Go Control Plane guide](../backend/go-control-plane.md)
