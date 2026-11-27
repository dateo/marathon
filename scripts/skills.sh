#!/usr/bin/env bash
# Reconcile shared skill symlinks for all active agents without rebuilding.
set -euo pipefail
cd "$(dirname "$0")/.."
source scripts/common.sh
count="$(config_agent_count)"
for ((i=1; i<=count; i++)); do
  echo "--- claude-$i ---"
  docker compose exec -T "claude-$i" sync-claude-skills
done
echo 'Use /reload-skills in Claude if new skills are not visible immediately.'
