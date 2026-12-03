#!/usr/bin/env bash
set -euo pipefail

mkdir -p "$HOME/.claude"
chmod 700 "$HOME/.claude"

# Refresh shared skill links (not a copy). Agents can also create personal skills.
sync-claude-skills

# Inbox relay: pastes replies from the session broker into this agent's tmux
# panes. Restarted by the loop if it ever exits.
if command -v stack-inbox-relay >/dev/null 2>&1; then
  nohup sh -c 'while true; do stack-inbox-relay; sleep 5; done' \
    >/tmp/stack-inbox-relay.log 2>&1 </dev/null &
fi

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

# The shared-browser-tools plugin of older images registered Playwright and
# Chrome DevTools a second time, straight to their containers, past the broker's
# live view. The stack MCP list (or bootstrap.mjs's fallback) has them, through
# the broker: remove the plugin once.
if [[ -e "$HOME/.claude/.docker-browser-plugin-installed" ]]; then
  plugin_log=/tmp/stack-plugin-install.log
  # No terminal: with tty: true, claude in a background process group stops on
  # terminal I/O (SIGTTIN/SIGTTOU); --kill-after makes the timeout final.
  if timeout -k 10 75 claude plugin uninstall shared-browser-tools@docker-local </dev/null >>"$plugin_log" 2>&1; then
    timeout -k 10 75 claude plugin marketplace remove docker-local </dev/null >>"$plugin_log" 2>&1 || true
    rm -f "$HOME/.claude/.docker-browser-plugin-installed"
    echo '[bootstrap] Removed the shared-browser-tools plugin: the browsers come from the stack MCP list, through the broker.'
  else
    echo "[bootstrap] Could not remove the shared-browser-tools plugin (see $plugin_log)." >&2
  fi
fi

# User-scope MCPs work regardless of the current repo. Adds a browser fallback
# if the local plugin has not installed yet, preserving Claude's other settings.
node /opt/claude-stack/bootstrap.mjs
exec "$@"
