---
type: Howto
title: "How do I manage agents and their accounts?"
description: "Change how many agents run, log each agent in to its own Claude account (in stackctl or the web UI), see which account an agent uses, attach to an agent's tmux, and use the GitHub CLI in an agent."
tags: [howto, agents, accounts, login, tmux, github]
aliases: [anzahl agents, login, account label, gh]
status: stable
timestamp: "2026-11-30T11:21:00Z"
generated: {by: claude-code/opus-5-5, at: "2026-11-30T11:21:00Z"}
sources:
  - compose.yaml
  - scripts/up.sh
  - scripts/agent.sh
  - agents/claude-identity.py
  - agents/Dockerfile
  - broker/term.go
  - tui/hostterm.go
  - broker/webui/src/pages/Agents.jsx
  - .env.example
---

# How do I manage agents and their accounts?

Set the number of agents with `COMPOSE_PROFILES` in `.env` and run `./scripts/up.sh`. Log each
agent in separately: every agent has its own home volume and its own Claude login.

# How do I change the number of agents?

| Agents | `.env` |
|---|---|
| 1 | `COMPOSE_PROFILES=instances-1` |
| 2 (default) | `COMPOSE_PROFILES=instances-2` |
| 3 | `COMPOSE_PROFILES=instances-3` |
| 4 | `COMPOSE_PROFILES=instances-4` |
| 5 | `COMPOSE_PROFILES=instances-5` |

Then run `./scripts/up.sh` (stackctl: Containers, `A`). Lowering the number removes the extra
containers but keeps their volumes, so their logins come back when you raise it again.

The local-model agent `claude-local-1` is not counted: it runs with every `instances-N` profile.
It needs no Claude login, see [Run local-model agents](run-local-model-agents.md).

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

They share the files, not separate checkouts: the agents `claude-1` … `claude-5` mount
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
