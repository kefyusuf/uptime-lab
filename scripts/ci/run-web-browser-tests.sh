#!/usr/bin/env bash
set -euo pipefail
ROOT="$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/../.." && pwd)"
DOCKER_BIN="${DOCKER_BIN:-docker}"
NPM_BIN="${NPM_BIN:-npm}"
export UPTIME_LAB_WEB_PORT="${UPTIME_LAB_WEB_PORT:-4173}"
export COMPOSE_PROJECT_NAME="uptime-lab-web-$$-$RANDOM"
mkdir -p "$ROOT/.cache"
WORK="$(mktemp -d "$ROOT/.cache/web-browser.XXXXXX")"
export WEB_BROWSER_ARTIFACT="$WORK/browser.json"
if command -v cygpath >/dev/null;then WEB_BROWSER_ARTIFACT="$(cygpath -m "$WEB_BROWSER_ARTIFACT")";export WEB_BROWSER_ARTIFACT;fi
compose() { "$DOCKER_BIN" compose -f "$ROOT/compose.yaml" -f "$ROOT/compose.web-local.yaml" "$@"; }
cleanup() { compose down -v --remove-orphans --rmi local >/dev/null 2>&1 || true;rm -rf "$WORK"; }
trap cleanup EXIT
trap 'exit 130' INT
trap 'exit 143' TERM
node --input-type=module -e 'import net from "node:net";const port=process.env.UPTIME_LAB_WEB_PORT;if(!/^[1-9][0-9]*$/.test(port)||+port<1024||+port>65535)throw new Error("Invalid local browser port");const server=net.createServer();server.once("error",()=>{console.error("Local Web port is occupied");process.exitCode=1;});server.listen(+port,"127.0.0.1",()=>server.close());'
"$DOCKER_BIN" compose -f "$ROOT/compose.yaml" config --format json > "$WORK/canonical.json"
compose config --format json > "$WORK/local.json"
node "$ROOT/scripts/ci/check-web-compose.mjs" "$WORK/canonical.json" "$WORK/local.json" "$UPTIME_LAB_WEB_PORT"
compose build api web checker
compose up -d db api web
live=false
for ((attempt=1;attempt<=30;attempt++));do
  if [[ "$(compose exec -T api wget -q -O - http://127.0.0.1:8080/livez 2>/dev/null)" == ok ]];then live=true;break;fi;sleep 1
done
[[ "$live" == true ]] || { printf 'API did not become live\n' >&2;exit 1; }
if compose exec -T api wget -q -O - http://127.0.0.1:8080/readyz >/dev/null 2>&1;then printf 'API ready before explicit migration\n' >&2;exit 1;fi
compose exec -T api /usr/local/bin/uptime-lab-migrate up
compose up -d --wait --wait-timeout 60 db api web
compose exec -T web node --input-type=module -e 'import fs from "node:fs";if(process.getuid()!==10001||process.getgid()!==10001)throw new Error("Web must be non-root");for(const path of ["/app/node_modules","/app/src","/app/server","/app/e2e"])if(fs.existsSync(path))throw new Error("Development source in runtime");try{fs.writeFileSync("/app/write-probe","x");throw new Error("Runtime is writable");}catch(error){if(error.code!=="EROFS"&&error.code!=="EACCES")throw error;}const r=await fetch("http://127.0.0.1:8080/healthz");if(!r.ok)throw new Error("Missing healthy build assets");'
browser() { (cd "$ROOT/apps/web";WEB_BROWSER_PHASE="$1" "$NPM_BIN" run test:e2e); }
browser register
compose up -d --wait --wait-timeout 60 checker
browser result
scheduling() { node "$ROOT/scripts/ci/web-scheduling-evidence.mjs" "$1" "$WEB_BROWSER_ARTIFACT" "${@:2}"; }
sql() { compose exec -T db sh -lc 'psql -v ON_ERROR_STOP=1 -U "$POSTGRES_USER" -d "$POSTGRES_DB" -Atc "$1"' sh "$1"; }
browser pause
SNAPSHOT_SQL="$(scheduling sql-snapshot)"
settled=false
for ((attempt=1;attempt<=20;attempt++));do
  sql "$SNAPSHOT_SQL" > "$WORK/snapshot.json"
  if node --input-type=module -e 'import fs from "node:fs";const s=JSON.parse(fs.readFileSync(process.argv[1],"utf8"));process.exit(s.pending===0?0:1);' "$WORK/snapshot.json";then settled=true;break;fi;sleep 1
done
[[ "$settled" == true ]] || { printf 'Earlier pending work did not settle\n' >&2;exit 1; }
scheduling record-snapshot before "$WORK/snapshot.json"
# Pause only this isolated fixture's other Monitors; preserve captured terminal timestamps.
sql "$(scheduling sql-prepare)" >/dev/null
due=false
for ((attempt=1;attempt<=65;attempt++));do
  sql "$SNAPSHOT_SQL" > "$WORK/snapshot.json"
  scheduling record-snapshot during "$WORK/snapshot.json"
  if node --input-type=module -e 'import fs from "node:fs";const s=JSON.parse(fs.readFileSync(process.argv[1],"utf8"));process.exit(s.due===true?0:1);' "$WORK/snapshot.json";then due=true;break;fi;sleep 1
done
[[ "$due" == true ]] || { printf 'Paused fixture did not reach existing cadence boundary\n' >&2;exit 1; }
for service in api checker;do
  container="$(compose ps -q "$service")"
  scheduling restart "$service" before "$("$DOCKER_BIN" inspect --format '{{.State.StartedAt}}' "$container")"
  compose restart "$service"
  compose up -d --wait --wait-timeout 60 "$service"
  scheduling restart "$service" after "$("$DOCKER_BIN" inspect --format '{{.State.StartedAt}}' "$(compose ps -q "$service")")"
done
browser paused
opportunities=false
for ((attempt=1;attempt<=20;attempt++));do
  count="$(compose logs --no-color --since "$(node --input-type=module -e 'import fs from "node:fs";console.log(JSON.parse(fs.readFileSync(process.argv[1],"utf8")).scheduling.restarts.checker.afterStartedAt);' "$WEB_BROWSER_ARTIFACT")" checker 2>&1 | grep -c 'event=claim_no_work' || true)"
  if (( count >= 3 ));then opportunities=true;break;fi;sleep 1
done
[[ "$opportunities" == true ]] || { printf 'Missing real paused claim opportunities\n' >&2;exit 1; }
sql "$SNAPSHOT_SQL" > "$WORK/snapshot.json"
scheduling record-snapshot during "$WORK/snapshot.json"
browser resume
resumed=false
for ((attempt=1;attempt<=20;attempt++));do
  sql "$SNAPSHOT_SQL" > "$WORK/snapshot.json"
  if scheduling record-resume "$WORK/snapshot.json" 2>/dev/null;then resumed=true;break;fi;sleep 1
done
[[ "$resumed" == true ]] || { printf 'Missing real resumed claim\n' >&2;exit 1; }
SQL="$(scheduling sql-rows)"
compose exec -T db sh -lc 'psql -v ON_ERROR_STOP=1 -U "$POSTGRES_USER" -d "$POSTGRES_DB" -Atc "$1"' sh "$SQL" > "$WORK/rows.json"
MONITOR_SQL="$(node --input-type=module -e 'import fs from "node:fs";const c=JSON.parse(fs.readFileSync(process.argv[1],"utf8")),ids=c.inventory?.ids;if(!Array.isArray(ids)||ids.length!==21||new Set(ids).size!==21||!ids.every(id=>typeof id==="string"&&/^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/.test(id)))throw new Error("Invalid captured inventory UUIDs");const q=String.fromCharCode(39);console.log(`SELECT coalesce(json_agg(row_to_json(m)), ${q}[]${q}::json) FROM (SELECT id,target_url,paused FROM monitoring.monitors WHERE id IN (${ids.map(id=>q+id+q).join(",")})) m;`);' "$WEB_BROWSER_ARTIFACT")"
compose exec -T db sh -lc 'psql -v ON_ERROR_STOP=1 -U "$POSTGRES_USER" -d "$POSTGRES_DB" -Atc "$1"' sh "$MONITOR_SQL" > "$WORK/monitors.json"
# Deletion journey: an isolated active fixture Monitor is claimed, permanently
# deleted through the real browser control, and proven removed across restarts.
# The claimed run's completion attempt is an orchestration proof: the real Rust
# worker never probes it, and its non-retry semantics stay covered by the
# unchanged Rust suite.
API_CONTAINER="$(compose ps -q api)"
CHECKER_CONTAINER="$(compose ps -q checker)"
compose stop checker
browser delete-register
DELETION_ID="$(node -p 'JSON.parse(require("node:fs").readFileSync(process.argv[1],"utf8")).deletion.monitorId' "$WEB_BROWSER_ARTIFACT")"
deletion() { node "$ROOT/scripts/ci/web-deletion-evidence.mjs" "$1" "$WEB_BROWSER_ARTIFACT" "${@:2}"; }
sql "UPDATE monitoring.monitors SET paused=true WHERE id <> '$DELETION_ID';" >/dev/null
claim_json="$(compose exec -T api sh -c 'wget -q -O - --post-data= --header="Authorization: Bearer $UPTIME_LAB_INTERNAL_AUTH_TOKEN" http://127.0.0.1:8081/internal/checks/claim')"
printf '%s' "$claim_json" > "$WORK/claim.json"
deletion record-claim "$WORK/claim.json"
browser delete
for service in api checker;do
  container="$API_CONTAINER";[[ "$service" != checker ]] || container="$CHECKER_CONTAINER"
  deletion restart "$service" before "$("$DOCKER_BIN" inspect --format '{{.State.StartedAt}}' "$container")"
  compose restart "$service"
  compose up -d --wait --wait-timeout 60 "$service"
  deletion restart "$service" after "$("$DOCKER_BIN" inspect --format '{{.State.StartedAt}}' "$container")"
done
compose exec -T web node --input-type=module -e 'const id=process.argv[1];const paths={monitor:"/monitors/"+id,availability:"/monitors/"+id+"/availability",latestResult:"/monitors/"+id+"/latest-result",scheduling:"/monitors/"+id+"/scheduling"};const out={};for(const name of Object.keys(paths)){const response=await fetch("http://api:8080"+paths[name],{headers:{Authorization:"Bearer uptime_lab_public_local_dev_token_32"}});out[name]=response.status;}console.log(JSON.stringify(out));' "$DELETION_ID" > "$WORK/deletion-reads.json"
deletion record-reads "$WORK/deletion-reads.json"
CLAIMED_CHECK="$(node -p 'JSON.parse(require("node:fs").readFileSync(process.argv[1],"utf8")).deletion.checkRunsBeforeDelete[0]' "$WEB_BROWSER_ARTIFACT")"
compose exec -T web node --input-type=module -e 'const check=process.argv[1],token=process.argv[2];const response=await fetch("http://api:8081/internal/checks/"+check+"/result",{method:"PUT",headers:{"content-type":"application/json",authorization:"Bearer "+token},body:JSON.stringify({kind:"http_response",durationMs:123,httpStatus:204})});console.log(JSON.stringify({status:response.status,attempts:1}));' "$CLAIMED_CHECK" "${UPTIME_LAB_INTERNAL_AUTH_TOKEN:-uptime_lab_internal_local}" > "$WORK/deletion-delivery.json"
deletion record-delivery "$WORK/deletion-delivery.json"
DELETION_ROWS_SQL="$(deletion sql-rows)"
compose exec -T db sh -lc 'psql -v ON_ERROR_STOP=1 -U "$POSTGRES_USER" -d "$POSTGRES_DB" -Atc "$1"' sh "$DELETION_ROWS_SQL" > "$WORK/deletion-rows.json"
DELETION_MON_SQL="$(deletion sql-monitor)"
compose exec -T db sh -lc 'psql -v ON_ERROR_STOP=1 -U "$POSTGRES_USER" -d "$POSTGRES_DB" -Atc "$1"' sh "$DELETION_MON_SQL" > "$WORK/deletion-monitors.json"
deletion record-final "$WORK/deletion-rows.json"
# History journey: a dedicated paused fixture Monitor with 25 backfilled
# terminal rows is paged through the real browser control across an API restart.
HISTORY_ID="$(sql "INSERT INTO monitoring.monitors (id,target_url,created_at,paused) VALUES (gen_random_uuid(),'http://web/',now() - interval '2 hours',true) RETURNING id::text;" | head -1 | tr -d '
')"
history() { node "$ROOT/scripts/ci/web-history-evidence.mjs" "$1" "$WEB_BROWSER_ARTIFACT" "${@:2}"; }
history record-monitor "$HISTORY_ID"
sql "INSERT INTO monitoring.check_runs (id, monitor_id, issued_at, deadline_at, completed_at, result_kind) SELECT gen_random_uuid(), '$HISTORY_ID', now() - (i || ' minutes')::interval, now() - (i || ' minutes')::interval + interval '10 seconds', now() - (i || ' minutes')::interval, 'worker_timeout' FROM generate_series(1,25) AS i;" >/dev/null
sql "UPDATE monitoring.monitors SET paused=true WHERE id='$HISTORY_ID';" >/dev/null
browser history
API_CONTAINER="$(compose ps -q api)"
history restart api before "$("$DOCKER_BIN" inspect --format '{{.State.StartedAt}}' "$API_CONTAINER")"
compose restart api
compose up -d --wait --wait-timeout 60 api
history restart api after "$("$DOCKER_BIN" inspect --format '{{.State.StartedAt}}' "$(compose ps -q api)")"
HISTORY_READS="$(compose exec -T web node --input-type=module -e 'const id=process.argv[1];const r=await fetch("http://api:8080/monitors/"+id+"/history?limit=20",{headers:{Authorization:"Bearer uptime_lab_public_local_dev_token_32"}});console.log(JSON.stringify({history:r.status}));' "$HISTORY_ID")"
printf '%s' "$HISTORY_READS" > "$WORK/history-reads.json"
history record-reads "$WORK/history-reads.json"
HISTORY_ROWS_SQL="$(history sql-rows)"
compose exec -T db sh -lc 'psql -v ON_ERROR_STOP=1 -U "$POSTGRES_USER" -d "$POSTGRES_DB" -Atc "$1"' sh "$HISTORY_ROWS_SQL" > "$WORK/history-rows.json"
# Target edit journey: an active fixture Monitor claimed and probed by the
# real Checker on the old target, edited through the real browser form, and
# proven to hand the edited target to the next claim across an API restart.
edit() { node "$ROOT/scripts/ci/web-target-edit-evidence.mjs" "$1" "$WEB_BROWSER_ARTIFACT" "${@:2}"; }
browser edit-register
EDIT_ID="$(node -p 'JSON.parse(require("node:fs").readFileSync(process.argv[1],"utf8")).targetEdit.monitorId' "$WEB_BROWSER_ARTIFACT")"
EDIT_ROWS_SQL="$(edit sql-rows)"
probed=false
for ((attempt=1;attempt<=30;attempt++));do
  sql "$EDIT_ROWS_SQL" > "$WORK/edit-rows.json"
  if node --input-type=module -e 'import fs from "node:fs";const r=JSON.parse(fs.readFileSync(process.argv[1],"utf8"));process.exit(Array.isArray(r)&&r.length>0?0:1);' "$WORK/edit-rows.json";then probed=true;break;fi;sleep 1
done
[[ "$probed" == true ]] || { printf 'Real Checker did not probe the registered target\n' >&2;exit 1; }
browser edit
compose stop checker
# The claim due boundary is one cadence (60s) after the latest terminal row,
# and a pending run stopped mid-flight terminalizes at its deadline before the
# monitor re-enters the window, so poll up to two minutes for the post-edit
# claim to hand out the edited target.
claimed=false
for ((attempt=1;attempt<=120;attempt++));do
  if compose exec -T api sh -c 'wget -q -O - --post-data= --header="Authorization: Bearer $UPTIME_LAB_INTERNAL_AUTH_TOKEN" http://127.0.0.1:8081/internal/checks/claim' > "$WORK/edit-claim.json" 2>/dev/null && edit record-claim "$WORK/edit-claim.json" 2>/dev/null;then claimed=true;break;fi;sleep 1
done
[[ "$claimed" == true ]] || { printf 'Post-edit claim did not probe the edited target\n' >&2;exit 1; }
API_CONTAINER="$(compose ps -q api)"
compose restart api
compose up -d --wait --wait-timeout 60 api
EDIT_READS="$(compose exec -T web node --input-type=module -e 'const id=process.argv[1];const response=await fetch("http://api:8080/monitors/"+id,{headers:{Authorization:"Bearer uptime_lab_public_local_dev_token_32"}});const body=await response.json();console.log(JSON.stringify({monitor:response.status,targetUrl:body.targetUrl}));' "$EDIT_ID")"
printf '%s' "$EDIT_READS" > "$WORK/edit-reads.json"
edit record-reads "$WORK/edit-reads.json"
# Re-capture the old evidence rows on the restarted adapter so the verifier
# links the capture to post-restart durable rows, not a pre-restart snapshot.
sql "$EDIT_ROWS_SQL" > "$WORK/edit-rows.json"
EDIT_MON_SQL="$(edit sql-monitor)"
compose exec -T db sh -lc 'psql -v ON_ERROR_STOP=1 -U "$POSTGRES_USER" -d "$POSTGRES_DB" -Atc "$1"' sh "$EDIT_MON_SQL" > "$WORK/edit-monitors.json"
# Confirmation/recovery journey: an isolated paused public-target fixture Monitor
# is driven through a backfilled terminal streak read by the real browser
# AvailabilityCard — one transient failure awaits confirmation (not an outage),
# three sustained failures confirm unavailable, then two sustained successes
# recover it — and the restarted API is proven to serve the same recovered
# assessment with durable SQL linkage of every streak row.
CONFIRMATION_ID="$(sql "INSERT INTO monitoring.monitors (id,target_url,created_at,paused) VALUES (gen_random_uuid(),'https://example.com',now() - interval '2 hours',true) RETURNING id::text;" | head -1 | tr -d '\n')"
confirmation() { node "$ROOT/scripts/ci/web-confirmation-recovery-evidence.mjs" "$1" "$WEB_BROWSER_ARTIFACT" "${@:2}"; }
confirmation record-monitor "$CONFIRMATION_ID"
sql "INSERT INTO monitoring.check_runs (id,monitor_id,issued_at,deadline_at,completed_at,result_kind,http_status,duration_ms) VALUES (gen_random_uuid(),'$CONFIRMATION_ID',now()-interval '6 seconds',now()+interval '4 seconds',now()-interval '5 seconds','http_response',500,10);" >/dev/null
browser confirmation-transient
sql "INSERT INTO monitoring.check_runs (id,monitor_id,issued_at,deadline_at,completed_at,result_kind,http_status,duration_ms) VALUES (gen_random_uuid(),'$CONFIRMATION_ID',now()-interval '2 seconds',now()+interval '8 seconds',now()-interval '1 second','http_response',500,10),(gen_random_uuid(),'$CONFIRMATION_ID',now()-interval '3 seconds',now()+interval '7 seconds',now()-interval '2 seconds','http_response',500,10);" >/dev/null
browser confirmation-confirmed
sql "INSERT INTO monitoring.check_runs (id,monitor_id,issued_at,deadline_at,completed_at,result_kind,http_status,duration_ms) VALUES (gen_random_uuid(),'$CONFIRMATION_ID',now()-interval '2 seconds',now()+interval '8 seconds',now()-interval '1 second','http_response',204,10);" >/dev/null
browser confirmation-recovering
sql "INSERT INTO monitoring.check_runs (id,monitor_id,issued_at,deadline_at,completed_at,result_kind,http_status,duration_ms) VALUES (gen_random_uuid(),'$CONFIRMATION_ID',now()-interval '2 seconds',now()+interval '8 seconds',now()-interval '1 second','http_response',204,10);" >/dev/null
browser confirmation-recovered
API_CONTAINER="$(compose ps -q api)"
confirmation restart api before "$("$DOCKER_BIN" inspect --format '{{.State.StartedAt}}' "$API_CONTAINER")"
compose restart api
compose up -d --wait --wait-timeout 60 api
confirmation restart api after "$("$DOCKER_BIN" inspect --format '{{.State.StartedAt}}' "$(compose ps -q api)")"
CONFIRMATION_READS="$(compose exec -T web node --input-type=module -e 'const id=process.argv[1];const r=await fetch("http://api:8080/monitors/"+id+"/availability",{headers:{Authorization:"Bearer uptime_lab_public_local_dev_token_32"}});const b=await r.json();console.log(JSON.stringify({availability:r.status,status:b.status,reason:b.reason,checkId:b.evidence?.checkId}));' "$CONFIRMATION_ID")"
printf '%s' "$CONFIRMATION_READS" > "$WORK/confirmation-reads.json"
confirmation record-reads "$WORK/confirmation-reads.json"
CONFIRMATION_ROWS_SQL="$(confirmation sql-rows)"
compose exec -T db sh -lc 'psql -v ON_ERROR_STOP=1 -U "$POSTGRES_USER" -d "$POSTGRES_DB" -Atc "$1"' sh "$CONFIRMATION_ROWS_SQL" > "$WORK/confirmation-rows.json"
CONFIRMATION_MON_SQL="$(confirmation sql-monitor)"
compose exec -T db sh -lc 'psql -v ON_ERROR_STOP=1 -U "$POSTGRES_USER" -d "$POSTGRES_DB" -Atc "$1"' sh "$CONFIRMATION_MON_SQL" > "$WORK/confirmation-monitors.json"
# Durable incident journey: an isolated active public-target fixture Monitor is
# driven through the real write-path fold — three sustained failures open a
# durable incident, two sustained successes resolve it — and the incident
# history is proven to survive an API restart and evidence retention truncation
# (nullable evidence links cleared, window persisted), while the availability
# read remains the separate evidence-derived assessment. The real Rust worker
# never probes it; claim/submit orchestration exercises the unchanged fold.
incident() { node "$ROOT/scripts/ci/web-incident-evidence.mjs" "$1" "$WEB_BROWSER_ARTIFACT" "${@:2}"; }
browser incident-register
INCIDENT_ID="$(node -p 'JSON.parse(require("node:fs").readFileSync(process.argv[1],"utf8")).durableIncident.monitorId' "$WEB_BROWSER_ARTIFACT")"
compose stop checker
sql "UPDATE monitoring.monitors SET paused=true WHERE id <> '$INCIDENT_ID';" >/dev/null
# Each completed run is backdated 70s: past the 60s claim cadence boundary so the
# next claim is immediately due, yet under the 120s availability freshness gate.
incident_drive() {
  local status="$1" claim_json check_id
  claim_json="$(compose exec -T api sh -c 'wget -q -O - --post-data= --header="Authorization: Bearer $UPTIME_LAB_INTERNAL_AUTH_TOKEN" http://127.0.0.1:8081/internal/checks/claim')"
  printf '%s' "$claim_json" > "$WORK/incident-claim.json"
  incident record-claim "$WORK/incident-claim.json"
  check_id="$(node -p 'JSON.parse(require("node:fs").readFileSync(process.argv[1],"utf8")).checkId' "$WORK/incident-claim.json")"
  compose exec -T web node --input-type=module -e 'const check=process.argv[1],status=+process.argv[2],token=process.argv[3];const response=await fetch("http://api:8081/internal/checks/"+check+"/result",{method:"PUT",headers:{"content-type":"application/json",authorization:"Bearer "+token},body:JSON.stringify({kind:"http_response",durationMs:10,httpStatus:status})});if(response.status!==204)throw new Error("Incident submit failed "+response.status);' "$check_id" "$status" "${UPTIME_LAB_INTERNAL_AUTH_TOKEN:-uptime_lab_internal_local}"
  sql "UPDATE monitoring.check_runs SET issued_at=issued_at-interval '70 seconds',deadline_at=deadline_at-interval '70 seconds',completed_at=completed_at-interval '70 seconds' WHERE id='$check_id';" >/dev/null
}
incident_drive 500
incident_drive 500
incident_drive 500
browser incident-open
incident_drive 204
incident_drive 204
browser incident-resolved
INCIDENT_ROWS_SQL="$(incident sql-rows)"
compose exec -T db sh -lc 'psql -v ON_ERROR_STOP=1 -U "$POSTGRES_USER" -d "$POSTGRES_DB" -Atc "$1"' sh "$INCIDENT_ROWS_SQL" > "$WORK/incident-rows.json"
API_CONTAINER="$(compose ps -q api)"
incident restart api before "$("$DOCKER_BIN" inspect --format '{{.State.StartedAt}}' "$API_CONTAINER")"
compose restart api
compose up -d --wait --wait-timeout 60 api
incident restart api after "$("$DOCKER_BIN" inspect --format '{{.State.StartedAt}}' "$(compose ps -q api)")"
INCIDENT_READS="$(compose exec -T web node --input-type=module -e 'const id=process.argv[1];const incidents=await fetch("http://api:8080/monitors/"+id+"/incidents",{headers:{Authorization:"Bearer uptime_lab_public_local_dev_token_32"}});const availability=await fetch("http://api:8080/monitors/"+id+"/availability",{headers:{Authorization:"Bearer uptime_lab_public_local_dev_token_32"}});console.log(JSON.stringify({incidents:incidents.status,availability:availability.status}));' "$INCIDENT_ID")"
printf '%s' "$INCIDENT_READS" > "$WORK/incident-reads.json"
incident record-reads "$WORK/incident-reads.json"
browser incident-restart
OPENED_BY="$(node -p 'JSON.parse(require("node:fs").readFileSync(process.argv[1],"utf8")).durableIncident.openedIncident.openedByCheckId' "$WEB_BROWSER_ARTIFACT")"
RESOLVED_BY="$(node -p 'JSON.parse(require("node:fs").readFileSync(process.argv[1],"utf8")).durableIncident.resolvedIncident.resolvedByCheckId' "$WEB_BROWSER_ARTIFACT")"
sql "DELETE FROM monitoring.check_runs WHERE id IN ('$OPENED_BY','$RESOLVED_BY');" >/dev/null
INCIDENT_INCIDENTS_SQL="$(incident sql-incidents)"
compose exec -T db sh -lc 'psql -v ON_ERROR_STOP=1 -U "$POSTGRES_USER" -d "$POSTGRES_DB" -Atc "$1"' sh "$INCIDENT_INCIDENTS_SQL" > "$WORK/incident-incidents.json"
INCIDENT_STATE_SQL="$(incident sql-state)"
compose exec -T db sh -lc 'psql -v ON_ERROR_STOP=1 -U "$POSTGRES_USER" -d "$POSTGRES_DB" -Atc "$1"' sh "$INCIDENT_STATE_SQL" > "$WORK/incident-state.json"
browser incident-truncated
node "$ROOT/scripts/ci/verify-web-evidence.mjs" "$WEB_BROWSER_ARTIFACT" "$WORK/rows.json" "$WORK/monitors.json" "$WORK/deletion-rows.json" "$WORK/deletion-monitors.json" "$WORK/history-rows.json" "$WORK/edit-rows.json" "$WORK/edit-monitors.json" "$WORK/confirmation-rows.json" "$WORK/confirmation-monitors.json" "$WORK/incident-rows.json" "$WORK/incident-incidents.json" "$WORK/incident-state.json"
printf 'Real browser/Go/Checker/PostgreSQL journey passed on loopback port %s\n' "$UPTIME_LAB_WEB_PORT"
