#!/usr/bin/env bash
set -euo pipefail
ROOT="$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/../.." && pwd)"
TMP="$(mktemp -d)";trap 'rm -rf "$TMP"' EXIT
awk '/^  gate:/ {gate=1} gate && /^        run: \|/ {body=1;next} body {sub(/^          /, "");print}' "$ROOT/.github/workflows/ci.yml" > "$TMP/gate.sh"
grep -q WEB_RESULT "$TMP/gate.sh"

PASS=0
run_gate() {
  local result="$1" required="$2"
  env -i PATH="$PATH" \
    POLICY_RESULT=success REPOSITORY_RESULT=success CHANGES_RESULT=success \
    LOCAL_DEV_RESULT="$result" GO_API_RESULT="$result" \
    PUBLIC_CONTRACT_RESULT="$result" INTERNAL_CONTRACT_RESULT="$result" \
    CHECKER_RESULT="$result" WEB_RESULT="$result" \
    LOCAL_DEV_REQUIRED="$required" GO_API_REQUIRED="$required" \
    PUBLIC_CONTRACT_REQUIRED="$required" INTERNAL_CONTRACT_REQUIRED="$required" \
    CHECKER_REQUIRED="$required" WEB_REQUIRED="$required" \
    bash "$TMP/gate.sh" >/dev/null 2>&1
}

check() {
  local result="$1" required="$2" want_zero="$3"
  local status=0
  run_gate "$result" "$required" || status=$?
  if [[ "$want_zero" == true ]]; then
    [[ "$status" == 0 ]]
  else
    [[ "$status" != 0 ]]
  fi
  PASS=$((PASS + 1))
}

check success true true
check failure true false
check cancelled true false
check skipped true false
check '' true false
check success false false
check skipped false true

# Baseline jobs are always required regardless of detection outputs.
status=0
env -i PATH="$PATH" \
  POLICY_RESULT=failure REPOSITORY_RESULT=success CHANGES_RESULT=success \
  LOCAL_DEV_RESULT=success GO_API_RESULT=success \
  PUBLIC_CONTRACT_RESULT=success INTERNAL_CONTRACT_RESULT=success \
  CHECKER_RESULT=success WEB_RESULT=success \
  LOCAL_DEV_REQUIRED=true GO_API_REQUIRED=true \
  PUBLIC_CONTRACT_REQUIRED=true INTERNAL_CONTRACT_REQUIRED=true \
  CHECKER_REQUIRED=true WEB_REQUIRED=true \
  bash "$TMP/gate.sh" >/dev/null 2>&1 || status=$?
[[ "$status" != 0 ]]
PASS=$((PASS + 1))

printf 'Web gate: %s cases passed\n' "$PASS"
