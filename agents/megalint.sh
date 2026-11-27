#!/usr/bin/env bash
set -euo pipefail

if [[ $# -ne 0 ]]; then
  echo 'Usage: megalint (scans the full workspace; no arguments allowed)' >&2
  exit 2
fi
: "${AGENT_ID:?AGENT_ID must be set}"
: "${MCP_GATEWAY_KEY:?MCP_GATEWAY_KEY must be set}"

response="$(curl --fail-with-body -sS --max-time "${MEGALINTER_CLIENT_TIMEOUT:-1300}" \
  -H "Authorization: Bearer ${MCP_GATEWAY_KEY}" \
  -H 'Content-Type: application/json' \
  --data "{\"agent\":\"${AGENT_ID}\"}" \
  http://megalinter:8079/run)"

echo "$response" | jq -r '.output // .error // "No output received"'
exit_code="$(echo "$response" | jq -r '.exit_code // 1')"
if [[ "$exit_code" =~ ^[0-9]+$ ]] && (( exit_code <= 125 )); then
  exit "$exit_code"
fi
exit 1
