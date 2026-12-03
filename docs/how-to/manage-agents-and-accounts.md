---
type: Howto
title: "How do I manage agents and their accounts?"
description: "Add and remove agents (any number, in stackctl or the web UI), give every agent this machine's extra mounts, log each agent in to its own Claude account (in stackctl or the web UI), see which account an agent uses, attach to an agent's tmux, and use the GitHub CLI in an agent."
tags: [howto, agents, accounts, login, tmux, github]
aliases: [anzahl agents, login, account label, gh]
status: stable
timestamp: "2026-12-03T10:50:00Z"
generated: {by: claude-code/opus-5-5, at: "2026-11-30T11:21:00Z"}
sources:
  - compose.yaml
  - scripts/agents-config.py
  - scripts/up.sh
  - scripts/agent.sh
  - agents/claude-identity.py
  - agents/Dockerfile
  - broker/term.go
  - tui/hostterm.go
  - broker/webui/src/pages/Agents.jsx
  - broker/webui/src/components/agentcount.jsx
  - tui/agentcount.go
  - .env.example
---

# How do I manage agents and their accounts?

Add or remove agents on the web UI's **Containers** page (**Agents** card) or in stackctl's
Containers tab (`+` and `-`). There is no fixed limit. Log each agent in separately: every agent
has its own home volume and its own Claude login.

# How do I change the number of agents?

Two numbers in `.env` say how many agents run:

| Setting | Agents | Default |
|---|---|---|
| `AGENT_COUNT` | `claude-1` … `claude-N`, each with its own Claude login | 2 |
| `LOCAL_AGENT_COUNT` | `claude-local-1` … `claude-local-M`, on your own model server, see [Run local-model agents](run-local-model-agents.md) | 1 |

Each can be 0 to 64. Change them in one of three places:

- **Web UI**, **Containers** page, **Agents** card (admins only): **Add** and **Remove**. Each
  click saves `.env` and applies the configuration at once; the job opens on the right.
- **stackctl**, Containers tab: `+` adds an agent, `-` removes the last one; `>` and `<` do the
  same for local-model agents. Removing asks first.
- **`.env`** by hand, then `make up` (stackctl: Containers, `A`).

Removing always takes the highest number. Its container goes, and its running sessions end; its
volumes stay, so its login and sessions are back when you add it again.

`make up` runs `scripts/agents-config.py`, which writes the agent services into
`compose.agents.yaml` (generated, ignored by Git). It also sets `COMPOSE_FILE` in `.env`, so that
every `docker compose` in the stack folder reads that file, and `COMPOSE_PROFILES=agents`. Leave
both as they are. An install from before has `COMPOSE_PROFILES=instances-N`; the script turns it
into `AGENT_COUNT=N` the first time.

# How do I give every agent this machine's own mounts?

Put them in `agent-mounts.yaml` next to `compose.yaml` (ignored by Git; start from
`agent-mounts.example.yaml`): a YAML list of volume
entries, as under a service's `volumes:`. `scripts/agents-config.py` copies them into every
`claude-N`, also the ones you add later, but never into a local-model agent.

```yaml
- type: bind
  source: ${HOME}/src/github.com
  target: /home/${USER_NAME:-developer}/src/github.com
  bind:
    create_host_path: false
```

Then `make up`. Do not list agents by name in `compose.override.yaml`: an agent named there that
does not run (above `AGENT_COUNT`) makes every `docker compose` fail. The override is still the
place for the other services, such as the broker's push key.

# How do I log an agent in?

- stackctl, **Accounts** tab: `l` runs `claude auth login` in the agent (`C` for a Console
  login). The login runs full screen so you can copy the URL in one piece.
- Web UI, **Agents** page: an agent without a login shows **Not logged in** and a **Log in**
  button. It opens `claude auth login` in the browser terminal; copy the URL, sign in and paste
  the code back. This needs a host worker, see [Run the host worker](run-the-host-worker.md).
- Or attach with `make agent-N` and run `/login` in Claude.

The login is stored in that agent's volumes only: `claude_N_home` (the home directory, with
`~/.claude.json`) and `claude_N_state` (`~/.claude`, with `.credentials.json`, transcripts and
history). Do not put `ANTHROPIC_API_KEY` or `CLAUDE_CODE_OAUTH_TOKEN` into the shared `.env`.

# How do I see which account an agent uses?

stackctl's **Accounts** tab and the web UI's Agents page show each agent's e-mail, organization,
plan and plan-limit use. In tmux, the status bar and the shell prompt show a label:

```text
agent-1 | developer@example.org          0:bash*        2026-10-19 17:00
[node@developer@example.org workspace]$
```

`AGENT_DISPLAY_MODE` in `.env` chooses the label: `email` (default), `localpart` (without the
domain), `organization`, or `manual` (always `AGENT_N_LABEL`). `AGENT_N_LABEL` is also the
fallback before the first login. The label comes from the agent's own `~/.claude.json`; it is
display metadata, not proof of billing. `claude auth status` or `/status` in Claude is the
authoritative check. For screen sharing, prefer `localpart` or `manual`.

`./scripts/agents.sh` (`make agents`) lists the active agents with their labels.

### Name and icon in the web UI

The web UI shows each agent by its name instead of its id (`claude-1`), with its login as
a badge (**Anthropic · e-mail**). An admin sets the name and an icon on the Agents page with
the pencil next to the agent: the agent's colour, the logo of Claude, Anthropic, NVIDIA or
AMD, or a generic **Other AI** sparkle (for OpenAI and other models). The broker keeps them in `agent-looks.json` in `BROKER_STATE_DIR`; no restart is needed.
Without a name set there, the web UI uses `AGENT_N_LABEL` from `.env` (after the agent image
is rebuilt once, since the relay reports it), else the id. The id stays the tooltip.

The logos come from [Simple Icons](https://simpleicons.org) (CC0-1.0) and are bundled in the
web UI, so nothing is loaded from outside. They remain their owners' trademarks and only say
what an agent runs on. OpenAI is not in Simple Icons, so it gets the generic icon instead of its logo.

# How do I attach to an agent's tmux?

| From | How |
|---|---|
| Shell | `make agent-1` … `make agent-5` (`./scripts/agent.sh N`); `Ctrl-b d` detaches. For `claude-local-1`: `docker compose exec claude-local-1 tmux new-session -A -s code` |
| stackctl | Accounts, `a` (embedded; `F12` returns) |
| Web UI | Agents page, **tmux**, or **Terminal** in a conversation; the session rail beside the terminal switches between sessions, see [Use the web UI from your phone](use-the-web-ui-from-your-phone.md#how-do-i-switch-between-sessions) |

A new tmux session `code` starts Claude in its first window; when Claude exits, the window drops
to a shell. `Ctrl-b C` opens another Claude window, `Ctrl-b c` a shell window. The tmux server
lives in the container: recreating the agent ends it.

# Can several agents work in the same repository?

They share the files, not separate checkouts: the agents `claude-1` … `claude-N` mount
`SHARED_REPOS_DIR` read and write (the local agent does not, it sees only its own folder). Give
parallel work separate repositories or separate Git worktrees, and never let two agents run
mutating Git commands in the same checkout at the same time.

Sessions a team leader starts get a worktree of their own: `<repository>.worktrees/<task>` next
to the repository, on the branch `spawn/<team>/<task>`. See [Work in teams](work-in-teams.md).

# Can an agent use the GitHub CLI?

Yes. The agent image has `gh` (2.106.0, checked against the release checksums). Nothing in the
stack signs it in: run `gh auth login` inside the agent, or give the agent `GH_TOKEN` or
`GITHUB_TOKEN` yourself, for example in `compose.override.yaml`. The token in
`GITHUB_PERSONAL_ACCESS_TOKEN` belongs to the `github-mcp` service and does not reach `gh`.
A `gh auth login` is stored in the agent's home volume, like its Claude login.

# Citations

1. `compose.yaml`: the agent templates and their volumes.
2. `scripts/agents-config.py`: `AGENT_COUNT`, `LOCAL_AGENT_COUNT` and `compose.agents.yaml`.
3. `scripts/up.sh` and `scripts/agent.sh`: starting the stack and attaching an agent.
4. `agents/claude-identity.py`: each agent's colour and label in tmux.
5. `agents/Dockerfile`: the agent image and its tools, `gh` among them.
6. `broker/term.go` and `tui/hostterm.go`: terminals in the web UI.
7. `broker/webui/src/pages/Agents.jsx`: the Agents page.
8. `broker/webui/src/components/agentcount.jsx` and `tui/agentcount.go`: adding and removing agents.
9. `.env.example`: the settings.
