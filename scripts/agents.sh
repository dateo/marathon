#!/usr/bin/env bash
# Print each running agent's independently resolved local account display.
set -euo pipefail
cd "$(dirname "$0")/.."
source scripts/common.sh
count="$(config_agent_count)"
printf '%-12s %-27s %s\n' 'SERVICE' 'CLAUDE ACCOUNT LABEL' 'PROFILE EMAIL (cached)'
for ((i=1; i<=count; i++)); do
  service="claude-$i"
  if json="$(docker compose exec -T "$service" claude-identity --json 2>/dev/null)"; then
    printf '%s\n' "$json" | python3 -c 'import json,sys; d=json.load(sys.stdin); print("%-12s %-27s %s"%(sys.argv[1],d["label"],d["email"] or "not available"))' "$service"
  else
    printf '%-12s %-27s %s\n' "$service" '(not running)' '-'
  fi
done
