# Resume after restart Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:executing-plans. Steps use checkbox (`- [ ]`) syntax.

**Goal:** After an agent container restart, the sessions that were running show up in the web UI as "stopped by restart", each with a Resume button (and Resume all per agent) and a dismiss ×.

**Design (approved by the user 2026-11-28, short form):** The relay keeps `~/.claude/stack-live.json` (on the agent's volume): `{"live": {sid: entry}, "stopped": {sid: entry}}`, entry `{cwd, window, team, title}`. At relay start, `live` moves to `stopped` (the relay only starts with its container). Every pass, sessions running now are `live`, and leave `stopped`. A session that ends while the relay runs simply leaves `live` (a normal end, not a restart). The relay reports `stopped` with its activity as `restarted`; the broker passes it to the UI. Resume uses the existing start delivery (`session` = id, `team`); dismiss is a new delivery `dismiss_restarted`. Not automatic: nothing starts without a click (user's choice).

**Tech Stack:** Python (relay), Go (broker), React (UI).

## Global Constraints

- `team` is read from the Claude process's environment (`/proc/<pid>/environ`, `PHEI_TEAM`) and only kept when it matches `^t_[0-9a-f]{16}$`.
- The file is written atomically (temp + rename); unreadable or missing file = empty state.
- Resume starts `claude --resume <id>` through `start_session(cwd="", prompt="", resume=id, team=team)` (the relay takes the folder from the transcript).

## Review Focus

1. The same session is already running again (resumed by hand): it leaves `stopped` on the next pass and is no longer offered.
2. A second restart before the user resumed: `stopped` keeps the first restart's sessions plus the newly live ones.
3. A session whose transcript is gone: Resume fails with the relay's "this agent has no session" message, shown at the entry.

### Task 1: Relay state and report

**Files:** `agents/inbox-relay.py` (`restart_load(path)`, `restart_start(state)`, `restart_pass(state, live)`, `restart_save(path, state)`, activity `restarted`, delivery `dismiss_restarted`); Test `tests/test_stack.py` `RelayRestartTests`.

- [ ] Failing tests: `test_live_sessions_become_stopped_at_start`; `test_running_again_leaves_stopped` (Focus 1); `test_second_restart_keeps_both` (Focus 2); `test_normal_end_is_not_a_restart` (a session gone between passes, relay not restarted → not in stopped); `test_save_load_roundtrip_and_bad_file`; `test_dismiss_removes`.
- [ ] Implement; activity carries `"restarted": [{sessionId, cwd, window, team, title}]`.

### Task 2: Broker

**Files:** `broker/activity.go` (`Activity.Restarted []RestartedSession`, passed out by `handleActivity` as `restarted`), `broker/main.go` (`POST /api/restarted/resume {agent, session}` → start delivery with session and the entry's team; `POST /api/restarted/dismiss {agent, session}` → delivery `dismiss_restarted`); Test `broker/broker_test.go` `TestRestartedSessions`.

- [ ] Failing test: the relay's `restarted` reaches `/api/activity`; resume sends `start` with `session` and `team`; dismiss sends `dismiss_restarted`; unknown session → 404.
- [ ] Implement.

### Task 3: UI

**Files:** `broker/webui/src/pages/Agents.jsx` (a "Stopped by restart" list per agent: title, folder, Resume, ×; "Resume all"); Test `broker/webui/src/pages/Agents.test.jsx`.

- [ ] Failing test: entries shown with Resume/×; Resume calls `/api/restarted/resume` with agent and session; Resume all calls it for each; an error from the start is shown at the entry (Focus 3).
- [ ] Implement, build, commit with gtt.
