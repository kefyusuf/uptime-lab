# ADR-0008: Target-edit evidence attribution

## Status

Accepted

## Context

Target-URL edit (R2) deliberately preserves Monitor identity and all previous CheckRuns, permits in-flight work claimed against the old target to complete, and stores no per-row target revision: CheckRun and incident rows identify only the Monitor. R3-1 confirmation/recovery and R3-2 durable incidents later built sequence and fold semantics on that evidence. Editing a target during a failure streak or an open incident therefore needs an explicit attribution rule: do streaks, availability sequences, and open incidents carry across the edit, and how are old-target results attributed after it?

## Decision

- A Monitor is a continuous logical service. Target edit changes only future claims; it never resets failure/success streaks, never opens or resolves incidents, and never rewrites historical rows.
- In-flight completions claimed against the old target count toward the fold and the availability sequence exactly like any other terminal result. Their evidence remains attributed to the Monitor, with the limitation that rows do not record which target revision produced them.
- Historical incidents keep their original opening evidence; an edit neither relabels nor clears it (`ON DELETE SET NULL` semantics unchanged).
- The limitation is disclosed to operators: the edit panel states that streaks/open incidents carry over and previous-target results remain part of the Monitor's evidence, and the canonical guides state the same qualification.

## Alternatives Considered

### Target revisions (evidence carries the target at issue time)

Deferred, not rejected forever: it requires a separately approved schema/migration and backfill semantics for historical rows whose target cannot be recovered. It becomes attractive if alerting needs per-target attribution; it is not required for the current local scope and must not silently relabel old observations.

### Reset semantics on edit (new evidence stream)

Rejected: it would discard confirmation/recovery context operators may rely on, contradict the R2 identity-preservation design, and complicate incident history (an open window would need a compensating resolution with no matching evidence).

### block edits during open incidents

Rejected: no product requirement supports freezing configuration during an outage; operators often need to retarget precisely then.

## Consequences

Benefits:

- one continuous evidence stream per Monitor; no migration or backfill;
- fold/sequence behavior across edits is deterministic and pinned by integration tests;
- historical facts are never silently relabeled.

Costs:

- mixed-target sequences cannot be separated after the fact from stored rows alone;
- availability/incident attribution after an edit must be read with the disclosed qualification.

## Related Documentation

- [Go Control Plane guide](../backend/go-control-plane.md)
- [Local Monitoring Web](../frontend/local-monitoring-web.md)
- [ADR-0004 — Availability alignment with durable incident state](0004-availability-incident-alignment.md)
- [ADR-0007 — Inventory budget, first-item limit, and target URL cap](0007-inventory-budget-and-target-cap.md)
