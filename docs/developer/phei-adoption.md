---
type: Reference
title: "What to adopt from phei"
description: "What the session-broker took from phei, what to take next and what to leave out, ranked by value."
tags: [phei, mcp, session-broker]
status: stable
generated: {by: claude-code/opus-5-5, at: "2026-12-11T18:10:00Z"}
---

# What to adopt from phei

[phei](https://github.com/dateo/phei) is an MCP server that lets agents notify
their humans and ask them things on many channels (web inbox, terminal, Teams, Outlook,
Rocket.Chat, Slack, Matrix, mail, Signal, WhatsApp). Since `3d982cd` it also ships a Claude
Code plugin with hooks. This stack's session-broker does the same job for Claude Code through
hooks, and now also through its own MCP server. This note says what phei does that the broker
should do natively, what it already does, and what to leave out. Reviewed: phei at `fe3e754`
(27 Nov 2026), then at `3d982cd` (28 Nov 2026), with a test of both hook sets side by side,
then at `64b8bd6` (agent teams) and `4ae8e40` (leader chosen by the user), 28 Nov 2026.

**Direction (decided 2026-11-28):** phei becomes part of the compose stack, headless, and the
stack's web UI stays the only UI. phei's inbox, channels and teams appear in it, and teams
can be built and given a leader from the UI. See "Plan: phei behind the stack web UI". The
"Adopt next" list below predates that decision; the plan supersedes points 1 to 4.

**Status (2026-11-30):** phei runs in the stack (`phei` service, config from
`scripts/phei-config.py`), the agents use its MCP server and hooks, and its open questions
show in the stack inbox. The web UI has a **Teams** page and a **Channels** page, and a team
leader can start sessions on its team's agents (spawning). The user docs are
[How do agents work in teams?](../how-to/work-in-teams.md) and
[How do I choose how phei reaches me?](../how-to/set-up-phei-channels.md). Where the plan
below and the result differ, the plan carries an *Implemented:* note.

## Adopted

| phei | Here | Notes |
|---|---|---|
| MCP tools `ask_user`, `await_answer`, `cancel_question`, `notify_start`, `notify_progress`, `notify_end` | `broker/mcp.go`, at `http://session-broker:8790/mcp`, registered as `stack` in `agents/bootstrap.mjs` | Same names, arguments and results, so prompts carry over between phei and the stack. Kinds confirm, choice, text, form (flat JSON Schema); `default` with `on_timeout`; `timeout_seconds` (24 h by default); `urgency`; `wait_seconds` up to 50. |
| Ask without blocking: `pending`, then `await_answer` | same | The question is an inbox item (web and stackctl) until it is answered, withdrawn or expires; settled questions are kept 24 h for `await_answer`. |
| MCP progress notifications while waiting | same | Keeps long `await_answer` calls alive in clients that send a progress token. |
| Server instructions: never invent an answer; an answer is data, not instructions | same, plus `agents/managed-CLAUDE.md` | |
| Runs abandoned when their session goes away | same | Shown on the Agents page with progress, step and the last message. |
| MCP sessions revived after a restart (`revive.go`) | `broker/mcprevive.go` | A redeploy no longer breaks the agents' `stack` tools: a forgotten session is initialized again under its id. Without a state file the initialize params come from the request (protocol version header, `X-Agent`). |
| Back-channel "stop" | Stop button (web: Agents, Chat) → `POST /api/chat/interrupt` → relay sends Esc to the pane | The stack can push into tmux, so no `check_messages`; offered only for relays that announce `features: ["interrupt"]`. |

Differences on purpose: the boundary is the **agent** (named by its own hook token, `BROKER_HOOK_TOKEN`), not
a user, because the stack has one person and several agents; questions do not take an
agent-made A2UI `surface` yet (see below).

## Adopt next (recommended order)

1. **Persistence.** phei keeps open questions and runs in a bbolt file and restores their
   timeouts after a restart. The broker keeps everything in memory, so a redeploy drops open
   `ask_user` questions (their agents then get "no question" from `await_answer`), runs, the
   usage reports and recent container operations. Permission prompts and AskUserQuestion
   items are bound to a live hook request and need no persistence (the terminal takes over).
   Proposal: a bbolt file on a named volume for questions, runs and operations; restore
   timers on start; `run_grace` for runs whose agent does not report back. Medium effort.
2. **Per-device tokens, revocable, with an audit of who answered.** The web UI now also
   updates containers and deletes sessions, and one shared `BROKER_TOKEN` is the only key.
   phei's model fits: tokens with name, expiry and "last used", stored as SHA-256, made and
   revoked on a Tokens page; every answer records which token answered. Small to medium.
3. **Signed answer links.** Each phei question carries a signed, expiring link that answers
   just that question without a full sign-in. Needed as soon as a question leaves the web UI
   (push, chat, mail), and handy on a phone. Small.
4. **Channels through phei's driver protocol.** phei's drivers are separate binaries behind a
   public gRPC contract (`proto/phei/driver/v1`, hashicorp/go-plugin), with capabilities
   (buttons, free text, forms, edit in place, secure). Hosting that protocol in the broker
   would let permission prompts, questions and finished turns reach Teams, Outlook and
   Rocket.Chat with phei's existing drivers, unchanged, and later Slack, mail and Signal.
   With it come phei's routing rules: per event and urgency, escalation `after:` a delay,
   **first answer wins** with the other channels' messages updated ("answered via …"), and
   `ParseTextAnswer` for channels without buttons. Larger; do it after 1 to 3.
   *Since `3d982cd`, weigh this against forwarding to phei instead (see "Hooks side by
   side"): phei now has seven channels and its own Claude Code hooks, so a broker-to-phei
   bridge may give the channels with less code than hosting the drivers.*
5. **One A2UI renderer for the TUI.** phei draws every question in its terminal inbox as an
   A2UI surface with an A2UI Bubble Tea renderer, so the terminal and the web cannot drift.
   stackctl renders inbox items from their fields instead (see the planning brief, weak spot
   1). Caveat: that renderer speaks A2UI v0.9, the broker emits v1.0. Either the library
   gains v1.0, or stackctl gets a small v1.0 renderer for the Basic Catalog subset the broker
   uses. Decide together with the A2UI clean-up.
6. **Agent-made surfaces for `ask_user`.** phei accepts an A2UI surface from the agent for a
   form question (answer `{action, values}`). Here it would be A2UI v1.0, Basic Catalog only,
   validated before it reaches the inbox. After 5.

## From phei's newer work (reviewed 2026-11-27)

phei has since added reconnects after restarts, a back-channel, question modes and typed
answers. Without replacing the stack's MCP server, these are worth taking:

1. *(done, see above)* **Revive MCP sessions after a broker restart** (`internal/mcpserver/revive.go`). The MCP Go
   SDK forgets its sessions on restart; the broker then answers an agent's next MCP request
   with 404 (checked), and unless the client starts over, the `stack` tools fail until the
   agent reconnects. phei records each session's `initialize` params and, for a session it no
   longer knows, initializes it again under the same id. Small to medium; needs a place to
   keep the records (see persistence).
2. **Persistence stays first** (`internal/broker/persist.go`, `internal/store/bolt.go`): one
   writer batching into bbolt, timeouts restored, `run_grace`, pruning after `retention`.
   Finished turns no longer need it (the broker rebuilds them from the transcript,
   `broker/restore.go`); `ask_user` questions, runs and dismissals still do.
3. *(Stop done, see above; a one-tap status request is still open)* **Stop and status from the phone** (back-channel, `internal/broker/messages.go`). phei
   queues stop / prompt / status until the agent's next tool call because MCP cannot push.
   The stack can push (the relay types into tmux), so no `check_messages` is needed, but the
   actions are: a **Stop** button for a working session (Esc into its pane) and a one-tap
   status request. Small.
4. **One parser for typed answers** (`pkg/driver/text.go`, `ParseTextAnswer`): yes/no in
   English and German and as emoji, an option's number or label, `field: value` lines. The
   inbox's comment fields and stackctl's number keys would use it, and later every channel.
   Small.
5. **Instruction wording**: phei tells agents what a stop means ("stop as soon as it is safe,
   say where you left off, and wait") and that the messages come from the verified human. Worth
   adding to `agents/managed-CLAUDE.md` together with 3.

Not needed: question modes (mirror, phei, local). They exist because a client can ask the
human itself as well as through phei. In the stack, phei's default (`mirror`) puts permission
prompts and AskUserQuestion to phei as well, while the broker's hooks already show them; the
broker leaves those phei questions out of the inbox (`syncPhei`), so a question appears once.

## From phei `3d982cd` (reviewed 2026-11-28)

41 commits since `fe3e754`; no release tags, the plugin says `0.1.0`.

- **Claude Code plugin** (`claude-plugin/`, `internal/hooks/claudecode.go`, docs in
  `docs/claude-code.md`). Hooks on SessionStart, UserPromptSubmit, PreToolUse,
  PermissionRequest, Stop and SessionEnd, each running `phei hook`, which posts the event to
  `POST /api/hooks/claude-code`. Every prompt becomes a run. Messages from the human are
  passed on at the next tool call. After **Stop**, phei turns away every further tool call
  until the turn ends. While the question mode is `phei` (away), permission prompts become
  confirm questions and a finished turn waits for a reply that can continue it. In `mirror`
  and `local` the hooks only report. AskUserQuestion and ExitPlanMode are left to the
  terminal (`claudecode.go:183`).
- **Channels**: Slack, Matrix (with stop, prompt and status from the DM), mail, Signal and
  WhatsApp.
- **Back-channel** (stop, prompt, status), **reconnects** after restarts, **usage reports**
  from agents, **minisign-signed plugins**, a Dockerfile, and only configured plugins start.

This weakens the main reason given below for not running phei next to the broker: phei now
sees permission prompts and finished turns through hooks, not only through MCP calls the
model chooses to make. What stays in the broker's favour: AskUserQuestion reaches the stack
inbox but not phei; Esc into the pane stops a long Bash command, while phei's stop only acts
at the next tool call; terminals, chat and containers.

## Hooks side by side (tested 2026-11-28)

Claude Code 2.1.311 on the host, phei `3d982cd` on loopback with a throwaway config, phei's
plugin (wait cut from 55m to 40s), and a stub in place of `stack-inbox-hook` that blocks for
a set time and then allows, denies or prints nothing. One Bash call per scenario; times from
the start of the PermissionRequest hooks.

| | phei mode | stack (stub) | phei | Ran at | Result |
|---|---|---|---|---|---|
| A | mirror | allow at 5 s | no decision, returns at once | 5 s | allowed |
| B | phei | allow at 5 s | nobody answers (40 s wait) | 40 s | allowed |
| C | phei | allow at 5 s | deny at 2 s | 5 s | denied |
| D | phei | deny at 5 s | allow at 2 s | 5 s | allowed |
| E | phei | allow at 1 s | deny at 3.5 s | 3.5 s | allowed |

What follows:

1. **Claude Code waits for every matching PermissionRequest hook**, then applies the
   decision of the hook that **finished first**. A later answer is dropped, a deny included
   (D, E). The person who denied in the slower channel is not told, and phei records the
   answer as given.
2. **In `phei` mode, an answer in the stack inbox is held until phei's wait ends** (B): up
   to 55 minutes with the plugin's default. By the same rule (not tested with the real
   broker), an answer in phei would be held by `stack-inbox-hook`, which blocks until the
   broker releases it, and the broker releases on the session's next PostToolUse, which
   cannot come while the call waits for permission: up to the hook's 3600 s timeout.
3. **`mirror` mode is safe to run alongside** (A): phei returns at once, only notes "waiting
   at the terminal" in the run, and the stack decides. The note then goes stale, because
   phei never hears the other hook's decision.
4. In `phei` mode, phei's Stop hook holds each finished turn open for a reply (40 s here,
   55 min by default); the stack's Stop hook is not affected.

So both PermissionRequest hooks must never wait for the human at the same time. Workable
splits:

- **phei in `mirror` only**: phei gets runs, progress, messages and stop on its channels;
  the stack answers permission prompts. Works today, no code.
- **Hand over by presence**: the broker's PermissionRequest hook stands back (prints
  nothing at once) while phei is in `phei` mode, and phei's stands back otherwise. Needs the
  broker to read phei's question mode (`GET /api/me` or a setting of its own).
- **One owner**: the broker forwards its inbox items to phei as questions and resolves them
  from phei's answers; agents get only the stack's hooks. One queue, phei's channels, no
  race. Larger, and phei stores the same question a second time.

Not tested: the real broker (it releases a pending prompt on the session's next
PostToolUse, Stop or UserPromptSubmit, which matters once the other hook has answered), and
phei's hooks inside an agent container.

## From phei `64b8bd6`: agent teams (reviewed 2026-11-28)

One commit, `580282d`, documented in phei's `docs/agent-teams.md`.

- **Teams per user**, formed by agents: `team_membership` `start` (the agent leads) or
  `join`, `$PHEI_TEAM` / `phei team spawn`, `phei team worker`, or by phei asking the human
  when a second agent starts in the same repository (and telling it to use its own worktree
  if they share a checkout). The first agent leads. When the leader's session ends or stays
  silent for 15 minutes, the longest-standing non-worker member takes over.
- **Peers** see each other's role, active run, state (working, idle, limited, offline) and
  pressure: usage limits (`StopFailure`), auto compactions (`PreCompact`), host load and
  memory, tokens and cost. The plugin gained hooks on those two events.
- **Messages** between members (`note`, `prompt`, `status`, `stop`; prompt and stop from the
  leader), marked as coming from peers and never as the human's instructions.
- **Tasks**: delegated to a member or to any free worker, with the result sent back. A task
  whose agent hits its limit or ends goes back to the team.
- **Questions go to the leader first**; it answers or forwards them, and after 5 minutes they
  reach the human anyway. Permission prompts, sensitive questions, the leader's own
  questions and questions sent `to: "human"` always go to the human.
- **Workers** (`examples/worker/`): headless Claude Code (`-p`, `bypassPermissions`) that
  takes tasks one after another; their turns never wait for the human.

Permission handling is unchanged for interactive sessions: only headless turns skip the
wait. The race in "Hooks side by side" still applies to claude-1 to claude-N.

What the human can do with teams today: list them (`GET /api/teams`, `phei team`), answer
held questions first, and agree when phei proposes a join for the same repository. Team
**membership is per Claude session** (`cc-<session id>`); a member leaves when its session
ends. `Manager` already has `Create`, `Join`, `Leave` and `Lead`, but only agents can call
them, and `Lead` lets only the leader hand over, or a member take over a silent leader.

**Since `843a67f` the user can choose the leader**: `POST /api/teams/{team}/leader` with
`{"session_id", "pin"}`, or `phei team lead <team> <session id>`. The old and the new leader
are told. A pinned leader (the default) can't be moved by agents, handing over or taking
over, and keeps the lead while quiet; the pin goes when the user changes it or the leader's
session ends, and phei then elects as usual. Still missing for the UI: creating teams and
adding or removing members as the user, and a choice that outlives the session.

## Plan: phei behind the stack web UI

Decided 2026-11-28: phei runs in the compose stack without a UI of its own being used; the
stack's web UI shows phei's inbox, runs, channels and teams, and is where teams are built
and leaders chosen.

### Who owns what

phei owns the agent-facing state: questions, runs, messages, teams, tasks, usage, and the
channels, persisted in its bbolt file. It replaces the broker's in-memory questions and runs
(and with that, "Adopt next" points 1 to 4). The broker keeps what needs the host and tmux:
terminals, chat, Esc into the pane, containers, the host worker, sign-in to the UI. The UI
talks only to the broker; the broker talks to phei. One owner per item, so the race in
"Hooks side by side" does not arise.

| Concern | Today | Planned |
|---|---|---|
| `ask_user`, `await_answer`, `notify_*` | `broker/mcp.go` (`stack`) | phei's MCP tools (same names, so prompts carry over); `stack` drops them |
| Permission prompts | broker hook, inbox item | phei hook, phei question, shown in the stack UI |
| AskUserQuestion | broker hook (PreToolUse) | phei hook, after the upstream change below; until then the broker's hook |
| Finished turns, runs, progress | broker hooks, restored from transcripts | phei hooks and runs |
| Stop | Esc into the pane | Esc into the pane **and** phei `stop`, so the next tool call is also turned away |
| Teams, tasks, pressure | none | phei, edited from the stack UI. *Implemented: teams and tasks on the Teams page; pressure not shown* |
| Channels (Teams, Matrix, mail, …) | none | phei drivers. *Implemented: shown on the Channels page* |
| Terminals, chat, containers, host worker | broker | broker (unchanged) |

### Compose

- A `phei` service built from phei's Dockerfile (distroless, `phei serve`, port 7777),
  on the internal network only, with no published port. State on a named volume at
  `/var/lib/phei`; config at `/etc/phei/phei.yaml` from the repo, secrets from `.env`.
  *Implemented:* `phei/phei.yaml` is written by `scripts/phei-config.py` from `.env` and the
  user's `phei/channels.yaml`; channel secrets come from `phei/phei.env` (phei's `env_file`),
  not `.env`. phei is on `mcp-net` and `local-net`.
- One phei user (the stack has one person) with one token per agent container, named after
  the agent, so revocation and "who answered" work per agent. The broker gets its own token
  for the UI.
- The broker proxies phei's signed answer links (`/q/{id}`, `/api/link/{id}`) on its UI
  listener, and phei's `public_url` points there, so a link from Teams or Matrix opens
  without exposing phei itself. *Not implemented:* the broker proxies no links; `public_url`
  comes from `PHEI_PUBLIC_URL` (default `http://phei:7777`), and making phei reachable at it is
  left to the person.
- Agent images get the `phei` binary and the plugin (or its hooks in
  `managed-settings.json`); `bootstrap.mjs` registers phei's MCP server. The broker's own
  PermissionRequest, Stop and UserPromptSubmit hooks go; PostToolUse stays as long as the
  relay needs it.

### Stack UI

- **Inbox** from phei: `GET /api/inbox`, live updates from `GET /api/events` (SSE),
  answers through `POST /api/questions/{id}/answer`, messages and stop through
  `POST /api/messages`. The broker forwards these with its token and adds the tmux side
  (pane, terminal link, Esc). Shows "answered by … via …" from phei.
- **Agents page**: runs from phei, plus pressure (limited, compactions, load) and the
  team, next to the terminal and container controls the broker already has.
- **Channels**: which drivers run (`GET /api/drivers`), the question mode (away or at the
  desk, `PUT /api/settings`), and later routes. *Implemented read-only:* the page shows the
  running drivers and the question mode (`GET /api/me`) and how to add a driver in
  `phei/channels.yaml`; it changes nothing.
- **Teams page** (below).

### Teams in the UI

Teams are defined **by agent** (claude-1 to claude-N, workers by name), not by Claude
session, so a team survives `/clear`, restarts and redeploys. On the page:

- create a team (name, optional repository), add and remove agents, delete it;
  *Implemented:* name, agents and leader; on edit also how the leader starts sessions (ask
  first or not, at most N at a time); no repository field. Sessions join through New session's
  **Team** choice or the session rail;
- **choose the leader**: the person picks one and phei pins it (`POST
  /api/teams/{team}/leader`, available since `843a67f`; *implemented* as the team's
  `leaderAgent` in `POST` and `PATCH /api/teams…`). Agents can't move a pinned lead.
  When the chosen agent's session ends, phei elects as usual and the page shows "acting
  leader" next to the chosen agent; with standing teams (upstream 4) the chosen agent takes
  the lead back with its next session;
- per member: role, state, active run, pressure, open tasks; send a note, prompt, status
  request or stop;
- the team's tasks (open, taken, done, failed) and the questions held for the leader, which
  the person can still answer first;
- phei's proposals to join for the same repository show up here to accept or decline.

*Implemented so far:* role, phei state and title per member, open tasks as a count, and the
spawned task of a member. Notes, prompts, stop, held questions and join proposals are not in the
UI yet.

### Upstream changes in phei

Needed before the stack can switch, roughly in this order:

1. **Agent name from the environment.** The hook opens every session as agent
   `claude-code` (`claudecode.go:121`); take it from `$PHEI_AGENT` (the stack sets
   `STACK_AGENT_NAME`), so the UI can tell claude-1 from claude-2 and map sessions to panes.
2. **Permission prompts as questions in `mirror` mode** too, answerable at the terminal or
   through phei, first answer wins, the question withdrawn when the terminal answered
   (the next PostToolUse shows it, as in `stack-inbox-hook`). Today `mirror` only notes the
   wait, so the stack UI would lose permission prompts while the person is at the desk.
3. **AskUserQuestion through the hook** as a choice question with the same mirror rule
   (today it is left to the terminal, `claudecode.go:183`).
4. **Standing teams by agent name**: a team lists agent names; when a session of a listed
   agent opens, phei puts it in that team. Membership by session stays for teams agents
   form themselves.
5. **Team API for the human**: `POST /api/teams` (name, repo, agents, leader),
   `PATCH /api/teams/{id}` (name, repo), `PUT /api/teams/{id}/members/{agent}`,
   `DELETE /api/teams/{id}/members/{agent}`, `DELETE /api/teams/{id}`, and the team in
   `GET /api/events`. *Leader: done in `843a67f`* (`POST /api/teams/{team}/leader`, pinned,
   by session id); with standing teams it should also take an agent name and keep the pin
   across that agent's sessions. *As used now:* `POST /api/teams` (name, agents,
   leaderAgent), `PATCH /api/teams/{id}` (name, agents, leaderAgent, spawn), `DELETE
   /api/teams/{id}`, and members by Claude session (`POST /api/teams/{id}/members` with
   `session_id: cc-…`, `DELETE …/members/cc-…`).
6. **Tell agents about changes the human made**: a `from_human` message to members when
   they join or leave. *Getting or losing the lead: done in `843a67f`.*

### Order of work

1. phei service in compose, broker proxies the inbox and links; agents keep the stack's
   hooks; phei only receives MCP calls. Nothing races, nothing is lost.
2. Upstream 1 to 3, then switch the hooks: phei's in, the broker's PermissionRequest, Stop
   and UserPromptSubmit out; retire `broker/mcp.go`'s question and run tools.
3. Upstream 4 to 6, then the Teams page. *Done*, and beyond the plan: a team leader starts
   sessions on the team's agents through phei's `team_spawn` and the broker's `/hook/spawn`,
   each in its own git worktree (see [How do agents work in teams?](../how-to/work-in-teams.md)).
4. Channels page and routes; workers as optional compose services (phei's worker image,
   one per team, with only the repository they may change mounted). *Channels page done
   (read-only); routes are edited in `phei/channels.yaml`; workers not started.*

### Open questions

- AskUserQuestion: wait for upstream 3, or keep the broker's hook for it meanwhile (one
  owner per event, so no race, but two sources in the inbox)?
- Where do team definitions live while upstream 4 and 5 are missing: in the broker, applied
  by setting `$PHEI_TEAM` per agent at session start (leader by start order only), or not
  at all until phei has them? *Answered:* standing teams live in phei; the relay sets
  `PHEI_TEAM` for a session started for a team.
- Workers in compose: which repositories may they change, and with which permissions,
  given they run with `bypassPermissions`?
- stackctl: does it read phei's inbox through the broker (no change for it) or phei
  directly (`phei tui` already exists, but would be a second inbox)?

## Leave out

- **A second inbox.** phei's own web inbox and `phei tui` would duplicate the stack's web UI
  and stackctl; the stack keeps one inbox.
- **Running phei next to the broker with both deciding permission prompts.** Shown above:
  Claude Code waits for both hooks and takes the first answer, so the slower channel's
  answer is lost and the faster one is held up. phei next to the broker in `mirror` mode, or
  with presence-based hand-over, is fine (see "Hooks side by side").
- **stdio mode and multi-user routing.** Agents run in containers and reach the broker over
  HTTP; the stack has one person. Revisit only if the stack is shared.
- **OIDC for now.** Worth it once the web UI is reachable beyond loopback or a VPN; until
  then per-device tokens (point 2) cover it. phei's implementation (code flow with PKCE,
  state and nonce, claim mapped to a configured user) is the model to copy then.
