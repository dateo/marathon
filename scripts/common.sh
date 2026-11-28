#!/usr/bin/env bash
# Bash functions used by the optional wrappers; do not source .env as shell code.
set -euo pipefail

config_agent_count() {
  local raw profile
  if [[ -n "${COMPOSE_PROFILES:-}" ]]; then
    profile="$COMPOSE_PROFILES"
  else
    if [[ ! -f .env ]]; then
      echo 'Missing .env. First run ./scripts/setup.sh' >&2
      return 2
    fi
    # A single profile, as required by the compose.yaml instance groups.
    raw="$(grep -E '^COMPOSE_PROFILES=' .env | tail -n 1 || true)"
    profile="${raw#COMPOSE_PROFILES=}"
    profile="${profile%$'\r'}"
    profile="${profile%%#*}"
    profile="${profile//[[:space:]]/}"
    profile="${profile%\"}"
    profile="${profile#\"}"
    profile="${profile%\'}"
    profile="${profile#\'}"
  fi
  if [[ ! "$profile" =~ ^instances-[1-5]$ ]]; then
    echo "Expected COMPOSE_PROFILES=instances-1 ... instances-5 in .env; found: '$profile'" >&2
    return 2
  fi
  printf '%s\n' "${profile#instances-}"
}

# Resolve CLAUDE_CODE_VERSION=latest to the concrete npm version. The agent
# image's npm-install layer is cached by its build-arg value, so a literal
# "latest" would keep reusing whatever version was current at the first build.
export_claude_version() {
  local configured v
  configured="${CLAUDE_CODE_VERSION:-$(grep -E '^CLAUDE_CODE_VERSION=' .env 2>/dev/null | tail -n 1 | cut -d= -f2- | tr -d "\"' " || true)}"
  if [[ -z "$configured" || "$configured" == latest ]]; then
    if v="$(curl -fsS --max-time 8 https://registry.npmjs.org/@anthropic-ai/claude-code/latest 2>/dev/null |
            python3 -c 'import json,sys; print(json.load(sys.stdin)["version"])' 2>/dev/null)" && [[ -n "$v" ]]; then
      export CLAUDE_CODE_VERSION="$v"
    fi
  fi
}

# phei is optional. When PHEI_SRC names a source that cannot be reached (a
# private or missing repository, a folder that does not exist), warn and build
# the placeholder instead of failing the whole build.
check_phei_src() {
  local src
  src="${PHEI_SRC-$(grep -E '^PHEI_SRC=' .env 2>/dev/null | tail -n 1 | cut -d= -f2- | tr -d "\"' " || true)}"
  src="${src//\$\{HOME\}/$HOME}"
  [[ -z "$src" || "$src" == ./agents/phei-stub ]] && return 0
  if [[ "$src" =~ ^(https?|ssh|git)://|^git@ ]]; then
    if GIT_TERMINAL_PROMPT=0 timeout 20 git ls-remote "${src%%#*}" HEAD >/dev/null 2>&1; then
      return 0
    fi
  elif [[ -d "$src" ]]; then
    return 0
  fi
  echo "warning: phei source $src cannot be reached; building without phei (a placeholder takes its place)." >&2
  export PHEI_SRC=./agents/phei-stub
}
