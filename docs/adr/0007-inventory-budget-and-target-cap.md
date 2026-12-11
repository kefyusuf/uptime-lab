# ADR-0007: Inventory response budget, first-item limit, and target URL cap

## Status

Accepted

## Context

Inventory pages are capped by a 245,760-byte JSON budget in addition to row limits. The encoder returns complete items only; if the first eligible item cannot fit, it returns a fixed `500` and blocks that traversal position rather than truncating a target or silently skipping a Monitor. Separately, target URLs were unbounded at registration: a single stored target larger than the whole page budget permanently poisoned the first inventory page with `500` until deleted by ID.

## Decision

- Keep the 245,760-byte inventory budget and the complete-prefix/first-item-`500` semantics unchanged. Oversized rows (only possible before the cap, or via direct database writes) still project as metadata markers in the PostgreSQL adapter.
- Bound new targets at the domain (8192 bytes) and in the database (`CHECK (octet_length(target_url) <= 8192)`, migration 00006), so a single registered target can never exceed the page budget and the first-item `500` becomes unreachable through the API.
- Registration/edit bodies remain bounded at the HTTP layer (16,384 bytes, `413` on overflow), well above the URL cap.

## Alternatives Considered

### Raise the page budget

Rejected: response size must stay bounded for the local browser/gateway path; a larger budget only moves the poisoning threshold.

### Truncate oversized targets in responses

Rejected: targets are evidence-bearing identifiers; silent truncation would misrepresent the registered probe target.

### Skip oversized items silently

Rejected: silently hiding a Monitor is worse than a loud fixed `500` for legacy rows, and skipping breaks keyset continuation honesty.

## Consequences

Benefits:

- one-request persistent inventory denial-of-service via registration is closed at both layers;
- page budget and traversal semantics for all legitimate rows are unchanged;
- the marker/`500` path remains as defense for any pre-cap or directly-written rows.

Costs:

- applying migration 00006 requires deleting or editing any pre-existing row above 8192 bytes first (such rows could only exist via the previously unbounded creation path);
- the oversized-projection code path is now defensive rather than reachable through the API.

## Related Documentation

- [Data Ownership](../architecture/data-ownership.md)
- [Go Control Plane guide](../backend/go-control-plane.md)
- [ADR-0003 — Contract and data ownership](0003-contract-and-data-ownership.md)
