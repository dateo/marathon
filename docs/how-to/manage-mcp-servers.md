---
type: Howto
title: "How do I manage the MCP servers of the agents?"
description: "See every MCP server of the stack with its status in each agent, and add, edit, switch off or delete servers for all agents at once from stackctl or the web UI."
tags: [howto, mcp, stackctl, web-ui, agents]
aliases: [mcp server, mcp list, mcp status, plugins]
status: stable
timestamp: "2026-12-03T12:39:00Z"
generated: {by: claude-code/opus-5-5, at: "2026-11-30T11:21:00Z"}
sources:
  - config/mcp-servers.json
  - agents/inbox-relay.py
  - broker/mcpadmin.go
  - tui/mcpconfig.go
  - tui/mcptab.go
  - broker/webui/src/pages/MCP.jsx
  - agents/bootstrap.mjs
  - broker/live.go
  - scripts/agents-config.py
  - config/mcp-servers.default.json
  - agents/agent-entrypoint.sh
---

# How do I manage the MCP servers of the agents?

Open the **MCP** page in the web UI or stackctl's tab **7 MCP**. Both show the stack's MCP list
with each agent's status per server, and every change applies to all agents within seconds.
The local-model agent `claude-local-1` is the exception: it never gets the stack list, see
[What about the local-model agent?](#what-about-the-local-model-agent).

Every agent, including local-model agents, also has the built-in server `marathon`
(`stack-turn-mcp`, stdio inside the agent): its tool `report_turn` reports the end of a turn to
the inbox. It is not in the list and cannot be removed from inside an agent; an entry named
`marathon` in the list replaces it, and `"enabled": false` there switches it off.

![MCP page: the stack list with the status in each agent](../images/mcp.png)

# Where is the list kept?

In `config/mcp-servers.json` in the project folder, your install's own list (ignored by Git).
Until you first change it, the agents use `config/mcp-servers.default.json`, the list marathon
ships with; the first save from the MCP page or stackctl writes your own file. Each entry is a name, an optional description, an `enabled` flag and
the server's Claude Code configuration:

```json
{
  "name": "gitlab",
  "description": "GitLab (service gitlab-mcp)",
  "enabled": true,
  "config": { "type": "http", "url": "http://gitlab-mcp:8000/mcp", "headers": { "Authorization": "Bearer ${MCP_GATEWAY_KEY}" } }
}
```

- `type` is `http`, `sse` or `stdio` (a command started inside each agent, with `command`,
  `args` and `env`).
- `${VAR}` is filled by Claude Code from the agent's environment, so secrets stay in `.env` and
  never appear in the file.
- `{{agent}}` is replaced with the agent's name (an alternative to an environment variable such
  as `${PHEI_AGENT}`, which the `phei` entry uses).

# How does a change reach the agents?

```mermaid
sequenceDiagram
  participant U as Web UI or stackctl
  participant B as session-broker
  participant W as host worker (stackctl)
  participant F as config/mcp-servers.json
  participant R as relay in each agent
  participant C as Claude Code config (~/.claude.json)
  U->>B: POST /api/mcp/save (web UI)
  B->>W: operation mcp_save
  W->>F: validate, write atomically
  Note over U,F: stackctl writes the file directly
  R->>F: sees the change (checks every 4 s)
  R->>C: claude mcp add-json / remove (user scope)
  R->>R: claude mcp list (health check)
  R->>B: POST /relay/mcp (status of every server)
  U->>B: GET /api/mcp
```

The folder is mounted read-only into every agent at `/etc/claude-stack`. Each agent's relay
applies the list with Claude Code's own `claude mcp` commands and remembers which servers it
put there (`~/.claude/stack-mcp-applied.json`). It only changes or removes those; servers an
agent added itself stay untouched. A switched-off or deleted server is removed from every agent.

Running Claude sessions keep the servers they connected to when they started. A new or resumed
session gets the current list; in a running session, `/mcp` reconnects.

# How is the GitHub MCP server set up?

`github` is in the list by default and points at the `github-mcp` container, which runs GitHub's
official `github-mcp-server` (pinned to v2.1.0 by digest in `github-mcp/Dockerfile`) behind the
stack's stdio-to-HTTP bridge with the gateway key. Set `GITHUB_PERSONAL_ACCESS_TOKEN` in `.env`
(a fine-grained token), optionally `GITHUB_TOOLSETS` (default `default`) and `GITHUB_HOST` for
GitHub Enterprise Server, then `docker compose up -d github-mcp`. The token is passed to that
container only; without it the container waits and the server shows **Failed** in the agents.

# What does the status mean?

| Status | Meaning |
|---|---|
| Connected | The server answered Claude Code's health check. |
| Needs authentication | The server refused the request (401 or 403): check the token or the server's allowed hosts. |
| Failed | No connection: the service is down, the URL is wrong, or the command does not start. |
| Pending approval | A project server from a repository's `.mcp.json` that was not approved yet. |
| Not applied yet | In the list but not yet in this agent: the relay applies it within seconds. |
| Off | Switched off in the list. |

Each relay checks its servers every 10 minutes and right after a change. **Check now** (web UI)
or `c` (stackctl) asks every agent at once.

# How do I change servers in the web UI?

- **Add server** opens a form: name, description, type, the URL and headers (one `Name: value`
  per line) or the command, arguments (one per line) and environment (`NAME=value`), and whether
  it is enabled.
- The checkbox in **On** switches a server off or on for every agent.
- **Edit** and the bin icon change or delete a server.
- **Added inside agents** lists servers that are not in the stack list: added in an agent with
  `claude mcp add`, from plugins, or claude.ai connectors. **Remove** deletes one an agent added
  itself.

Saving in the web UI needs a host worker (stackctl open, or `stackctl serve`), because the broker
cannot write files on the host.

![MCP page on a phone](../images/phone-mcp.png)

# How do I change servers in stackctl?

Tab **7 MCP** shows the same list with one status column per agent (`●` connected, `!` needs
authentication, `✗` failed, `–` not applied yet) and the agents' own servers below.

| Key | Does |
|---|---|
| `a` | Add a server (form) |
| `enter` | Edit the selected server |
| `space` | Switch it on or off |
| `d` | Delete it from the list (asks first) |
| `x` | Remove an agent's own server from that agent (asks first) |
| `c` | Check every agent's servers now |
| `r` | Reload |

stackctl writes `config/mcp-servers.json` directly. If the file was changed elsewhere since it
was loaded (for example in the web UI), the save is refused and the tab reloads.

# Why do the browsers go through the broker?

The entries `playwright` and `chrome-devtools` point at the broker
(`http://session-broker:8790/browser/<name>/mcp`), not at the browser containers. The broker
passes every request on unchanged and notes which Claude process (`X-Phei-Proc`, set by
`headersHelper: "phei mcp-headers"`) uses which browser session. That is how the web UI can
show a session's browser live: it asks the broker for a screenshot on that session's own
browser, and the answer goes only to the web UI.

`make up` (`scripts/agents-config.py`) moves `playwright` and `chrome-devtools` in your
`config/mcp-servers.json` to the broker when they still have the old address and nothing of
your own; an entry you changed stays as it is (and has no live view). The agents no longer
install the `shared-browser-tools` plugin, which reached the browsers directly; an agent that
has it from before removes it at its next start.

Each live picture is a Playwright screenshot, so Playwright may keep a file for it in its
output folder inside `playwright-mcp`. The broker takes at most one every 1.5 seconds per
browser, and only while someone watches.

# What do the agents need?

The relay and the mount come with the agent image and `compose.yaml`: rebuild and recreate the
agents once (`make build && make up`). Until then the web UI and stackctl show the list, and
name the agents whose relay cannot report MCP status yet.

# What about the local-model agent?

`claude-local-1` is on a network that reaches only the broker and phei, so the MCP services in
the list would not answer it anyway. It does not mount `/etc/claude-stack`, and its bootstrap
registers only `phei` (`STACK_LOCAL_MODEL=1`) and removes the built-in servers. Changes to the
stack list never reach it.

The MCP page knows this: it leaves `claude-local-1` out of the stack servers' status and does
not ask to recreate it. Its `phei` shows under **Added inside agents**. See
[Run local-model agents](run-local-model-agents.md).

# Limitations

- A `stdio` server runs its command inside every agent. Anyone who can edit the list can run
  commands there; the web UI already gives that access through its terminal, so keep
  `BROKER_ALLOW` tight.
- Per-agent exceptions (a stack server switched off for one agent only) are not supported;
  only the local-model agents are left out, always.

# Citations

1. `config/mcp-servers.json`: the stack MCP list.
2. `agents/inbox-relay.py`: how the relay applies the list in each agent.
3. `broker/mcpadmin.go`: the MCP servers for the web UI and stackctl.
4. `tui/mcpconfig.go` and `tui/mcptab.go`: stackctl's MCP tab.
5. `broker/webui/src/pages/MCP.jsx`: the web UI's MCP page.
6. `agents/bootstrap.mjs`: the agent's start, which leaves the stack servers to the relay.
7. `broker/live.go`: `/browser/{name}/mcp`: the browser MCP servers through the broker.
8. `scripts/agents-config.py`: moving unchanged browser entries to the broker at `make up`.
9. `config/mcp-servers.default.json`: the browser entries with the broker's address and `headersHelper`.
10. `agents/agent-entrypoint.sh`: removing the old `shared-browser-tools` plugin.
