# Runtime Flows

**Architecture state:** Committed

**Implementation state:** Public Monitor create/read/list, latest result, current availability with assessment-only confirmation/recovery, pause/resume scheduling, confirmed delete, bounded check-run history, target-URL edit, durable incident history (write-path fold plus bounded read), the internal Go/Rust loop and local browser journey are implemented. Remote exposure, unbounded full CheckRun history, materialized availability history and incident notification remain deferred.

Current availability is exposed by `GET /monitors/{monitorId}/availability` as a read-only assessment of the bounded recent terminal sequence (newest-first, at most five rows). It returns `status`, `reason`, UTC `evaluatedAt`, and terminal `evidence` (`checkId`, `completedAt`). A known Monitor without a terminal result returns `200 unknown/no_result` with evidence omitted; the raw latest-result route retains its empty `204`. Every matched availability response, including errors and `405`, uses `Cache-Control: no-store`; `HEAD` returns `405` with `Allow: GET`. The durable incident fold (migration 00005) is separate write-path persistence; this read only aligns an `available` sequence verdict to `unavailable/recovering` while an incident window is open.

## Purpose

This document defines the current collaboration patterns between Go, Rust, PostgreSQL, and external targets while retaining the committed Web boundary.

## Create Monitor

```mermaid
sequenceDiagram
    actor User
    participant Web as Future Web / container-local caller
    participant Go as Go Control Plane
    participant Monitoring as Monitoring Application
    participant DB as PostgreSQL

    User->>Web: Configure HTTP/HTTPS monitor
    Web->>Go: POST /monitors
    Go->>Monitoring: RegisterMonitor
    Monitoring->>DB: INSERT monitoring.monitors
    DB-->>Monitoring: persisted
    Monitoring-->>Go: Monitor
    Go-->>Web: 201 Monitor
```

`POST /monitors` is implemented and consumed by the local React client through the restricted gateway. Remote public exposure remains deferred.

## Execute Due Check

```mermaid
sequenceDiagram
    participant Rust as Rust Checker
    participant Go as Go Control Plane
    participant Monitoring as Monitoring Execution Application
    participant DB as PostgreSQL
    participant Target as External Target

    Rust->>Go: POST /internal/checks/claim
    Go->>Monitoring: ClaimDueCheck
    Monitoring->>DB: reconcile expired + atomically claim due Monitor
    DB-->>Monitoring: Monitor + durable pending CheckRun
    Monitoring-->>Go: CheckWork
    Go-->>Rust: 200 CheckWork
    Rust->>Rust: validate destination / resolve / bind addresses
    Rust->>Target: bounded HTTP/HTTPS probe
    Target-->>Rust: response or transport outcome
    Rust->>Go: PUT /internal/checks/{checkId}/result
    Go->>Monitoring: SubmitCheckResult
    Monitoring->>DB: terminalize CheckRun
    DB-->>Monitoring: committed
    Go-->>Rust: 204
```

Go owns due-work and durable identity. Rust probes a claimed CheckID once and submits only a normalized result. Rust never accesses PostgreSQL directly.

Each terminal completion also advances the durable per-Monitor incident fold inside the same completion transaction (N=3 failures open one window, M=2 successes resolve it, inconclusive resets both streaks). The fold is write-path state; the availability read below never consults it.

The canonical Docker smoke proves the private `http://web/` target is rejected by production destination policy as `policy_rejected`, persisted as a terminal CheckRun, and read back through the public latest-result route.

## Read Monitor

```mermaid
sequenceDiagram
    actor User
    participant Web as Future Web / container-local caller
    participant Go as Go Control Plane
    participant Monitoring as Monitoring Application
    participant DB as PostgreSQL

    User->>Web: Open Monitor
    Web->>Go: GET /monitors/{monitorId}
    Go->>Monitoring: GetMonitor
    Monitoring->>DB: SELECT monitoring.monitors
    DB-->>Monitoring: Monitor
    Monitoring-->>Go: Monitor
    Go-->>Web: 200 Monitor
```

The Monitor route returns registration state only. Execution facts remain separate from the Monitor payload.

## Read Latest Terminal Result

```mermaid
sequenceDiagram
    actor User
    participant Web as Future Web / container-local caller
    participant Go as Go Control Plane
    participant Monitoring as Monitoring Application
    participant DB as PostgreSQL

    User->>Web: Inspect latest execution fact
    Web->>Go: GET /monitors/{monitorId}/latest-result
    Go->>Monitoring: GetLatestCheckResult
    Monitoring->>DB: SELECT latest terminal CheckRun
    DB-->>Monitoring: terminal CheckRun or no terminal result
    Monitoring-->>Go: latest execution fact / no-result
    Go-->>Web: 200 latest result or 204
```

Only `completed_at IS NOT NULL` rows participate. Pending CheckRuns are invisible, including a newer pending run when an older terminal result exists. `resultKind` is an execution fact, not an up/down verdict. `worker_timeout` exposes neither `httpStatus` nor `durationMs`. Full history remains deferred.

## Current Availability Read

```mermaid
sequenceDiagram
    participant Caller
    participant Go as Monitoring HTTP
    participant App as Monitoring Application
    participant DB as PostgreSQL
    Caller->>Go: GET /monitors/{monitorId}/availability
    Go->>App: GetMonitorAvailability
    App->>DB: Read up to 5 recent terminal CheckRuns, newest-first (no locks or writes)
    DB-->>App: recent terminal sequence or known Monitor/no result
    App->>App: Validate walked prefix, sample clock once, apply freshness then sequence policy (N=3/M=2)
    App-->>Go: immutable assessment with its own evidence
    Go-->>Caller: 200 assessment, Cache-Control no-store
```

Future evidence and age greater than 120 seconds take precedence over the
sequence; exactly 120 seconds is fresh. Unknown reasons distinguish missing,
future, stale, policy-rejected, execution-failed, and below-threshold
(`awaiting_confirmation`) evidence. A confirmed outage (N=3 leading failures)
reads `unavailable`; once it succeeds again below the recovery threshold (M=2) it
reads `unavailable/recovering`, and at M=2 leading successes it reads `available`.
The walk resets at the first inconclusive row and the lookback is retention-bounded
to five rows. The complete mapping is documented in
[Go availability policy](../backend/go-control-plane.md#availability-policy).
Pending runs remain invisible and are never reconciled by this GET. Two separate
raw-result and availability requests can legitimately read different CheckIDs.

## Durable Incident History Read

The browser sends one bounded `GET /api/monitors/{id}/incidents` through the exact same-origin gateway. Go validates the raw query and canonical version-3 cursor before storage; PostgreSQL pages the durable windows in `(opened_at DESC, id DESC)` order with a `limit+1` lookahead (no locks or writes); the application maps the closed incident shape and omits null evidence links. Go returns the complete-prefix page plus an optional continuation cursor as `200` with `Cache-Control: no-store`, and the browser renders the Incident history section (open badge or resolved duration and opening reason).

Unlike availability, this read returns durable write-path state: one row per incident window opened by the fold and retained independently of the newest-50 terminal check-run window. The version-`3|` cursor, query grammar, 245760-byte budget and complete-prefix continuation mirror the inventory/history conventions; only GET is supported (`405 Allow: GET`), every matched response is `no-store`, an unknown Monitor is `404` and no incidents is a successful empty `200`. Optional `openedByCheckId`/`resolvedByCheckId` evidence links are omitted when retention truncation has cleared them (`ON DELETE SET NULL`); the window itself persists. The browser renders the window's open badge or resolved duration and opening reason but does not derive availability from it — the AvailabilityCard remains the separate evidence-derived assessment, so the two reads can diverge.

## Failure Boundary

```mermaid
sequenceDiagram
    participant Target as External Target
    participant Rust as Rust Checker
    participant Go as Go Control Plane
    participant Monitoring as Monitoring Execution Application
    participant DB as PostgreSQL

    Target--xRust: raw DNS/TCP/TLS/protocol/policy outcome
    Rust->>Rust: normalize to closed result vocabulary
    Rust->>Go: PUT normalized result
    Go->>Monitoring: validate/apply completion semantics
    Monitoring->>DB: persist terminal CheckRun
```

Raw library errors, response bodies, headers, resolved addresses, stack traces, and credentials do not cross the internal contract.

A late result is rejected and Go owns the durable `worker_timeout` transition.

## Local Browser Read and Refresh

```mermaid
sequenceDiagram
    participant Browser
    participant Web as Restricted Node gateway
    participant Go as Go Control Plane
    Browser->>Web: GET /api/monitors/{id}
    Web->>Go: GET /monitors/{id}
    Go-->>Browser: immutable Monitor
    par Independent assessment
        Browser->>Web: GET /api/monitors/{id}/availability
        Web->>Go: GET /monitors/{id}/availability
        Go-->>Browser: status/reason/evaluatedAt + optional evidence
    and Independent execution fact
        Browser->>Web: GET /api/monitors/{id}/latest-result
        Web->>Go: GET /monitors/{id}/latest-result
        Go-->>Browser: terminal result or 204
    end
    Browser->>Browser: manual Refresh clears old cards and starts new generation
```

The two CheckIDs may differ. No client-side timer reclassifies status or changes `evaluatedAt`; no polling, browser inventory persistence or joined result/assessment is introduced. Current Monitor errors hide subordinate cards. Navigation and refresh cancel previous reads and suppress late responses. An unconfirmed creation warns that the Monitor may already exist; only an explicit user retry can submit again.

## Local inventory read

The start page sends one bounded collection GET through the exact same-origin gateway. Go validates the raw query and canonical persisted cursor before storage. PostgreSQL reads `limit+1` candidates in `(created_at DESC,id DESC)` order using a strict tuple lower bound without finding an anchor row. Oversized targets become metadata markers. Go includes complete items within 245,760 JSON bytes; continuation names the last included row. Web replaces one 20-row page and opens the existing detail route without health fan-out. Refresh resets the anchor; Retry repeats the failed anchor; cancellation/generation checks suppress late responses.

An oversized first item returns the approved 500 and blocks that traversal position. Inventory provides local discovery without authorization, snapshot isolation or lifecycle mutation.

## Correlation Context

CheckID and MonitorID are stable cross-runtime correlation identifiers for the implemented execution path. No tracing backend or concrete distributed-tracing propagation contract is introduced by this milestone.

## Related Decisions

- [Container View](container-view.md)
- [Module Boundaries](module-boundaries.md)
- [Dependency Rules](dependency-rules.md)
- [Data Ownership](data-ownership.md)
- [Rust Checker](../checker/rust-checker.md)
- [ADR-0002](../adr/0002-control-plane-and-execution-plane.md)
- [ADR-0003](../adr/0003-contract-and-data-ownership.md)
