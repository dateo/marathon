# Codex agents, plan 1 of 3: phei's Codex hook driver

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** phei accepts Codex CLI hook events and answers them in Codex's output
shapes, so a Codex session joins teams, gets team news mid-turn, relays its
permission prompts and is continued from the phone, exactly as a Claude Code
session is.

**Architecture:** The existing `hooks.ClaudeCode` handler keeps all team, ask
and news logic. A small `dialect` value carries what differs between the agents:
the label, session-ID prefix, default agent name and how a finished turn is
continued. `NewCodex` returns the same handler type with the Codex dialect. It
is served at `POST /api/hooks/codex`, and `phei hook --agent codex` forwards
there.

**Tech Stack:** Go (phei module `github.com/dateo/phei`), cobra, net/http.

**Spec:** `notes/superpowers/specs/2026-12-19-codex-agents-design.md` in the stack
repo (/home/czeumer/claude-compose-stack-v3). All paths below are in the phei
repo: /home/czeumer/src/github.com/dateo/phei.

## Global Constraints

- The Claude Code behaviour must not change. Every existing test in
  `internal/hooks`, `internal/web` and `internal/cli` passes unchanged.
- Codex `PermissionRequest` output is `hookSpecificOutput.decision.behavior`
  `allow` or `deny` (+ `message`) only. It never carries `updatedInput`,
  `updatedPermissions` or `interrupt`.
- A Codex `Stop` continuation is `{"decision":"block","reason":<text>}`. An empty
  answer is "no output".
- Codex `PreToolUse` deny and additional context use the same
  `hookSpecificOutput` keys as Claude (`permissionDecision: "deny"` +
  `permissionDecisionReason`; `additionalContext`).
- Codex has no `AskUserQuestion` and no `StopFailure`.
- Work on branch `feat/codex-hooks` from `origin/main`. This is a GitHub
  project: commit with plain `git`, never `gtt`, and add no AI attribution lines.

## Review Focus

1. **A Claude session and a Codex session with the same `session_id` string.**
   They must stay separate sessions in phei, through the different prefixes
   `cc-` and `cx-`. Test: `TestCodexAndClaudeSessionsApart` (Task 1).
2. **A human reply while a Codex turn is stopping.** It must come back as a
   `block` continuation, not as `additionalContext`, which Codex would drop on
   Stop. Test: `TestCodexStopContinuesWithBlock` (Task 1).
3. **An `--agent` value phei doesn't know.** `phei hook` prints nothing and exits
   0, never failing the agent's hook. Test: `TestHookUnknownAgent` (Task 3).
4. **A permission answer from the phone for Codex.** The output must not include
   keys Codex fails closed on. Test: `TestCodexPermissionShapes` (Task 1).
5. **A server without the Codex endpoint**, i.e. an older phei server with a newer
   CLI. `phei hook --agent codex` gets 404 and prints nothing. Covered by the
   error path in Task 3's test, `TestHookCodexEndpointMissing`.

---

### Task 1: Codex dialect in the hook handler

**Files:**
- Create: `internal/hooks/dialect.go`
- Modify: `internal/hooks/claudecode.go` (struct, `NewClaudeCode`,
  `input.agent`, `Handle`, `promptSubmit`, `permission`, `goOn`)
- Test: `internal/hooks/codex_test.go`

**Interfaces:**
- Produces:
  - `func NewCodex(b *broker.Broker, set *settings.Manager, log *slog.Logger) *ClaudeCode`
  - unexported `type dialect struct { label, sidPrefix, agent string; continueTurn func(text string) map[string]any }`
  - `var claudeDialect, codexDialect dialect`
  - field `ClaudeCode.d dialect`

- [ ] **Step 1: Write the failing tests** in `internal/hooks/codex_test.go`. Use
  the helpers `claudecode_test.go` already uses to build a broker, post events and
  answer questions; read them first.
  - `TestCodexTurnIsARun`: `UserPromptSubmit` then `Stop` (mode not phei) opens
    one run titled `"<project>: <prompt>"` whose description starts
    `"Codex in "`, and ends it with status success.
  - `TestCodexMessagesArriveAsContext`: a human message queued during a turn
    comes back on the next `PreToolUse` as
    `hookSpecificOutput.additionalContext` containing the message text.
  - `TestCodexPermissionShapes`: mode phei, a `PermissionRequest` for
    `tool_name: "Bash"` answered "true" gives exactly
    `{"hookSpecificOutput":{"hookEventName":"PermissionRequest","decision":{"behavior":"allow"}}}`.
    Answered "false", `decision` is `{"behavior":"deny","message":...}`. The prompt
    text starts with `"Codex wants to "`.
  - `TestCodexStopContinuesWithBlock`: mode phei, a human reply arrives while
    `Stop` waits. The output is `{"decision":"block","reason":<text>}`, where
    `<text>` contains the reply, and it has no `hookSpecificOutput` key.
  - `TestCodexAndClaudeSessionsApart`: the same `session_id` posted to a
    `NewClaudeCode` and a `NewCodex` handler sharing one broker opens two broker
    sessions, `cc-<id>` and `cx-<id>`.
  - `TestCodexDefaultAgentName`: without `phei.agent`, the session's agent is
    `"codex"`.
  - `TestCodexJoinsTeamFromEnv`: `SessionStart` with `phei.team` set joins the
    team and returns `additionalContext` naming the team, like the Claude test
    `TestHooksInATeam`.

- [ ] **Step 2: Run them to make sure they fail**

  Run: `go test ./internal/hooks/ -run Codex -v`
  Expected: FAIL to compile (`undefined: NewCodex`).

- [ ] **Step 3: Implement the dialect**
  - In `dialect.go`:
    - `claudeDialect` = label `"Claude Code"`, prefix `"cc-"`, agent
      `"claude-code"`, continueTurn `withContext("Stop", text)`.
    - `codexDialect` = label `"Codex"`, prefix `"cx-"`, agent `"codex"`,
      continueTurn `map[string]any{"decision": "block", "reason": text}`.
  - `NewClaudeCode` sets `d: claudeDialect`.
  - `NewCodex` is the same constructor with `codexDialect`.
  - Replace the literals at:
    - `Handle` (`"cc-"`).
    - `input.agent` (`"claude-code"`; make it take the dialect's default).
    - `promptSubmit` (`"Claude Code in "`).
    - `permission` (`"Claude Code wants to "`).
    - `goOn` (`withContext("Stop", ...)` → `h.d.continueTurn(...)`).

- [ ] **Step 4: Run the hooks package tests**

  Run: `go test ./internal/hooks/ -v`
  Expected: PASS, including all existing Claude tests.

- [ ] **Step 5: Commit**

```bash
git add internal/hooks/dialect.go internal/hooks/claudecode.go internal/hooks/codex_test.go
git commit -m "hooks: Codex dialect of the agent hook handler"
```

### Task 2: Serve Codex hooks

**Files:**
- Modify: `internal/web/server.go:54,86-87,115,326-350`, `internal/cli/cli.go:335`
- Test: `internal/web/codexhook_test.go`

**Interfaces:**
- Consumes: `hooks.NewCodex` (Task 1).
- Produces:
  - `func (s *Server) SetCodexHooks(h *hooks.ClaudeCode)`
  - route `POST /api/hooks/codex`, the same auth, `?wait` and status codes as
    `/api/hooks/claude-code`

- [ ] **Step 1: Write the failing test** `TestCodexHookEndpoint`.
  - With `SetCodexHooks` wired, a POST of a `UserPromptSubmit` body returns 200
    and JSON with `hookSpecificOutput.additionalContext`.
  - Without it, the endpoint returns 501 `"hooks are not available on this server"`.
  - Model it on the existing claude-code hook test in `internal/web`.
- [ ] **Step 2: Run it to make sure it fails**

  Run: `go test ./internal/web/ -run CodexHook -v`
  Expected: FAIL (404 or undefined `SetCodexHooks`).
- [ ] **Step 3: Implement**
  - Add a `cxHooks` field.
  - Have `claudeCodeHook`'s body take the handler as a parameter, so both routes
    share it.
  - In `cli.go`, build `cx := hooks.NewCodex(b, set, log)`, give it the same
    teams manager as `cc`, and call `SetCodexHooks(cx)`.
- [ ] **Step 4: Run the web and cli tests**

  Run: `go test ./internal/web/ ./internal/cli/`
  Expected: PASS.
- [ ] **Step 5: Commit** with `git commit -m "web: serve Codex hook events at /api/hooks/codex"`.

### Task 3: `phei hook --agent codex`, and docs

**Files:**
- Modify: `internal/cli/hook.go:25-55,103-121`, `docs/agent-teams.md`
- Create: `examples/codex-hooks.json`
- Test: `internal/cli/hook_test.go` (create it if it doesn't exist)

**Interfaces:**
- Produces: the flag `--agent` on `phei hook`, values `claude-code` (default) and
  `codex`. The stack probes for it by looking for the string `--agent` in the
  output of `phei hook --help`, so the flag name and that help line are a
  contract.

- [ ] **Step 1: Write the failing tests** against an `httptest.Server`.
  - `TestHookAgentCodexPostsToCodexEndpoint`: `runHook` with agent `codex` posts
    to `/api/hooks/codex`.
  - `TestHookDefaultAgentPostsToClaudeEndpoint`: the default still posts to
    `/api/hooks/claude-code`.
  - `TestHookUnknownAgent`: `--agent foo` makes the command print nothing, exit
    nil, and write `phei hook: unknown agent "foo"` to stderr.
  - `TestHookCodexEndpointMissing`: a 404 from the server gives no stdout and a
    nil error from the command.
- [ ] **Step 2: Run them to make sure they fail**

  Run: `go test ./internal/cli/ -run Hook -v`
  Expected: FAIL.
- [ ] **Step 3: Implement**
  - Add an `agent string` parameter to `runHook` and map it to the endpoint
    path: `claude-code` → `/api/hooks/claude-code`, `codex` → `/api/hooks/codex`.
  - Update the command's Short and Long text to say it serves Claude Code and
    Codex.
- [ ] **Step 4: Add the docs**
  - `examples/codex-hooks.json` wires `exec phei hook --agent codex` on these
    events, with `--wait 55m` and timeout 3600 on the last two:
    - SessionStart, UserPromptSubmit, PreToolUse `*`, PostToolUse `*`,
      PreCompact `auto`, SessionEnd (timeout 3).
    - PermissionRequest `*`, Stop.
  - Add a "Codex" section to `docs/agent-teams.md` that names the example, and
    note that Codex asks through the `ask_user` MCP tool because it has no
    question tool of its own.
- [ ] **Step 5: Run the whole suite**

  Run: `go test ./... && go vet ./...`
  Expected: PASS.
- [ ] **Step 6: Commit and open the PR**

```bash
git add internal/cli/hook.go internal/cli/hook_test.go docs/agent-teams.md examples/codex-hooks.json
git commit -m "cli: phei hook --agent codex"
git push -u origin feat/codex-hooks
```

  Open the PR against `dateo/phei` main. Use the `gh` token from the stack
  `.env` (`GITHUB_PERSONAL_ACCESS_TOKEN`). The stack plan (plan 2) merges only
  after this PR has landed.
