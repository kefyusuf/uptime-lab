# ADR-0009: Correlation IDs and dependency-free metrics for the single-host topology

## Status

Accepted

## Context

Issue #112 required structured telemetry across the three runtimes: sanitized
error causes, structured access logging, request correlation, RED/USE metrics,
and rate limiting. The Go baseline (sanitized logs, `X-Request-Id` middleware,
internal `/metrics`, token-bucket rate limiting) landed earlier; two items
remained open: correlation propagation from the Rust Checker and checker-side
metric counters. Full OpenTelemetry instrumentation was also proposed, but the
approved Path-A topology is a single host with four Compose services and no
collector infrastructure.

## Decision

- **Correlation:** `X-Request-Id` is the correlation contract for v1. The web
  gateway mints (32 lowercase hex) or safely echoes a client-supplied ID,
  forwards it to the Go API, returns it on the response, and records it in its
  access log. The Go API echoes a valid incoming ID or generates one and logs
  it on every access entry. The Rust Checker originates a fresh 32-hex ID per
  claim/result operation (process sequence mixed with wall-clock nanos and
  PID), so a checker's claim and result submission can be matched to API
  access-log lines.
- **Metrics:** the dependency-free Prometheus-text `/metrics` endpoint on the
  internal listener (HTTP RED counters/histograms with bounded route labels,
  DB pool gauges) remains the metrics surface. The Rust Checker keeps
  process-local counters (claim outcomes, probes completed, results
  delivered/failed, retries, panics, active probes, drain timeouts) exposed
  via `Worker::stats()` and printed as one sanitized `event=worker_stats`
  line at shutdown.
- **Tracing:** no OpenTelemetry SDK or `traceparent` emission in v1. There is
  no collector in the single-host topology to receive spans, and adding one
  only to describe four local processes would be cost without signal.

## Alternatives Considered

### Adopt OpenTelemetry now

Deferred, not rejected forever: it becomes the right choice when a
multi-host/collector topology is approved (Path-B pivot). At that point the
`X-Request-Id` minted at the edge is the natural parent for `traceparent`
propagation, so this decision does not block that migration.

### Scrape checker counters over HTTP

Rejected for v1: the Checker intentionally exposes no listener. A shutdown
stats line plus structured lifecycle events cover local diagnosis without
widening the attack surface.

## Consequences

Benefits:

- one correlation ID now joins browser → gateway → API logs, and checker
  operations are matchable in API access logs;
- checker outcome accounting (delivered vs failed vs retried) is visible
  without new network surface;
- no new runtime dependency or collector deployment.

Costs:

- no distributed traces; cross-process latency breakdowns require log
  correlation by hand;
- checker counters are lost on crash (they are process-local by design).

## Related Documentation

- [Audit backlog classification](../roadmap/2026-12-11-audit-backlog-classification.md)
- [Go Control Plane guide](../backend/go-control-plane.md)
- [Rust Checker guide](../checker/rust-checker.md)
