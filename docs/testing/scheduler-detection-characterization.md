# Scheduler and Detection Characterization Protocol

## Purpose

Bounded, evidence-only characterization of the local single-Checker pipeline:
due eligibility → claim delay → probe duration → result persistence → terminal
outcome → confirmation/recovery visibility. This protocol exists to prioritize the
remaining scheduler/checker work (#110/#111 follow-ups) and to decide whether a
scheduler redesign is ever necessary. It explicitly does **not** produce a supported
Monitor count, capacity claim, or SLO.

## Non-goals

- No production workload, third-party traffic, or public-internet load.
- No distributed workers, queues, or new metrics stacks.
- No public-exposure qualification and no availability guarantee.
- No optimization work without a measured bottleneck from this protocol.

## Existing evidence to reuse first

- The populated-data EXPLAIN record (`docs/testing/populated-explain-evidence.md`):
  25 Monitors × 50 terminal rows with index-usage assertions for the exercised
  query shapes. It qualifies index usage at that scale only — not concurrent
  execution capacity or detection latency.
- The composed real-stack journeys in CI and `docs/devops/current-handoff.md`,
  which already prove claim → probe → persist → readback at small scale.

## Prerequisites (measurement gate)

Live-probe characterization needs a **package-owned controlled target** that the
production destination policy accepts (public unicast destinations only). Until the
owner approves such a target (for example a checker-side test fixture reachable at a
public address, or a policy-scoped test harness), live measurement is deferred and
only backfilled-evidence analysis (below) may run. Do not substitute arbitrary
third-party targets.

**Status (2026-12-11, updated 2026-12-12):** the backfilled-evidence analysis was executed and
recorded in `scheduler-characterization-evidence.md` (claim-path sub-millisecond
at 25×50 scale; no scheduler redesign justified; indexed `next_check_at` stays
deferred). The live-probe portion was then executed on 2026-12-12 against a
package-owned local target using the test-policy characterization runner
(production destination policy unchanged); results are recorded in the same
evidence document. Bounded re-runs remain possible via
`scripts/characterization/run-live-characterization.sh`.

## Bounded protocol (when the gate is met)

- Scale: at most the populated-evidence shape (25 Monitors × 50 retained terminal
  rows) plus one pending run per Monitor; single Checker (4 probe slots), 60-second
  completion-based cadence, 10-second probe timeout (R0 conventions, not guarantees).
- Controlled target mixes: healthy (fast 2xx), slow (near-deadline responses),
  timeout-heavy (blackholed/unresponsive), and failure-heavy (5xx), each in separate
  bounded runs with a fixed wall-clock budget and explicit stop criteria.
- Measurements per run: offered vs completed checks; due-to-claim delay;
  terminalization lag (completion timestamp vs durable visibility); detection
  elapsed time (first failure → confirmed unavailable) and recovery elapsed time
  (first success after outage → available), including the N=3/M=2 contribution;
  unknown/inconclusive outcome counts.
- Interruption cases: Checker restart mid-flight and API restart during backlog;
  record that reconciliation is claim-driven (no worker poll, no reconciliation)
  rather than assuming background progress.
- Record actual runtime/configuration (image digests, pool bounds, slot count),
  measurement uncertainty, and raw counts beside every derived number. Scheduler
  throughput must be reported separately from target availability outcomes.

## Backfilled-evidence analysis (runnable now)

Using SQL-seeded terminal rows (no probing), measure claim-path behavior only:
candidate selection latency distribution, reconciliation batch behavior at the
100-row bound, and retention cost per completion at 25×50 scale. This needs no
controlled target and no external traffic, and it must be labeled as claim-path
evidence, not detection evidence.

## Decision rules

- If due-to-claim delay stays well below one cadence (60 s) across mixes, no
  scheduler redesign is justified; keep the current claim model.
- If detection elapsed time is dominated by probe timeouts or result-delivery
  retries rather than claim delay, prioritize Checker transport work over
  scheduler schema changes (e.g. defer `next_check_at`).
- Any supported-count or SLO statement requires a separately approved
  characterization run meeting this protocol end to end.
