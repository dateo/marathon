#!/usr/bin/env bash
set -euo pipefail

mkdir -p "$HOME/.claude"
chmod 700 "$HOME/.claude"

# Refresh shared skill links (not a copy). Agents can also create personal skills.
sync-claude-skills

# The Go toolchain PATH is NOT set here: /etc/profile resets PATH for login
# shells, so it lives in /etc/profile.d/10-claude-stack.sh instead.
#
# Account-aware shell prompt. Shells display the local Claude profile identity
# instead of the static Docker hostname. The prompt is rendered on every command.
if ! grep -q 'claude-compose-account-prompt' "$HOME/.bashrc" 2>/dev/null; then
  cat >> "$HOME/.bashrc" <<'BASHRC'
# claude-compose-account-prompt
if [[ $- == *i* ]]; then
  PS1='[\u@$(claude-identity) \W]\$ '
fi
BASHRC
fi

# Install local Claude plugin which connects to the SHARED remote browser MCPs.
# The agents also ship their own Chrome (chrome-devtools-local, see bootstrap.mjs).
if [[ ! -e "$HOME/.claude/.docker-browser-plugin-installed" ]]; then
  echo '[bootstrap] Registering shared-browser-tools Claude plugin...'
  if timeout 75 claude plugin marketplace add /opt/claude-marketplace && \
     timeout 75 claude plugin install shared-browser-tools@docker-local --scope user; then
    touch "$HOME/.claude/.docker-browser-plugin-installed"
    echo '[bootstrap] Shared Playwright + Chrome DevTools plugin installed.'
  else
    echo '[bootstrap] Plugin installation did not succeed; user-level MCP fallback enabled.' >&2
  fi
fi

# User-scope MCPs work regardless of the current repo. Adds a browser fallback
# if the local plugin has not installed yet, preserving Claude's other settings.
node /opt/claude-stack/bootstrap.mjs
exec "$@"
