# Local Development

Current availability is exposed by `GET /monitors/{monitorId}/availability` as a read-only assessment of the latest terminal CheckRun. It returns `status`, `reason`, UTC `evaluatedAt`, and terminal `evidence` (`checkId`, `completedAt`). A known Monitor without a terminal result returns `200 unknown/no_result` with evidence omitted; the raw latest-result route retains its empty `204`. Every matched availability response, including errors and `405`, uses `Cache-Control: no-store`; `HEAD` returns `405` with `Allow: GET`. No new persistence, reconciliation, history, or public deployment is introduced.

## Status

Docker Compose is the canonical local-development substrate.

The current topology runs:

- real PostgreSQL;
- real Go Control Plane;
- real Rust Checker;
- compiled React Web and restricted Node gateway.

This is a development topology, not a production deployment contract.

No application host ports are published.

## Explicit Local Browser Access

Canonical Compose publishes no application ports. Start and migrate the real stack explicitly, then opt in to loopback Web access:

```bash
docker compose -f compose.yaml -f compose.web-local.yaml up -d db api web
docker compose -f compose.yaml -f compose.web-local.yaml exec -T api /usr/local/bin/uptime-lab-migrate up
docker compose -f compose.yaml -f compose.web-local.yaml up -d --wait --wait-timeout 60
```

Open `http://127.0.0.1:4173`. Only Web is published; API, Checker and DB remain private. For a custom port, export `UPTIME_LAB_WEB_PORT=4817` before every paired Compose command and use the matching URL. `.env.example` documents this optional value. An occupied port is an error; do not substitute a wildcard address. Web's `/healthz` verifies assets and remains independent of Go schema readiness. Normal `down` preserves data; `down -v` destroys this project's database.

Create a Monitor, use the bounded inventory, or reopen a saved ID. The detail page has explicit local Pause/Resume scheduling controls; paused Monitors stop receiving **new** claims, while already-claimed work can finish. The persisted state survives API/Checker restarts and Resume does not reset completion-based cadence. An uncertain scheduling PUT requires a new scheduling read, never a blind automatic retry. Availability is a server snapshot; Refresh refetches Monitor and both independent cards. Their CheckIDs can differ. Unknown/no_result differs from raw empty `204`. Unconfirmed creation warns of possible success and duplicate retry; no automatic retry occurs. No browser persistence or polling exists.

Run `./scripts/ci/run-web-browser-tests.sh` for the staged real browser journey and `UPTIME_LAB_WEB_PORT=4817 ./scripts/ci/run-web-browser-tests.sh` for custom-port acceptance. The runner owns and cleans isolated projects/volumes. See [Web verification](../testing/local-monitoring-web.md). Loopback access does not establish remote deployment readiness.

## Prerequisites

- Git
- Docker Engine or Docker Desktop
- Docker Compose >= 2.22.0

Verify:

~~~bash
docker compose version
~~~

## Canonical Topology

The root `compose.yaml` defines exactly four services:

~~~text
PostgreSQL (db)
      |
      | service_healthy
      v
Go Control Plane (api)
      |
      | service_healthy
      v
Rust Checker (checker)

Web asset server starts independently
~~~

The Checker uses the real repository image and:

~~~text
UPTIME_LAB_CONTROL_PLANE_URL=http://api:8081
UPTIME_LAB_INTERNAL_AUTH_TOKEN=${UPTIME_LAB_INTERNAL_AUTH_TOKEN:-uptime_lab_internal_local}
~~~

The API serves the internal Checker routes on the dedicated `:8081` listener (not the public `:8080` listener) and requires the shared bearer token above; override `UPTIME_LAB_INTERNAL_AUTH_TOKEN` on the host to use a different local secret.

The public API likewise requires authentication: browser traffic logs in at `/login` (the Compose bootstrap defaults seed `admin` / `uptime_lab_admin_local` on first boot — change or unset them beyond throwaway local evaluation), while direct API calls from scripts use the machine bearer `UPTIME_LAB_PUBLIC_AUTH_TOKEN` (minimum 32 characters; the gateway itself injects no credential).

To enable internal TLS or mTLS, mount PEM files into the `api` and `checker` services via a Compose override, set `UPTIME_LAB_CONTROL_PLANE_URL=https://api:8081`, and configure the matching `UPTIME_LAB_INTERNAL_TLS_*_FILE` / `UPTIME_LAB_CONTROL_PLANE_TLS_*_FILE` paths inside the containers (see `.env.example` comments). The bearer tokens remain required with TLS enabled.

Both API and Checker are non-root/read-only-compatible. Checker readiness uses `/run/uptime-lab/ready`.

## Fresh Database Bootstrap

A fresh PostgreSQL volume intentionally leaves API live but unready until migrations are explicitly applied:

~~~bash
docker compose build api
docker compose build web checker
docker compose up -d db api

docker compose exec -T api /usr/local/bin/uptime-lab-migrate up

docker compose up -d --wait --wait-timeout 60
docker compose ps
~~~

Before migration:

- `/livez` becomes available;
- `/readyz` remains unavailable;
- Goose metadata is absent.

After explicit migration, API becomes ready and the real Checker starts.

API startup never applies migrations.

## Follow Logs

~~~bash
docker compose logs -f api
docker compose logs -f checker
docker compose logs -f db
docker compose logs -f web
~~~

Checker logs expose stable execution events such as `check_claimed`, `probe_completed`, and `result_delivered` with CheckID/MonitorID where relevant.

## Runtime HTTP Surfaces

Public Monitor transport inside the container network:

~~~text
POST /monitors
GET  /monitors
GET  /monitors/{monitorId}
GET  /monitors/{monitorId}/latest-result
GET  /monitors/{monitorId}/availability
GET  /monitors/{monitorId}/scheduling
PUT  /monitors/{monitorId}/scheduling
DELETE /monitors/{monitorId}
GET  /monitors/{monitorId}/history
PATCH /monitors/{monitorId}
~~~

Internal Checker transport:

~~~text
POST /internal/checks/claim
PUT  /internal/checks/{checkId}/result
~~~

Operational health:

~~~text
GET /livez
GET /readyz
~~~

The internal source contract is `contracts/openapi/internal.yaml`.

Because no application host port is published, these live transports do not imply public network deployment.

## Explicit Database Migrations

Migrations are never applied automatically by API startup.

~~~bash
docker compose exec api /usr/local/bin/uptime-lab-migrate status
docker compose exec api /usr/local/bin/uptime-lab-migrate up
docker compose exec api /usr/local/bin/uptime-lab-migrate down
~~~

Normal schema evolution uses migrations, not volume deletion.

## PostgreSQL Access

~~~bash
docker compose exec db sh -lc 'psql -U "$POSTGRES_USER" -d "$POSTGRES_DB"'
~~~

Development defaults:

~~~text
database: uptime_lab
user:     uptime_lab
password: uptime_lab_local
~~~

Do not reuse development credentials in production.

## Persistence and Restart

Preserve data:

~~~bash
docker compose down
docker compose up -d --wait --wait-timeout 60
~~~

The existing migrated volume is reused; no migration rerun is required when the migration set is unchanged.

The canonical smoke verifies Monitor registration/execution before normal restart and retains Monitor state after restart.

## Destructive Reset

Delete local PostgreSQL state:

~~~bash
docker compose down -v
~~~

After destructive reset, API returns to live-but-unready until the explicit migration command runs again. Previous Monitor and CheckRun state is absent.

## Optional Environment Overrides

The stack works without a copied environment file.

`.env.example` documents local PostgreSQL overrides:

~~~dotenv
POSTGRES_DB=uptime_lab
POSTGRES_USER=uptime_lab
POSTGRES_PASSWORD=uptime_lab_local
~~~

Initialization variables affect a fresh PostgreSQL data directory only.

## Worktree and Project Isolation

No fixed Compose project name, container name, globally named network, or globally named volume is used.

For parallel worktrees:

~~~bash
export COMPOSE_PROJECT_NAME=uptime-lab-my-branch
~~~

Use the same project name for build/up/exec/logs/down commands in that worktree.

## Host Verification

Go:

~~~bash
cd apps/api
go test ./...
go test -count=1 -race ./...
~~~

Rust:

~~~bash
cd apps/checker
cargo fmt --all --check
cargo check --workspace --all-targets --locked
cargo clippy --workspace --all-targets --all-features --locked -- -D warnings
cargo test --workspace --all-targets --locked
~~~

Real PostgreSQL and real Docker remain required CI evidence.

## Repository Verification

~~~bash
./scripts/ci/test-detect-local-dev-changes.sh
./scripts/ci/test-check-local-dev.sh
./scripts/ci/test-smoke-local-dev.sh
./scripts/ci/check-local-dev.sh .
./scripts/ci/smoke-local-dev.sh
docker compose config --quiet
~~~

The canonical Docker smoke proves the real execution path using:

~~~text
targetUrl = http://web/

Go claim
-> Rust Checker
-> production private-address policy
-> policy_rejected
-> Go result submission
-> PostgreSQL terminal CheckRun
-> GET /monitors/{monitorId}/latest-result
-> GET /monitors/{monitorId}/availability
~~~

The target resolves to the private Compose network. Production policy must reject it; there is no test-only private-network bypass or public-internet dependency.

The smoke bounded-polls PostgreSQL, verifies one terminal `policy_rejected` CheckRun and zero pending rows, then reads the same terminal fact through `GET /monitors/{monitorId}/latest-result`. The public payload must match the persisted CheckID and duration, omit `httpStatus`, and keep `resultKind = policy_rejected`; pending work remains invisible. It then requires exact availability/evidence keys, `unknown/policy_rejected`, the same CheckID and completion instant, and a PostgreSQL-validated age between zero and 120 seconds inclusive. A delayed run returning `stale_result` fails. The same CheckID/MonitorID is also correlated with Checker events:

~~~text
check_claimed
-> probe_completed(policy_rejected)
-> result_delivered
~~~

The fake-Docker harness validates shell control flow and diagnostics only. The real smoke is authoritative runtime evidence.

## Troubleshooting

### API is unhealthy

Inspect `docker compose ps` and API/DB logs. On a fresh volume, keep API running and apply migrations explicitly.

### Checker is unhealthy

~~~bash
docker compose ps
docker compose logs checker
docker compose logs api
~~~

Checker health means its worker loop started after configuration/runtime construction; it does not mean an external target is reachable.

### Migration status is unexpected

~~~bash
docker compose exec api /usr/local/bin/uptime-lab-migrate status
~~~

### Parallel worktrees interfere

Use a distinct `COMPOSE_PROJECT_NAME`.

## Current Limitations

- Web serves the React client and proxies only the twenty-one public Go operations. It starts independently with build-asset health.
- Public Monitoring surface covers Monitor create/read/list, latest terminal result, current availability assessment, pause/resume scheduling, confirmed delete, bounded check-run history and target-URL edit.
- Bounded check-run history (newest-50 terminal retention) is available; unbounded full CheckRun history and materialized availability history remain unavailable.
- Monitor lifecycle mutations require an authenticated session (or the machine bearer) and remain local-only via the loopback-published gateway.
- Only one logical Checker process is supported.
- Production probe execution rejects private/non-public destinations.
- No application host port is exposed.
- Ingress/TLS and production deployment topology remain deferred (authentication/authorization and rate limiting are implemented).

## Related Architecture

- [Architecture index](../architecture/README.md)
- [Container View](../architecture/container-view.md)
- [Runtime Flows](../architecture/runtime-flows.md)
- [Data Ownership](../architecture/data-ownership.md)
- [Go Control Plane](../backend/go-control-plane.md)
- [Rust Checker](../checker/rust-checker.md)
- [Single-Checker Execution Testing](../testing/single-checker-execution-slice.md)
- [Repository Governance](repository-governance.md)

## Inventory migration and discovery

New immutable00003 adds the nonunique `(created_at DESC,id DESC)` Monitor index. Start API live but unready, explicitly migrate, verify readiness, then start Checker. Canonical smoke checks the index after each explicit migration; a missing/wrong index fails with task-owned cleanup. Exact migration-set readiness is not rolling-upgrade compatibility.

The loopback start page lists registered targets in one replacing20-row page. Inventory introduces no CheckRun mutation, ownership boundary or remote release configuration. A first target exceeding245760 escaped JSON bytes returns fixed500 and can block traversal; direct UUID reopen remains available. Canonical Compose remains four services without published ports.
