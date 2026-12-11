# Go Control Plane

## Availability policy

Go Monitoring samples its clock once after one successful, validated bounded
recent-terminal read: newest-first, at most `AvailabilitySequenceLimit = 5` rows,
reusing the latest-result three-key ordering (`completed_at`, `issued_at`, `id`
descending) so index 0 matches the latest terminal CheckRun. Unsupported durable
shapes fail as sanitized persistence errors; an invalid evaluation clock fails as
a sanitized evaluation error.

Each terminal observation is classified from its execution fact alone:

| Fresh execution evidence | Outcome | Single-row reason |
|---|---|---|
| HTTP 200–299 | success | successful_response |
| HTTP 100–199 or 300–599 | failure | unexpected_http_status |
| dns_error, timeout, connect_error, tls_error, protocol_error | failure | probe_failure |
| policy_rejected | inconclusive | policy_rejected |
| internal_error, worker_timeout | inconclusive | execution_failure |

The assessment is derived from this newest-first sequence, never from durable
incident state. Future completion of the latest row takes precedence as
`unknown/future_result`; otherwise age greater than 120 seconds takes precedence
as `unknown/stale_result`. Exactly 120 seconds is fresh; comparison is not
rounded. An inconclusive latest row short-circuits to its own unknown reason.
Otherwise the walk stops at the first inconclusive row (a reset boundary): rows
beyond it are neither counted nor validated.

- No terminal result: `unknown/no_result`, evidence omitted.
- Leading failures below the confirmation threshold (N=3): `unknown/awaiting_confirmation` — a transient failure is not yet an outage.
- Leading failures at or above N=3: `unavailable` with the latest failure reason (`unexpected_http_status` or `probe_failure`).
- Leading successes after a confirmed failure run, below the recovery threshold (M=2): `unavailable/recovering`.
- Leading successes at or above M=2, or with no preceding confirmed failure run: `available/successful_response`.

Every non-empty assessment keeps its evidence (index 0), even unknown. The
lookback is retention-bounded: only the five newest terminal rows are read, so a
streak that has aged out of the retained window can neither confirm an outage nor
gate a recovery. There is no body-content or complete-download claim, and no
write or reconciliation. Separate raw-result and availability requests can
observe different CheckIDs; each assessment identifies its own evidence. Public
timestamps are normalized to UTC and validated for JSON representation before the
HTTP response is written.

Current availability is exposed by `GET /monitors/{monitorId}/availability` as a read-only assessment of the recent terminal sequence. It returns `status`, `reason`, UTC `evaluatedAt`, and terminal `evidence` (`checkId`, `completedAt`). A known Monitor without a terminal result returns `200 unknown/no_result` with evidence omitted; the raw latest-result route retains its empty `204`. Every matched availability response, including errors and `405`, uses `Cache-Control: no-store`; `HEAD` returns `405` with `Allow: GET`. No new persistence, reconciliation, history, or public deployment is introduced.

## Status

The Go Control Plane is implemented for public Monitor create/read, latest terminal execution-result read, and the Single-Checker execution loop.

It owns product semantics, scheduling truth, durable Monitor/CheckRun state, public/internal HTTP adapters, explicit migrations, and schema-aware readiness.

Reviewed Go toolchain: Go 1.27.5.

## Scope

The Go runtime is rooted at `apps/api`.

Authoritative contracts:

- public: `contracts/openapi/public.yaml`;
- internal: `contracts/openapi/internal.yaml`.

The public runtime surface is:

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
GET  /monitors/{monitorId}/incidents
GET  /incidents
GET  /system/status
~~~

`GET /incidents` returns one bounded page of currently open incidents across all monitors (newest first, keyset cursor, at most one open incident per monitor), served by the partial `incidents_open_order_idx` index from migration 00008. `GET /system/status` returns the operator-safe deployment snapshot (readiness verdict, API version, schema compatibility); a failed compatibility check is reported as data (`not_ready`/`incompatible`), not an HTTP error.

The internal Checker surface is:

~~~text
POST /internal/checks/claim
PUT /internal/checks/{checkId}/result
~~~

Operational health remains:

~~~text
GET /livez
GET /readyz
~~~

The latest-result route exposes only the latest terminal CheckRun execution fact. Pending rows are invisible; a known Monitor with no terminal result maps to `204`. Bounded check-run history (newest-50 terminal retention) is exposed by `GET /monitors/{monitorId}/history`; unbounded full CheckRun history and materialized availability history remain deferred.

## Durable local scheduling

Scheduling is separate from immutable Monitor registration. Migration 00004 adds `paused boolean NOT NULL DEFAULT false`; existing and new Monitors start active. GET/PUT return only `{state:active|paused}`. PUT sets a desired state and commits before success; repeating the same desired state still acquires the Monitor row lock. Unknown Monitor maps to 404; persistence/commit failures are sanitized 500.

Claims use explicit Read Committed, select active candidates with `FOR UPDATE OF monitor SKIP LOCKED`, then read the locked candidate's current paused state in a separate statement before inserting a CheckRun. This recheck covers a candidate snapshot overlapping a committed pause. Pause does not lock or cancel CheckRuns; work claimed before pause may complete normally. Reconciliation, the pending guard, global concurrency bound and 60-second cadence after the latest terminal completion remain intact. Resume does not reset that cadence.

Scheduling owns strict 1024-byte PUT input, exact token-wise state JSON, JSON with optional UTF-8 charset and no content encoding. Raw path aliases/escapes and any query are 400; only GET/PUT are supported. HEAD/OPTIONS return 405 with `Allow: GET, PUT`. GET rejects body framing. All matched responses use no-store; no redirect or Location is emitted. This local capability adds no ownership, maintenance or deployment qualification.

## Monitoring Domain

Go owns:

- MonitorID;
- CheckID;
- TargetURL registration syntax;
- immutable Monitor;
- normalized CheckResult vocabulary/invariants.

Registration-time TargetURL validation is not execution safety. The Rust Checker performs execution-time destination policy.

## Application Capabilities

### RegisterMonitor / GetMonitor

These preserve the existing immutable public Monitor create/read behavior.

### GetLatestCheckResult

This public read is side-effect free and uses a dedicated read-facing persistence port. It considers only terminal CheckRuns and orders them by `completed_at DESC, issued_at DESC, id DESC`.

A newer pending CheckRun does not hide the previous terminal result, and the read path never reconciles expired pending work. Public `resultKind` values are execution facts only; no up/down/healthy/degraded policy is derived. `worker_timeout` exposes neither `httpStatus` nor a fabricated `durationMs`.

### ClaimDueCheck

Go generates a UUID v7 CheckID and uses one server-time instant to derive scheduling inputs.

Current fixed policy:

~~~text
cadence        60 seconds
probe timeout  10 seconds
deadline       20 seconds
max redirects  3
~~~

The persistence boundary atomically reconciles expired pending work, chooses one due Monitor, and creates one pending CheckRun.

A Monitor with no terminal run is immediately eligible. Otherwise its latest terminal completion controls cadence eligibility.

### SubmitCheckResult

Go validates CheckID/result shape, supplies completion time, and atomically completes the pending CheckRun.

Exact duplicate canonical results are idempotent success.

Conflicting duplicates are rejected.

A result arriving at/after deadline causes Go-owned `worker_timeout` terminalization.

Rust cannot submit `worker_timeout`.

Every terminal completion also advances the durable per-Monitor incident fold inside the same completion transaction, still holding the CheckRun row lock. The fold is a write-path concern; the availability read never consults it. See [Durable incident semantics](#durable-incident-semantics).

## Persistence Ports

Monitoring owns narrow Monitor, latest-result read, and execution persistence interfaces.

`LatestCheckResultRepository` is separate from `CheckExecutionRepository`. The former performs the bounded terminal read; execution persistence remains limited to claim/completion behavior. No generic Unit of Work or repository hierarchy is introduced.

## Database Schema

Go exclusively owns durable product state in PostgreSQL.

The Monitoring schema contains:

~~~text
monitoring.monitors
monitoring.check_runs
monitoring.incidents
monitoring.incident_state
~~~

`monitoring.check_runs` contains:

~~~text
id
monitor_id
issued_at
deadline_at
completed_at
result_kind
http_status
duration_ms
~~~

Database constraints protect valid pending/terminal shapes, bounds, timestamp order, and one pending run per Monitor.

`monitoring.incidents` (migration 00005) contains one row per durable incident window:

~~~text
id
monitor_id
opened_at
resolved_at
opening_reason
opened_by_check_id
resolved_by_check_id
~~~

`opening_reason` is constrained to the closed vocabulary `unexpected_http_status`/`probe_failure`; `resolved_at` is null while open and constrained `>= opened_at` once set. Both evidence links are nullable foreign keys to `monitoring.check_runs` with `ON DELETE SET NULL`, so retention truncation clears the link without deleting the window. A partial unique index (`incidents_one_open_per_monitor_idx`, `WHERE resolved_at IS NULL`) enforces at most one open incident per Monitor; a keyset index (`incidents_monitor_opened_idx`, `(monitor_id, opened_at DESC, id DESC)`) serves the bounded history read.

`monitoring.incident_state` (migration 00005) is the per-Monitor fold position, keyed by `monitor_id`:

~~~text
monitor_id
failure_streak
success_streak
open_incident_id
~~~

Both streaks are non-negative integers defaulting to zero; `open_incident_id` is a nullable foreign key to `monitoring.incidents`. State accrues lazily from the first completion (a missing row reads as the zero value).

## Migrations and Readiness

Migrations are repository-owned SQL under `apps/api/migrations` and are applied only through the separate migration binary:

~~~text
uptime-lab-migrate up
uptime-lab-migrate down
uptime-lab-migrate status
~~~

API startup never auto-migrates.

The production runtime uses a read-only migration compatibility checker for `/readyz`. Compatibility requires the applied Goose migration set to exactly match repository-owned embedded migration versions.

Landed migration SQL is immutable; schema evolution requires a new migration version.

## HTTP Composition

The generic platform server owns operational routing.

`cmd/api` composes:

~~~text
one pgx pool
  |-> Monitoring PostgreSQL repository
  |     |-> public Monitoring module/adapter (create/read/latest terminal result)
  |     |-> execution application
  |           |-> internal Checker adapter
  |
  |-> stdlib wrapper
        |-> read-only migration compatibility checker

public + internal product router
  -> generic platform HTTP server
~~~

Platform-owned `/livez` and `/readyz` keep precedence.

The Go process opens no second PostgreSQL pool for execution or readiness.

## Internal Checker Adapter

The internal adapter maps the two contract operations to `ClaimDueCheck` and `SubmitCheckResult`.

It returns one exact CheckWork or 204 for no work and accepts only the normalized Rust result vocabulary.

Application/database errors are mapped to stable sanitized HTTP responses; raw persistence details do not cross the contract.

## Platform Runtime

Configuration includes the existing HTTP/logging and standard PG environment.

`/livez` remains database-independent.

`/readyz` is bounded, database/schema-aware, and read-only.

Graceful server shutdown remains driven by process cancellation.

## Docker

The API image remains non-root and read-only-compatible and contains both API and migration binaries.

Canonical Compose publishes no application host ports.

The Rust Checker reaches the internal API through `http://api:8081` inside the Compose network. The internal execution routes are served on a dedicated listener (`UPTIME_LAB_INTERNAL_HTTP_ADDR`, default `:8081`), separate from the public listener, and require a bearer token (`UPTIME_LAB_INTERNAL_AUTH_TOKEN`) whenever the internal listener is not loopback-bound. Setting `UPTIME_LAB_INTERNAL_TLS_CERT_FILE`/`UPTIME_LAB_INTERNAL_TLS_KEY_FILE` enables TLS 1.2+ on that listener, and `UPTIME_LAB_INTERNAL_TLS_CLIENT_CA_FILE` additionally requires verified client certificates (mTLS); the bearer token stays required in all modes.

The public listener requires authentication whenever it is bound beyond loopback — the default `:8080` bind fails closed without a credential. Two credential kinds resolve to identities (ADR-0010): an operator session cookie (`POST /auth/login` issues an opaque server-side session; roles are hierarchical `viewer < operator < admin`, viewers are rejected with 403 on mutations and only admins may administer users) and the shared machine bearer token (`UPTIME_LAB_PUBLIC_AUTH_TOKEN`, minimum 32 characters), which resolves to an admin-equivalent identity for scripts and recovery. A presented session cookie must validate — there is no bearer fallback. The web gateway still injects the machine token server-side for browser traffic until the login UI lands. `/livez` and `/readyz` stay unauthenticated for healthchecks, while `/metrics` requires a credential. The first admin is seeded at startup from `UPTIME_LAB_BOOTSTRAP_ADMIN_USERNAME`/`_PASSWORD` only while the users table is empty.

## CI

The path-aware Go job verifies formatting/tidy/mod/vet, architecture fitness, unit/race tests, real PostgreSQL migrations/persistence/composition, and `govulncheck`.

Current architecture fitness:

~~~text
Go architecture tests: 24 passed, 0 failed
~~~

Cross-runtime Docker acceptance is documented separately in [../testing/single-checker-execution-slice.md](../testing/single-checker-execution-slice.md).

## Durable monitor deletion

`DELETE /monitors/{monitorId}` is the eighth public operation. The adapter recognizes the shared raw Monitor resource once deletion is composed, keeps every matched response `no-store`, answers unsupported methods with `Allow: GET, PATCH, DELETE`, rejects declared or streamed bodies with 400, and succeeds with an empty `204` after the commit. After deletion every read of the Monitor is 404 and the inventory excludes it; a repeated delete is 404.

`Repository.Delete` runs one explicit Read Committed transaction whose four statements pipeline through a single `pgx.Batch` round trip: sweep the Monitor's CheckRuns, `SELECT ... FOR UPDATE` the Monitor row with not-found detection, sweep again under the lock, and delete the parent row before committing. The identifier binds as a binary `pgtype.UUID` parameter. The re-sweep under the lock is load-bearing: a claim that commits a pending run between the sweep and the lock would otherwise violate the `NO ACTION` foreign key at the parent delete, and the gated interleaving suite reproduces exactly that failure when the re-sweep is removed. Composition wires the deletion repository and use case through `NewModuleWithDeletion` and `NewHandlerWithDeletion`.

## Monitor target edit

`PATCH /monitors/{monitorId}` is the tenth public operation. The adapter recognizes the shared raw Monitor resource once the edit is composed, keeps every matched response `no-store`, answers unsupported methods with the exact `Allow` combination of the composed capabilities, rejects queries/fragments/alternate raw spellings with 400, and mirrors creation's body handling: `application/json` only, a strict closed single-document decode (`targetUrl` exactly once, no unknown keys, no trailing content), a 16384-byte budget, 400 for malformed framing and 422 for contract violations with zero use-case calls. Success returns `200` with the full closed `Monitor` document; `404` for an unknown Monitor and `422` for a target the domain rejects.

`Repository.EditTarget` runs one explicit Read Committed transaction whose existence probe and `UPDATE monitoring.monitors SET target_url = ... WHERE id = ... RETURNING` pipeline through a single `pgx.Batch` round trip with a binary `pgtype.UUID` binding. The transaction serializes on the Monitor row: an in-flight claim probes the old target and completes durably, the next claim probes the edited target, a racing delete resolves as either a completed edit followed by removal or a not-found edit, and concurrent edits are last-committed-wins. The domain-level edit keeps `id` and `createdAt` immutable. Composition wires the repository and use case through `NewModuleWithTargetEdit` and `NewHandlerWithTargetEdit`; scheduling state and recorded evidence are untouched by an edit. Failure/success streaks and any open incident also carry over unchanged, and in-flight old-target completions count toward the fold and the availability sequence (see [ADR-0008](../adr/0008-target-edit-evidence-attribution.md) for the attribution rule and its disclosed limitation).

## Retained history window

The claim transaction's reconciliation phase enforces a retained history window: after terminalizing expired pending rows, one retention statement removes terminal CheckRuns ranking above the newest 50 per Monitor (window-function rank partitioned by Monitor, ordered by terminal completion then CheckRun identity). Pending rows are never ranked and never removed — the immunity is structural, enforced by the `completed_at` filters. The cap (50) is a repository-owned local convention, not a configurable policy and not an R0-07 decision. The statement pipelines through the deletion adapter's batch formulation, takes no locks beyond the rows it removes, and a completion holding a CheckRun row lock resolves the race benignly (the completion commits; the removed row's later replay observes the existing not-found mapping). The bounded history read, latest-result read and availability assessment are unchanged apart from rows disappearing under the keyset predicate.

## Bounded check-run history read

`GET /monitors/{monitorId}/history` is the ninth public operation: a bounded, terminal-only, keyset-paginated page (default 20, maximum 50) of one Monitor's terminal CheckRuns, ordered by terminal completion descending then CheckRun UUID descending. The adapter runs one explicit Read Committed transaction whose existence probe and page query pipeline through a single `pgx.Batch` round trip, so a concurrent deletion resolves as a consistent page or a 404. The version-`2|` cursor encodes the persisted completion instant plus CheckRun UUID as 88-character base64url and is rejected for cross-resource use; the query grammar, response budget (245760 bytes) and cursor contract mirror the inventory conventions, served by the existing `check_runs_latest_terminal_idx` partial index with equal-completion ties sorted within the page. No new index or migration is added and no query performance claim is made.

## Bounded inventory read

ListMonitors uses a dedicated bounded port and an 88-character raw-base64url position containing version 1, a fixed microsecond UTC timestamp and a lowercase nonzero UUID. Separate parameterized first/continuation queries use `(created_at DESC,id DESC)` and the nonunique `monitoring.monitors_inventory_order_idx`, added by 00003. Raw targets are projected only at most 245,760 bytes; larger values return explicit metadata markers. The use case validates at most 51 candidates, order and strict anchor bounds. HTTP accounts for escaped JSON, 128 framing bytes and all commas, returning complete-prefix continuation or the approved first-item 500. A cursor requires no anchor-row lookup and provides no ownership, authentication or snapshot guarantee. CheckRun state is unchanged.

## Durable incident semantics

R3-2 adds a durable per-Monitor incident fold on the write path and a bounded incident-history read. Availability is derived from the retained terminal sequence and then aligned with durable state: while an incident window is open, an `available` sequence verdict is reported as `unavailable/recovering` until the fold resolves the window. Incidents accrue durably on every completion regardless of retention, so a resolved window persists after its evidence rows are truncated even though availability no longer references it.

The fold (`domain.ApplyIncidentOutcome`) is total and deterministic, reusing the fixed R3-1 thresholds `confirmationFailureThreshold = 3` and `recoverySuccessThreshold = 2` (R0-03 local conventions, not per-Monitor policy):

- N=3 consecutive classified failures open one candidate incident, capturing the confirming failure's reason (`unexpected_http_status` or `probe_failure`) and CheckRun evidence; an already-open incident is never re-opened.
- M=2 consecutive successes resolve the open incident, capturing the recovering CheckRun evidence, then zero both streaks and clear the open pointer.
- An inconclusive result (`policy_rejected`, `internal_error`, `worker_timeout`) resets both streaks and leaves any open incident untouched.
- A first success with no open incident is action none; there is no confirmation gate on the up transition.

`Repository.foldIncidentOutcome` runs inside the completion transaction while the CheckRun row lock is held. It reads the current fold position (a missing `incident_state` row is the zero value), applies the domain fold, writes the `incidents` row before upserting `incident_state` so the `open_incident_id` foreign key always references an existing window, and upserts the streaks/pointer. The steady-state upsert of an existing row whose `monitor_id` is unchanged takes no monitors lock. The claim transaction's reconciliation phase separately zeroes both streaks for exactly the Monitors whose expired pending runs were just terminalized to `worker_timeout` (an inconclusive reconciliation never resolves an open window); it pipelines through one batch and leaves the open pointer untouched.

`GET /monitors/{monitorId}/incidents` is the eleventh public operation: a bounded, keyset-paginated page (default 20, maximum 50) of one Monitor's durable incident windows, ordered by `opened_at DESC, id DESC` over `incidents_monitor_opened_idx`. The version-`3|` cursor encodes the persisted microsecond UTC opening instant plus Incident UUID as 88-character base64url and rejects alternate representations and cross-resource use. The query grammar (optional `limit`/`cursor` each once, 128 ASCII raw bytes, no escapes/plus/semicolon/whitespace/empty values/duplicate or unknown keys), 245760-byte response budget, complete-prefix continuation and approved first-item 500 mirror the inventory/history conventions. Every matched response uses `Cache-Control: no-store`; only GET is supported (`HEAD`/others return 405 with `Allow: GET`); declared or streamed bodies and empty queries are 400. An unknown Monitor is 404; invalid query/cursor is 400; persistence/encode failures are sanitized 500. No incidents is a successful empty `200` page. Each item carries `incidentId`, UTC `openedAt`, `openingReason`, optional `resolvedAt`, and optional `openedByCheckId`/`resolvedByCheckId` evidence links omitted when null (cleared by `ON DELETE SET NULL` truncation). Durable incidents are retained independently of the newest-50 terminal check-run window, so a cursor anchored on a removed evidence row continues with strictly older incidents or an empty page. Composition wires the read repository and use case through the Monitoring module and handler; the gateway forwards only the contracted GET.

This capability adds no notification/delivery (R4), uptime percentage, maintenance window, per-Monitor configurable threshold, aggregation, historical backfill, ownership or remote access.

## Deferred

Still deferred:

- public Monitor operations beyond the eleven implemented (create, inventory, read, latest-result, availability, scheduling GET/PUT, delete, history, target-edit, incidents);
- incident notification/delivery (R4);
- full CheckRun history and materialized availability history;
- mutable Monitor lifecycle beyond the edited target URL;
- multi-worker coordination/leases;
- broker/outbox;
- authentication/authorization;
- CORS/rate limiting;
- public ingress/TLS/deployment topology.
