# Codex agents: design

Date: 2026-12-19. Status: draft for review.

## Intent

Teams in marathon should be able to mix models. Today every agent runs Claude Code,
either against Anthropic or against a local model through the broker's gateway. We add
a second kind of agent, `codex-N`, that runs the OpenAI Codex CLI itself, not OpenAI
models behind Claude Code. It is a full member of the stack: the same MCP servers, phei
teams (join, message, spawn), permission prompts relayed to the user's phone and the web
inbox, and the marathon tools.

Each kind's instructions tell it that the other kind exists and that it can reach it
through phei and the team tools.

## Goals

- `codex-N` containers next to `claude-N`, configured from `.env` like the other kinds.
- The MCP servers in `config/mcp-servers.json` reach Codex agents. That includes phei,
  the bridges, the broker's browser proxy and the stdio `marathon` server.
- Codex sessions join phei teams, receive team messages during a turn, and can be
  spawned by a leader of either kind with `team_spawn`.
- Codex permission prompts reach the user through phei and the web inbox, as Claude's do.
- The web UI lists Codex sessions with title, busy/idle, conversation, token usage and
  cost. Replies, interrupts and ends work as they do for Claude.
- The team prompt on both sides says the other kind can be used through phei and teams.

## Non-goals

- Codex against local models or through the broker's LLM gateway. Codex talks to OpenAI
  directly for now.
- A shared OpenAI API key or an account pool.
- Claude plugins, skills or pstack modes inside Codex.
- Replacing tmux with Codex's app-server protocol.

## Anti-goals

- Codex weakening the stack's security model. It must not get a wider network, extra
  mounts, docker access that bypasses docker-gate, or a bypass of approvals that Claude
  agents don't have.
- Claude agents behaving differently or losing anything. Every Claude path keeps working
  unchanged; the second kind is added beside it, not threaded through it.
- A Codex member that looks like a team member but isn't one: a session that silently
  misses team messages or permission prompts.

## Constraints

- Codex CLI 0.167.x. The hook events used here are `SessionStart`, `UserPromptSubmit`,
  `PreToolUse`, `PermissionRequest`, `PostToolUse`, `Stop`, `PreCompact` and
  `SessionEnd`. Codex's payloads share Claude's common fields (`session_id`,
  `transcript_path`, `cwd`, `hook_event_name`, `tool_name`, `tool_input`,
  `last_assistant_message`) but accept fewer outputs:
  - `PreToolUse` cannot answer "ask".
  - `PermissionRequest` takes only `decision.behavior` allow/deny (+ `message`). It does
    not take `updatedInput` or `updatedPermissions`.
  - `Stop` needs JSON on exit 0. `decision: "block"` plus a `reason` turns the reason
    into the next user prompt.
  - The hook timeout defaults to 600 s. It can be set per hook; the maximum for blocking
    events is not documented.
- There is no `AskUserQuestion` tool. Codex asks through phei's `ask_user` MCP tool.
- There is no busy/idle registry like `~/.claude/sessions/*.json`. State comes from hook
  events.
- System-wide config: `/etc/codex/hooks.json` and `requirements.toml`
  (`allow_managed_hooks_only`). Hooks that aren't managed must be trusted with `/hooks`
  first. Instructions come from `$CODEX_HOME/AGENTS.md` and project `AGENTS.md` files,
  capped at 32 KiB.
- MCP: streamable HTTP with `http_headers`, `env_http_headers`, `bearer_token_env_var`
  and `http_headers_helper`, which is the counterpart of Claude's `headersHelper`.
- Codex documents its transcript format as "not a stable interface". Parsers must
  tolerate unknown records and log, not crash, on schema drift.
- phei is a separate repository (github.com/dateo/phei). It is designed to work with
  any agent program, but it only has a Claude Code hook driver
  (`internal/hooks/claudecode.go`, wired at `internal/cli/cli.go:335`).
- Pin the Codex version in the image (`CODEX_VERSION`), as `CLAUDE_CODE_VERSION` is.

## Approaches

1. **Same hooks as Claude (chosen).** Add a Codex hook driver to phei and teach the
   stack's inbox hook and relay a second agent kind. Codex becomes a full member: phone
   permission prompts, mid-turn team messages, spawning, web inbox, budgets. It is the
   most work, and the only approach that gives the phei and marathon integration asked
   for.
2. **Teams through phei's MCP tools only.** No hooks: Codex runs on auto-approve and
   polls `team_status`. It is quick, but prompts don't reach the user, messages wait
   until Codex looks, and the inbox and budgets don't see it. Rejected as half the ask.
3. **OpenAI models behind Claude Code through the broker gateway.** Rejected: the user
   wants Codex itself in the team.

The user chose approach 1, delivered in two stages.

## Design

### Stage 1: a Codex member of the team

**Image.** Codex goes into the existing agent image as a second CLI
(`npm i -g @openai/codex@${CODEX_VERSION}` in `agents/Dockerfile`), so both kinds share
toolchains, the docker wrapper and helpers. The image also gets:
- `/etc/codex/hooks.json` (managed hooks, see below).
- `/etc/codex/requirements.toml` with `allow_managed_hooks_only = true`, so a repository
  cannot add or override hooks.
- A managed `AGENTS.md`, the Codex counterpart of `agents/managed-CLAUDE.md`. The
  entrypoint links it to `$CODEX_HOME/AGENTS.md`.

**Compose.** An `x-agent`-based `codex-agent-base` template and `CODEX_AGENT_COUNT` in
`.env` (default 0). `scripts/agents-config.py` generates `codex-N` like `claude-N`:
- Same network, mounts, ports scheme with its own offset, and docker-gate settings.
- Own volumes `codex_N_home` → `~` and `codex_N_state` → `~/.codex`.
- `AGENT_ID`, `PHEI_AGENT`, `PHEI_TOKEN`, `BROKER_HOOK_TOKEN`.
- `AGENT_KIND=codex`, which the relay, hooks and entrypoint branch on.

**Auth (user's decision).** Each `codex-N` logs in with its own ChatGPT plan account,
using `codex login` with the device-code flow, into its own volume. This mirrors Claude
subscription logins. The TUI and the web terminal's "login" mode run the device-code
login for Codex agents. `OPENAI_API_KEY` is forbidden in `.env`, as `ANTHROPIC_API_KEY`
is, and documented the same way. Cost shown for Codex is therefore notional (list price
× tokens), like Claude's.

**Approvals (user's decision: match Claude).** A Codex agent asks for every shell command
that isn't on the same managed allow list Claude's manual mode uses
(`agents/managed-settings.json`), whether or not Codex's own sandbox would have let it
run. How it's enforced is the builder's call, in this order of preference:
1. Codex's command rules, pinned system-wide, with "prompt" for anything not
   allowlisted.
2. A managed `PreToolUse` hook that holds unlisted commands and asks through phei and
   the inbox, then returns allow or deny.

The stage-1 spike must show a non-allowlisted command reaching the phone in every
sandbox mode it tries. If Codex's sandbox can't run in the container, the container is
the boundary and the ask-everything rule still holds.

The web UI's permission modes map onto Codex as follows:
- manual → ask as above.
- acceptEdits → file edits (`apply_patch`) allowed, shell asks.
- auto → nearest Codex setting that still asks for docker compose and anything outside
  the workspace.
- plan → read-only sandbox.

**docker compose (my call).** Codex hooks can't answer "ask". `docker compose` and the
evasions `stack-docker-ask-hook` catches get a "prompt" command rule pinned
system-wide, so a repo can't override it. If that can't be pinned, the managed
`PreToolUse` hook asks through phei/inbox as above. If neither works, they are denied.
Codex never runs `docker compose` without a question.

**MCP servers.** The relay's `mcp_sync` gets a Codex writer. It renders the same
`config/mcp-servers.json` list into the `[mcp_servers.*]` tables of
`~/.codex/config.toml`:
- `url` → `url`.
- Static headers → `http_headers`.
- Headers holding `${VAR}` → `env_http_headers`, or `bearer_token_env_var` for
  `Authorization: Bearer ${VAR}`.
- `headersHelper` → `http_headers_helper`.
- stdio → `command`/`args`/`env`.

The `{{agent}}` substitution is kept. Entries Codex can't express (SSE-only servers, if
any) are skipped and reported to `/relay/mcp` as "unsupported", not silently dropped.
Status comes from `codex mcp list` (JSON output if available, else text) and is posted
to `/relay/mcp` as today.

**Hooks.** `/etc/codex/hooks.json` wires the same handlers as `managed-settings.json`:
`stack-inbox-hook` and `phei hook --agent codex` on the events listed under Constraints.
Blocking events (`PermissionRequest`, `Stop`) get the longest timeout Codex accepts.
Testing finds that maximum. Where it is below 55 minutes, the hook answers "no decision"
in time, so Codex falls back to its own prompt in the terminal while the inbox item
stays open. It must never hang or auto-allow.

**phei (separate PR in dateo/phei).** A `hooks.Codex` driver next to
`hooks.ClaudeCode`. It shares the team, ask and news machinery, which we factor out of
`claudecode.go` into a common core, and has its own input parsing and output shapes:
- `SessionStart` joins the team from `PHEI_TEAM`/`PHEI_TASK` and returns
  `additionalContext`.
- `PreToolUse` and `PostToolUse` deliver team news as `additionalContext`.
- `PermissionRequest` asks through phei and answers allow/deny only.
- `Stop` holds for a reply and continues with `decision: "block"` and the reply as
  `reason`.

`phei hook` selects the driver by `--agent codex` (or by detecting the payload) and
returns the right shape. `phei mcp-headers` must identify a Codex process as it does a
Claude one.

**Stack inbox hook.** `agents/inbox-hook.py` detects the agent kind:
- It finds the `codex` process, not `claude`, when walking the ppid chain.
- It sends `X-Agent-Kind: codex`.
- `broker/main.go`'s hook handlers turn Codex permission answers into Codex's output
  shape. Allow-with-rule ("always allow") isn't possible, so the inbox offers only
  allow/deny for Codex prompts.

**marathon tools.** `turn-mcp.py` (stdio) is added to Codex's `config.toml` as well. The
broker captures `report_turn` from PostToolUse by tool name. Codex names MCP tools
differently, so the broker matches either name. If that turns out fragile, `turn-mcp.py`
posts the turn report to the broker itself instead.

**Team prompt.**
- `agents/managed-CLAUDE.md` gets a "Codex members" section beside the local-model
  section (`:151-165`). It says Codex agents are full team members, reachable with
  `team_task`, `team_message` and `team_spawn`. They have no Claude skills, plugins or
  pstack modes, so tasks for them must be self-contained.
- The managed `AGENTS.md` mirrors it: Claude agents are teammates reached the same way.
  It also tells Codex to use phei's `notify_*` and `ask_user` and to end turns with
  `report_turn`, as `managed-CLAUDE.md` tells Claude.

**Launch for stage 1.** The relay's `start_session` gets a Codex branch:
- Runs `codex [resume <id>] [-m model] [--add-dir …] -- "$prompt"; exec bash -l` in the
  `code` tmux session, with `PHEI_TEAM`/`PHEI_TASK` in the environment.
- A Codex flag whitelist replaces `start_flags`; nothing bypasses approvals or the
  sandbox beyond what the policy below sets.
- Approval and sandbox settings follow "Approvals" above.
- Replies keep using tmux bracketed paste; `codex queue` is the fallback if paste proves
  unreliable.

**Stage 1 ships usable on its own (my call).** With `CODEX_AGENT_COUNT>0` after stage 1:
- The relay finds `codex` processes and Codex sessions, so replies, interrupts and ends
  work.
- Spawned sessions are linked and cleaned up.
- The busy/idle state from hooks (stage 2 section) moves into stage 1.
- `spawntier.go` gives Codex agents Codex model names.
- `teamflow.go` skips the `/pstack:` and `/goal` wrappers.
- `spawnhold.go` skips the Anthropic plan check.

Stage 2 keeps the web conversation view, usage/cost, budgets, rename and identity.

**phei compatibility (my call).**
- The stack hands Codex hook events to phei only when the installed phei has the Codex
  driver. It detects this with a feature probe, like the existing secret_env "auto"
  check.
- Otherwise `stack-inbox-hook` answers Codex permission prompts from the web inbox
  itself, so no prompt is lost.
- The phei PR lands first, and the stack PR merges after it.

### Stage 2: full stack parity

**Runtime adapter in the relay.** `agents/inbox-relay.py` gets a small per-kind
interface. The Claude implementation is today's code moved, not changed. The interface
covers:
- `launch_cmd`, `resume_ok`.
- `transcript_path`, `scan_transcript`, `conversation`, `scan_usage`.
- `status_of`.
- `identity`, `plan_limits`.
- `trust_project`.
- `mcp_sync`.

**Busy/idle for Codex.** Built from hook events, not from a registry file:
- `UserPromptSubmit` → busy.
- `PermissionRequest` → waiting.
- `PostToolUse` → busy.
- `Stop` → idle.
- `SessionEnd` → gone.

The inbox hook appends these to a per-agent state file (`~/.codex/stack-state.json`).
The relay's `collect_activity` reads that file, plus a process check, for Codex
sessions.

**Transcripts.** A tolerant reader for Codex rollouts (`transcript_path` from the hook
payload, with the path recorded at `SessionStart`):
- Title from the first prompt.
- Conversation entries and tool steps.
- Token usage, and compactions from `PreCompact`.
- Failed shell commands, for budgets.

Rename is stored in the relay's own `stack-live.json`, not appended to the rollout.

**Broker.**
- `agentlook.go` gets an icon per kind.
- `usage.go` gets an OpenAI price table for Codex models.
- `spawntier.go` maps small/default/large to Codex models and reasoning effort.
- `spawnhold.go` skips the Anthropic plan-window check for Codex agents. An OpenAI
  equivalent is out of scope.
- `teamflow.go` skips the `/pstack:` and `/goal` first-prompt wrappers for Codex.
- `spawn.go` lets `team_spawn` target either kind.
- Project trust for spawned worktrees is pre-seeded in `config.toml` (`projects.<path>`)
  instead of `~/.claude.json`.

**Identity.** `claude-identity.py` grows a Codex branch reading `~/.codex/auth.json` for
the account label in the tmux bar and the web UI.

**Docs.**
- `docs/intended-use.md` and `docs/index.md` drop "Codex does not run as an agent".
- `docs/architecture/agent-relay.md` and `session-inbox.md` describe the two kinds.
- A how-to "Run Codex agents" is added.
- `docs/log.md` gets an entry.

## Testing

- Unit tests:
  - The Codex hook output shapes, in phei and in the broker's hook handlers.
  - The MCP list → `config.toml` renderer, every entry type of
    `config/mcp-servers.default.json`.
  - The Codex transcript reader against a recorded rollout fixture.
  - The hook-event state machine.
- `tests/` compose tests:
  - `codex-N` services are generated with the right volumes, env and network.
  - With `CODEX_AGENT_COUNT=0` the generated compose is unchanged.
- End-to-end, manual, recorded in the PR:
  - A mixed team. A Claude leader spawns a Codex worker; the worker asks permission (the
    phone prompt is answered); the worker messages the leader mid-turn; the leader
    replies; the worker finishes and is ended.
  - Then the same with a Codex leader.

## Left to the builder

- The sandbox mode that works in the container, and which ask mechanism enforces
  "Approvals" (stage-1 spike).
- The longest blocking-hook timeout Codex honours, and what Codex does on hook timeout.
- How Codex names MCP tools in hook payloads, for the `report_turn` capture.
- `codex mcp list` output format.
- The exact rollout record schema (fixture first, then parser).
- How to factor `claudecode.go` in phei; the driver behaviour above is the contract.
