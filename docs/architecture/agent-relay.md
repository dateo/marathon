---
type: Concept
title: "The agent relay"
description: "What stack-inbox-relay does inside each agent: deliveries from the broker (replies, new sessions, transcripts, Stop), activity and usage reports, and the safety checks before it types into tmux."
tags: [architecture, relay, tmux, agents]
status: stable
timestamp: "2026-11-27T18:00:00Z"
generated: {by: claude-code/opus-5-5, at: "2026-11-27T18:00:00Z"}
sources:
  - agents/inbox-relay.py
  - agents/agent-entrypoint.sh
  - broker/inbox.go
  - broker/activity.go
---

# The agent relay

`stack-inbox-relay` runs in every agent container (started by the entrypoint and restarted if
it exits). It is the broker's hands inside the agent: it does what needs the agent's tmux,
processes and transcripts, and it reports what the agent's Claude sessions are doing. Its log is
`/tmp/stack-inbox-relay.log` in the container.

# What work does the broker hand the relay?

The relay long-polls `GET /relay/next` (25 seconds) and answers each delivery with
`POST /relay/done`.

| Delivery kind | Does | Used by |
|---|---|---|
| `reply` | Pastes text into a tmux pane (bracketed paste, then Enter) | Inbox replies, chat messages, "Continue the task" |
| `start` | Opens a new tmux window with `claude` (optionally `--resume <id>` and a first prompt) | New session, resume, chat to an ended session |
| `transcript` | Reads a session's transcript from a byte position on, as chat entries | Conversation view, restoring finished turns |
| `interrupt` | Sends Esc to a pane | Stop button |
| `select` | Moves the selection of a startup question to an option and confirms it | Startup questions in the inbox |
| `mcp_check` | Checks this agent's MCP servers now (`claude mcp list`) | Check now on the MCP page |
| `mcp_remove` | Removes a server the agent added itself (`claude mcp remove`) | Remove on the MCP page |

```mermaid
sequenceDiagram
  participant B as session-broker
  participant R as stack-inbox-relay
  participant T as tmux
  participant C as Claude Code
  loop every delivery
    R->>B: GET /relay/next?agent=claude-1&alive=pid:start,…
    B-->>R: {kind, pane, proc, text, session, cursor}
    alt reply or interrupt
      R->>R: is process "proc" still the Claude in "pane"?
      R->>T: paste-buffer + Enter, or send-keys Escape
      T->>C: input
    else start
      R->>T: new-window running claude --resume, then a login shell
    else transcript
      R->>R: read the .jsonl from the cursor
    end
    R->>B: POST /relay/done {ok, error, pane, data}
  end
```

# Why can a reply fail with "no longer runs Claude"?

Before it types anything, the relay checks that the Claude process the item belongs to (the
`pid:starttime` the hook reported) still runs in that pane. It walks the process tree rather than
trusting tmux's `pane_current_command`: a window started as `claude …; exec bash -l` shares the
shell's process group, so tmux reports `bash` while Claude runs. If the process ended or another
one took the pane, the delivery fails with the reason and the item shows "Not delivered", so a
reply never lands in the wrong program.

# What does the relay report?

| Report | Endpoint | Every | Content |
|---|---|---|---|
| Activity | `POST /relay/activity` | 4 seconds | Each running Claude process: session ID, pane, window, folder, title, first prompt, status (busy or idle), current tool, last text, model, context size, background shells, stopped background commands, and for a session without a transcript a startup question on its screen. Also the account identity and the relay's `features`. |
| MCP status | `POST /relay/mcp` | 10 minutes, after each change of the stack list, and on request | Every MCP server Claude Code knows in this agent with its health-check result and where it comes from (stack list, the agent itself, a plugin, claude.ai). Before reporting, the relay applies the stack list when it changed. |
| Usage | `POST /relay/usage` | 1 minute (plan limits every 5 minutes) | Token counts from the agent's transcripts (35 days) per hour, model and session, and the plan limits from the same endpoint Claude Code's `/usage` reads; only percentages leave the container. |

The `alive` list on every poll lets the broker drop finished-turn items of Claude processes
that ended without a `SessionEnd` hook, for example when their tmux window was closed.

# How does the broker know what an older relay can do?

The relay lists the delivery kinds beyond replies it understands in `features` (currently
`interrupt`, `mcp` and `dialog`). An older relay treats an unknown kind as a reply and would press Enter, so the
broker only offers Stop for agents whose relay announced it. Relay changes reach an agent only
when its image is rebuilt and the container recreated.

# Citations

1. `agents/inbox-relay.py`: `main`, `inject`, `interrupt`, `check_pane`, `start_session`, `conversation`, `collect_activity`.
2. `broker/inbox.go`: `Delivery`, the relay queue.
3. `broker/activity.go`: `Activity`, `SessionActivity`.
