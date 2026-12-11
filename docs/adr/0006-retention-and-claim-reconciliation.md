# ADR-0006: Completion-scoped retention and bounded claim reconciliation

## Status

Accepted

## Context

The newest-50 terminal retention window was originally enforced by a global window-function `DELETE` inside every `ClaimDueCheck` transaction, before candidate selection. Every worker poll therefore scanned and sorted all terminal rows of all Monitors, even when nothing was due, and contended with completions on the same table. Expired-pending reconciliation was a single unbounded `UPDATE` in the same transaction. At local scale (one checker, at most 50 terminal rows per Monitor) this was tolerable, but cost grew linearly with Monitor count and the claim poll is the hottest path in the system.

## Decision

- Retention runs scoped to the completed Monitor inside `CompleteCheck` (both the normal and late-terminalization paths), after the terminal row and incident fold are written. The prune only ranks that Monitor's terminal rows.
- Claim reconciliation terminalizes expired pending runs in bounded batches (100 rows, ordered by `(deadline_at, id)`, `FOR UPDATE SKIP LOCKED`) served by a partial index on `(deadline_at) WHERE completed_at IS NULL`. Rows beyond one batch wait for the next claim poll.
- Migration 00007 adds the supporting indexes: partial indexes on `incidents.opened_by_check_id` / `resolved_by_check_id` (the `ON DELETE SET NULL` foreign keys), the pending-deadline partial index above, and a latest-terminal index keyed `(monitor_id, completed_at DESC, id DESC)` matching the history/latest keysets.

## Alternatives Considered

### Background maintenance job / separate reconciler process

Rejected for the single-process local topology: it adds a lifecycle, scheduling truth questions (who owns cadence), and a second write path for no measured need. Completion-scoped pruning keeps exactly one Go-owned deletion path.

### Keep claim-time global retention

Rejected: O(N) work per poll with lock contention, paid even when no work is due.

### Indexed `next_check_at` due column

Deferred: due selection already uses skip-locked candidate selection over unpaused Monitors; a persistent next-due column is a larger schema/semantics change to revisit only with characterization evidence (see issue #119).

## Consequences

Benefits:

- claim polls no longer scan the whole terminal table;
- retention cost is proportional to one Monitor's window and paid only by the write that grew it;
- reconciliation is bounded, ordered, and skip-locked under concurrency.

Costs:

- a Monitor's window can exceed 50 rows between completions (e.g. rows inserted by backfill/fixtures) until its next completion;
- `ON DELETE SET NULL` evidence links still depend on the new partial FK indexes for efficiency at scale.

## Related Documentation

- [Data Ownership](../architecture/data-ownership.md)
- [Runtime Flows](../architecture/runtime-flows.md)
- [ADR-0003 — Contract and data ownership](0003-contract-and-data-ownership.md)
