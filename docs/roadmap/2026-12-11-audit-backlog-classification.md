# Audit Backlog Classification (Post-R3-2)

**Status:** Accepted classification for issues #108–#119. This document sequences the
2026-11-29 standards-audit backlog against the approved Path-A scope (single-operator
loopback evaluation; external beta NO-GO). It does not authorize Path-B work.

## Baseline

- Landed baseline before the audit increments: `main@85ed626` (R3-2, PR #106), plus
  dependency landings #101/#102/#105.
- Audit verification re-checked every finding against live source at `main@701a411`;
  no finding was stale in substance (several severities are lower under Path A because
  canonical Compose publishes no API/DB/Checker ports and Web is loopback-only).
- Dependency PRs landed first, in order: #121 (npm security group fixing the audit gate),
  #122 (Go 1.27.5 closing GO-2026-7052/7038), #116 (goose 3.30.2), #120 (setup-node 7.2.0),
  #123 (#109 HTTP hardening).

## Classification

| Issue | Class | Landed in the hardening sequence | Remaining / gate |
|---|---|---|---|
| #108 listener/auth | Path-A correctness now | Dedicated internal listener, bearer auth with fail-closed config, Rust token plumbing, internal OpenAPI security scheme, internal TLS/mTLS (opt-in PEM files, fail-closed pairing), public bearer boundary with fail-closed wildcard binds + gateway server-side injection, public OpenAPI `securitySchemes` | None for the single-operator scope; external exposure still requires the Path-B pivot decisions (multi-operator identity, ingress TLS) beyond this single shared credential |
| #109 HTTP limits | Path-A correctness now | Body limits + 413 everywhere, strict JSON, target-URL cap (domain + migration 00006), header/envelope consistency | None (contract declarations landed with #115) |
| #110 Rust checker | Path-A correctness/safety now | Signal wiring + bounded drain, ready-dir/cleanup/heartbeat freshness, transport connect/chunked/1xx, retryable 429/5xx + Retry-After, panic isolation, caller-bounded DNS, IPv6 `2000::/3` allowlist, space/single-label rejection, buffered heads, fair-share connect, jittered backoff | Strictly cancellable DNS (deadline-aware resolver) only if characterization shows thread accumulation matters |
| #111 PostgreSQL | Path-A correctness now; one deferred item | Migration 00007 indexes, completion-scoped retention, bounded skip-locked reconciliation, pool bounds/timeouts, goose session locker, availability/incident alignment with regression tests | Indexed `next_check_at` column stays deferred: #119 evidence (2026-12-11) shows sub-ms claim-path latency at characterized scale, so no redesign is justified |
| #112 observability | Path-A baseline now | Sanitized error logging (startup/migrate/handlers/gateway) with cause labels, `ErrorLog` wiring, request-id + access logs, rate limiting, `/metrics` RED + pool gauges on the internal listener, success-only readiness cache, Rust startup/readiness causes + event ts/level/worker_id, Rust-originated `X-Request-Id` per claim/result operation, gateway correlation propagation, worker outcome counters (`event=worker_stats` at shutdown) | None for Path-A scope; OpenTelemetry SDK/collector deferred by ADR-0009 until a multi-host topology is approved |
| #113 web | Path-A correctness now | Edit dead-end fix, WCAG 2.1 AA contrast/focus/aria/title/heading hierarchy, gateway headers/encoding/agent, preloaded assets, error boundary, humanized enums, Label-in-Name | Render-phase retained-target adjustment deliberately kept (React-documented derivation; effect/ref alternatives violate the repo lint rules) — recorded in code |
| #114 devops | Maintenance now; scans follow-up | `.dockerignore` coverage, digest pinning, checker dependency-layer caching, container hardening limits, Dependabot npm/cargo/docker, CI gate symmetry + fixture detection + PR-only cancel, placeholder removal | Scheduled security-scanner workflow (Trivy/Gitleaks/linters) is the next separate increment; it must land with locally-validated findings, not as a red baseline |
| #115 docs/contracts | Maintenance now | Reconciled README/architecture/backend/frontend/glossary/SECURITY, ADRs 0004–0008, OpenAPI merge-key/405/413/Cache-Control/Problem/x-max/internal operationId+security fixes | Availability `oneOf` discriminator deliberately not added (variants share status values; no single discriminator property exists); public `securitySchemes` lands only with public auth (#108 Path-B) |
| #117 target-edit attribution | Decision now | ADR-0008 (continuous logical service; preserve mixed-target evidence with explicit disclosure) + integration pinning test | Target-revision schema only via a separately approved design if alerting later requires per-target attribution |
| #118 this classification | Decision now | This document + handoff update | Any Path-B pivot reopens the relevant R0 decisions explicitly |
| #119 characterization | Evidence protocol now; backfilled + live analysis executed | Bounded protocol in `docs/testing/scheduler-detection-characterization.md`; backfilled-evidence analysis executed 2026-12-11 and live mixes executed 2026-12-12 via the test-policy characterization runner against a package-owned local target, both recorded in `docs/testing/scheduler-characterization-evidence.md` (claim-path sub-ms at 25×50; live detection cadence/timeout-bound; no scheduler redesign justified) | None for Path-A evidence; production destination policy unchanged (runner is test infrastructure only) |

## Sequencing and dependencies

1. Dependency PRs first (#121 → #122 → #116/#120 → #123): the npm security group was
   blocking every web CI run, and the Go stdlib advisories blocked every go-api run.
2. #108/#112 Go listener + telemetry, then #110 Rust hardening (the Rust bearer plumbing
   in #108 is required by the listener split; #110 builds on it).
3. #111 database/API semantics (independent of #110; rebased onto it only for stack order).
4. #113 web, #114 devops (independent surfaces).
5. #115 contracts/docs last, so declarations describe landed runtime behavior.
6. #117/#118/#119 decisions and evidence protocol (this increment).

Suggested implementations from the audit were treated as options and re-justified per
increment; where the verification found a better minimal shape (success-only readiness
caching, availability alignment via the open-incident pointer instead of re-folding the
sequence, render-phase retained state), the landed shape differs from the issue text and
the PR body records why.

## Local acceptance checkpoint (before any R4/R5 work)

A fresh-clone operator journey must pass end to end on loopback:

1. `docker compose up` (canonical) + explicit `uptime-lab-migrate up`; all four services healthy.
2. Register a Monitor through the web UI; observe claim → probe → terminal result.
3. Pause/resume, edit the target, view history and incidents, delete with confirmation.
4. Restart `api` and `checker`; registrations and evidence survive; internal routes
   refuse unauthenticated calls from a second container process.
5. Known limitations acknowledged at the checkpoint: public API unauthenticated
   (loopback/gateway boundary only), newest-50 retention, single Checker, mixed-target
   evidence after edits (ADR-0008), no notification delivery, no supported Monitor
   count or SLO claim (#119).

Anything beyond this checkpoint — remote exposure, multi-operator auth, distributed
workers, queues, notification channels — is Path-B/R4+ work requiring the
reopened-decision process in the R0 brief.
