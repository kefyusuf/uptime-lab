# ADR-0004: Availability alignment with durable incident state

## Status

Accepted

## Context

R3-1 introduced assessment-only confirmation/recovery over a bounded newest-first terminal sequence (at most five rows). R3-2 added a durable per-Monitor incident fold on the write path. The two models can diverge: for example, newest-first `[success, inconclusive, failure, failure, failure]` evaluates to `available` over the retained sequence (the walk stops at the inconclusive row) while the durable incident opened by the three failures is still open (one success is below the two-success recovery threshold). A longer sequence whose confirmed run falls outside the five-row window diverges the same way. The browser could therefore show `available` over an open durable incident.

## Decision

- Availability remains derived from the retained terminal sequence (freshness, thresholds, and evidence semantics from R3-1 are unchanged).
- When the sequence verdict is `available`, the read consults durable `incident_state`: if an incident window is open, the assessment is reported as `unavailable/recovering` with the latest evidence. Non-`available` verdicts (`unknown`, `unavailable`) are unchanged.
- Incident windows remain durable and independent of the retained CheckRun window; resolving evidence rows may be pruned (`ON DELETE SET NULL`) while the window persists.

## Alternatives Considered

### Derive availability solely from the durable fold

Rejected because availability must also reflect latest-evidence freshness and inconclusive outcomes (unknown/future/stale), which the fold does not model. It would also change R3-1 evidence semantics for every read.

### Keep the two reads fully independent

Rejected because a user-visible `available` over an open incident is contradictory product behavior, even though each read is internally consistent.

## Consequences

Benefits:

- the two public reads can no longer contradict on recovery state;
- R3-1 sequence semantics and evidence shape are preserved;
- no schema change is needed (the open-incident pointer already exists).

Costs:

- the availability read performs one extra indexed existence query on the `available` path only;
- inconclusive latest evidence still reports `unknown` even with an open incident (documented behavior, not an override).

## Related Documentation

- [Data Ownership](../architecture/data-ownership.md)
- [Runtime Flows](../architecture/runtime-flows.md)
- [Go Control Plane guide](../backend/go-control-plane.md)
- [ADR-0003 — Contract and data ownership](0003-contract-and-data-ownership.md)
