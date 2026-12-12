#!/usr/bin/env bash
# Bounded live characterization run (issue #119 follow-up).
#
# Drives the test-policy characterization runner against the package-owned
# local target fixture through healthy/slow/timeout/failure mixes, a
# failure->recovery flip, and a checker stop/restart interruption, then
# collects durable-row measurements as JSON for the evidence record.
# Manual evidence run only; not part of CI. Requires Docker Compose.
set -euo pipefail

ROOT="$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/../.." && pwd)"
DOCKER_BIN="${DOCKER_BIN:-docker}"
export COMPOSE_PROJECT_NAME="${COMPOSE_PROJECT_NAME:-uptime-lab-char-$$}"
COMPOSE_FILE_A="$ROOT/compose.yaml"
COMPOSE_FILE_B="$ROOT/compose.characterization.yaml"
PUBLIC_TOKEN="uptime_lab_public_local_dev_token_32"

compose() { "$DOCKER_BIN" compose -f "$COMPOSE_FILE_A" -f "$COMPOSE_FILE_B" "$@"; }
cleanup() { compose down -v --remove-orphans >/dev/null 2>&1 || true; }
trap cleanup EXIT

mkdir -p "$ROOT/.cache"
WORK="$(mktemp -d "$ROOT/.cache/char.XXXXXX")"
printf 'workdir=%s\n' "$WORK"

sql() { compose exec -T db sh -lc 'psql -v ON_ERROR_STOP=1 -U "$POSTGRES_USER" -d "$POSTGRES_DB" -Atc "$1"' sh "$1"; }
control() { curl -fsS -X POST http://127.0.0.1:19080/control -H 'Content-Type: application/json' -d "{\"key\":\"$1\",\"behavior\":\"$2\"}" >/dev/null; }
api_post_monitor() {
  local key="$1" response
  response="$(compose exec -T api wget -q -O - \
    --header="Authorization: Bearer $PUBLIC_TOKEN" \
    --header='Content-Type: application/json' \
    --post-data="{\"targetUrl\":\"http://target.internal/work/$key\"}" \
    http://127.0.0.1:8080/monitors)"
  printf '%s' "$response" | node -p 'JSON.parse(require("node:fs").readFileSync(0,"utf8")).id'
}

compose up -d --build db api target
for ((attempt=1; attempt<=30; attempt++)); do
  if [[ "$(compose exec -T api wget -q -O - http://127.0.0.1:8080/livez 2>/dev/null)" == ok ]]; then break; fi
  sleep 1
done
compose exec -T api /usr/local/bin/uptime-lab-migrate up
compose up -d --wait --wait-timeout 60 db api target

# Target behaviors for the four mixes.
for key in healthy1 healthy2 healthy3; do control "$key" healthy; done
for key in slow1 slow2 slow3; do control "$key" slow; done
for key in timeout1 timeout2 timeout3; do control "$key" blackhole; done
for key in failure1 failure2 failure3; do control "$key" error; done

printf 'run_started_at=%s\n' "$(date -u +%FT%TZ)"
for key in healthy1 healthy2 healthy3 slow1 slow2 slow3 timeout1 timeout2 timeout3 failure1 failure2 failure3; do
  id="$(api_post_monitor "$key")"
  printf '%s %s\n' "$key" "$id" >> "$WORK/monitors.txt"
done
cat "$WORK/monitors.txt"

compose up -d --wait --wait-timeout 60 checker
printf 'checker_started_at=%s\n' "$(date -u +%FT%TZ)"
sleep 240

# Recovery flip: failure1 starts succeeding; two successes resolve it.
control failure1 healthy
printf 'recovery_flip_at=%s\n' "$(date -u +%FT%TZ)"
sleep 180

# Interruption: no worker polls for 90s; backlog must be reconciled by
# claims after restart, never in the background while stopped.
compose stop checker
printf 'checker_stopped_at=%s\n' "$(date -u +%FT%TZ)"
sleep 90
compose up -d --wait --wait-timeout 60 checker
printf 'checker_restarted_at=%s\n' "$(date -u +%FT%TZ)"
sleep 180
printf 'run_ended_at=%s\n' "$(date -u +%FT%TZ)"

sql "SELECT coalesce(jsonb_pretty(jsonb_agg(row_to_json(t))),'[]') FROM (SELECT m.id::text AS monitor_id, substring(m.target_url from '/work/([A-Za-z0-9_-]+)') AS mix_key, count(r.id) AS runs_offered, count(r.completed_at) AS runs_completed, count(*) FILTER (WHERE r.completed_at IS NULL) AS runs_pending, min(r.completed_at) AS first_completed_at, max(r.completed_at) AS last_completed_at FROM monitoring.monitors m LEFT JOIN monitoring.check_runs r ON r.monitor_id=m.id GROUP BY m.id, m.target_url ORDER BY mix_key) t;" > "$WORK/summary.json"
sql "SELECT coalesce(jsonb_pretty(jsonb_agg(row_to_json(t))),'[]') FROM (SELECT monitor_id, result_kind, http_status, count(*) AS outcomes FROM monitoring.check_runs WHERE completed_at IS NOT NULL GROUP BY monitor_id, result_kind, http_status ORDER BY monitor_id, result_kind, http_status) t;" > "$WORK/outcomes.json"
sql "SELECT coalesce(jsonb_pretty(jsonb_agg(row_to_json(t))),'[]') FROM (SELECT m.id::text AS monitor_id, substring(m.target_url from '/work/([A-Za-z0-9_-]+)') AS mix_key, r.id::text AS check_id, r.issued_at, r.completed_at, r.result_kind, r.http_status, r.duration_ms, round(extract(epoch FROM (r.completed_at - (r.issued_at + make_interval(secs => r.duration_ms/1000.0))))::numeric,3) AS terminalization_lag_s, round(extract(epoch FROM (r.issued_at - (lag(r.completed_at) OVER w + interval '60 seconds')) )::numeric,3) AS due_delay_s, lag(r.completed_at) OVER w AS prev_completed_at FROM monitoring.monitors m JOIN monitoring.check_runs r ON r.monitor_id=m.id WHERE r.completed_at IS NOT NULL WINDOW w AS (PARTITION BY m.id ORDER BY r.issued_at, r.id) ORDER BY mix_key, issued_at) t;" > "$WORK/runs.json"
sql "SELECT coalesce(jsonb_pretty(jsonb_agg(row_to_json(t))),'[]') FROM (SELECT i.id::text AS incident_id, i.monitor_id::text AS monitor_id, substring(m.target_url from '/work/([A-Za-z0-9_-]+)') AS mix_key, i.opened_at, i.resolved_at, i.opening_reason FROM monitoring.incidents i JOIN monitoring.monitors m ON m.id=i.monitor_id ORDER BY i.opened_at) t;" > "$WORK/incidents.json"
sql "SELECT coalesce(jsonb_pretty(jsonb_agg(row_to_json(t))),'[]') FROM (SELECT (SELECT count(*) FROM monitoring.check_runs WHERE completed_at IS NULL) AS pending_at_end, (SELECT count(*) FROM monitoring.check_runs) AS total_runs) t;" > "$WORK/totals.json"

printf 'Real live characterization run finished; evidence JSON in %s\n' "$WORK"
