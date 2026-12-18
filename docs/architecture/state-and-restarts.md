---
type: Concept
title: "State and restarts"
description: "Where the stack keeps its state, what survives a broker redeploy or an agent recreation, and how finished turns, interrupted tasks, sessions stopped by a restart and MCP sessions are recovered."
tags: [architecture, state, volumes, restarts, session-broker]
status: stable
generated: {by: claude-code/opus-5-5, at: "2026-12-18T14:40:00Z"}
sources:
  - {id: compose, resource: ../../compose.yaml, title: "The volumes, bind mounts and phei's state and env file"}
  - {id: restore, resource: ../../broker/restore.go, title: "Restoring finished turns"}
  - {id: interrupted, resource: ../../broker/interrupted.go, title: "Interrupted items and AutoContinue"}
  - {id: mcprevive, resource: ../../broker/mcprevive.go, title: "MCP session revival"}
  - {id: web, resource: ../../broker/web.go, title: "The sign-in cookie and its lifetime"}
  - {id: push, resource: ../../broker/push.go, title: "The push devices file"}
  - {id: webpush, resource: ../../broker/webpush.go, title: "The Web Push subscriptions file"}
  - {id: agentlook, resource: ../../broker/agentlook.go, title: "Agents' names and icons in agent-looks.json"}
  - {id: activity, resource: ../../broker/activity.go, title: "handleRestarted: Resume and Forget"}
  - {id: llm, resource: ../../broker/llm.go, title: "The local agents' model choice in llm.json"}
  - {id: relay, resource: ../../agents/inbox-relay.py, title: "stack-live.json and the restart list"}
  - {id: phei-config, resource: ../../scripts/phei-config.py, title: "Writes phei/phei.yaml"}
  - {id: artifacts, resource: ../../broker/artifacts.go, title: "The artifact library's files in BROKER_STATE_DIR"}
---

# State and restarts

The stack keeps durable state in Docker volumes and in the shared repositories, and keeps the
inbox in the broker's memory. What a restart loses is recovered from the agents where it
matters.

# Where is what stored?

| State | Where | Survives agent recreation | Survives broker restart |
|---|---|---|---|
| Claude login, settings, MCP registrations, plugins | Agent volume `claude_N_home` (the home directory)[^compose] | yes | not affected |
| Transcripts, history, file history | Agent volume `claude_N_state` (`~/.claude`) | yes | not affected |
| Sessions that were running, and those a restart stopped | Agent volume `claude_N_state` (`~/.claude/stack-live.json`)[^relay] | yes: listed under **Stopped by restart** | not affected |
| Local agent's home and transcripts | Volumes `claude_local_1_home` and `claude_local_1_state` | yes | not affected |
| Local agent's workspace | Host directory `LOCAL_REPOS_DIR` (default `~/src/local`, bind mount) | yes | not affected |
| Stack MCP list | Host file `config/mcp-servers.json`; applied into each agent's `~/.claude.json` | yes, re-applied at relay start | not affected |
| Repositories and their working trees | Host directory `SHARED_REPOS_DIR` (bind mount) | yes | not affected |
| Worktrees of spawned team sessions | Next to their repository in `SHARED_REPOS_DIR` (`<repo>.worktrees/<task>`) | yes, until the session ends or is forgotten: then the relay removes them, unless they hold changes or unmerged commits | not affected |
| tmux sessions and running agent processes | Inside the agent container | **no** | not affected |
| A session's scratchpad and background-command output | Inside the agent container (`/tmp/claude-<uid>`) | **no** | not affected; removed by the relay when the session ends or is deleted, unless it holds unsaved git work |
| Background Bash commands of a session | Inside the agent container | **no**: reported as interrupted | not affected |
| Inbox items (prompts, questions, finished turns) | Broker memory | see below | see below |
| `ask_user` questions and runs | Broker memory | not affected | **no** |
| Web sign-in | Cookie signed with `BROKER_TOKEN` (30 days)[^web] | not affected | yes; ends when the token changes |
| Push devices of the iOS app | Broker volume `broker_state` (`/var/lib/session-broker/push-devices.json`)[^push] | not affected | yes |
| Web Push subscriptions of browsers | Broker volume `broker_state` (`/var/lib/session-broker/webpush-subscriptions.json`)[^webpush] | not affected | yes; dropped when `BROKER_WEBPUSH_PRIVATE_KEY` changes (the browsers subscribe again); a start without a valid key leaves the file as it is |
| Agents' names and icons | Broker volume `broker_state` (`/var/lib/session-broker/agent-looks.json`)[^agentlook] | not affected | yes |
| Local agents' model choice | Broker volume `broker_state` (`/var/lib/session-broker/llm.json`)[^llm] | not affected | yes |
| Artifact library (copies of the accounts' claude.ai artifacts) | Broker volume `broker_state` (`/var/lib/session-broker/artifacts/`)[^artifacts] | not affected | yes |
| Files sent with chat messages | Agent volume `claude_N_home` (`~/chat-uploads/<session>/`) | yes; kept until deleted by hand | not affected |
| Which transcript lines the relay reported to the artifact library | Agent volume `claude_N_state` (`~/.claude/stack-artifacts.json`) | yes | not affected |
| phei's questions, runs, teams and tasks | phei volume `phei_state` (`/var/lib/phei/phei.db`) | not affected | not affected |
| phei's config and channel secrets | Host files `phei/phei.yaml` (written by `scripts/phei-config.py`)[^phei-config], `phei/channels.yaml`, `phei/phei.env` | not affected | not affected |
| Usage and container status | Broker memory, re-sent by relays and the host worker | rebuilt within a minute | rebuilt within a minute |

`make down` and `docker compose down` keep the volumes. `docker compose down -v` deletes every
agent's login and history.

# What happens to the inbox when the broker restarts?

```mermaid
flowchart TD
  restart(["Broker restarts, inbox empty"]) --> blocking{"Hook waiting on a<br/>permission or question?"}
  blocking -->|yes| terminal["The hook's request ends: no decision,<br/>Claude Code asks in the terminal"]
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
  away, the hook gets no decision and Claude Code asks in the terminal, so nothing hangs.
- **Finished turns** are restored: when an agent reports an idle session that has no inbox item,
  the broker fetches the end of its transcript through the relay. If the last turn ended with a
  `Still open:` list and nobody has answered it since, the item comes back. Messages that were
  answered or dismissed are remembered and not restored again, until the broker restarts.[^restore]
- **Interrupted tasks** are detected by the relay from the transcript, so they reappear after any
  restart until someone continues or dismisses them.[^interrupted]
- **MCP sessions** are revived on the agent's next call,[^mcprevive] see
  [The stack MCP server](stack-mcp-server.md).

# What happens when an agent container is recreated?

Recreating an agent (rebuild, update, `apply`) ends its tmux server and every session in
it. Logins and transcripts stay in the volumes. The web UI and stackctl ask before an operation
that ends sessions and say how many.

The relay keeps a list of the sessions that run, in `~/.claude/stack-live.json` on the agent's
volume, with each session's folder, window, title and, for team sessions, its team and task. The
relay starts only with its container, so when it starts, every session still on that list was
stopped by the restart. The web UI shows them on the Agents page, in the agent's card, under
**Stopped by restart**:

- **Resume** starts the session again (`claude --resume` in its folder), with its team and task,
  so it rejoins its team. **Resume all** appears when there are several.
- If a background command was running, the resumed session continues its task by itself: the
  broker types **Continue the task** for the session's next **Interrupted** report within
  10 minutes of the Resume.
- **X** (Forget) takes a session off the list. A session that runs again leaves it by itself.[^activity]

Nothing restarts without a click. Sessions can also be resumed from stackctl's Sessions tab or
the web UI's Sessions page; resumed that way, a session keeps no team, and an interrupted task
waits as **Interrupted** with **Continue the task** for your click.

# What is still lost on a broker restart?

Open `ask_user` questions and runs, and the memory of dismissed items. Persisting them (phei
keeps them in a bbolt file) is the next step in
[What to adopt from phei](../developer/phei-adoption.md).

[^compose]: `compose.yaml`: volumes `claude_N_home`, `claude_N_state`, `broker_state` and `phei_state`, the bind mounts, and phei's `phei/phei.env`.
[^restore]: `broker/restore.go`: restoring finished turns.
[^interrupted]: `broker/interrupted.go`: interrupted items, `AutoContinue` and `autoContinueFor` (10 minutes).
[^mcprevive]: `broker/mcprevive.go`: MCP session revival.
[^web]: `broker/web.go`: `sessionValue`, `cookieTTL` (30 days).
[^push]: `broker/push.go`: the push devices file in `BROKER_STATE_DIR`.
[^webpush]: `broker/webpush.go`: the Web Push subscriptions file in `BROKER_STATE_DIR`, with the key each was made for.
[^agentlook]: `broker/agentlook.go`: agents' names and icons in `BROKER_STATE_DIR/agent-looks.json`.
[^activity]: `broker/activity.go`: `handleRestarted`, Resume and Forget.
[^llm]: `broker/llm.go`: the model choice in `llm.json`.
[^artifacts]: `broker/artifacts.go`: the library's `index.json` and the copies' files in `BROKER_STATE_DIR/artifacts`.
[^relay]: `agents/inbox-relay.py`: `RESTART_FILE`, `restart_start`, `restart_pass`, `restart_report`.
[^phei-config]: `scripts/phei-config.py`: writes phei's config `phei/phei.yaml`.
