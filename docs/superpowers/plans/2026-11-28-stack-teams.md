# Stack Teams Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Use phei's standing teams from the stack: the broker as the user's admin client, a Teams page, a Team field in New session (sessions started with `PHEI_TEAM`), and "Add to team" / "Leave team" in the session rail.

**Architecture:** `scripts/phei-config.py` makes the broker token phei's admin token; the broker forwards `/api/phei/teams…` to phei (`broker/phei.go`); New session lists the chosen agent's teams and passes the team id through the relay (`tmux new-window -e PHEI_TEAM=<id>`); the web UI gets `pages/Teams.jsx` and rail actions.

**Tech Stack:** Python 3 (setup script, relay), Go (broker), React 19 + Vitest (web UI), phei `6f0d4fd` (standing teams API).

**Spec:** `docs/superpowers/specs/2026-11-28-agent-teams-design.md` (phei part done; this is its "Stack" section, with the decisions after the builder check).

## Global Constraints

- phei API (from `6f0d4fd`): `GET /api/teams` → `[{team: {id, name, agents, leaderAgent, pinned, members:[{sessionId, agent, role, worker}]}, peers, tasks, …}]`; `POST /api/teams` `{name, agents, leaderAgent}` → 201; `PATCH /api/teams/{team}`; `DELETE /api/teams/{team}` → 204; `POST /api/teams/{team}/members` `{session_id}`; `DELETE /api/teams/{team}/members/{session}` → 204. Errors `{"error"}` with 403/404/422.
- phei session ids of Claude Code sessions are `cc-<Claude session id>`; the rail knows Claude session ids.
- Team ids match `^t_[0-9a-f]{16}$`; only ids travel in `PHEI_TEAM` (never names).
- Only the broker token is admin (`admin_sha256`); agent tokens stay in `token_sha256`.
- Compose commands need `env -u SONARQUBE_TOKEN -u SENTRY_AUTH_TOKEN`; recreate the broker only with an empty inbox; the relay change needs the agents recreated: that is the user's call, never done by the executor.

## Review Focus

1. phei unreachable or the broker without a token: Teams page and New session still work (no team field / a clear message), nothing blocks starting a session.
2. A team deleted between loading New session and pressing Start: the start fails with a clear message, no session starts in a wrong team.
3. Resume with a team: the resumed session gets `PHEI_TEAM` too (decision 2: the form decides).
4. Rail "Add to team" for a session whose agent is in no team: the action is absent, not an error.
5. A relay that does not know `team` (agents not yet recreated): the session starts without the team, and the UI says the agent must be recreated for teams.

---

### Task 1: The broker token becomes phei's admin token

**Files:** Modify `scripts/phei-config.py`, `tests/test_stack.py` (`PheiChannelsTests` / `PheiTests`).

- [ ] **Step 1: Failing test** `test_broker_token_is_phei_admin`: generated config has `admin_sha256: [sha(PHEI_BROKER_TOKEN)]` under the user and `token_sha256` holds exactly the five agent token hashes.
- [ ] **Step 2: Run** `python3 -m unittest tests.test_stack.PheiTests` — Expected: FAIL.
- [ ] **Step 3: Implement**; update the existing config test's expectation (6 → 5 hashes in `token_sha256`).
- [ ] **Step 4: Run** `python3 -m unittest discover -s tests` — Expected: only the known `test_agent_mounts` fails.

### Task 2: Broker forwards the team API

**Files:** Modify `broker/phei.go`, `broker/main.go`; Test `broker/phei_test.go`.

**Interfaces — Produces:** `GET /api/phei/teams`, `POST /api/phei/teams`, `PATCH /api/phei/teams/{team}`, `DELETE /api/phei/teams/{team}`, `POST /api/phei/teams/{team}/members`, `DELETE /api/phei/teams/{team}/members/{session}` (UI listener, signed in): same body and status as phei; phei off → 503, unreachable → 502 (as `/api/phei/channels`). `func (b *Broker) pheiTeamsOf(agent string) []pheiTeam` (teams listing `agent`) for Task 3.

- [ ] **Step 1: Failing test** `TestPheiTeamsForwarded` (fake phei records method, path, body; answers 201/204/422): each route forwards method, path and body with the broker's token and returns phei's status and body; phei off 503; unreachable 502.
- [ ] **Step 2: Run** `cd broker && go test -count=1 -run TestPheiTeams .` — Expected: FAIL (404).
- [ ] **Step 3: Implement** one forwarding handler (`handlePheiTeams`) for the six routes.
- [ ] **Step 4: Run** `cd broker && go vet ./... && go test -count=1 ./...` — Expected: ok.

### Task 3: New session starts team sessions

**Files:** Modify `broker/a2ui.go` (`NewSessionSurface` gets `teams []pheiTeam`), `broker/main.go` (`handleNewSessionSurface`, `handleStartSession`, `Delivery.Team`), `broker/inbox.go` (`Delivery`), `agents/inbox-relay.py` (`start_session(cwd, prompt, resume="", team="")`); Tests `broker/broker_test.go`, `tests/test_stack.py` (relay).

- [ ] **Step 1: Failing tests**: broker `TestNewSessionTeams`: the form for `?agent=claude-2` has a `team` picker with "No team" plus the teams listing claude-2 (fake phei); starting with `team: ["t_…"]` sends a start delivery with `team`; a team id not in the agent's teams → 400. Relay `test_start_session_sets_phei_team`: with a fake `tmux` on PATH that records its arguments, `start_session(cwd, "", "", "t_0123456789abcdef")` runs `new-window … -e PHEI_TEAM=t_0123456789abcdef …`; a team not matching the id format → error, no tmux call.
- [ ] **Step 2: Run** both — Expected: FAIL.
- [ ] **Step 3: Implement**; the relay reports `features: ["team"]` with its activity, and the broker refuses a team start for a relay without it (409 "recreate the agent for teams").
- [ ] **Step 4: Run** `cd broker && go test -count=1 ./... ; python3 -m unittest discover -s tests` — Expected: ok (except `test_agent_mounts`).

### Task 4: Teams page

**Files:** Create `broker/webui/src/pages/Teams.jsx`, `broker/webui/src/pages/Teams.test.jsx`; Modify `broker/webui/src/App.jsx` (route `#/teams`, nav "Teams", tab title).

- [ ] **Step 1: Failing tests** (mock `@/lib/api`): lists standing teams with agents, chosen leader and live members (agent, role); session-formed teams listed read-only; create (name, agent checkboxes from `/api/activity` agents, leader select) posts `{name, agents, leaderAgent}`; edit sends PATCH with only changed fields; delete asks to confirm then DELETE; phei's 422 message shown at the form; phei unreachable shows the error, not "No teams".
- [ ] **Step 2: Run** `npx vitest run src/pages/Teams.test.jsx` — Expected: FAIL.
- [ ] **Step 3: Implement** following `Channels.jsx` / `MCP.jsx` structure (`Card`, `SidePanel` for the form, `ConfirmDialog`).
- [ ] **Step 4: Run** `npx vitest run` — Expected: all PASS.

### Task 5: Team actions in the session rail

**Files:** Modify `broker/webui/src/components/switcher.jsx` (`SessionRail` props `teams`, `onAddToTeam(session, teamId)`, `onLeaveTeam(session, teamId)`), `broker/webui/src/components/appswitcher.jsx`, `broker/webui/src/pages/Terminal.jsx` (load `/api/phei/teams`, pass actions); Test `broker/webui/src/components/switcher.test.jsx`.

- [ ] **Step 1: Failing tests**: an expanded rail row of a team session shows its team name; "Add to team…" lists only teams that list the session's agent and calls `onAddToTeam(session, id)`; a team session offers "Leave team"; no teams for the agent → no "Add to team…".
- [ ] **Step 2: Run** `npx vitest run src/components/switcher.test.jsx` — Expected: FAIL.
- [ ] **Step 3: Implement**; the callers POST/DELETE through `/api/phei/teams/{id}/members[/cc-<session>]` and reload teams.
- [ ] **Step 4: Run** `npx vitest run && npm run build` — Expected: all PASS, `✓ built`.
- [ ] **Step 5: Commit** (stage the plan's files; check `git status`): `gtt chore -m "Teams in the stack: Teams page, team sessions, rail actions" -t <time>`.

### Task 6: Deploy

- [ ] **Step 1:** `./scripts/phei-config.py`, then recreate `phei` (`--force-recreate`, phei now at `6f0d4fd` with admin tokens: rebuild its image from the checkout first) and, with an empty inbox, the broker.
- [ ] **Step 2:** Tell the user: team sessions need the agents recreated (relay); history is safe on the volumes.
