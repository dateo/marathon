---
type: Concept
title: "State and restarts"
description: "Where the stack keeps its state, what survives a broker redeploy or an agent recreation, and how finished turns, interrupted tasks and MCP sessions are recovered."
tags: [architecture, state, volumes, restarts, session-broker]
status: stable
timestamp: "2026-11-30T20:00:00Z"
generated: {by: claude-code/opus-5-5, at: "2026-11-30T20:00:00Z"}
sources:
  - compose.yaml
  - broker/restore.go
  - broker/interrupted.go
  - broker/mcprevive.go
  - broker/web.go
  - broker/push.go
---

# State and restarts

The stack keeps durable state in Docker volumes and in the shared repositories, and keeps the
inbox in the broker's memory. What a restart loses is recovered from the agents where it
matters.

# Where is what stored?

| State | Where | Survives agent recreation | Survives broker restart |
|---|---|---|---|
| Claude login, settings, MCP registrations, plugins | Agent volume `claude_N_home` (the home directory) | yes | not affected |
| Transcripts, history, file history | Agent volume `claude_N_state` (`~/.claude`) | yes | not affected |
| Stack MCP list | Host file `config/mcp-servers.json`; applied into each agent's `~/.claude.json` | yes, re-applied at relay start | not affected |
| Repositories and their working trees | Host directory `SHARED_REPOS_DIR` (bind mount) | yes | not affected |
| tmux sessions and running Claude processes | Inside the agent container | **no** | not affected |
| Background Bash commands of a session | Inside the agent container | **no**: reported as interrupted | not affected |
| Inbox items (prompts, questions, finished turns) | Broker memory | see below | see below |
| `ask_user` questions and runs | Broker memory | not affected | **no** |
| Web sign-in | Cookie signed with `BROKER_TOKEN` (30 days) | not affected | yes; ends when the token changes |
| Push devices of the iOS app | Broker volume `broker_state` (`/var/lib/session-broker/push-devices.json`) | not affected | yes |
| Usage and container status | Broker memory, re-sent by relays and the host worker | rebuilt within a minute | rebuilt within a minute |

`make down` and `docker compose down` keep the volumes. `docker compose down -v` deletes every
agent's login and history.

# What happens to the inbox when the broker restarts?

```mermaid
flowchart TD
  restart(["Broker restarts, inbox empty"]) --> blocking{"Hook waiting on a<br/>permission or question?"}
  blocking -->|yes| terminal["The hook's request ends: no decision,<br/>Claude asks in the terminal"]
  restart --> reports["Relays report activity every 4 s"]
  reports --> idle{"Idle session<br/>without an item?"}
  idle -->|yes| fetch["Broker reads the end of its transcript<br/>through the relay"]
  fetch --> open{"Last turn ended with<br/>Still open: points?"}
  open -->|yes| item["Finished-turn item restored"]
  open -->|no| plain["Shown as idle, no item"]
  reports --> stopped{"Stopped background<br/>commands reported?"}
  stopped -->|yes| interrupted["Interrupted item"]
  restart --> mcp["Next MCP call of an agent"] --> revive["Session revived under its id"]
```

- **Permission prompts and questions** are bound to a waiting hook request. When the broker goes
  away, the hook gets no decision and Claude asks in the terminal, so nothing hangs.
- **Finished turns** are restored: when an agent reports an idle session that has no inbox item,
  the broker fetches the end of its transcript through the relay. If the last turn ended with a
  `Still open:` list and nobody has answered it since, the item comes back. Messages that were
  answered or dismissed are remembered and not restored again, until the broker restarts.
- **Interrupted tasks** are detected by the relay from the transcript, so they reappear after any
  restart until someone continues or dismisses them.
- **MCP sessions** are revived on the agent's next call, see
  [The stack MCP server](stack-mcp-server.md).

# What happens when an agent container is recreated?

Recreating an agent (rebuild, update, `apply`) ends its tmux server and every Claude session in
it. Logins and transcripts stay in the volumes. Sessions can be resumed from stackctl's Sessions
tab or the web UI's Sessions page (`claude --resume`). A background command that was running is
gone; the resumed session shows as **Interrupted** with **Continue the task**. The web UI and
stackctl ask before an operation that ends sessions and say how many.

# What is still lost on a broker restart?

Open `ask_user` questions and runs, and the memory of dismissed items. Persisting them (phei
keeps them in a bbolt file) is the next step in
[What to adopt from phei](../developer/phei-adoption.md).

# Citations

1. `compose.yaml`: volumes `claude_N_home` and `claude_N_state`.
2. `broker/restore.go`: restoring finished turns.
3. `broker/interrupted.go`: interrupted items.
4. `broker/mcprevive.go`: MCP session revival.
5. `broker/web.go`: `sessionValue`, cookie lifetime.
6. `broker/push.go`: the push devices file in `BROKER_STATE_DIR`.
