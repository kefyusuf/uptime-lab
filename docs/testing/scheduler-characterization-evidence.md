# Scheduler and Detection Characterization — Evidence Record

**Recorded:** 2026-12-11
**Scope:** backfilled-evidence (claim-path) analysis executed per
`scheduler-detection-characterization.md`. No probing was performed; no
live-probe mixes were run (see "Deferred" below). This record qualifies
behavior at the protocol scale only — it is not a supported Monitor count,
capacity claim, or SLO.

## Method

- Fresh reproduction of the populated-data EXPLAIN suite
  (`TestExplainEvidenceOverPopulatedDataset`) on the migrated schema:
  25 Monitors × 50 terminal rows + 1 pending row, in
  `postgres:18.6-alpine3.24` (digest-pinned, as in `compose.yaml`) driven
  from a `golang:1.27.5-alpine3.24` container on a Docker network — the
  same shape as `scripts/ci/run-go-postgres-tests.sh`. Suite result: PASS.
- Claim/retention/completion integration suites
  (`-run "Claim|Retention|CompleteCheck"` over the PostgreSQL adapter):
  PASS (package ok, 3.13 s), including skipped-locked reconciliation of
  expired pending runs, newest-50 retention convergence, and the
  confirmation/recovery fold.
- Single-monitor real-stack smoke observation on the Compose stack the
  same day (healthy target only, n=1): monitor created → first terminal
  result ≈ 4.9 s later (claim poll + 85 ms probe); next completion
  60.7 s after the previous one — i.e. bound by the 60-second
  completion-based cadence, with probe durations of 58–85 ms.

## Fresh EXPLAIN (ANALYZE) execution times (2026-12-11)

| Query shape | Execution | Planning |
|---|---|---|
| Inventory first page | 0.169 ms | 0.382 ms |
| History first page | 0.081 ms | 0.234 ms |
| History anchored page | 0.112 ms | 0.049 ms |
| Latest terminal read | 0.132 ms | 0.183 ms |
| Claim candidate | 0.385 ms | 0.289 ms |

A same-day repeat run measured the claim candidate at 0.417 ms. Index
assertions in the suite passed again (the recorded 2026-11-10 plans in
`populated-explain-evidence.md` remain representative).

## Decisions (protocol decision rules applied)

- **No scheduler redesign is justified.** Due-to-claim delay at the
  characterized scale is dominated by the 60-second cadence and the
  single Checker's 4 probe slots, not by database claim latency
  (sub-millisecond candidate selection). The indexed `next_check_at`
  column therefore stays deferred; revisit only if dataset scale or
  measured claim latency grows by orders of magnitude.
- **Detection elapsed time is policy-bound, not scheduler-bound.**
  Confirmation (N=3) / recovery (M=2) at a 60-second cadence, plus up to
  10-second probe timeouts per attempt, dominate end-to-end
  detection/recovery elapsed time. Any future optimization belongs to
  Checker transport/policy work, not schema changes.
- **Reconciliation is claim-driven.** With no worker polling, no
  reconciliation progresses (verified by the passing claim-path suites);
  interruption behavior is unchanged from the #111 design.

## Uncertainty and limits

- Single host, containerized PostgreSQL, warm caches; EXPLAIN ANALYZE
  values are single executions per run (two runs, same order of
  magnitude), not percentile distributions.
- Dataset is exactly the protocol scale (25 × 50 + 1). Concurrency
  evidence is limited to the suites' own race tests (concurrent claim
  attempts create one pending run; retention racing completion does not
  deadlock).
- Scheduler throughput and target availability outcomes were not
  separated by live mixes because no live probing ran; the smoke
  observation above is a single healthy-target datapoint, not a mix.

## Deferred (owner decision)

Live healthy/slow/timeout-heavy/failure-heavy mixes and
checker/API interruption runs require a package-owned controlled target
compatible with the production destination policy (public unicast only).
That approval has not been given and no third-party target was
substituted. The protocol in `scheduler-detection-characterization.md`
is retained so the live portion can be executed later under the same
bounded rules; until then Path A stands and no supported-count or SLO
claim is made.
