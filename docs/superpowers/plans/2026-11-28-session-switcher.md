# Session Switcher Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Switch between running sessions and agents from the terminal page and the chat view: a collapsed session rail, `` Alt+` `` MRU cycling, `Alt+K` search, `Alt+↑/↓` stepping; the terminal switches in place.

**Architecture:** Pure logic in two libs (session list + MRU; key state machine), one component module (rail, cycle list, search overlay, and a `Switcher` that wires keys to them), then integration into the terminal page (xterm custom key handler, hashchange, own activity poll) and the main app (chat view rail, window key listener).

**Tech Stack:** React 19, Vite, Vitest + Testing Library (jsdom), xterm.js 6 (`@xterm/xterm`), Tailwind tokens already in `src/index.css`.

**Spec:** `docs/superpowers/specs/2026-11-28-session-switcher-design.md`

## Global Constraints

- Keys: `` Alt+` `` matched by `e.code === "Backquote"` (layout independent), `Shift+Alt+\`` reverses; `Alt+K` by `e.code === "KeyK"`; `Alt+ArrowUp` / `Alt+ArrowDown`. Matched keys are never forwarded to the shell; every other key is.
- Cycle: first press opens the MRU list with the **second** entry selected; releasing Alt (`keyup` with `e.key === "Alt"`) switches; Escape cancels.
- MRU: `localStorage` key `stack.mru`, array of `"agent/sessionId"`, max 30, newest first; every read/write in try/catch; works with storage unavailable. "Used" = shown for ≥ 2000 ms.
- Rail: collapsed ~44 px, expanded ~260 px overlaying (never resizing) the terminal; hover 300 ms or click expands; Escape / click outside collapses; pin state in `localStorage` key `stack.rail.pinned`.
- Only running sessions (from `/api/activity`); a session without `pane` opens only in the chat view.
- Terminal switches with `location.replace` of the hash, so Back still leaves the terminal.
- The terminal's current session is the pane in the latest `stack-pane:%N` title (xterm `onTitleChange`), falling back to the hash's pane until the first title arrives.
- Where a switch opens: from the chat view the session's chat; from everywhere else the terminal if the session has a pane, else its chat.
- The terminal page polls `GET /api/activity` every 4000 ms; the main app reuses its existing poll.

## Review Focus

1. A key event with Alt held for another purpose (e.g. `Alt+b` word-back in bash): reaches the shell unchanged.
2. Releasing Alt when no cycle is open (normal typing): nothing happens, nothing swallowed.
3. The current session disappears from `/api/activity` (it ended): rail and overlays still render; switching away works; no crash on a missing current.
4. `localStorage` throws (private mode): MRU falls back to rail order, pin state to collapsed.
5. Switching from the terminal to a session of another agent while the old socket is still connecting: the old socket is closed, only one connection remains.

---

### Task 0: Independent tmux views with the active pane as title (host worker)

**Files:** Modify `tui/hostterm.go` (`termCommand`), `tui/sessions.go` (new const `viewScript` next to `attachScript`); Test `tui/hostterm_test.go`, new `tui/viewscript_test.go`.

**Interfaces — Produces:** web terminals run `docker compose exec <agent> bash -c viewScript view <view id> [<pane>]`; the view id is the broker's terminal request id (`termReq.ID`, characters `[A-Za-z0-9_-]` only, else refused). The PTY stream then carries OSC title sequences `stack-pane:%N` whenever the view's active pane changes. Login mode and stackctl's own scripts are unchanged.

- [ ] **Step 1: Write the failing tests**: in `hostterm_test.go`, `TestTermCommand` cases change to expect `bash -c <viewScript> view <id>` (plus the pane when given) and a refused id with other characters; new `TestViewScript` (skip if `tmux` is missing) runs the script against an isolated tmux server (`TMUX_TMPDIR` = temp dir) with a `code` session of two windows, under a PTY (`creack/pty`): a view for the second window's pane → a session `view-<id>` exists, grouped with `code`, its active pane is that pane, **`code`'s active window is unchanged**, `set-titles-string` is `stack-pane:#{pane_id}`, the PTY output contains `stack-pane:%<n>`; closing the PTY removes `view-<id>`.
- [ ] **Step 2: Run** `cd tui && go test -count=1 -run 'TestTermCommand|TestViewScript' .` — Expected: FAIL.
- [ ] **Step 3: Implement** `viewScript` (create `code` if missing as `attachScript` does, apply `claudeKeyBinding`, create the grouped session, set `destroy-unattached`, `set-titles`, `set-titles-string`, select the pane's window in the view session only, `exec tmux attach -t view-<id>`), and use it in `termCommand` for non-login terminals.
- [ ] **Step 4: Run** `cd tui && go vet ./... && go test -count=1 ./...` — Expected: `ok stackctl`.

### Task 1: Session list and MRU (`lib/sessions.js`)

**Files:** Create `broker/webui/src/lib/sessions.js`, `broker/webui/src/lib/sessions.test.js`

**Interfaces — Produces:**
- `flattenSessions(activity) -> Session[]` with `Session = {agent, sessionId, pane, title, status, waiting, since, key}`; `key = "agent/sessionId"`; `title` falls back to `prompt`, then `"untitled"`; agents in name order, sessions by `since` ascending; skips entries without `sessionId`.
- `readMru() -> string[]`, `touchMru(key) -> void` (moves to front, dedupes, caps at 30), `orderByMru(sessions, mru) -> Session[]` (MRU keys first in MRU order, then the rest in their given order).

- [ ] **Step 1: Write the failing tests** `sessions.test.js`: `flattens agents in order and skips id-less entries`; `title falls back to prompt then untitled`; `touchMru moves to front, dedupes, caps at 30` (31 touches → length 30, newest first); `orderByMru puts used first`; `storage that throws gives an empty MRU and touch does not throw` (stub `localStorage.getItem/setItem` to throw).
- [ ] **Step 2: Run** `cd broker/webui && npx vitest run src/lib/sessions.test.js` — Expected: FAIL (module not found).
- [ ] **Step 3: Implement** the four functions in `lib/sessions.js`.
- [ ] **Step 4: Run** the same command — Expected: PASS.

### Task 2: Key state machine (`lib/switchkeys.js`)

**Files:** Create `broker/webui/src/lib/switchkeys.js`, `broker/webui/src/lib/switchkeys.test.js`

**Interfaces — Produces:** `createSwitchKeys(actions) -> { handle(e): boolean, state(): {cycling: boolean, index: number} }`, where `actions = { cycleOpen(index), cycleMove(index), cycleCommit(index), cycleCancel(), search(), step(delta) }` and `handle` returns `true` when it consumed the event (caller then prevents default / returns false to xterm). It needs the list length: `createSwitchKeys(actions, () => count)`.

- [ ] **Step 1: Write the failing tests** (plain objects as events: `{type:"keydown", code, key, altKey, shiftKey}`): `` Alt+` opens with index 1 and further presses move, wrapping``; `Shift+Alt+\` moves back`; `releasing Alt commits the selected index`; `Escape cancels`; `Alt+K calls search`; `Alt+ArrowDown/Up call step(+1/-1)`; `Alt+b is not consumed`; `releasing Alt without a cycle is not consumed`; `with fewer than 2 sessions Alt+\` is consumed but opens nothing`.
- [ ] **Step 2: Run** `npx vitest run src/lib/switchkeys.test.js` — Expected: FAIL.
- [ ] **Step 3: Implement** `createSwitchKeys`.
- [ ] **Step 4: Run** — Expected: PASS.

### Task 3: Rail, cycle list, search overlay (`components/switcher.jsx`)

**Files:** Create `broker/webui/src/components/switcher.jsx`, `broker/webui/src/components/switcher.test.jsx`

**Interfaces:**
- Consumes: Task 1 (`Session`, `orderByMru`, `readMru`), Task 2 (`createSwitchKeys`).
- Produces: `SessionRail({ sessions, current, onPick, onAgent })` (`current` = key or `""`; `onPick(session)`; `onAgent(agent)` opens the agent's whole tmux); `Switcher({ sessions, current, onPick, keyTarget })` renders the cycle list and search overlay and returns nothing visible otherwise; it exposes its key handler through `keyTarget.current = (e) => boolean` so the terminal can call it from xterm and the main app from `window`. Elements carry `data-session={key}` and `data-status={status|"waiting"}`.

- [ ] **Step 1: Write the failing tests**: `collapsed rail shows one dot per session, waiting marked` (`data-status="waiting"` when `waiting` set); `current session is marked` (`aria-current="true"`); `clicking the strip expands and lists titles; Escape collapses`; `clicking a session calls onPick with it`; `Alt+K opens the search, typing filters by title/agent, Enter picks`; `` Alt+` twice then Alt keyup picks the third MRU entry`` (mru seeded in localStorage); `renders with a current key that is not in the list` (Review Focus 3); `the agent button calls onAgent with the agent`.
- [ ] **Step 2: Run** `npx vitest run src/components/switcher.test.jsx` — Expected: FAIL.
- [ ] **Step 3: Implement** with the existing `Badge`, `AgentChip`, tokens; the rail is `position: absolute` over its container.
- [ ] **Step 4: Run** — Expected: PASS.

### Task 4: Terminal page integration

**Files:** Modify `broker/webui/src/terminal-main.jsx`, `broker/webui/src/pages/Terminal.jsx`; Create `broker/webui/src/pages/Terminal.test.jsx`

**Interfaces — Consumes:** Tasks 1–3. **Produces:** `TerminalPage` prop `keyHandler: (e) => boolean` (true = consumed); `terminal-main` re-renders on `hashchange`.

- [ ] **Step 1: Write the failing tests** (mock `@xterm/xterm`, `@xterm/addon-fit` and `WebSocket` as small fakes that record calls): `matched switch keys are not forwarded` (the function passed to `attachCustomKeyEventHandler` returns `false` for `` Alt+` `` keydown and `true` for `Alt+b`); `a pick sets the hash with location.replace to the session's agent and pane`; `a new agent/pane closes the old socket before opening the new one` (Review Focus 5: one open socket after two quick switches); `the header shows the session title for the current pane`; `a stack-pane title from tmux makes that pane's session current` (fake terminal fires onTitleChange("stack-pane:%7") → rail ring and header follow %7).
- [ ] **Step 2: Run** `npx vitest run src/pages/Terminal.test.jsx` — Expected: FAIL.
- [ ] **Step 3: Implement**: `TerminalPage` calls `t.attachCustomKeyEventHandler((e) => !(keyHandler?.(e)))`; `terminal-main` keeps `params()` in state updated on `hashchange`, polls `/api/activity` every 4000 ms, renders `SessionRail` + `Switcher` around `TerminalPage`, touches MRU after 2000 ms on a session, and switches with `location.replace("#" + new URLSearchParams({agent, pane, back}))`.
- [ ] **Step 4: Run** `npx vitest run` — Expected: all files PASS.

### Task 5: Chat view and app-wide keys

**Files:** Modify `broker/webui/src/App.jsx`, `broker/webui/src/pages/Chat.jsx`; Create `broker/webui/src/pages/Chat.switcher.test.jsx`

**Interfaces — Consumes:** Tasks 1–3 and the existing `activity` state in `App.jsx`.

- [ ] **Step 1: Write the failing tests**: `the chat view shows the rail with the current session marked`; `picking a session navigates to #/chat/<agent>/<id>`; `Alt+K on window opens the search on any page`; `a pick outside the chat view opens the terminal for sessions with a pane and the chat for sessions without`; `a rail entry's terminal button links to the terminal page for its pane` (`termLink(agent, pane, back)`); `the existing n / j / k keys still work` (Alt not held).
- [ ] **Step 2: Run** `npx vitest run src/pages/Chat.switcher.test.jsx` — Expected: FAIL.
- [ ] **Step 3: Implement**: `App.jsx` renders `Switcher` once (all pages) with a `window` keydown/keyup listener calling its `keyTarget`; `ChatPage` renders `SessionRail` on its left and touches MRU after 2000 ms.
- [ ] **Step 4: Run** `npx vitest run && npm run build` — Expected: all PASS, `✓ built`.
- [ ] **Step 5: Commit** Tasks 1–5 with the user's workflow: `gtt chore -m "Session switcher: rail, Alt+\` cycling, Alt+K search, switching in place" -t <time>` (stage only the switcher files; check `git status` first).

### Task 6: Deploy and check live

- [ ] **Step 1:** Broker inbox empty (`GET /api/inbox` items == 0)? If not, stop and tell the user. Then `env -u SONARQUBE_TOKEN -u SENTRY_AUTH_TOKEN docker compose build session-broker && … up -d --no-deps session-broker`.
- [ ] **Step 2:** In the real terminal page (`http://10.208.1.4:8791`): switch between two agents and between two panes of one agent by click, `` Alt+` ``, `Alt+K`, `Alt+↑/↓`; confirm nothing is typed into bash or Claude Code (the pane's prompt line unchanged).
