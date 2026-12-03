---
type: Howto
title: "How do I work with stackctl?"
description: "The stackctl terminal UI tab by tab: containers, accounts, sessions, the inbox, the .env editor and the setup wizard, with their keys and the embedded tmux terminal."
tags: [howto, stackctl, tui, keys]
aliases: [terminal ui, tui keys, tastenkürzel]
status: stable
timestamp: "2026-12-03T10:50:00Z"
generated: {by: claude-code/opus-5-5, at: "2026-11-30T11:21:00Z"}
sources:
  - tui/model.go
  - tui/inboxtab.go
  - tui/sessionstab.go
  - Makefile
---

# How do I work with stackctl?

Run `make tui`. It builds `bin/stackctl` with the host Go SDK and starts it in the project
folder. Switch tabs with the number keys `1` to `7`; the header shows how many inbox requests
are waiting on every tab.

# What does each tab do?

| Tab | What it does |
|---|---|
| **1 Containers** | State, image freshness and config drift per service. `c` checks registries for newer images and base images and npm for a newer Claude Code; `u` updates the selected service, `U` pulls and rebuilds everything, `A` applies `.env` and compose changes through `scripts/up.sh`, `l` shows logs, `R` restarts. |
| **2 Accounts** | Per agent: login state, e-mail, organization and plan, plan-limit use (5-hour and 7-day windows) and local token use. `l` runs `claude auth login` in the container, `C` the Console login, `a` opens its tmux inside stackctl, `n` starts another Claude session on the same account (folder and optional first prompt, in a new tmux window), `x` logs out, `enter` opens the agent's sessions. |
| **3 Sessions** | Every Claude session of every agent as a usage table: agent, state, tmux pane, project, title, prompts, output tokens, input tokens, cache reads and context size, with totals. The state shows `● Needs you`, `◆ N open` (a finished turn with open points) or `■ Interrupted` from the inbox. `enter` resumes a session (`claude --resume` in a new window) or jumps to its pane; `n` starts a new session, `d` deletes a stopped one; `/` searches, `f` filters by agent, `L` shows live ones only, `s` sorts by output. |
| **4 Inbox** | Everything the sessions wait for, see below. `g` jumps to the session's tmux pane, `b` chooses the network interface the web UI is published on, `w` shows its address, a sign-in link and a QR code. |
| **5 Environment** | Edits `.env` in place (comments and order kept, mode 0600), validates values and host paths, masks secrets (`v` reveals), `g` generates a new gateway key. Changing the broker settings restarts the broker. |
| **6 Setup** | The first setup as a wizard: **Configuration** (writes `.env`, including web inbox access and the optional OIDC sign-in, imported from the provider's Well-Known URL), **Images**, **Containers**, **Accounts**, then a summary. `n` and `b` move between steps. Opens by itself when `.env` is missing. |
| **7 MCP** | The stack MCP list with each agent's status per server and the servers agents added themselves. `a` adds, `enter` edits, `space` switches on or off, `d` deletes, `x` removes an agent's own server, `c` checks now. See [Manage MCP servers](manage-mcp-servers.md). |

`W` anywhere shows the QR code for opening the web UI on your phone.

# How do I answer the inbox in stackctl?

| Item | Keys |
|---|---|
| Permission prompt | `a` allow, `A` allow and remember the rule, `d` deny with a reason, `D` deny |
| `AskUserQuestion` | number keys pick options, `enter` sends, `t` hands the question to the terminal |
| Finished turn | `enter` opens one field per open point plus a next prompt. Points with options show them as `[1 Yes / 2 No]`; typing the number picks that option, anything else is your own answer. `x` dismisses. |
| Interrupted session | `enter` (or `c`) continues the task, with an optional added instruction; `x` dismisses |
| `ask_user` question | `y` / `n` for a confirmation, `enter` opens the choice, text or form |

# How does the embedded terminal work?

Attaching (`a` in Accounts) and resuming (`enter` in Sessions) open the agent's tmux inside
stackctl, with a shortcut legend that lights up while `Ctrl-b` waits for a key. All keys and the
mouse go to tmux except `F12` (back to stackctl; tmux keeps running, like `Ctrl-b d`) and `F1`
(legend on or off; it hides itself below 90 columns).

- Copying in tmux (mouse drag, or `Ctrl-b [` … `Space` … `Enter`) puts the text on your
  clipboard, as OSC 52 and through `wl-copy`, `xclip` or `xsel` on the host. What Claude Code
  copies itself goes through a tmux buffer and reaches the clipboard the same way. The web
  terminal gets these copies too.
- `Ctrl-Shift-V` pastes; Shift and drag uses your terminal's own selection.
- The Claude login (`l`, `C`) runs full screen so the login URL can be copied in one piece.
- `STACKCTL_TERMLOG=<file>` records the raw tmux output when debugging rendering problems.

A new tmux session starts Claude in its first window; when Claude exits, that window drops to a
shell. `Ctrl-b C` opens another window with Claude, `Ctrl-b c` a plain shell window.

Each web terminal is a view of its own on the agent's tmux session `code` (a grouped session
`view-<id>` with the same windows): switching windows in the browser does not move stackctl's
window, and the view ends when its browser tab closes.

# Limitations

- stackctl shows Claude's messages as plain text; tables and other Markdown render only in the
  web UI.
- While stackctl is open it also acts as the host worker for the web UI. For the web UI without
  stackctl open, see [Run the host worker](run-the-host-worker.md).

# Citations

1. `tui/model.go`: stackctl's tabs and keys.
2. `tui/inboxtab.go`: the Inbox tab and its answer form.
3. `tui/sessionstab.go`: the Sessions tab and its filters.
4. `Makefile`: `make tui` and `make tui-build`.
