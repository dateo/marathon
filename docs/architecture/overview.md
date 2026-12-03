---
type: Concept
title: "Architecture overview"
description: "The services of the stack, how they connect, and which part does what: agents, the local-model agent, session-broker, phei, MCP services, MegaLinter and the stackctl host tool."
tags: [architecture, compose, overview]
status: stable
timestamp: "2026-12-03T15:00:00Z"
generated: {by: claude-code/opus-5-5, at: "2026-11-30T11:21:00Z"}
sources:
  - compose.yaml
  - agents/Dockerfile
  - broker/main.go
  - broker/llm.go
  - agents/bootstrap.mjs
  - tui/main.go
  - broker/live.go
---

# Architecture overview

The stack is one Docker Compose project (`marathon`) that runs up to 64 Claude Code
agents (`AGENT_COUNT` in `.env`, two by default) next to shared MCP services, a session broker
and phei. Local-model agents (`claude-local-1` and up, `LOCAL_AGENT_COUNT`, one by default) run
Claude Code on your own vLLM model server instead of Anthropic, on a network with no route out.
A host program, stackctl, manages the stack and does the Docker work the containers are not
allowed to do.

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
    subgraph agent["claude-1 … claude-N"]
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
    qemu["qemu-mcp<br/>QEMU VMs, /dev/kvm"]
    phei["phei<br/>teams, channels, questions"]
  end

  subgraph lnet["Compose network local-net (internal, no route out)"]
    local["claude-local-1<br/>Claude Code on the local model"]
  end

  vllm[("vLLM<br/>VLLM_URL")]
  localdir[("LOCAL_REPOS_DIR")]

  claude --> hook -->|"hook events"| hookport
  relay <-->|"deliveries, activity, usage"| hookport
  claude -->|"stack MCP tools"| hookport
  claude --> mcps
  claude -->|"megalint"| mega
  claude -->|"MCP qemu"| qemu
  claude -->|"phei MCP and hooks"| phei
  broker <-->|"teams, channels, questions, spawn"| phei
  local -->|"/llm, hooks, relay"| hookport
  local -->|"phei MCP"| phei
  hookport -->|"VLLM_API_KEY"| vllm
  stackctl -->|"host worker, Bearer BROKER_TOKEN"| ui
  repos --- agent
  repos --- mega
  repos --- qemu
  localdir --- local
```

The broker and phei are on both networks. `local-net` is `internal`, so the local agent reaches
only those two; the broker talks to vLLM over `mcp-net`.

# Which services are there?

| Service | Image | Role |
|---|---|---|
| `claude-1` … `claude-N` | `local/claude-tmux` (built from `agents/Dockerfile`) | Claude Code in tmux, one login per agent. `AGENT_COUNT` in `.env` says how many run; `scripts/agents-config.py` writes them into `compose.agents.yaml` from the template `agent-base`. |
| `claude-local-1` | `local/claude-tmux` | Claude Code on your vLLM through the broker's `/llm` gateway; no Claude login. Only on `local-net`; works in `LOCAL_REPOS_DIR`. `LOCAL_AGENT_COUNT` says how many run (template `local-agent-base`). See [Run local-model agents](../how-to/run-local-model-agents.md). |
| `session-broker` | `local/session-broker` (built from `broker/Dockerfile`) | Inbox for permission prompts, questions and finished turns; the stack MCP server; the web UI and its API; the `/llm` gateway to vLLM for the local agents. |
| `phei` | `local/phei` (built from `PHEI_SRC`, or a placeholder) | Notifies and asks you through its channels, and runs the agents' teams. Config from `phei/phei.yaml`, written by `scripts/phei-config.py`. See [Work in teams](../how-to/work-in-teams.md) and [Set up phei's channels](../how-to/set-up-phei-channels.md). |
| `gitlab-mcp` | `@zereight/mcp-gitlab`, bridged from stdio to HTTP | GitLab tools for the agents. |
| `github-mcp` | GitHub's `github-mcp-server` (pinned v2.1.0), bridged from stdio to HTTP | GitHub tools; the token stays in this container. |
| `sentry-mcp` | `srcgrp/sentry-mcp-server`, bridged to HTTP | Tools for a self-hosted Sentry. |
| `sonarqube-mcp` | `mcp/sonarqube` | SonarQube tools. |
| `playwright-mcp` | Microsoft Playwright MCP, headless Chromium | Browser automation; the agents reach it through the broker, which shows each session's browser live in the web UI. |
| `chrome-devtools-mcp` | Google Chrome DevTools MCP, headless Chromium | Browser debugging, through the broker like Playwright. |
| `megalinter` | MegaLinter v10 with a small HTTP wrapper | Linting of the shared repositories, started by `megalint` in an agent. |
| `qemu-mcp` | QEMU, qemu-img and OVMF with a small Go MCP server (`qemu-mcp/`) | VMs for testing Linux images, with `/dev/kvm` when the host has it. See [Test images in VMs](../how-to/test-images-in-vms.md). |

Every service except `claude-local-1` joins the bridge network `mcp-net` and reaches the
others by service name. `claude-local-1` is only on `local-net`, an internal network that it
shares with the session-broker and phei. Only the session-broker publishes a port to the host:
its web UI listener, on `BROKER_BIND:BROKER_PORT` (loopback by default).

# What is inside an agent container?

An agent image is `node:22-bookworm-slim` with Claude Code (`CLAUDE_CODE_VERSION`), tmux, kubectl,
helm, golangci-lint, the GitHub CLI `gh` (`GH_VERSION`; it signs in with `GH_TOKEN`,
`GITHUB_TOKEN` or `gh auth login`), Google Chrome with a local `chrome-devtools-mcp`, and the
stack's own scripts:

| Path in the container | From | Does |
|---|---|---|
| `/usr/local/bin/agent-entrypoint` | `agents/agent-entrypoint.sh` | Links the shared skills, starts the relay (restarted if it exits), sets the account-aware shell prompt, installs the browser plugin and runs the bootstrap. tmux sessions are started later, by `scripts/agent.sh` or stackctl. |
| `/opt/claude-stack/bootstrap.mjs` | `agents/bootstrap.mjs` | Without the stack MCP list: registers the built-in MCP servers in the agent's own `~/.claude.json`. With it, the relay does that. In a local-model agent (`STACK_LOCAL_MODEL=1`) it registers only `phei` and `marathon` and removes the others. |
| `/etc/claude-stack/mcp-servers.json` | `config/mcp-servers.json` (folder mounted read-only) | The stack MCP list; the relay applies it, see [Manage MCP servers](../how-to/manage-mcp-servers.md). |
| `/usr/local/bin/stack-inbox-hook` | `agents/inbox-hook.py` | Claude Code hook: hands events to the broker. |
| `/usr/local/bin/stack-turn-mcp` | `agents/turn-mcp.py` | The built-in `marathon` MCP server (stdio): `report_turn`, the structured end of a turn for the inbox. |
| `/usr/local/bin/stack-inbox-relay` | `agents/inbox-relay.py` | Long-running relay: types replies into tmux, reports activity, usage and MCP status, applies the stack MCP list. |
| `/etc/claude-code/managed-settings.json` | `agents/managed-settings.json` | Wires the hook into every Claude session and allows `report_turn` without a prompt. |
| `/etc/claude-code/CLAUDE.md` | `agents/managed-CLAUDE.md` | Stack-wide instructions: ending a turn with `report_turn` and the `Still open:` list, formatting for the inbox and the phone, asking through phei, keeping a to-do list for the current step, and how to work with local-model agents. |
| `/usr/local/bin/stack-osc52` | `agents/osc52.sh` | tmux's copy command: sends copied text to the attached terminals as OSC 52, so it reaches the browser's clipboard. |
| `/usr/local/bin/sync-claude-skills` | `agents/sync-skills.sh` | Links shared skills into the agent's own skills folder. |
| `/usr/local/bin/megalint` | `agents/megalint.sh` | Asks the megalinter service for a scan. |

Each agent keeps its home directory and its `~/.claude` in its own named volumes, so logins,
history and plugins are per agent. The shared repositories are one bind mount that the agents
`claude-1` … `claude-N` and MegaLinter use. `claude-local-1` does not see them: its only work
folder is `LOCAL_REPOS_DIR`, mounted at `~/src/local`, unless `LOCAL_AGENT_ACCESS=shared`
makes it work like the Claude agents, with their network, MCP servers and folders (template
`local-agent-shared-base`).

# What does stackctl do?

stackctl (`tui/`, built to `bin/stackctl`) is the operator's tool on the host. As a terminal UI
it shows containers, accounts, sessions, the inbox, the `.env` file and a setup wizard. As a
**host worker** (`stackctl serve`, or stackctl itself while it is open) it runs the Docker
operations that the web UI asks for, because the broker has no Docker access.

# What does the web UI look like?

![Agents page: every session as a face that works, waits or idles, with its current step](../images/agents.png)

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
4. `broker/llm.go`: the `/llm` gateway between the local agent and vLLM.
5. `agents/bootstrap.mjs`: local mode registers only phei.
6. `broker/live.go`: the browsers through the broker and the live view.
