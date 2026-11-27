---
type: Howto
title: "How do I manage agents and their accounts?"
description: "Change how many agents run, log each agent in to its own Claude account, see which account an agent uses, and attach to an agent's tmux."
tags: [howto, agents, accounts, login, tmux]
aliases: [anzahl agents, login, account label]
status: stable
timestamp: "2026-11-27T18:00:00Z"
generated: {by: claude-code/opus-5-5, at: "2026-11-27T18:00:00Z"}
sources:
  - compose.yaml
  - scripts/up.sh
  - scripts/agent.sh
  - agents/claude-identity.py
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

# How do I log an agent in?

- stackctl, **Accounts** tab: `l` runs `claude auth login` in the agent (`C` for a Console
  login). The login runs full screen so you can copy the URL in one piece.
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
| Shell | `make agent-1` … `make agent-5` (`./scripts/agent.sh N`); `Ctrl-b d` detaches |
| stackctl | Accounts, `a` (embedded; `F12` returns) |
| Web UI | Agents page, **tmux**, or **Terminal** in a conversation |

A new tmux session `code` starts Claude in its first window; when Claude exits, the window drops
to a shell. `Ctrl-b C` opens another Claude window, `Ctrl-b c` a shell window. The tmux server
lives in the container: recreating the agent ends it.

# Can several agents work in the same repository?

They share the files, not separate checkouts: all agents mount `SHARED_REPOS_DIR` read and
write. Give parallel work separate repositories or separate Git worktrees, and never let two
agents run mutating Git commands in the same checkout at the same time.
