# Agent links in stackctl's terminal: short design

Status: approved 2026-12-03. Builds on
[Agent links and ports](2026-12-03-agent-links-and-ports-design.md).

## Intent

The user runs stackctl over SSH in iTerm2 (no tmux in between) and watches agents in its
embedded terminal. Agent URLs (`http://localhost:3000/`) and absolute paths should open in the
laptop's browser with one click, through the same broker addresses the web UI uses.

## Approaches

1. **OSC 8 hyperlinks in stackctl's terminal** (picked). stackctl wraps detected links in OSC 8
   sequences pointing at broker URLs; iTerm2 opens them on Cmd+click (Option+Cmd+click when mouse
   reporting is on). No new keys.
2. A link picker key that copies a chosen link to the clipboard. Works in every terminal but
   costs steps on every use; not needed for iTerm2.
3. Both. Only worth it for terminals without OSC 8.

## Design

- Same rules as the web terminal (`broker/webui/src/lib/agentlinks.js`):
  - a URL with host `localhost`, `127.0.0.1`, `0.0.0.0`, `[::1]` or the agent's name and an
    agent port → `<BROKER_PUBLIC_URL scheme://host>:<host port><path?query#fragment>`;
    a local URL on another port is not linked;
  - an absolute path, optional `:line` / `:line:col` (a space ends it; trailing `.,;:)]}'"`
    excluded; not inside a URL) → `<BROKER_PUBLIC_URL>/view.html?agent=<a>&path=<p>#L<line>`;
  - other URLs are left as they are (iTerm2 finds them itself).
- Port map computed in stackctl from `.env` (`AGENT_PORTS` default 5, `AGENT_PORT_BASE`
  default 8800, `0` = off) with the formula of `scripts/agents-config.py`
  (`claude-N`: base + 10·(N-1) + k, `claude-local-N`: base + 500 + 10·(N-1) + k, container port
  3000 + k). A test pins Go and Python to the same numbers.
- Empty `BROKER_PUBLIC_URL`: nothing is rewritten or linked.
- The links are drawn in the embedded terminal's rendering only; what tmux and the agent see does
  not change.

## Not included

URLs wrapped across lines by tmux; `make agent-N` (plain `docker exec … tmux attach`, nothing in
between); terminals without OSC 8.
