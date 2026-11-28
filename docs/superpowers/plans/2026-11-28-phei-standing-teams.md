# phei Standing Teams Implementation Plan (upstream)

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** phei gets standing teams (agents + chosen leader agent), a user-only team API, joins limited to member agents, sessions leaving on end, and user overrides that survive `/clear`.

**Architecture:** All in phei (`~/src/gitlab.autonubil.net/czeumer/phei`, module `github.com/dateo/phei`, branch from `main` at `87c269a`): config gets per-user admin token hashes; `internal/teams` gets the standing-team model and rules; `internal/hooks` reports the Claude process and leaves on session end; `internal/web/teams.go` gets the admin API.

**Tech Stack:** Go 1.27, phei's bbolt store, `net/http`; tests in the packages' existing style (`setup`/`fixture` in hooks, `start`/`connect`/`api` in web).

**Spec:** `/home/czeumer/claude-compose-stack-v3/docs/superpowers/specs/2026-11-28-agent-teams-design.md` (its "Decisions after the builder check" override earlier parts).

## Global Constraints

- Team names: `^[A-Za-z0-9._-]{1,64}$`, unique among the user's teams (create and rename refuse a taken name).
- `$PHEI_TEAM` value: a team id (`t_…`) or a name. An id that matches no team is refused; a name that matches no team keeps today's behaviour (creates a session-formed team).
- A standing team (`len(Agents) > 0`) is never deleted by members leaving; only by `DELETE`.
- Standing-team join rule: the session's agent is in `Agents`, or the session is a worker named `<name>` and `Agents` holds `worker:<name>`.
- Admin = a request with a bearer token whose hash is in the user's `admin_sha256`, or a logged-in browser session (cookie). Mutating team endpoints require admin; `GET /api/teams` does not.
- Overrides are keyed by `host:pid` of the Claude process (the hook's parent process); cleared on `SessionEnd` with `reason` other than `clear`. Kept in memory (a phei restart forgets them).
- Every user change is told to the affected members with a `from_human` message.
- Commit with `gtt chore` on a feature branch, push, MR to `main` (the user's workflow for phei).

## Review Focus

1. `/clear` in a session the user took out of its team: the new session does not rejoin (override applies), while a `/clear` in an untouched team session rejoins as before.
2. Renaming a standing team while sessions are started with its id: later joins still land in the same team.
3. The pinned leader agent's session ends and another member is elected; the leader agent starts a new team session: it takes the lead back.
4. An agent token calling a mutating team endpoint gets 403, the broker's admin token and a browser login succeed.
5. Deleting a standing team with members and open tasks: members are told, tasks return as when a member leaves, `$PHEI_TEAM=<old id>` later is refused.

---

### Task 1: Admin tokens

**Files:** Modify `internal/config/config.go` (`User.AdminSHA256 []string yaml:"admin_sha256"`), `internal/web/server.go` (`userByToken` accepts admin hashes too; new `func (s *Server) isAdmin(r *http.Request) bool`; new wrapper `func (s *Server) admin(h func(http.ResponseWriter, *http.Request, string)) http.HandlerFunc` → 403 `{"error":"only the user may change teams"}`); Test `internal/web/admin_test.go`.

- [ ] **Step 1: Write the failing tests** `TestAdminToken`: config user with `token_sha256: [sha(agent)]`, `admin_sha256: [sha(broker)]`; `isAdmin` true for the broker token and for a logged-in cookie, false for the agent token and no auth; the broker token alone authenticates (`GET /api/me` 200); `POST /api/teams/{team}/leader` with the agent token → 403 (the existing route becomes admin-only).
- [ ] **Step 2: Run** `go test -count=1 -run TestAdminToken ./internal/web/` — Expected: FAIL (field/func undefined).
- [ ] **Step 3: Implement**; wrap `setLeader` with `admin`. Document `admin_sha256` in `phei.example.yaml` and README's config section.
- [ ] **Step 4: Run** `go vet ./... && go test -count=1 ./...` — Expected: all ok (adjust existing leader tests to use an admin token).

### Task 2: Standing teams in the model

**Files:** Modify `internal/teams/teams.go`; Test `internal/teams/standing_test.go`.

**Interfaces — Produces:** `Team.Agents []string json:"agents,omitempty"`, `Team.LeaderAgent string json:"leaderAgent,omitempty"`, `func (t Team) Standing() bool`; `func (m *Manager) CreateStanding(principal, name string, agents []string, leaderAgent string) (Team, error)`; `func (m *Manager) Update(principal, team string, name *string, agents *[]string, leaderAgent *string) (Team, error)`; `func (m *Manager) Delete(principal, team string) error`; `func (m *Manager) AddSession(principal, team, sid string) (Team, error)`; `func (m *Manager) RemoveSession(principal, team, sid string) error`. Errors wrap `ErrInvalid` / `ErrNotFound` / `ErrForbidden`.

- [ ] **Step 1: Write the failing tests**: `TestStandingTeamSurvivesItsLastSession`; `TestStandingTeamSurvivesRestart` (new Manager on the same store); `TestJoinOnlyForMemberAgents` (agent not in `Agents` → `ErrForbidden`; `worker:<name>` admits that worker); `TestJoinByIdAfterRename`; `TestJoinMissingIdRefusedNameCreates`; `TestNamesUnique`; `TestLeaderAgentTakesTheLead` (leader agent's session joins → pinned leader; it leaves → elected other member; leader agent's new session → pinned again); `TestRemovingAnAgentTakesItsSessionsOut` (told); `TestDeleteTellsMembersAndReturnsTasks`.
- [ ] **Step 2: Run** `go test -count=1 -run 'Standing|JoinOnly|JoinBy|JoinMissing|NamesUnique|LeaderAgent|RemovingAnAgent|DeleteTells' ./internal/teams/` — Expected: FAIL.
- [ ] **Step 3: Implement**: `Leave` skips deletion for standing teams; `Join` applies the join rule, id/name resolution (standing team preferred for names), and the leader-agent pin; the new functions; persistence through the existing `saveTeam`.
- [ ] **Step 4: Run** `go test -count=1 ./internal/teams/` — Expected: ok.

### Task 3: Sessions leave on end; overrides survive `/clear`

**Files:** Modify `internal/cli/hook.go` (`withLocal` adds `"proc": "<host>:<ppid>"`), `internal/hooks/claudecode.go` (`local.Proc`, `input.Reason`; SessionEnd → `teams.SessionEnded(sid, proc, reason)`; `sessionStart` asks `teams.OverrideFor(proc)` before `$PHEI_TEAM`), `internal/teams/teams.go` (`SessionEnded`, `OverrideFor(proc) (team string, ok bool)`, overrides recorded by `AddSession`/`RemoveSession` for the session's proc, which `Report`/`observe` learn); Test `internal/hooks/claudecode_test.go`, `internal/cli/hook_test.go`.

- [ ] **Step 1: Write the failing tests**: `TestHookSendsProc` (cli: body has `"proc":"<host>:<ppid>"`); hooks: `TestEndedSessionLeavesItsTeam`; `TestClearKeepsTheUsersChoice` (session started with `$PHEI_TEAM`=t, user removes it, SessionEnd reason `clear`, new session id same proc with `$PHEI_TEAM`=t → not in t); `TestClearInAnUntouchedSessionRejoins`; `TestOverrideEndsWithTheProcess` (SessionEnd reason `logout` clears it; a later process rejoins by env).
- [ ] **Step 2: Run** `go test -count=1 -run 'Proc|Ended|Clear|Override' ./internal/hooks/ ./internal/cli/` — Expected: FAIL.
- [ ] **Step 3: Implement** as listed in Files.
- [ ] **Step 4: Run** `go test -count=1 ./...` — Expected: ok.

### Task 4: User team API

**Files:** Modify `internal/web/teams.go` (routes and handlers), `internal/web/server.go` if routing helpers are needed; Test `internal/web/teams_test.go`.

**Interfaces — Produces (all JSON, errors `{"error": "…"}`):** `GET /api/teams` → array of `{team: Team (with agents, leaderAgent, pinned), standing, leader, members:[{sessionId, agent, role, state}], tasksOpen}`; `POST /api/teams` `{name, agents, leaderAgent}` → 201 Team (admin); `PATCH /api/teams/{team}` `{name?, agents?, leaderAgent?}` → Team (admin); `DELETE /api/teams/{team}` → 204 (admin); `POST /api/teams/{team}/members` `{session_id}` → Team (admin); `DELETE /api/teams/{team}/members/{session}` → 204 (admin). Status codes: 400 invalid, 403 not admin / join rule, 404 unknown team or session, 409 name taken.

- [ ] **Step 1: Write the failing tests** (`start`/`api` helpers, an admin token in the test config): create → list shows it standing with no members; agent token create → 403; rename to a taken name → 409; add a running session of a member agent → member; add a session of a non-member agent → 403; remove → gone; delete → 204 and list empty; a `connect`ed agent's `$PHEI_TEAM` join (through the hook endpoint) of the created id lands in the team.
- [ ] **Step 2: Run** `go test -count=1 -run TestTeamAPI ./internal/web/` — Expected: FAIL (404s).
- [ ] **Step 3: Implement** the handlers on the Task 2 functions.
- [ ] **Step 4: Run** `go vet ./... && go test -count=1 ./...` — Expected: all ok. Update `docs/agent-teams.md` (standing teams, user API, admin tokens, overrides) and `phei.example.yaml`.
- [ ] **Step 5: Commit, push, MR** (`gtt chore`, MR to `main` via push options, auto-merge as the user wants for phei).
