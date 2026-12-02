#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")/.."
source scripts/common.sh
instance="${1:-}"
# Keep a/b as aliases for users of the first two-agent release.
case "$instance" in
  a) instance=1 ;;
  b) instance=2 ;;
  ''|*[!0-9]*) echo 'Usage: scripts/agent.sh <number>  (a/b are supported aliases)' >&2; exit 2 ;;
esac
count="$(config_agent_count)"
if ((instance > count)); then
  echo "claude-$instance is not running; AGENT_COUNT in .env is $count." >&2
  exit 2
fi
echo "Attaching claude-$instance (account: $(docker compose exec -T "claude-$instance" claude-identity 2>/dev/null || echo unavailable))"
# A new tmux session starts with Claude in its first window (shell after exit);
# an existing session is just attached.
exec docker compose exec "claude-$instance" tmux new-session -A -s code -n claude 'claude; exec bash -l'
