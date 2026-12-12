---
type: Concept
title: "The agent relay"
description: "What stack-inbox-relay does inside each agent: deliveries from the broker (replies, new and spawned sessions, transcripts, Stop, rename), activity and usage reports with status and current step, the list of sessions a restart stopped, and the safety checks before it types into tmux or runs git."
tags: [architecture, relay, tmux, agents]
status: stable
generated: {by: claude-code/opus-5-5, at: "2026-12-04T11:50:00Z"}
sources:
  - {id: relay, resource: ../../agents/inbox-relay.py, title: "The relay: deliveries, activity, usage and MCP reports, restarts, worktrees"}
  - {id: entrypoint, resource: ../../agents/agent-entrypoint.sh, title: "Starts stack-inbox-relay and restarts it when it ends"}
  - {id: inbox, resource: ../../broker/inbox.go, title: "Delivery and the relay queue"}
  - {id: activity, resource: ../../broker/activity.go, title: "Activity, SessionActivity and RestartedSession"}
  - {id: spawn, resource: ../../broker/spawn.go, title: "The start delivery of a spawned session"}
  - {id: chat, resource: ../../broker/chat.go, title: "Stop, rename and the relay feature check"}
  - {id: main, resource: ../../broker/main.go, title: "New session: refuses options for an older relay"}
  - {id: compose, resource: ../../compose.yaml, title: "STACK_REPO_ROOTS from REPOS_TARGET"}
  - {id: artifacts, resource: ../../broker/artifacts.go, title: "The artifact library the relay's reports build"}
---

# The agent relay

`stack-inbox-relay` runs in every agent container (started by the entrypoint and restarted if
it exits).[^entrypoint] It is the broker's hands inside the agent: it does what needs the agent's tmux,
processes and transcripts, and it reports what the agent's sessions are doing. Its log is
`/tmp/stack-inbox-relay.log` in the container.

# What work does the broker hand the relay?

The relay long-polls `GET /relay/next` (25 seconds) and answers each delivery with
`POST /relay/done`.[^inbox]

| Delivery kind | Does | Used by |
|---|---|---|
| `reply` | Pastes text into a tmux pane (bracketed paste, then Enter) | Inbox replies, chat messages, "Continue the task" |
| `start` | Opens a new tmux window with `claude` (optionally `--resume <id>`, New session's `options` as `--model`, `--permission-mode` and `--effort`, checked against fixed lists, and `--add-dir` for each of `addDirs`, which must be absolute and exist, and a first prompt).[^relay] With a team it sets `PHEI_TEAM` in the agent's environment, with a task `PHEI_TASK`; with a worktree it first creates a git worktree for the session | New session, resume, Resume after a restart, chat to an ended session, a team leader's spawned session |
| `transcript` | Reads a session's transcript from a byte position on, as chat entries | Conversation view, restoring finished turns |
| `image` | Reads one picture of a session's transcript (a tool's screenshot, a pasted picture) by its reference, png, jpeg, gif or webp only | Pictures in the conversation view |
| `interrupt` | Sends Esc to a pane | Stop button |
| `select` | Moves the selection of a startup question to an option and confirms it | Startup questions in the inbox |
| `mcp_check` | Checks this agent's MCP servers now (`claude mcp list`) | Check now on the MCP page |
| `mcp_remove` | Removes a server the agent added itself (`claude mcp remove`) | Remove on the MCP page |
| `rename` | Appends the same `custom-title` record to the session's transcript that `/rename` writes; an empty name goes back to Claude Code's title | Rename in the conversation header and the Sessions panel |
| `dismiss_restarted` | Takes a session off the list of sessions a restart stopped | **X** under **Stopped by restart** |
| `upload` | Saves a file of a chat message (base64, at most 20 MB) under `~/chat-uploads/<session>/` with a safe name, never over an earlier file (folder 0700, file 0600), and answers `{path, bytes}` | Photos and files in the conversation's composer |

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
      R->>R: is process "proc" still the agent in "pane"?
      R->>T: paste-buffer + Enter, or send-keys Escape
      T->>C: input
    else start
      opt worktree (spawned session)
        R->>R: git worktree add <repo>.worktrees/<task>
      end
      R->>T: new-window running claude --resume, then a login shell (PHEI_TEAM, PHEI_TASK)
    else transcript
      R->>R: read the .jsonl from the cursor
    end
    R->>B: POST /relay/done {ok, error, pane, data}
  end
```

# Why can a reply fail with "no longer runs the agent"?

Before it types anything, the relay checks that the agent process (Claude Code) the item belongs to (the
`pid:starttime` the hook reported) still runs in that pane. It walks the process tree rather than
trusting tmux's `pane_current_command`: a window started as `claude …; exec bash -l` shares the
shell's process group, so tmux reports `bash` while Claude Code runs. If the process ended or another
one took the pane, the delivery fails with the reason and the item shows "Not delivered", so a
reply never lands in the wrong program.

# How does the relay start a spawned session safely?

A team leader's session reaches the relay as a `start` with a worktree: a repository folder, the
task and the branch `spawn/<team>/<task>`.[^spawn] The relay creates the worktree `<repo>.worktrees/<task>`
on that branch and starts the session there. It refuses a folder that is not the top folder of a
git repository strictly below the shared repositories (`STACK_REPO_ROOTS`, which compose sets to
`REPOS_TARGET`[^compose]; without it `~/src/repos` and `~/src/github.com`), and a path tmux could read as a
format. Every git call runs with `core.hooksPath=/dev/null` and `core.fsmonitor=false`
(`GIT_SAFE`), so no code from the repository runs, and `git worktree add` gets 20 seconds, below
the broker's 30 seconds for a delivery. When git times out or tmux cannot open the window, the
relay removes the worktree and the branch again. See
[How do agents work in teams?](../how-to/work-in-teams.md).

When a spawned session ends while the relay runs (it leaves the live list of `stack-live.json`),
or is forgotten from the restart list, `spawn_cleanup` removes its worktree with
`git worktree remove` (no `--force`, so git keeps one with changes or untracked files) and its
branch with `git branch -d` (so git keeps one that is not merged). It leaves everything alone
while a process still has its current folder inside the worktree, and logs each decision as
`spawn cleanup: …` in `/tmp/stack-inbox-relay.log`. A session a container restart stopped keeps its worktree for Resume.

Every session, spawned or not, also leaves temporary folders in `/tmp/claude-<uid>`: its
scratchpad `s/<n>/` (Claude Code names it after the session id) and `<project>/<session>/` with
the output of its background commands. When a session ends while the relay runs, the relay
removes both (`temp cleanup: …` in the log). Once at start and then every hour it also sweeps
leftovers: the folders of every session that no process runs or works for and that is not on
the restart list, once nothing in them changed for an hour (`temp sweep: …`). Both keep a
folder a process still works in, and a scratchpad with a git checkout that has uncommitted
changes or commits on no remote branch. The sweep leaves scratchpads alone when none of the
running sessions has its scratchpad where the relay expects it, so a change in how Claude Code
names them removes nothing.

# What does the relay report?

| Report | Endpoint | Every | Content |
|---|---|---|---|
| Activity[^activity] | `POST /relay/activity` | 4 seconds | Each running agent process: session ID, pane, window, folder, title, first prompt, status (`busy`, `idle` or `waiting`) with `waitingFor`, the current step, current tool, last text, model, context size, background shells, stopped background commands, and for a session without a transcript a startup question on its screen. Also the account identity, the sessions a restart stopped (`restarted`), the relay's `features`, and after each scan (every 5 minutes) or once a minute the git repositories below `~/src` and the shared roots, at most three folders deep (`repos`, New session's folder suggestions; the broker keeps the last list). |
| MCP status | `POST /relay/mcp` | 10 minutes, after each change of the stack list, and on request | Every MCP server Claude Code knows in this agent with its health-check result and where it comes from (stack list, the agent itself, a plugin, claude.ai). Before reporting, the relay applies the stack list when it changed. |
| Artifacts[^artifacts] | `POST /relay/artifacts` | 10 seconds, when there is something new | The claude-artifacts tool calls (`publish_version`, `publish_files` with its files, `edit_version`, `read_artifact`, `get_artifact`, `list_artifacts`) found in the transcripts since the last report, each with its answer, and the account. The read offset per transcript is kept in `~/.claude/stack-artifacts.json`; the first run reads every transcript from the start. See [the artifact library](../how-to/share-artifacts-between-accounts.md). |
| Usage | `POST /relay/usage` | 1 minute (plan limits every 5 minutes) | Token counts from the agent's transcripts (35 days) per hour, model and session, and the plan limits from the same endpoint Claude Code's `/usage` reads; only percentages leave the container. Each session names the team task it worked on: the relay notes `$PHEI_TASK` while the session runs (`~/.claude/stack-session-tasks.json`, kept while the session has usage in the window), else a spawned session's worktree names it. |

The `alive` list on every poll lets the broker drop finished-turn items of agent processes
that ended without a `SessionEnd` hook, for example when their tmux window was closed.

# Where do status, title and current step come from?

- **Status** comes from Claude Code's own session registry (`~/.claude/sessions/*.json`):
  `busy`, `idle`, or `waiting` when a question, permission prompt or dialog is on the session's
  screen; `waitingFor` carries Claude Code's reason, such as "input needed". Claude Code's
  `shell` (the turn ended, background work still runs) is reported as `idle` with at least one
  background shell, so the web UI shows **Background**. A registry file whose `procStart` does
  not match the running process belongs to an earlier process with the same pid and is ignored.
  An older Claude Code
  without a status is judged by its transcript: busy if it changed in the last 2 minutes and
  ended with a prompt or a tool call.
- **Title**: a name set by hand (Rename, or `/rename`) wins. If the first prompt only set the
  session up in a team ("become team leader", "join team QA", at most 80 characters), the next
  prompt names the session. Otherwise it is Claude Code's own title.
- **Current step**: the to-do item in progress (`TodoWrite`, or `TaskCreate` and `TaskUpdate`,
  matched by the task number in the tool's result), or the first sentence of the latest
  `notify_progress` (at most 100 characters). `notify_end` and a new prompt clear it.

# How does the relay remember sessions across a restart?

On every activity pass the relay writes the running sessions to `~/.claude/stack-live.json` on
the agent's volume, with folder, window, title, and the team and task read from the agent
process's environment. The relay starts only with its container, so at start it moves every
session on that list to "stopped" and reports them as `restarted`. A stopped session that runs
again leaves the list; `dismiss_restarted` takes one off. The web UI offers them under
**Stopped by restart**, see [State and restarts](state-and-restarts.md).

# How does the broker know what an older relay can do?

The relay lists the delivery kinds beyond replies it understands in `features` (currently
`interrupt`, `mcp`, `dialog`, `team`, `restarted`, `spawn`, `rename`, `images`,
`start-options`, `artifacts` and `uploads`). An older relay treats an unknown kind as a reply and would press Enter, so the
broker only offers Stop for agents whose relay announced it,[^chat] and refuses team starts, spawned
sessions, renames, New session's options and folders, adding an account's older artifacts and
files in chat messages with a message to recreate the agent.[^main] Relay changes reach an agent only when its image is rebuilt and the container
recreated.

[^relay]: `agents/inbox-relay.py`: `main`, `inject`, `interrupt`, `check_pane`, `start_flags`, `start_session`, `conversation`, `collect_activity`, `repo_folders`, `status_of`, `session_title`, `step_of_tool`, `make_worktree`, `drop_worktree`, `restart_report`, `rename_session`.
[^entrypoint]: `agents/agent-entrypoint.sh`: starts `stack-inbox-relay` in the background and restarts it when it ends.
[^inbox]: `broker/inbox.go`: `Delivery`, the relay queue and its long poll.
[^activity]: `broker/activity.go`: `Activity`, `SessionActivity`, `RestartedSession`.
[^spawn]: `broker/spawn.go`: the `start` delivery of a spawned session.
[^artifacts]: `agents/inbox-relay.py`: `artifact_scan`, `artifact_round` and `artifact_loop`; `broker/artifacts.go` builds the library from the reports.
[^chat]: `broker/chat.go`: Stop and rename, and `relayHas`, the check of the relay's `features`.
[^main]: `broker/main.go`: New session refuses options and more folders for a relay without `start-options`.
[^compose]: `compose.yaml`: `STACK_REPO_ROOTS` set from `REPOS_TARGET`.
