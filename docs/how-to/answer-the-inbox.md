---
type: Howto
title: "How do I answer what the agents wait for?"
description: "Answer permission prompts, questions, finished turns with open points, interrupted sessions and ask_user questions from the web UI or stackctl, and stop a working session."
tags: [howto, inbox, open-points, web-ui, stackctl]
aliases: [approve, freigeben, open points, still open]
status: stable
timestamp: "2026-12-03T10:50:00Z"
generated: {by: claude-code/opus-5-5, at: "2026-11-30T11:21:00Z"}
sources:
  - broker/a2ui.go
  - broker/openpoints.go
  - broker/interrupted.go
  - broker/webui/src/components/a2ui.jsx
  - broker/webui/src/pages/Agents.jsx
  - agents/managed-CLAUDE.md
---

# How do I answer what the agents wait for?

Open the **Inbox** (web UI or stackctl tab 4), pick a request and answer it there. The terminal
keeps working at the same time: whichever answer comes first wins.

In the web UI, Ctrl+Enter (Cmd+Enter on a Mac) in a text field, such as **Next prompt** or a
written answer, presses the request's main button, for example **Send to Claude**.

# How do I answer a permission prompt?

The request names the tool and shows what it wants to do: the command, the diff or the file.
**Allow** runs it once, **Always allow** also adds the rule Claude suggests, **Deny** stops it with
an optional reason that Claude reads. stackctl: `a`, `A`, `d` (with reason), `D`.

# How do I answer a question from AskUserQuestion?

Pick one option per question (several where the question allows it) or write your own answer
in the field below. **Answer in the terminal** hands the question back to tmux. If nobody
answers within `BROKER_QUESTION_WAIT` seconds (default 300), the terminal asks.

# How do I answer a finished turn with open points?

![A finished turn with three open points: a choice, yes/no and a question](../images/inbox.png)

When Claude ends a turn with open points (reported through `report_turn`, or as a
`Still open:` list in its reply), every point becomes its own answer:

- A yes/no question gets **Yes** and **No**.
- A question that names alternatives ("…, or …?", "A / B") gets one button per alternative.
- A plain question gets a text field; a statement gets an optional comment.
- Every point with buttons also has a comment field for what the buttons do not cover. Tap a
  selected button again to clear it.

Add a **Next prompt** if you like, then **Send to Claude**. Claude receives your next prompt,
then "Answers to the open points:" with each answered point and your answer below it (a picked
option and a comment are joined, for example `web only — keep the API draft`).
Points you left empty are skipped. The reply is typed into the session's tmux pane. In stackctl, options show as
`[1 Yes / 2 No]` and typing the number picks the option.

# How do I get better buttons from Claude?

Agents are told (in `/etc/claude-code/CLAUDE.md`) to name the options of a point in brackets:

```markdown
Still open:
- Keep both targets? [both | web only | API only]
- Commit on a branch and open an MR? [yes | no]
```

Bracketed options are used exactly as written; without them the inbox guesses from the wording.

# What does a session marked "Background" mean?

The turn ended while Bash commands still run in the background. Claude continues by itself when
they finish; a prompt sent now starts right away. The request disappears when the session uses a
tool again.

# What does "Waits for you in the terminal" mean?

Claude Code reports a question, permission prompt or dialog on the session's screen that the
inbox has no request for, for example because the broker restarted while it waited and Claude
then asked in the terminal. The Agents page says **Waits for you in the
terminal** with Claude Code's reason below it, the Sessions page and the conversation say
**Needs you**. This wins over **Background**: the session waits for you even while background
commands run. Open its terminal and answer there.

# How do I continue an interrupted session?

**Interrupted** means a background command was stopped because the session's Claude process
ended, typically when the agent container was recreated. **Continue the task** types an
instruction that names the stopped commands and their output files and asks Claude to check
partial results, re-run what is needed and continue; add your own instruction in the field if
you like. **Dismiss** hides it.

A session you resume with **Resume** under **Stopped by restart** on the Agents page continues
its task by itself: the inbox sends **Continue the task** for you. Resumed any other way, Claude
does not pick the task up by itself and the request waits for your click. See
[State and restarts](../architecture/state-and-restarts.md#what-happens-when-an-agent-container-is-recreated).

# How do I answer a question Claude Code asks before a session starts?

A new session can stop at a question on Claude Code's own screen, most often **trust this
folder**, which also lists the tool permissions the folder's `.claude/settings.json`
pre-approves. It appears in the inbox as a **Startup question** with the screen's text and one
button per option. **Answer in the terminal** leaves it to tmux.

If nobody answers the trust question within 30 seconds, the inbox answers **Yes, I trust this
folder**: the agent runs in its own container. On the Sessions page a session like this shows
**Needs you**; its panel has **Answer** and **Open tmux**.

# How do I answer an ask_user question?

Agents ask through the stack MCP server when the question should not stop them. Answer with
**Yes** or **No**, an option, text, or a form; the answer goes back typed through the MCP tool,
not into tmux. Unanswered questions expire after their timeout (default 24 hours), and the agent
then gets its default answer if it gave one.

# How do I stop a session that is working?

**Stop** on the Agents page or in the conversation sends Esc to the session's pane, as in the
terminal: Claude ends the current turn and waits for your next prompt. The button appears only
for agents whose relay supports it.

# What if an answer is not delivered?

| What you see | What it means | What to do |
|---|---|---|
| "Not delivered: that Claude session is no longer running in pane %3" | The session ended or was restarted after the request was made | Resume the session, or answer in the terminal |
| "No stack-inbox-relay is running in claude-1" | The agent's relay is down or the image predates it | Check `/tmp/stack-inbox-relay.log` in the agent; rebuild the agent image |
| "This session does not run in tmux" | The session was started outside tmux | Answer in its terminal |

# Citations

1. `broker/a2ui.go`: the A2UI surface built for each inbox item (the answer form).
2. `broker/openpoints.go`: the shape of an open point and the control the inbox offers for it.
3. `broker/interrupted.go`: interrupted sessions and their inbox items.
4. `broker/webui/src/components/a2ui.jsx`: how the web UI renders an inbox item.
5. `broker/webui/src/pages/Agents.jsx`: the Agents page.
6. `agents/managed-CLAUDE.md`: what the agents are told about `report_turn` and the `Still open:` list.
