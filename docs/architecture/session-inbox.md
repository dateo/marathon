---
type: Concept
title: "The session inbox"
description: "How permission prompts, questions, finished turns, MCP questions and interrupted sessions travel from Claude Code through the session-broker to stackctl and the web UI, and how answers travel back."
tags: [architecture, inbox, hooks, a2ui, session-broker]
status: stable
generated: {by: claude-code/opus-5-5, at: "2026-12-04T15:10:00Z"}
sources:
  - {id: hook, resource: ../../agents/inbox-hook.py, title: "The hook that reports to the broker and waits for a decision"}
  - {id: managed-settings, resource: ../../agents/managed-settings.json, title: "The hooks that report to the broker, and report_turn allowed"}
  - {id: managed-claude, resource: ../../agents/managed-CLAUDE.md, title: "The instruction to end a turn with report_turn and a Still open list"}
  - {id: turn-mcp, resource: ../../agents/turn-mcp.py, title: "The report_turn tool and what it refuses"}
  - {id: turnreport, resource: ../../broker/turnreport.go, title: "Turning a turn report into an idle item"}
  - {id: relay, resource: ../../agents/inbox-relay.py, title: "Deliveries into tmux, interrupted sessions and startup questions"}
  - {id: main, resource: ../../broker/main.go, title: "Hook handling, actions and reply composition"}
  - {id: inbox, resource: ../../broker/inbox.go, title: "Item, the store and the relay's Delivery"}
  - {id: phei, resource: ../../broker/phei.go, title: "phei's questions in the inbox, without those the broker already shows"}
  - {id: openpoints, resource: ../../broker/openpoints.go, title: "Classifying open points"}
  - {id: interrupted, resource: ../../broker/interrupted.go, title: "Interrupted sessions and the continue text"}
  - {id: dialog, resource: ../../broker/dialog.go, title: "Startup questions and the trust default"}
  - {id: a2ui, resource: ../../broker/a2ui.go, title: "The A2UI surface of each item kind"}
  - {id: a2ui-render, resource: ../../broker/webui/src/components/a2ui.jsx, title: "The web UI's A2UI renderer"}
  - {id: a2ui-schemas, resource: ../../broker/testdata/a2ui/v1_0/, title: "The vendored A2UI v1.0 schemas the tests validate against"}
  - {id: a2ui-spec, resource: "https://a2ui.org", title: "A2UI, the protocol the surfaces follow"}
---

# The session inbox

The inbox is the one list of everything the agents' sessions wait for. The
session-broker builds it from Claude Code hooks, the agents' relays and its own MCP server, and
stackctl and the web UI show the same items and send answers back.[^inbox]

# Which items are there?

| Kind | Comes from | What you do | How the answer gets back |
|---|---|---|---|
| `permission` | Hook `PermissionRequest` (any tool but AskUserQuestion) | Allow, allow and remember, deny with a reason | Hook response (`decision`), the waiting hook exits |
| `question` | Hook `PreToolUse` or `PermissionRequest` for `AskUserQuestion` | Pick options or write an answer, or hand it to the terminal | Hook response with `updatedInput.answers` |
| `idle` | Hook `Stop` (end of a turn), or restored from the transcript | Answer the open points, write a next prompt, or dismiss | The relay types the reply into the session's tmux pane |
| `ask` | MCP tool `ask_user` | Confirm, choose, write text or fill a form | Typed value through `await_answer` / `ask_user` |
| `interrupted` | Relay activity report: background commands stopped by a restart | Continue the task, or dismiss; automatic after a Resume under Stopped by restart | The relay types a "continue" instruction into the pane |
| `dialog` | Relay activity report: a selection list on the screen of a session without a transcript (trust this folder, a project's `.mcp.json` servers) | Pick an option, or answer in the terminal | The relay moves the selection to the option and presses Enter |

Each item has a status: `pending`, `sending` while a reply is on its way, `failed` with the
reason if the relay could not deliver it.[^inbox]

# How does a permission prompt reach me?

The hook blocks while the broker waits for a decision.[^managed-settings] The terminal dialog stays usable at the
same time, and the first answer wins.

```mermaid
sequenceDiagram
  participant C as Claude Code
  participant H as stack-inbox-hook
  participant B as session-broker
  participant U as Web UI or stackctl
  C->>H: PermissionRequest (tool, input)
  H->>B: POST /hook (X-Agent, X-Tmux-Pane, X-Claude-Proc)
  B->>B: item "permission", A2UI surface
  U->>B: GET /api/inbox
  U->>B: POST /api/action (permission.allow)
  B-->>H: decision allow
  H-->>C: hook output
  Note over C,B: Answered in the terminal instead: the next PostToolUse,<br/>Stop or UserPromptSubmit of the session releases the waiting hook.
```

If the broker cannot be reached, the hook prints nothing, which Claude Code reads as "no decision":
it asks in the terminal as usual.[^hook] A question (`AskUserQuestion`) waits `BROKER_QUESTION_WAIT`
seconds (default 300) for a remote answer, then the terminal asks;[^main] if Claude Code then raises a
`PermissionRequest` for the same question, the inbox shows the question again instead of its
raw tool input, so the same question never appears twice.

phei's hooks run beside the broker's and, in phei's default question mode (`mirror`), put
every permission prompt and `AskUserQuestion` to phei as well. The broker shows phei's open
questions in the inbox, but not one of a session that has a `permission` or `question` item of
its own: that is the same question. It stays hidden until phei closes it, also after the
broker's item is answered. A phei question of a session shows only once it is two seconds old,
so the broker's item comes first and nothing pops up or pushes twice.[^phei]

# How does a finished turn become an item?

When a turn ends, the `Stop` hook sends the agent's last message.

If the agent called **`report_turn`** in that turn (MCP server `marathon`, `agents/turn-mcp.py`,
built into every agent), the item comes from that call instead:[^turnreport] the broker takes the
arguments from the `PostToolUse` hook (`broker/turnreport.go`). `summary` becomes the
inbox line and the push text when nothing is open, and each of `open_points` becomes an open
point: `options` `["yes", "no"]` give `yesno`, other options `choice`, none `text`. The report
is used once, at the end of its turn; a new prompt drops one that was not used. Arguments the
inbox cannot show (an empty or multi-line summary, a point without a question, one option)
are refused by the tool, and the broker then parses the message as below.[^turn-mcp]

Without a report, the broker parses a `Still open:` list at the end of the message into
**open points** and classifies each one, so the inbox can offer the right control:[^openpoints]

| Point looks like | Kind | Control |
|---|---|---|
| `… [both \| web only \| API only]` (explicit options) | `choice` (or `yesno` for `[yes \| no]`) | One chip per option, plus an optional comment |
| `Shall I commit …, or do you want to build …?` | `choice` | One chip per alternative |
| `Did you want the attacker side too?` | `yesno` | Yes and No chips |
| `Which port should the API use?` | `text` | A text field |
| A statement without a question mark | `note` | An optional comment |

`agents/managed-CLAUDE.md` asks the agent to end a turn with such a list and to name the options
in brackets.[^managed-claude] Each answer is sent back as one numbered reply, followed by the next prompt if
one was written.

```mermaid
sequenceDiagram
  participant C as Claude Code
  participant H as stack-inbox-hook
  participant B as session-broker
  participant R as stack-inbox-relay
  participant U as Web UI
  C->>H: Stop (last_assistant_message)
  H->>B: POST /hook (X-Background-Shells)
  B->>B: item "idle" with open points
  U->>B: POST /api/action (idle.reply: choices, comments, prompt)
  B->>B: compose the reply, status "sending"
  R->>B: GET /relay/next (long poll)
  B-->>R: delivery "reply" (pane, proc, text)
  R->>R: check that the process still owns the pane
  R->>C: tmux paste-buffer, Enter
  R->>B: POST /relay/done ok
  B->>B: remove the item
```

A turn that ends while Bash commands still run in the background is shown as **Background**,
not as finished: the agent continues by itself when they end, and the item goes away when the
session uses a tool again.

# What is an interrupted session?

A background command dies with its agent process (Claude Code), for example when the agent container
restarts. When the session is resumed, Claude Code records a task notification "stopped …
before the previous session ended" but starts no turn, so the session would look idle while its
task is unfinished. The relay finds these notifications in the transcript and reports them; the
broker turns them into an `interrupted` item.[^interrupted] **Continue the task** types an instruction that
names the stopped commands and their output files and asks the agent to pick the task up.

A session resumed with **Resume** under **Stopped by restart** on the Agents page does not wait
for that click: the person asked for it to go on, so for 10 minutes after the Resume the broker
dismisses the session's next `interrupted` item and types the same instruction by itself. A
session resumed any other way keeps the item until someone continues or dismisses it.

# What is a startup question?

Before a session starts, Claude Code asks some questions on its own screen: whether to trust the
folder (and the tool permissions its `.claude/settings.json` pre-approves), whether to use the
servers of a project's `.mcp.json`. No hook fires for them, so a new session could wait unseen.
The relay reads the screen (`tmux capture-pane`) of every session that has no transcript yet;
when it finds a selection list (a `❯` marker and at least two options), it reports the question,
the options and which one is selected.[^relay] The broker shows it as a `dialog` item with one button
per option. Answering moves the marker step by step, checks that it is on the chosen option, and
presses Enter.

The trust question is answered **Yes, I trust this folder** after 30 seconds if nobody answers:
the agent runs in its own container, which is the stack's isolation boundary, and a session
waiting unseen helps nobody. Other questions wait for an answer.[^dialog]

# How does an item change state?

```mermaid
stateDiagram-v2
  [*] --> pending: hook, relay report or ask_user
  pending --> sending: reply or continue (typed into tmux)
  sending --> [*]: relay delivered it
  sending --> failed: pane gone or process changed
  failed --> sending: try again
  pending --> [*]: answered, dismissed, released or settled
  failed --> [*]: dismissed
```

Items are also removed when the session moves on without the inbox: a prompt typed in the
terminal (`UserPromptSubmit`), a tool call (`PostToolUse`), the end of the session
(`SessionEnd`), or the agent process disappearing from the relay's report.

# How are items rendered?

Every item carries an [A2UI](https://a2ui.org) v1.0[^a2ui-spec] `createSurface` message (Basic Catalog:
Card, Column, Row, Text, TextField, ChoicePicker, Button) in its `a2ui` field.[^a2ui] The web UI renders
it with `broker/webui/src/components/a2ui.jsx`; a button press is sent back as an A2UI action
message to `POST /api/action`, with action names qualified by the item kind, for example
`idle.reply` or `interrupted.continue`.[^a2ui-render] The broker's tests validate every surface variant
against the vendored A2UI v1.0 schemas in `broker/testdata/a2ui/v1_0`.[^a2ui-schemas]

[^hook]: `agents/inbox-hook.py`: the blocking events, the headers it sends and the "no decision" fallback.
[^managed-settings]: `agents/managed-settings.json`: the hooks that report to the broker and phei, and `report_turn` allowed.
[^managed-claude]: `agents/managed-CLAUDE.md`: ending a turn with `report_turn` and a `Still open:` list with options in brackets.
[^turn-mcp]: `agents/turn-mcp.py`: the `report_turn` tool, its 180-character summary and the arguments it refuses.
[^turnreport]: `broker/turnreport.go`: a turn report taken from the `PostToolUse` hook, its open points and dropping an unused one.
[^relay]: `agents/inbox-relay.py`: typing replies into tmux, finding interrupted tasks in the transcript, and reading startup questions with `tmux capture-pane`.
[^main]: `broker/main.go`: hook handling, `BROKER_QUESTION_WAIT`, actions and reply composition.
[^inbox]: `broker/inbox.go`: `Item` and its status, the store and the relay's `Delivery`.
[^openpoints]: `broker/openpoints.go`: open point classification.
[^interrupted]: `broker/interrupted.go`: interrupted sessions, the continue text and the 10-minute auto-continue after a Resume.
[^dialog]: `broker/dialog.go`: the `dialog` item and the trust question's default after 30 seconds.
[^a2ui]: `broker/a2ui.go`: surfaces per kind and action names qualified by the kind.
[^a2ui-render]: `broker/webui/src/components/a2ui.jsx`: rendering a surface and sending a button press back as an action.
[^a2ui-schemas]: `broker/testdata/a2ui/v1_0/`: the A2UI v1.0 schemas the broker's tests validate every surface against.
[^a2ui-spec]: <https://a2ui.org>: the A2UI protocol and its Basic Catalog.
[^phei]: `broker/phei.go`: `syncPhei` shows phei's open questions, leaves out those of a session with a broker `permission` or `question` item, and holds a fresh one for `pheiSettle` (2 s).
