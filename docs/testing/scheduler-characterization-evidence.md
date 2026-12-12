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

## Live characterization (executed 2026-12-12)

The protocol's live portion ran against a package-owned local target
(`scripts/characterization/target-server.mjs` on the characterization
Compose network) driven by the test-policy `characterization-runner`
binary — the production worker/control-plane/probe stack with the
destination policy relaxed for non-public addresses. The production
checker binary and its public-unicast policy are unchanged; the runner
is never shipped in the canonical checker image.

Run shape (bounded by the protocol): 12 monitors (3 per mix:
healthy/slow-6s/timeout-blackhole/failure-500), single runner with
4 probe slots, 60-second completion cadence, 10-second probe timeout.
Timeline (UTC): monitors created 10:50:06, checker started 10:51:31,
failure1 flipped error→healthy 10:55:31, checker stopped 10:58:32 and
restarted 11:00:06, measurement ended 11:03:06. Reproduce with
`scripts/characterization/run-live-characterization.sh`.

### Offered vs completed (123 offered, 122 completed, 0 pending at end)

| Mix | Monitors | Completed each | Outcome kinds |
|---|---|---|---|
| healthy | 3 | 10–11 | http_response 200 (probe 1–38 ms) |
| slow | 3 | 10 | http_response 200 (probe ~6.0 s) |
| timeout | 3 | 9 | timeout (probe ~10.2 s, at the 10 s deadline) |
| failure (500) | 2 | 10 | http_response 500 throughout |
| failure→recovered | 1 | 10 | 4× http_response 500, then 6× 200 after the flip |

No unknown/inconclusive outcomes occurred (no worker_timeout or
policy_rejected rows); timeout monitors complete fewer runs because
each cycle is cadence-plus-probe-time (≈70 s).

### Due-to-claim delay (derived: issued_at − (previous completed_at + 60 s))

Pre-interruption medians are sub-second on every mix (healthy 0.40 s /
slow 0.51 s / timeout 0.43 s / failure 0.68 s; maxima ≤ 5.2 s), so the
claim path is not the detection bottleneck live either. Runs issued
immediately after the checker restart show 47–91 s derived delay —
the 90-second stop — after which cadence re-syncs.

### Detection and recovery elapsed (durable incident instants)

- Fast-failure detection (first 500 → incident opened, N=3): 121–122 s.
- Timeout detection (first timeout → opened, N=3): 142–146 s — each
  10-second probe deadline extends its cycle, exactly as the
  completion-based cadence predicts.
- Recovery (failure1): flipped at 10:55:31, first success 10:55:41,
  incident resolved 10:56:41.56 — 70 s flip→resolved, 60.3 s
  first-success→resolved (M=2 at cadence).
- Terminalization lag proxy (completed_at − (issued_at + duration)):
  median 0.01–0.05 s per mix; isolated maxima ≤ 4.3 s around the
  restart drain. Result persistence is not a visible delay contributor.

### Interruption

No runs were issued while the checker was stopped (10:58:32–11:00:03);
the backlog was claimed immediately at restart (bulk issued_at
11:00:04) with derived due delays matching the stop duration —
reconciliation remains claim-driven, with no background progress
while no worker polls. No pending run crossed its deadline during
this stop, so expired-pending reconciliation to `worker_timeout`
was not exercised live (it remains covered by the claim-path suites).

### Live-run limits

- 12 monitors, not the protocol's 25-monitor maximum; one host, one
  runner, warm caches, loopback-grade target latency. Due-to-claim
  delay is derived from stored timestamps (there is no persisted due
  instant), so it is an approximation bounded by clock resolution of
  the same database.
- The runner's relaxed destination policy means target-answer timing
  is measured faithfully, but production-policy rejections (by design)
  are not part of this run.

## Decision after live evidence

The live measurements confirm the backfilled conclusions: detection
elapsed time is dominated by the 60-second cadence, the N=3/M=2 fold,
and probe deadlines — not by claim latency, scheduler throughput at
this scale, or result persistence. No scheduler redesign is justified;
the indexed `next_check_at` column stays deferred, and no
supported-count or SLO claim is made. Path A stands.
