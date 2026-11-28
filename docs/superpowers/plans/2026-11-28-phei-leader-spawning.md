# phei Leader Spawning Implementation Plan (upstream)

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:executing-plans. Steps use checkbox (`- [ ]`) syntax.

**Goal:** A team leader starts interactive sessions on the team's agents (`team_spawn`), asked first or freely per team with a limit; phei asks the stack's spawner to start them.

**Architecture:** In phei (`~/src/gitlab.autonubil.net/czeumer/phei`, branch `feat/leader-spawning` from `6f0d4fd`): `Team.Spawn` settings; `internal/teams/spawn.go` (policy, limit, approval, spawner call, task lifecycle); `internal/config` `spawner`; MCP tool in `internal/mcpserver/teams.go`; hook changes in `internal/hooks/claudecode.go`.

**Spec:** `/home/czeumer/claude-compose-stack-v3/docs/superpowers/specs/2026-11-28-leader-spawning-design.md` ("Decisions after the builder check" override).

## Global Constraints

- `Team.Spawn{Mode: "ask"|"free" (default "ask"), Max int (default 3)}`, json `spawn`; set by `PATCH /api/teams/{team}` `{spawn}` (admin).
- Config `spawner: {url, token_env}`; POST `{agent, team, task, prompt, root}` with `Authorization: Bearer <token>`; 2xx = started.
- Task fields added: `SpawnAgent string json:"spawnAgent,omitempty"`, `Root string json:"root,omitempty"`; statuses added: `TaskApproval = "approval"` (waiting for the user), `TaskSpawning = "spawning"` (started, not yet taken).
- Limit counts the team's tasks with `SpawnAgent != ""` and status in {approval, spawning, assigned}.
- Approval: a confirm question asked under a phei system session `phei-spawn-<team id>` (agent `phei`), never held for a leader; timeout 24 h.
- `$PHEI_TASK` sessions are not headless (only `$PHEI_WORKER` is); they join their team; leader-agent pinning ignores them.
- Task end: `team_task complete` as today; usage limit → failed to the leader with the reason; SessionEnd with reason `clear` keeps the task for the next session with the same `$PHEI_TASK`; other SessionEnd / session close → failed "the session ended without a result"; a session starting with `$PHEI_TASK` of a task in `assigned` whose assignee is gone takes it over (resume).
- After a phei restart, tasks in `approval` become failed ("phei restarted while the approval was open"), result to the leader.

## Review Focus

1. The leader answering its own approval through `team_question`: refused.
2. A non-leader calling `team_spawn`, or a target agent not in the team: refused, nothing created.
3. Max reached by pending approvals: a further spawn is refused even though nothing runs yet.
4. A spawned session on the leader's own agent does not take the lead.
5. Spawner down: the task fails with the error, the leader is told, the place is free again.

### Task 1: Settings, config, model

- [ ] Tests (`internal/teams/spawn_test.go`): defaults ask/3; `Update(... spawn)` sets them (admin path in web test); config parses `spawner`.
- [ ] Implement `Team.Spawn`, `Update` gains a `spawn *SpawnPolicy` parameter (callers updated), config `Spawner{URL, TokenEnv}`.

### Task 2: `Spawn` in the manager

- [ ] Tests: leader-only; agent in team; limit incl. approvals; ask → question under `phei-spawn-<team>`, yes → spawner called with prompt + root (fake spawner func), task `spawning`; no → failed + leader told; free → spawner at once; spawner error → failed + told; leader without git root refused; Focus 1 (leaderOf refuses).
- [ ] Implement `func (m *Manager) Spawn(principal, sid, agent, title, instructions string) (Task, error)` with an injectable `m.spawner func(ctx, SpawnRequest) error` (set from config in serve).

### Task 3: Hooks and lifecycle

- [ ] Tests (`internal/hooks`): `$PHEI_TASK` session joins its team and takes the task, is not headless (a permission prompt in phei mode waits for the user); Focus 4; usage limit fails the task to the leader; `/clear` keeps it for the next session; SessionEnd logout fails it; a new session with the same `$PHEI_TASK` while the assignee is gone takes it over.
- [ ] Implement.

### Task 4: MCP tool, API, docs

- [ ] Tests (`internal/web`): MCP `team_spawn` end to end with a fake spawner (httptest) and an admin answering the approval through `/api/questions/{id}/answer`; `PATCH spawn` admin-only.
- [ ] Implement `team_spawn` (MCP), wire the spawner in `phei serve`, docs (`docs/agent-teams.md`), example config.
- [ ] Commit (gtt), MR, final review, fixes, merge.
