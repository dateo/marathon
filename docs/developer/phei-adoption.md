---
type: Reference
title: "What to adopt from phei"
description: "What the session-broker took from phei, what to take next and what to leave out, ranked by value."
tags: [phei, mcp, session-broker]
status: stable
timestamp: "2026-11-27T18:00:00Z"
generated: {by: claude-code/opus-5-5, at: "2026-11-27T18:00:00Z"}
---

# What to adopt from phei

[phei](https://gitlab.autonubil.net/czeumer/phei) is an MCP server that lets agents notify
their humans and ask them things on many channels (web inbox, terminal, Teams, Outlook,
Rocket.Chat; Slack, mail, Signal and WhatsApp planned). This stack's session-broker does the
same job for Claude Code through hooks, and now also through its own MCP server. This note
says what phei does that the broker should do natively, what it already does, and what to
leave out. Reviewed: phei at `fe3e754` (27 Nov 2026).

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

Differences on purpose: the boundary is the **agent** (`X-Agent`, behind the gateway token), not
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
human itself as well as through phei; in the stack, AskUserQuestion already reaches the same
inbox through the hooks, so a question never appears twice.

## Leave out

- **A second inbox.** phei's own web inbox and `phei tui` would duplicate the stack's web UI
  and stackctl; the stack keeps one inbox.
- **Running phei next to the broker** as the hub. Two queues for one person, two places to
  answer, and hooks (permission prompts, AskUserQuestion, finished turns) are not MCP calls.
  Hosting phei's driver protocol natively (point 4) gives its channels without that split.
- **stdio mode and multi-user routing.** Agents run in containers and reach the broker over
  HTTP; the stack has one person. Revisit only if the stack is shared.
- **OIDC for now.** Worth it once the web UI is reachable beyond loopback or a VPN; until
  then per-device tokens (point 2) cover it. phei's implementation (code flow with PKCE,
  state and nonce, claim mapped to a configured user) is the model to copy then.
