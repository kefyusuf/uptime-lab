#!/usr/bin/env bash
set -euo pipefail

ROOT="${1:-.}"
COMPOSE_FILE="$ROOT/compose.yaml"
API_DOCKERFILE="$ROOT/apps/api/Dockerfile"
CHECKER_DOCKERFILE="$ROOT/apps/checker/Dockerfile"
CHECKER_LOCKFILE="$ROOT/apps/checker/Cargo.lock"

fail() {
  printf 'Local-dev invariant failed: %s\n' "$1" >&2
  exit 1
}

require_hardening() {
  local block="$1"
  local name="$2"
  grep -Fqx '    cap_drop:' <<<"$block" || fail "$name must drop capabilities"
  grep -Fqx '      - ALL' <<<"$block" || fail "$name cap_drop must be ALL"
  grep -Fqx '    security_opt:' <<<"$block" || fail "$name must set security_opt"
  grep -Fqx '      - no-new-privileges:true' <<<"$block" || fail "$name must enable no-new-privileges"
  grep -Fqx '    mem_limit: 512m' <<<"$block" || fail "$name memory limit is missing"
  grep -Fqx '    pids_limit: 256' <<<"$block" || fail "$name pids limit is missing"
}

[[ -f "$COMPOSE_FILE" ]] || fail "compose.yaml is missing"
[[ -f "$API_DOCKERFILE" ]] || fail "API Dockerfile is missing"
[[ -f "$CHECKER_DOCKERFILE" ]] || fail "Checker Dockerfile is missing"
[[ -f "$CHECKER_LOCKFILE" ]] || fail "Checker Cargo.lock is missing"
[[ -f "$ROOT/apps/api/Dockerfile.dockerignore" ]] || fail "API Dockerfile.dockerignore is missing"
[[ -f "$ROOT/apps/checker/Dockerfile.dockerignore" ]] || fail "Checker Dockerfile.dockerignore is missing"

extract_service_block() {
  local service="$1"
  awk -v service="$service" '
    $0 == "services:" { in_services=1; next }
    in_services && /^[^ ]/ { exit }
    in_services && $0 == "  " service ":" { in_target=1; next }
    in_target && /^  [A-Za-z0-9_.-]+:[[:space:]]*$/ { exit }
    in_target { print }
  ' "$COMPOSE_FILE"
}

SERVICES="$({
  awk '
    $0 == "services:" { in_services=1; next }
    in_services && /^[^ ]/ { exit }
    in_services && /^  [A-Za-z0-9_.-]+:[[:space:]]*$/ {
      service=$0
      sub(/^  /, "", service)
      sub(/:[[:space:]]*$/, "", service)
      print service
    }
  ' "$COMPOSE_FILE"
} | sort)"

[[ "$SERVICES" == $'api\nchecker\ndb\nweb' ]] || fail "service set must be exactly api, checker, db, web"

if grep -Eq '^name:[[:space:]]' "$COMPOSE_FILE"; then
  fail "fixed root Compose project name is forbidden"
fi
if grep -Eq '^[[:space:]]+container_name:' "$COMPOSE_FILE"; then
  fail "container_name is forbidden"
fi
if grep -Eq '^[[:space:]]+ports:' "$COMPOSE_FILE"; then
  fail "host ports are forbidden"
fi
if grep -Eq '^[[:space:]]+restart:' "$COMPOSE_FILE"; then
  fail "restart policy is forbidden"
fi
if grep -Eq '^[[:space:]]+profiles:' "$COMPOSE_FILE"; then
  fail "Compose profiles are forbidden"
fi
if grep -Eq '^[[:space:]]+network_mode:[[:space:]]*host([[:space:]]|$)' "$COMPOSE_FILE"; then
  fail "host network mode is forbidden"
fi
if grep -Eq '^[[:space:]]+external:[[:space:]]*true([[:space:]]|$)' "$COMPOSE_FILE"; then
  fail "external Compose resources are forbidden"
fi
if grep -Eq '^[[:space:]]+image:[[:space:]]*[^[:space:]#]+:latest([[:space:]]|$)' "$COMPOSE_FILE"; then
  fail "floating latest image is forbidden"
fi
if grep -Eq '^    name:[[:space:]]' "$COMPOSE_FILE"; then
  fail "globally named Compose resources are forbidden"
fi

WEB_BLOCK="$(extract_service_block web)"
API_BLOCK="$(extract_service_block api)"
CHECKER_BLOCK="$(extract_service_block checker)"
DB_BLOCK="$(extract_service_block db)"

[[ -f "$ROOT/apps/web/Dockerfile" && -f "$ROOT/apps/web/package-lock.json" ]] || fail "Web runtime manifests are missing"
grep -Fqx '      dockerfile: apps/web/Dockerfile' <<<"$WEB_BLOCK" || fail "web must use the built Web image"
grep -Fqx '      context: .' <<<"$WEB_BLOCK" || fail "web context must be repository root"
grep -Fqx '      UPTIME_LAB_WEB_PORT: ${UPTIME_LAB_WEB_PORT:-4173}' <<<"$WEB_BLOCK" || fail "web origin port is missing"
grep -Fqx '    init: true' <<<"$WEB_BLOCK" || fail "web must enable init"
grep -Fqx '    read_only: true' <<<"$WEB_BLOCK" || fail "web must be read-only"
require_hardening "$WEB_BLOCK" web
grep -Fqx '    healthcheck:' <<<"$WEB_BLOCK" || fail "web healthcheck is missing"
grep -Fqx "      test: [\"CMD\", \"node\", \"-e\", \"fetch('http://127.0.0.1:8080/healthz').then(r=>process.exit(r.ok?0:1)).catch(()=>process.exit(1))\"]" <<<"$WEB_BLOCK" || fail "web must check HTTP asset health"
grep -Fqx 'USER 10001:10001' "$ROOT/apps/web/Dockerfile" || fail "web must run as non-root"

if grep -Fq '    depends_on:' <<<"$WEB_BLOCK"; then
  fail "web must start independently"
fi

grep -Fqx '    build:' <<<"$API_BLOCK" || fail "api must use explicit build mapping"
grep -Fqx '      context: .' <<<"$API_BLOCK" || fail "api build context must be repository root"
grep -Fqx '      dockerfile: apps/api/Dockerfile' <<<"$API_BLOCK" || fail "api must use apps/api/Dockerfile"
grep -Fqx '      UPTIME_LAB_HTTP_ADDR: ":8080"' <<<"$API_BLOCK" || fail "api HTTP address is missing"
grep -Fqx '      UPTIME_LAB_INTERNAL_HTTP_ADDR: ":8081"' <<<"$API_BLOCK" || fail "api internal HTTP address is missing"
grep -Fqx '      UPTIME_LAB_INTERNAL_AUTH_TOKEN: ${UPTIME_LAB_INTERNAL_AUTH_TOKEN:-uptime_lab_internal_local}' <<<"$API_BLOCK" || fail "api internal auth token mapping is missing"
grep -Fqx '      UPTIME_LAB_LOG_LEVEL: info' <<<"$API_BLOCK" || fail "api log level is missing"
grep -Fqx '      PGHOST: db' <<<"$API_BLOCK" || fail "api PGHOST must be db"
grep -Fqx '      PGPORT: "5432"' <<<"$API_BLOCK" || fail "api PGPORT must be 5432"
grep -Fqx '      PGDATABASE: ${POSTGRES_DB:-uptime_lab}' <<<"$API_BLOCK" || fail "api PGDATABASE mapping is missing"
grep -Fqx '      PGUSER: ${POSTGRES_USER:-uptime_lab}' <<<"$API_BLOCK" || fail "api PGUSER mapping is missing"
grep -Fqx '      PGPASSWORD: ${POSTGRES_PASSWORD:-uptime_lab_local}' <<<"$API_BLOCK" || fail "api PGPASSWORD mapping is missing"
grep -Fqx '      PGSSLMODE: disable' <<<"$API_BLOCK" || fail "api PGSSLMODE must be disable"
grep -Fqx '    init: true' <<<"$API_BLOCK" || fail "api must enable init"
grep -Fqx '    read_only: true' <<<"$API_BLOCK" || fail "api must be read-only"
require_hardening "$API_BLOCK" api
grep -Fqx '    healthcheck:' <<<"$API_BLOCK" || fail "api healthcheck is missing"
grep -Fqx '      test: ["CMD", "wget", "-q", "-O", "/dev/null", "http://127.0.0.1:8080/readyz"]' <<<"$API_BLOCK" || fail "api healthcheck must call real /readyz"
grep -Fqx '    depends_on:' <<<"$API_BLOCK" || fail "api dependency is missing"
grep -Fqx '      db:' <<<"$API_BLOCK" || fail "api must depend on db"
grep -Fqx '        condition: service_healthy' <<<"$API_BLOCK" || fail "api must wait for healthy db"

grep -Fqx '    build:' <<<"$CHECKER_BLOCK" || fail "checker must use explicit build mapping"
grep -Fqx '      context: .' <<<"$CHECKER_BLOCK" || fail "checker build context must be repository root"
grep -Fqx '      dockerfile: apps/checker/Dockerfile' <<<"$CHECKER_BLOCK" || fail "checker must use apps/checker/Dockerfile"
grep -Fqx '      UPTIME_LAB_CONTROL_PLANE_URL: http://api:8081' <<<"$CHECKER_BLOCK" || fail "checker control-plane URL must use the internal API service"
grep -Fqx '      UPTIME_LAB_INTERNAL_AUTH_TOKEN: ${UPTIME_LAB_INTERNAL_AUTH_TOKEN:-uptime_lab_internal_local}' <<<"$CHECKER_BLOCK" || fail "checker internal auth token mapping is missing"
grep -Fqx '    init: true' <<<"$CHECKER_BLOCK" || fail "checker must enable init"
grep -Fqx '    read_only: true' <<<"$CHECKER_BLOCK" || fail "checker must be read-only"
require_hardening "$CHECKER_BLOCK" checker
grep -Fqx '      - /run/uptime-lab:uid=10001,gid=10001,mode=0700' <<<"$CHECKER_BLOCK" || fail "checker tmpfs readiness contract is missing"
grep -Fqx '    healthcheck:' <<<"$CHECKER_BLOCK" || fail "checker healthcheck is missing"
grep -Fqx '      test: ["CMD-SHELL", "find /run/uptime-lab/ready -mmin -1 2>/dev/null | grep -q ."]' <<<"$CHECKER_BLOCK" || fail "checker healthcheck must evaluate readiness marker freshness"
grep -Fqx '    depends_on:' <<<"$CHECKER_BLOCK" || fail "checker dependency is missing"
grep -Fqx '      api:' <<<"$CHECKER_BLOCK" || fail "checker must depend on api"
grep -Fqx '        condition: service_healthy' <<<"$CHECKER_BLOCK" || fail "checker must wait for healthy api"

grep -Fqx '    image: postgres:18.6-alpine3.24@sha256:9ba53c7d41ea093baf5c1ba635ba5434c4f979880527d49bb7d9237d3193085b' <<<"$DB_BLOCK" || fail "db must use the digest-pinned postgres image"
grep -Fqx '      - postgres-data:/var/lib/postgresql' <<<"$DB_BLOCK" || fail "db must mount postgres-data at /var/lib/postgresql"
grep -Fqx '    healthcheck:' <<<"$DB_BLOCK" || fail "db healthcheck is missing"
grep -Fq 'pg_isready' <<<"$DB_BLOCK" || fail "db healthcheck must use pg_isready"

for forbidden in migrations package.json go.mod go.work Cargo.toml; do
  [[ ! -e "$ROOT/$forbidden" ]] || fail "phase-forbidden path exists: $forbidden"
done

if [[ -e "$ROOT/apps" && ! -d "$ROOT/apps" ]]; then
  fail "apps must be a directory when present"
fi

if [[ -d "$ROOT/apps" ]]; then
  while IFS= read -r app_path; do
    app_name="$(basename "$app_path")"
    case "$app_name" in
      api|checker|web) ;;
      *) fail "phase-forbidden app path exists: apps/$app_name" ;;
    esac
  done < <(find "$ROOT/apps" -mindepth 1 -maxdepth 1 -print)

  if [[ -e "$ROOT/apps/api" && ! -d "$ROOT/apps/api" ]]; then
    fail "apps/api must be a directory"
  fi
  if [[ -e "$ROOT/apps/checker" && ! -d "$ROOT/apps/checker" ]]; then
    fail "apps/checker must be a directory"
  fi
fi

mapfile -t API_FROM_LINES < <(grep -E '^FROM[[:space:]]+' "$API_DOCKERFILE")
[[ "${#API_FROM_LINES[@]}" -eq 2 ]] || fail "API Dockerfile must have exactly builder and runtime stages"
[[ "${API_FROM_LINES[0]}" == 'FROM golang:1.27.5-alpine3.24@sha256:b06f2e2c1335c73a9a528db388690cf5190e2d93d1352bfe962ddd2cfc21b968 AS builder' ]] || fail "API builder image must use exact reviewed Go digest pin"
[[ "${API_FROM_LINES[1]}" == 'FROM alpine:3.24.2@sha256:294b683cb724975bec92580e1e685676bd4b50bda910ddb8c51d4cabeaec77e6' ]] || fail "API runtime image must use exact Alpine digest pin"
grep -Fq 'HEALTHCHECK' "$API_DOCKERFILE" || fail "API Dockerfile HEALTHCHECK is missing"

grep -Fqx 'WORKDIR /src/apps/api' "$API_DOCKERFILE" || fail "API builder workdir is invalid"
grep -Fqx 'COPY apps/api/go.mod apps/api/go.sum ./' "$API_DOCKERFILE" || fail "API Dockerfile must copy module manifests before source"
grep -Fqx 'RUN go mod download' "$API_DOCKERFILE" || fail "API Dockerfile must download modules before source copy"
grep -Fqx 'COPY apps/api/ ./' "$API_DOCKERFILE" || fail "API Dockerfile source copy is missing"
grep -Fq 'CGO_ENABLED=0' "$API_DOCKERFILE" || fail "API build must disable CGO"
grep -Fq -- '-trimpath' "$API_DOCKERFILE" || fail "API build must use -trimpath"
grep -Fq -- '-buildvcs=false' "$API_DOCKERFILE" || fail "API build must disable accidental VCS stamping"
grep -Fq '/out/uptime-lab-api ./cmd/api' "$API_DOCKERFILE" || fail "API binary build is missing"
grep -Fq '/out/uptime-lab-migrate ./cmd/migrate' "$API_DOCKERFILE" || fail "migration binary build is missing"
grep -Fq 'apk add --no-cache ca-certificates' "$API_DOCKERFILE" || fail "API runtime must install CA certificates"
grep -Fqx 'COPY --from=builder /out/uptime-lab-api /usr/local/bin/uptime-lab-api' "$API_DOCKERFILE" || fail "API runtime binary copy is missing"
grep -Fqx 'COPY --from=builder /out/uptime-lab-migrate /usr/local/bin/uptime-lab-migrate' "$API_DOCKERFILE" || fail "migration runtime binary copy is missing"
grep -Fqx 'USER 10001:10001' "$API_DOCKERFILE" || fail "API runtime must run as USER 10001:10001"
grep -Fqx 'ENTRYPOINT ["/usr/local/bin/uptime-lab-api"]' "$API_DOCKERFILE" || fail "API runtime entrypoint is invalid"

mapfile -t CHECKER_FROM_LINES < <(grep -E '^FROM[[:space:]]+' "$CHECKER_DOCKERFILE")
[[ "${#CHECKER_FROM_LINES[@]}" -eq 2 ]] || fail "Checker Dockerfile must have exactly builder and runtime stages"
[[ "${CHECKER_FROM_LINES[0]}" == 'FROM rust:1.98.1-alpine3.24@sha256:7cc1c22d77d9432f7fe012a70e6d3e555af54c2a6832700ed7d553f1769ae89f AS builder' ]] || fail "Checker builder image must use exact reviewed Rust digest pin"
[[ "${CHECKER_FROM_LINES[1]}" == 'FROM alpine:3.24.2@sha256:294b683cb724975bec92580e1e685676bd4b50bda910ddb8c51d4cabeaec77e6' ]] || fail "Checker runtime image must use exact Alpine digest pin"
grep -Fq 'HEALTHCHECK' "$CHECKER_DOCKERFILE" || fail "Checker Dockerfile HEALTHCHECK is missing"
grep -Fq 'mkdir -p /run/uptime-lab' "$CHECKER_DOCKERFILE" || fail "Checker runtime must create the readiness directory"

grep -Fqx 'WORKDIR /src/apps/checker' "$CHECKER_DOCKERFILE" || fail "Checker builder workdir is invalid"
grep -Fqx 'COPY apps/checker/Cargo.toml apps/checker/Cargo.lock ./' "$CHECKER_DOCKERFILE" || fail "Checker Dockerfile must copy dependency manifests before source"
grep -Fqx 'COPY apps/checker/ ./' "$CHECKER_DOCKERFILE" || fail "Checker Dockerfile source copy is missing"
grep -Fqx 'RUN cargo build --release --locked -p checker' "$CHECKER_DOCKERFILE" || fail "Checker release build must use Cargo.lock"
grep -Fq 'apk add --no-cache ca-certificates' "$CHECKER_DOCKERFILE" || fail "Checker runtime must install CA certificates"
grep -Fqx 'COPY --from=builder /src/apps/checker/target/release/checker /usr/local/bin/uptime-lab-checker' "$CHECKER_DOCKERFILE" || fail "Checker runtime binary copy is missing"
grep -Fqx 'USER 10001:10001' "$CHECKER_DOCKERFILE" || fail "Checker runtime must run as USER 10001:10001"
grep -Fqx 'ENTRYPOINT ["/usr/local/bin/uptime-lab-checker"]' "$CHECKER_DOCKERFILE" || fail "Checker runtime entrypoint is invalid"
