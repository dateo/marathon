# Session switcher: design

Date: 2026-11-28. Status: approved by the user (chat, 2026-11-28), with the three decisions below.

## Intent

Moving between sessions and agents takes too long: every switch goes back to the Agents page.
The user works in both the terminal and the chat view, **mostly the terminal**. They want to
jump to any session (of any agent) in a moment, by mouse or keyboard, Ctrl+Tab style.

## Goals

1. A **session rail** on the left of the terminal page and the chat view: agents → their
   running sessions, with status, collapsed to a narrow strip by default, expanding on hover
   or click.
2. **`` Alt+` ``**: cycle through recently used sessions, Ctrl+Tab style (hold Alt, press `` ` ``
   repeatedly, release Alt to switch).
3. **`Alt+K`**: a search overlay over all running sessions, most recently used first; type to
   filter, Enter to switch.
4. In the terminal, a switch happens **in place**: no page reload, the terminal reconnects to
   the chosen agent and pane.

## Non-goals

- Sessions that are not running (past sessions); resuming stays in New session and the
  Sessions page.
- Changing tmux key bindings or the agents' tmux config.
- Other pages (Inbox, Usage, …) get the overlay but no rail.

## Anti-goals

- A switcher key reaching bash, tmux or Claude Code as well (a stray Meta sequence typed into
  a session).
- Breaking the browser's own Ctrl+Tab, or any key the terminal needs today.
- The rail stealing terminal width when collapsed beyond a narrow strip.

## Facts this rests on

- Session views: chat `#/chat/<agent>/<session id>` (main app) and the terminal
  `/terminal.html#agent=…&pane=%N&back=…` (separate page, own CSP for xterm; `TerminalPage`
  in `pages/Terminal.jsx`, entry `terminal-main.jsx`, which reads the hash once today).
- `TerminalPage` builds the xterm and the websocket in one effect keyed on `[agent, pane,
  mode]`; changing those props tears down and reconnects. Within one agent all sessions are
  windows of the tmux session `code`; the host worker's "goto pane" selects the pane's window.
- xterm runs with `macOptionIsMeta: true`: Alt combinations are sent to the shell as Meta
  sequences unless intercepted (`attachCustomKeyEventHandler` returning false).
- The main app polls `GET /api/activity` every 4 s: per agent its running sessions
  (`sessionId`, `pane`, `title`, `prompt`, `status`, `tool`, `detail`, `since`, `cwd`,
  waiting info merged from the inbox: `waiting`, `waitingItem`). The terminal page does not
  poll it today. Browsers do not deliver Ctrl+Tab to pages.
- Existing global keys (`App.jsx:~140`): `n` (new), and ↑/↓/j/k in the inbox; all ignore
  Alt, Ctrl and Meta, so `Alt+…` does not collide.

## Approaches considered

| | How | Trade-off | Chosen |
|---|---|---|---|
| A | Sidebar only | Always visible; costs terminal width; mouse-first | no |
| B | Quick switcher overlay only | No width; invisible until a key | no |
| **C** | **Collapsed rail + `` Alt+` `` cycling + `Alt+K` search** | Glanceable state, keyboard-fast, little width | **yes** (user) |

## Design

### Data

- A shared hook `useSessions()` (main app and terminal page): polls `/api/activity` (main
  app reuses its existing poll; the terminal page polls every 4 s itself) and returns the
  running sessions as a flat list `{agent, sessionId, pane, title, status, waiting, since}`
  grouped by agent. A session without a pane (outside tmux) is listed but can only open in
  the chat view.
- **Recently used (MRU):** a list of `{agent, sessionId}` in `localStorage` (key
  `stack.mru`, max 30, per viewer; read and write wrapped in try/catch, works without).
  A session is "used" when it is shown in the terminal or the chat view for at least 2 s.
  The cycle and the overlay order sessions by MRU, then the rest by agent and start time.

### Rail

- Left edge, full height, on the terminal page and the chat view. **Collapsed** (default):
  ~44 px wide; per agent its avatar/chip, below it one dot per session, colour by status
  (working, idle, waiting for you = attention colour with a pulse). The current session's dot
  is ringed. **Expanded** (hover for 300 ms, or click the strip; click outside or Escape to
  collapse; a pin button keeps it open, remembered in `localStorage`): ~260 px, agents with
  their sessions as rows (title or first prompt, status word, "waiting" badge).
- Click a session: the terminal switches in place (if it has a pane), the chat view goes to
  that session's chat. A per-agent button opens the agent's whole tmux session (no pane).
- The rail never covers the terminal: expanded, it overlays the terminal (absolute) instead
  of resizing it, so xterm does not refit while hovering.

### Keys

- Captured before xterm (`attachCustomKeyEventHandler`) and on `window` in the main app;
  never forwarded to the shell when they match:
  - **`` Alt+` ``** (backquote, `e.code === "Backquote"` so keyboard layouts do not matter):
    first press opens a small centred list of MRU sessions with the second entry selected;
    each further press (Alt held) moves down, `Shift+Alt+\`` up; **releasing Alt** switches to
    the selected one; Escape cancels.
  - **`Alt+K`**: the search overlay (all running sessions, MRU first, filter by agent, title,
    folder; ↑/↓, Enter switches, Escape closes).
  - **`Alt+↑` / `Alt+↓`**: previous / next session in rail order without opening anything.
- On macOS, Option is Alt (`e.altKey`); the same keys apply.
- Every other key reaches the terminal as today.

### Switching in the terminal

- `terminal-main.jsx` listens to `hashchange` and passes the new `agent`/`pane` to
  `TerminalPage`; a switch sets `location.hash` (`replace`, so Back still leaves the
  terminal to the page it came from). The existing effect reconnects. The header shows the
  agent and session title of the current pane.
- Within the same agent the reconnect goes to the other pane like today's links; no special
  tmux path is needed.

### Chat view

- Gets the rail and the keys; switching navigates to `#/chat/<agent>/<session id>`. A rail
  entry's terminal button opens the terminal page for that pane.

## Decisions after the builder check (user, 2026-11-28)

1. **Independent views.** Every web terminal gets its own **grouped tmux session**
   (`tmux new-session -d -t code -s view-<terminal id>`, `destroy-unattached on`): the same
   windows as `code`, but its own current window. A switch in one view never moves another
   view, stackctl's embedded terminal, or a second browser. Only the web terminal changes
   (a new host-worker script in `tui/`); stackctl's own `attachScript`/`gotoPaneScript` stay.
   The script is sent from the host each time, so agents need no rebuild.
2. **Follow tmux.** The view session sets `set-titles on` and
   `set-titles-string 'stack-pane:#{pane_id}'`; tmux then sends the active pane as the
   terminal title whenever it changes (also after `^b n`, `^b w`). The terminal page reads it
   with xterm's `onTitleChange` and uses it as the current session (ring, header, MRU). No
   broker or relay change.
3. **Where a switch opens.** From the chat view: that session's chat. From anywhere else
   (terminal and all other pages): the terminal if the session has a pane, else its chat.

These replace the earlier "no special tmux path is needed" and the hash as the source of the
current session in the terminal.

## Testing

- Unit: MRU ordering and cap; `useSessions` flattening (sessions without pane); key handler:
  `` Alt+` `` sequence (open, move, release switches, Escape cancels), `Alt+K`, `Alt+↑/↓`;
  matched keys are not forwarded (the custom key handler returns false), unmatched keys are.
- Component: rail collapsed shows one dot per session with the waiting state; expanded lists
  titles; click switches (terminal: hash changes to the session's agent and pane; chat:
  hash to the chat route).
- Live: in the real terminal page, switch between two agents and between two panes of one
  agent with each key and by click; bash and Claude Code receive nothing from the switch.

## Left to the builder

Exact sizes and colours (from the existing tokens), the overlay's look, rail animation, how
the per-agent "whole tmux" button looks, the 2 s MRU threshold if it feels wrong in use.
