# Data Ownership

**Architecture state:** Committed

**Implementation state:** Implemented for Monitor registration/read, latest terminal CheckRun read, and single-Checker execution persistence.

Current availability is exposed by `GET /monitors/{monitorId}/availability` as a read-only assessment of the latest terminal CheckRun. It returns `status`, `reason`, UTC `evaluatedAt`, and terminal `evidence` (`checkId`, `completedAt`). A known Monitor without a terminal result returns `200 unknown/no_result` with evidence omitted; the raw latest-result route retains its empty `204`. Every matched availability response, including errors and `405`, uses `Cache-Control: no-store`; `HEAD` returns `405` with `Allow: GET`. No new persistence, reconciliation, history, or public deployment is introduced.

## Primary Ownership Rule

Go exclusively owns durable product state in PostgreSQL.

PostgreSQL is not a shared integration surface between Web, Go, and Rust.

## Runtime Access

### Web Client

React consumes the public Go contract through Web's fixed same-origin gateway and never accesses PostgreSQL directly. Its card states are temporary snapshots, not durable product state or a client-side availability policy.

### Rust Checker

The Rust Checker is implemented and obtains work/submits normalized results through the internal Go contract.

Rust never accesses PostgreSQL directly.

### Go Control Plane

Go owns schema access, migrations, scheduling truth, persistence mapping, and interpretation of durable CheckRun state.

The production API uses one PostgreSQL pool for Monitoring persistence and readiness composition.

## Monitoring Schema

The module-owned namespace is:

~~~text
monitoring
~~~

Current durable tables are:

~~~text
monitoring.monitors
monitoring.check_runs
monitoring.incidents
monitoring.incident_state
~~~

`monitoring.monitors` stores Monitor registration state. Identity (`id`) and `created_at` are immutable; `target_url` (target edit) and `paused` (scheduling) are the only mutable columns. Target URLs are bounded to 8192 bytes by domain validation and a database CHECK (migration 00006).

`monitoring.check_runs` stores Go-owned execution identity/timing and terminal normalized results:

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

`monitoring.incidents` stores one durable row per incident window (opened/resolved instants, opening reason, and nullable evidence links to the opening/resolving CheckRuns with `ON DELETE SET NULL`). `monitoring.incident_state` stores the per-Monitor fold state (failure/success streaks and the open-incident pointer) advanced inside the completion transaction.

Database constraints enforce pending/terminal shape, bounds, timestamp ordering, and at most one pending CheckRun per Monitor.

There is no enabled flag, Monitor update/version column, monitor_states table, lease owner, worker identity, or materialized status projection. The public latest-result read queries existing terminal `monitoring.check_runs`; it does not add duplicated status state.

## Persistence Boundary

Monitoring persistence is intentionally narrow.

Monitor persistence supports create/read, target-URL edit, pause/resume scheduling, and serialized hard deletion.

Execution persistence supports atomic due claim and completion. Claim creates the pending CheckRun; Rust does not create or mutate database rows directly.

A separate latest-result read port selects the latest terminal CheckRun without locks, writes, or reconciliation. Pending rows remain invisible.

Availability reuses that same read port and samples the injected Go clock after
row validation. The assessment is computed in memory under the
[Go availability policy](../backend/go-control-plane.md#availability-policy);
it introduces no status table, materialized projection, or SQL policy. When the
sequence verdict is `available`, the read also consults durable
`incident_state`: an open incident aligns the assessment to
`unavailable/recovering` until the fold resolves it.

Late completion is resolved by Go into durable `worker_timeout` state using the stored deadline.

## Migrations

Versioned SQL lives under `apps/api/migrations`:

~~~text
00001_create_monitoring_monitors.sql
00002_create_monitoring_check_runs.sql
00003_add_monitor_inventory_order_index.sql
00004_add_monitor_scheduling_state.sql
00005_create_monitoring_incidents.sql
00006_bound_monitor_target_url.sql
00007_harden_monitoring_indexes.sql
~~~

API startup does not apply migrations.

The separate `uptime-lab-migrate` binary owns explicit `up`, `down`, and `status` operations.

Readiness checks migration metadata read-only against the repository-owned embedded migration set. Landed migration files are protected as immutable history.

## Go Module Ownership

A business module's tables are implementation details of that module, not a cross-module API.

Cross-module SQL reads remain forbidden unless a later accepted architecture decision changes that rule.

## Cross-Module Integration

A future module may interact through a declared application interface or an event boundary justified by a concrete requirement.

No Kafka, RabbitMQ, Redis broker, outbox, or event-sourcing infrastructure is introduced by this milestone.

## Deferred Persistence Decisions

Still deferred:

- materialized availability/status history projection;
- archival beyond the retained newest-50 terminal window;
- multi-worker leases/identity;
- broker/outbox topology;
- production deployment migration orchestration.

## Related Decisions

- [Container View](container-view.md)
- [Module Boundaries](module-boundaries.md)
- [Dependency Rules](dependency-rules.md)
- [Go Control Plane](../backend/go-control-plane.md)
- [Rust Checker](../checker/rust-checker.md)
- [ADR-0003](../adr/0003-contract-and-data-ownership.md)
