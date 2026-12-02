#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")/.."
source scripts/common.sh
count="$(config_agent_count)"
for service in gitlab-mcp sentry-mcp sonarqube-mcp playwright-mcp chrome-devtools-mcp megalinter qemu-mcp; do
  printf '\n--- %s ---\n' "$service"
  docker compose ps "$service"
done
for ((i=1; i<=count; i++)); do
  agent="claude-$i"
  printf '\n--- %s MCP registrations ---\n' "$agent"
  docker compose exec -T "$agent" claude mcp list || true
  printf '\n--- %s CLI tools ---\n' "$agent"
  docker compose exec -T "$agent" sh -lc 'command -v tmux; command -v megalint; command -v claude'
  printf '\n--- %s account display ---\n' "$agent"
  docker compose exec -T "$agent" claude-identity --tmux
  printf '\n--- %s mounted skills ---\n' "$agent"
  docker compose exec -T "$agent" bash -lc 'find "$HOME/.claude/skills" -mindepth 1 -maxdepth 1 -type l -printf "%f\n" | sort' || true
  printf '\n--- %s independent auth volume ---\n' "$agent"
  docker compose exec -T "$agent" sh -lc 'test -d "$HOME/.claude" && echo "Claude home present"'
done
