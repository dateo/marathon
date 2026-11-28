---
type: Concept
title: "Architecture overview"
description: "The services of the stack, how they connect, and which part does what: agents, session-broker, MCP services, MegaLinter and the stackctl host tool."
tags: [architecture, compose, overview]
status: stable
timestamp: "2026-11-27T18:00:00Z"
generated: {by: claude-code/opus-5-5, at: "2026-11-27T18:00:00Z"}
sources:
  - compose.yaml
  - agents/Dockerfile
  - broker/main.go
  - tui/main.go
---

# Architecture overview

The stack is one Docker Compose project (`claude-dev-stack`) that runs one to five Claude Code
agents next to shared MCP services and a session broker. A host program, stackctl, manages it
and does the Docker work the containers are not allowed to do.

# What runs where?

```mermaid
flowchart LR
  you(["You at the host"]) --> stackctl["stackctl<br/>TUI and host worker"]
  phone(["Phone or browser"]) -->|"BROKER_BIND:BROKER_PORT"| ui

  subgraph host["Docker host"]
    stackctl -->|"docker compose"| engine[("Docker Engine")]
    repos[("Shared repositories<br/>SHARED_REPOS_DIR")]
  end

  subgraph net["Compose network mcp-net"]
    subgraph agent["claude-1 … claude-5"]
      claude["Claude Code in tmux"]
      hook["stack-inbox-hook"]
      relay["stack-inbox-relay"]
    end
    subgraph broker["session-broker"]
      hookport[":8790 hooks, relay, MCP"]
      ui[":8791 web UI and API"]
    end
    mcps["MCP services<br/>gitlab, github, sentry, sonarqube,<br/>playwright, chrome-devtools"]
    mega["megalinter"]
  end

  ext["External SSE MCPs<br/>cgc-mcp, graphify-mcp"]

  claude --> hook -->|"hook events"| hookport
  relay <-->|"deliveries, activity, usage"| hookport
  claude -->|"stack MCP tools"| hookport
  claude --> mcps
  claude -->|"megalint"| mega
  claude --> ext
  stackctl -->|"host worker, Bearer BROKER_TOKEN"| ui
  repos --- agent
  repos --- mega
```

# Which services are there?

| Service | Image | Role |
|---|---|---|
| `claude-1` … `claude-5` | `local/claude-tmux` (built from `agents/Dockerfile`) | Claude Code in tmux, one login per agent. The profile `instances-N` in `.env` selects how many run. |
| `session-broker` | `local/session-broker` (built from `broker/Dockerfile`) | Inbox for permission prompts, questions and finished turns; the stack MCP server; the web UI and its API. |
| `gitlab-mcp` | `@zereight/mcp-gitlab`, bridged from stdio to HTTP | GitLab tools for the agents. |
| `github-mcp` | GitHub's `github-mcp-server` (pinned v2.1.0), bridged from stdio to HTTP | GitHub tools; the token stays in this container. |
| `sentry-mcp` | `srcgrp/sentry-mcp-server`, bridged to HTTP | Tools for a self-hosted Sentry. |
| `sonarqube-mcp` | `mcp/sonarqube` | SonarQube tools. |
| `playwright-mcp` | Microsoft Playwright MCP, headless Chromium | Browser automation. |
| `chrome-devtools-mcp` | Google Chrome DevTools MCP, headless Chromium | Browser debugging. |
| `megalinter` | MegaLinter v10 with a small HTTP wrapper | Linting of the shared repositories, started by `megalint` in an agent. |

Every service joins the bridge network `mcp-net` and reaches the others by service name. Only
the session-broker publishes a port to the host: its web UI listener, on
`BROKER_BIND:BROKER_PORT` (loopback by default).

# What is inside an agent container?

An agent image is `node:22-bookworm-slim` with Claude Code (`CLAUDE_CODE_VERSION`), tmux, kubectl,
helm, golangci-lint, Google Chrome with a local `chrome-devtools-mcp`, and the stack's own
scripts:

| Path in the container | From | Does |
|---|---|---|
| `/usr/local/bin/agent-entrypoint` | `agents/agent-entrypoint.sh` | Links the shared skills, starts the relay (restarted if it exits), sets the account-aware shell prompt, installs the browser plugin and runs the bootstrap. tmux sessions are started later, by `scripts/agent.sh` or stackctl. |
| `/opt/claude-stack/bootstrap.mjs` | `agents/bootstrap.mjs` | Without the stack MCP list: registers the built-in MCP servers in the agent's own `~/.claude.json`. With it, the relay does that. |
| `/etc/claude-stack/mcp-servers.json` | `config/mcp-servers.json` (folder mounted read-only) | The stack MCP list; the relay applies it, see [Manage MCP servers](../how-to/manage-mcp-servers.md). |
| `/usr/local/bin/stack-inbox-hook` | `agents/inbox-hook.py` | Claude Code hook: hands events to the broker. |
| `/usr/local/bin/stack-inbox-relay` | `agents/inbox-relay.py` | Long-running relay: types replies into tmux, reports activity, usage and MCP status, applies the stack MCP list. |
| `/etc/claude-code/managed-settings.json` | `agents/managed-settings.json` | Wires the hook into every Claude session. |
| `/etc/claude-code/CLAUDE.md` | `agents/managed-CLAUDE.md` | Stack-wide instructions, for example the `Still open:` list. |
| `/usr/local/bin/sync-claude-skills` | `agents/sync-skills.sh` | Links shared skills into the agent's own skills folder. |
| `/usr/local/bin/megalint` | `agents/megalint.sh` | Asks the megalinter service for a scan. |

Each agent keeps its home directory and its `~/.claude` in its own named volumes, so logins,
history and plugins are per agent. The shared repositories are one bind mount that all agents
and MegaLinter use.

# What does stackctl do?

stackctl (`tui/`, built to `bin/stackctl`) is the operator's tool on the host. As a terminal UI
it shows containers, accounts, sessions, the inbox, the `.env` file and a setup wizard. As a
**host worker** (`stackctl serve`, or stackctl itself while it is open) it runs the Docker
operations that the web UI asks for, because the broker has no Docker access.

# What does the web UI look like?

![Agents page: every session as a bot that works, waits or idles](../images/agents.png)

# Where to read next

- [The session inbox](session-inbox.md): how a permission prompt or a finished turn reaches you.
- [The agent relay](agent-relay.md): how replies get into tmux and what the agents report.
- [The host worker](host-worker.md): containers, sessions and terminals from the web UI.
- [The stack MCP server](stack-mcp-server.md): `ask_user` and the `notify_*` tools.
- [State and restarts](state-and-restarts.md): what survives a restart, and how.
- [Security model](security.md): tokens, ports, the access list and the content policy.

# Citations

1. `compose.yaml`: services, profiles, networks, volumes and the published broker port.
2. `agents/Dockerfile`: agent image contents and installed paths.
3. `tui/main.go`: the `serve` subcommand of stackctl.
