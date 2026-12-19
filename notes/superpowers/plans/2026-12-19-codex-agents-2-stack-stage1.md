# Codex agents, plan 2 of 3: stack stage 1 (a Codex member of the team)

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** `codex-N` agents run the Codex CLI with the stack's MCP servers, join
phei teams, relay permission prompts, ask for every shell command outside the
managed allow list, and can be started, replied to, interrupted, ended and spawned
from the web UI and by team leaders.

**Architecture:**
- **Image and compose.** Codex goes into the existing agent image. A
  `codex-agent-base` template sets `AGENT_KIND=codex`, and
  `scripts/agents-config.py` generates `codex-N` services.
- **The relay.** Codex-specific code lives in a new module,
  `agents/codex_kind.py`: MCP-to-`config.toml` rendering, the argv test and the
  launch flags. `agents/inbox-relay.py` calls it when `AGENT_KIND=codex`.
- **Busy/idle.** `stack-inbox-hook` keeps a per-process session registry under
  `~/.codex/stack-sessions/` with the same schema as Claude's
  `~/.claude/sessions/*.json`, so the relay's existing registry logic serves both
  kinds.
- **Approvals.** A managed `PreToolUse` gate, `stack-codex-gate`, enforces the
  ask-for-shell rule. When a command needs asking, it routes a synthetic
  `PermissionRequest` through phei or the inbox and fails closed.

**Tech Stack:** Python 3 (stdlib, `tomllib` for tests), Go (broker, tui), Docker
Compose, Codex CLI 0.167.1.

**Spec:** `notes/superpowers/specs/2026-12-19-codex-agents-design.md`

## Global Constraints

- **Pin the Codex version.** `ARG CODEX_VERSION=0.167.1` in `agents/Dockerfile`.
- **Claude agents behave exactly as before.** `AGENT_KIND` unset means `claude`.
  With `CODEX_AGENT_COUNT=0` (the default) the generated `compose.agents.yaml` is
  byte-identical to today's. The whole existing test suite passes (`make test`, or
  `python3 -m pytest tests` and `go test ./...` in `broker/` and `tui/`).
- **No approval bypass.** No Codex launch ever passes
  `--dangerously-bypass-approvals-and-sandbox`, `--dangerously-bypass-hook-trust`,
  `--approve-for-me` or `-a never`.
- **Shell asks.** A Codex agent asks for every shell command outside the managed
  allow list. `docker compose` and the evasions `needs_ask()` in
  `agents/docker-ask-hook.py` detects ask in every permission mode.
- **The gate fails closed.** No answer, or an unreachable inbox and phei, means
  deny.
- **No API keys.** `OPENAI_API_KEY` is never set for agents. Login is
  `codex login --device-auth` per agent into its own `~/.codex` volume.
- **phei first.** Codex events go to phei only if the installed phei has the Codex
  driver (plan 1): `phei hook --help` mentions `--agent`. Otherwise the stack
  inbox answers.
- **Commits.** Branch `feat/codex-agents` (the spec's commit is already on it).
  This is a GitHub project: plain `git commit`, never `gtt`, no AI attribution
  lines. `gh` takes its token from the stack `.env`
  (`GITHUB_PERSONAL_ACCESS_TOKEN`).
- **Merge order.** The stack PR merges after the phei PR from plan 1.

## Review Focus

1. **A stale registry entry after a container restart reuses a pid.** The relay
   must ignore entries whose `procStart` doesn't match the live process, as it
   does for Claude. Test: `test_codex_registry_ignores_reused_pid` (Task 5).
2. **The human doesn't answer a gated command within the hook timeout.** The gate
   denies and never allows. Test: `test_gate_fails_closed_without_answer`
   (Task 4).
3. **An old phei without `--agent`.** Prompts go to the stack inbox, not to a
   phei that drops them. Test: `test_old_phei_leaves_prompts_to_the_inbox`
   (Task 4).
4. **Someone edits `~/.codex/config.toml` by hand.** The next MCP sync must not
   lose settings kept in `~/.codex/config.user.toml`, and the write is atomic.
   Test: `test_user_config_is_kept_across_syncs` (Task 3).
5. **A command chained after a read-only one** (`ls && rm -rf x`,
   `cat a > b`, `$(…)`). It must ask, not pass as read-only. Test:
   `test_chains_and_redirects_ask` (Task 4).

---

### Task 1: Spike — pin down Codex's behaviour in our container

This task produces facts and fixtures, not product code. Later tasks name the
constants these findings set.

**Files:**
- Create: `notes/superpowers/specs/2026-12-19-codex-spike-findings.md`
- Create: `tests/fixtures/codex/` containing `hook-<Event>.json` for each event,
  `mcp-list.txt`, and `rollout.jsonl` (secrets scrubbed)

- [ ] **Step 1: Build a throwaway image.** Add
  `RUN npm install -g "@openai/codex@0.167.1"` to `agents/Dockerfile` and
  run it as `claude-1`'s image with an extra container (`docker compose run`), or
  locally. Don't commit the Dockerfile change in this task.
- [ ] **Step 2: Record each answer in the findings file**, with the command used
  and its output:
  1. **Which file makes hooks run without the `/hooks` trust prompt?** Candidates
     are `/etc/codex/hooks.json`, or `[hooks]` in `/etc/codex/requirements.toml`
     plus `allow_managed_hooks_only = true`. → constant `CODEX_HOOKS_FILE`.
  2. **What does Codex do when a blocking hook passes its timeout, and is
     `timeout = 3600` honoured** for `PreToolUse`, `PermissionRequest` and `Stop`?
     → constant `CODEX_BLOCKING_TIMEOUT`.
  3. **The process tree.** What `/proc/<pid>/cmdline` the interactive `codex`
     process has (native binary vs node wrapper), and whether hooks run as its
     direct children or through `sh -c`.
  4. **Tool names in hook payloads** for shell commands, patches and MCP tools
     (e.g. `mcp__marathon__report_turn` or something else). → constants
     `SHELL_TOOLS`, `EDIT_TOOLS`, `MCP_TOOL_RE`.
  5. **The rollout path pattern** under `~/.codex/sessions`.
  6. **Sandbox modes.** Which `sandbox_mode` (`workspace-write` or
     `danger-full-access`) runs a command inside our container under the default
     Docker seccomp profile. → constant `SANDBOX_MODE`.
  7. **The output of `codex mcp list`**, and whether a JSON flag exists.
  8. **Launch syntax.** Whether `codex resume <id> -- "<prompt>"` and
     `codex -m X --add-dir D -- "<prompt>"` parse.
  9. **The TUI in tmux.** Bracketed paste followed by Enter submits a prompt, and
     Escape interrupts a running turn.
  10. **`http_headers_helper`.** Whether it takes a string command or an argv
      array, and whether `phei mcp-headers` run from it sees the `codex` process
      as its parent, and what output shape it expects (a JSON object of
      headers?). If the parent is not `codex`, a Codex member's `team_*` and
      `ask_user` calls act as the MCP connection's own session, not the `cx-`
      hook session that joined the team.
  11. **Device-code login.** `codex login --device-auth` completes inside
      `docker compose exec -it`.
  12. **Stop continuations.** Does Codex cap consecutive `{"decision":"block"}`
      Stop answers? phei caps them at eight in a row for Codex (Claude Code caps
      itself). Record whether Codex's own cap, if any, comes first.
  13. **Hook coverage against `examples/codex-hooks.json` in phei.** Whether
      matcher `"*"` on `PreToolUse`/`PostToolUse` fires for every tool or only
      shell. Whether `PreCompact` accepts a matcher. Whether Codex honours
      `hookSpecificOutput.additionalContext` on `PreToolUse` and `SessionStart`.
      How it treats empty stdout on `Stop`.
- [ ] **Step 3: Save the fixtures** under `tests/fixtures/codex/` (one hook payload
  per event, the `mcp list` output, a short rollout), with tokens and e-mail
  addresses scrubbed.
- [ ] **Step 4: Commit**

```bash
git add notes/superpowers/specs/2026-12-19-codex-spike-findings.md tests/fixtures/codex
git commit -m "docs: Codex CLI spike findings and fixtures"
```

If any finding contradicts the spec (for example, no sandbox mode lets the gate
work), stop and bring it to the user before Task 2.

### Task 2: Image and `codex-N` services

**Files:**
- Modify: `agents/Dockerfile` (ARGs near :18, npm install near :88, COPY/chmod
  block :194-263), `agents/agent-entrypoint.sh`, `compose.yaml` (after
  `agent-base`, :119-127), `scripts/agents-config.py` (`agent_counts` :139,
  `port_map` :304, `spare_slots` :314, `compose_text` :402, `override_problems`
  :563, `main` :642), `.env.example`
- Test: `tests/test_stack.py` (class `CodexComposeTests`)

**Interfaces:**
- Produces:
  - `agent_counts(values) -> tuple[int, int, int]`, i.e. (agents, local, codex).
  - `compose_text(agents, local, mounts, …, codex=0)`.
  - Service `codex-N` with:
    - `AGENT_KIND: codex`, `AGENT_ID: agent-codex-N`, `PHEI_AGENT: codex-N`,
      `PHEI_TOKEN: ${PHEI_TOKEN_CODEX_N:-}`, `BROKER_HOOK_TOKEN`.
    - Volumes `codex_N_home:{HOME}` and `codex_N_state:{HOME}/.codex`.
    - Ports starting `PORT_CODEX_OFFSET = 1000` above the port base.
  - `.env` key `CODEX_AGENT_COUNT` (default 0).
  - Image paths:
    - `/usr/local/lib/stack/codex_kind.py`.
    - `/usr/local/bin/stack-codex-gate`, `/usr/local/bin/stack-phei-hook`.
    - `/etc/codex/AGENTS.md`.
    - `CODEX_HOOKS_FILE` from Task 1.

- [ ] **Step 1: Write the failing tests** in `tests/test_stack.py`, with the
  existing `generated_stack` helper.
  - `test_codex_agents_generated`: `CODEX_AGENT_COUNT=2` gives `codex-1` and
    `codex-2`, each:
    - extending `codex-agent-base`;
    - with environment `AGENT_ID=agent-codex-N`, `PHEI_AGENT=codex-N` and
      `PHEI_TOKEN=${PHEI_TOKEN_CODEX_N:-}`;
    - with volumes `codex_N_home:/home/${USER_NAME:-developer}` and
      `codex_N_state:/home/${USER_NAME:-developer}/.codex`;
    - with the agent mounts and the docker env when `DOCKER_FOR_AGENTS=on`.
  - `test_no_codex_agents_leaves_compose_unchanged`: the output for
    `CODEX_AGENT_COUNT=0` equals the output without the key.
  - `test_codex_ports_do_not_overlap`: with 50 Claude, 3 local and 3 Codex agents,
    every host port in `port_map` and `spare_slots` is unique.
  - `test_codex_template`: `compose.yaml`'s `codex-agent-base` extends
    `agent-base` and sets `AGENT_KIND: codex`. No service anywhere sets
    `OPENAI_API_KEY`.
  - `test_override_warns_about_codex_agents_that_do_not_run`: mirrors the
    existing Claude test.
- [ ] **Step 2: Run them to make sure they fail**

  Run: `python3 -m pytest tests/test_stack.py -k codex -v`
  Expected: FAIL.
- [ ] **Step 3: Implement the generator and template.** Follow the `claude-N`
  block in `compose_text`. The broker needs no extra environment for Codex agents.
- [ ] **Step 4: Change the image**
  - In `agents/Dockerfile`:
    - Add `ARG CODEX_VERSION=0.167.1` and npm install
      `@openai/codex@${CODEX_VERSION}`.
    - COPY `agents/codex_kind.py`, `agents/codex-gate.py` → `stack-codex-gate`,
      `agents/phei-hook.sh` → `stack-phei-hook`, `agents/codex-hooks.json` →
      `CODEX_HOOKS_FILE`, and `agents/managed-AGENTS.md` → `/etc/codex/AGENTS.md`.
    - Add the new binaries to the chmod list.
  - Tasks 3, 4 and 7 create those source files. Create them as empty placeholders
    here so the build works.
  - In `agents/agent-entrypoint.sh`, when `AGENT_KIND=codex`:
    - `mkdir -p ~/.codex` and chmod it 700.
    - Link `/etc/codex/AGENTS.md` to `~/.codex/AGENTS.md` if absent.
    - Skip the Claude plugin install block.
- [ ] **Step 5: Run the tests**

  Run: `python3 -m pytest tests/test_stack.py -v`
  Expected: PASS, including the existing Claude and local tests.
- [ ] **Step 6: Commit** with `git commit -m "compose: codex-N agents (CODEX_AGENT_COUNT)"`.

### Task 3: MCP servers in Codex's `config.toml`

**Files:**
- Create: `agents/codex_kind.py`
- Modify: `agents/inbox-relay.py` (`mcp_sync` :2037, `mcp_report` :2198,
  `_claude` :2005)
- Test: `tests/test_codex_kind.py`, `tests/test_relay_mcp.py`

**Interfaces:**
- Produces, in `codex_kind.py`:
  - `CODEX_DIR = os.path.join(os.path.expanduser("~"), ".codex")`
  - `def mcp_table(name: str, cfg: dict) -> tuple[dict | None, str]`: a Claude
    `mcpServers` entry → a Codex `[mcp_servers.<name>]` table, or `(None, reason)`
    when Codex can't express it.
  - `def toml_value(v) -> str` for str, bool, int, list and inline dict.
  - `def render_config(servers: dict[str, dict], trusted: list[str], user_extra: str) -> str`
  - `def write_config(servers: dict[str, dict], trusted: list[str]) -> None`:
    renders, then writes `CODEX_DIR/config.toml` atomically (tmp + `os.replace`).
    It reads `config.user.toml` as `user_extra` and `stack-trusted.json` as
    `trusted`.
  - `def sync_mcp(desired: dict[str, dict]) -> str`: the `; `-joined errors,
    `""` when everything applied.
  - `def parse_mcp_list(out: str, applied=()) -> list[dict]`, with the same keys
    as the relay's `parse_mcp_list` (`name`, `target`, `transport`, `status`,
    `detail`, `source`).
  - `BASE_SETTINGS = {"approval_policy": "on-request", "sandbox_mode": SANDBOX_MODE, "check_for_update_on_startup": False}`

- [ ] **Step 1: Write the failing tests** in `tests/test_codex_kind.py`. Each test
  parses the rendered text back with `tomllib`.
  - `test_gateway_bearer_becomes_bearer_token_env_var`:
    `{"type":"http","url":"http://gitlab-mcp:8000/mcp","headers":{"Authorization":"Bearer ${MCP_GATEWAY_KEY}"}}`
    → `{"url": …, "bearer_token_env_var": "MCP_GATEWAY_KEY"}`.
  - `test_whole_value_env_header_becomes_env_http_headers`: `{"X-Key":"${FOO}"}`
    → `env_http_headers = {"X-Key": "FOO"}`.
  - `test_static_header_becomes_http_headers`.
  - `test_headers_helper_becomes_http_headers_helper`: `"exec phei mcp-headers"`
    → `http_headers_helper` in the form Task 1 found.
  - `test_stdio_entry`: `command`, `args` and `env` carry over.
  - `test_sse_is_unsupported` and `test_templated_header_is_unsupported`
    (`"Bearer x-${A}"`): `(None, reason)`, with the reason naming the server.
  - `test_every_shipped_server_renders`: every entry of
    `config/mcp-servers.default.json` either renders or is reported unsupported,
    and none raises.
  - `test_trusted_projects`: `trusted=["/r"]` gives
    `projects."/r".trust_level == "trusted"`.
  - `test_user_config_is_kept_across_syncs`: the text of `config.user.toml`
    survives two `write_config` calls, and its keys parse at top level.
  - `test_base_settings`: `approval_policy == "on-request"`, and no key of the
    rendered config contains `bypass` or `never`.
  - `test_parse_mcp_list_fixture`: `tests/fixtures/codex/mcp-list.txt` parses to
    one entry per configured server, with statuses from `_mcp_status`'s
    vocabulary.

  In `tests/test_relay_mcp.py`, add `test_codex_sync_writes_config_toml`. With
  `AGENT_KIND=codex` and a temp HOME, `relay.mcp_sync()` writes
  `~/.codex/config.toml` containing the list's servers plus `marathon`
  (stdio `stack-turn-mcp`), and does not call `claude`.
- [ ] **Step 2: Run them to make sure they fail**

  Run: `python3 -m pytest tests/test_codex_kind.py tests/test_relay_mcp.py -v`
  Expected: FAIL (`No module named codex_kind`).
- [ ] **Step 3: Implement `codex_kind.py`**
  - `{{agent}}` substitution stays in the relay's `_subst`.
  - `write_config` emits `BASE_SETTINGS` first, then `[mcp_servers.*]`, then
    `[projects.*]`, then the user text.
- [ ] **Step 4: Wire the relay**
  - At the top of the relay:
    - `KIND = os.environ.get("AGENT_KIND", "claude")`.
    - Put `/usr/local/lib/stack` and the script's own directory on `sys.path`.
    - `import codex_kind`.
  - In `mcp_sync`, when `KIND == "codex"`, return `codex_kind.sync_mcp(desired)`
    after computing `desired`.
  - In `mcp_report`, list with `codex mcp list` and `codex_kind.parse_mcp_list`.
  - Skip the tool-size probe (`mcp_tool_sizes`) for Codex only if it calls
    `claude`; it doesn't if it speaks HTTP directly.
- [ ] **Step 5: Run the tests**

  Run: `python3 -m pytest tests/test_codex_kind.py tests/test_relay_mcp.py -v`
  Expected: PASS.
- [ ] **Step 6: Commit** with `git commit -m "relay: the stack MCP list in Codex's config.toml"`.

### Task 4: Hooks, the phei probe and the approval gate

**Files:**
- Create: `agents/codex-hooks.json` (or the `requirements.toml` form, per Task 1),
  `agents/phei-hook.sh`, `agents/codex-gate.py`
- Modify: `agents/inbox-hook.py` (`phei_owns_prompts` :24, `claude_proc` :49,
  `main` :85)
- Test: `tests/test_codex_hooks.py`

**Interfaces:**
- Consumes:
  - `needs_ask(command) -> bool` from `agents/docker-ask-hook.py`.
  - `phei_owns_prompts() -> bool` from `agents/inbox-hook.py`.
  - Both are loaded with `importlib.machinery.SourceFileLoader` from their
    installed paths (`/usr/local/bin/stack-docker-ask-hook`,
    `/usr/local/bin/stack-inbox-hook`) or, in tests, from `agents/`.
- Produces:
  - In `inbox-hook.py`:
    - `def phei_speaks_codex(run=subprocess.run) -> bool`.
    - `def note_codex_state(event: str, payload: dict, proc: str, root: str) -> None`.
      It writes `root/<pid>.json` = `{"pid", "procStart", "sessionId",
      "transcriptPath", "cwd", "status", "waitingFor", "prompt", "updatedAt"}`.
      `root` defaults to `~/.codex/stack-sessions`.
    - The request header `X-Agent-Kind: codex`.
  - In `codex-gate.py`:
    - `def decide(tool: str, tool_input: dict, mode: str) -> str` (`"allow"` or
      `"ask"`).
    - `def ask(payload: dict) -> dict | None` (Codex `decision` or None).
    - `def main() -> int`.

- [ ] **Step 1: Write the failing tests** in `tests/test_codex_hooks.py`.
  - **State.** `test_state_follows_events`:
    - SessionStart → `idle`, with `sessionId`, `transcriptPath` and `cwd` set.
    - UserPromptSubmit → `busy`, and `prompt` is the first prompt (a second
      prompt doesn't replace it).
    - PermissionRequest → `waiting` / `waitingFor: "permission"`.
    - PostToolUse → `busy`.
    - Stop → `idle`.
  - `test_session_end_removes_state`.
  - **phei probe.**
    - `test_old_phei_leaves_prompts_to_the_inbox`: with `AGENT_KIND=codex`, a
      `PHEI_TOKEN`, and `phei_speaks_codex` false, `phei_owns_prompts()` is
      False.
    - `test_phei_probe_reads_help`: a fake `run` returning help text with
      `--agent` → True; without it, or raising `OSError` → False.
  - **Hook wiring.** `test_hooks_file_wires_every_event`:
    - The hooks file has SessionStart, UserPromptSubmit, PreToolUse,
      PermissionRequest, PostToolUse, Stop, PreCompact and SessionEnd.
    - `stack-codex-gate` is on PreToolUse with `CODEX_BLOCKING_TIMEOUT`.
    - PermissionRequest and Stop run `stack-inbox-hook` and
      `exec stack-phei-hook --wait 55m` with `CODEX_BLOCKING_TIMEOUT`.
  - **Gate decisions:**
    - `test_read_only_commands_run`: `ls -la`, `git status`, `git diff HEAD~1`,
      `rg foo src`, `cat a.txt | wc -l` → allow in `manual`.
    - `test_chains_and_redirects_ask`: `ls && rm -rf x`, `cat a > b`,
      `echo $(id)`, `` echo `id` ``, `find . -delete`, `find . -exec rm {} ;`,
      `git push` → ask.
    - `test_docker_runs_compose_asks_in_every_mode`: `docker ps` → allow in
      manual (the managed allow list has `Bash(docker:*)`);
      `docker compose up`, `env docker compose up` and `sh -c 'docker compose
      up'` → ask in manual, acceptEdits, auto and plan.
    - `test_edits_ask_in_manual_and_plan_run_in_accept_edits_and_auto`: an
      `EDIT_TOOLS` call.
    - `test_auto_runs_shell_but_asks_compose`: `make build` → allow in auto.
    - `test_mcp_and_unknown_tools_pass`: `mcp__phei__team_status` → allow.
      Codex's own MCP approvals still apply to these.
  - **Gate output:**
    - `test_gate_allow_prints_nothing`.
    - `test_gate_deny_carries_message`: a fake `ask` returning
      `{"behavior":"deny","message":"no"}` → stdout is the PreToolUse deny shape
      with `permissionDecisionReason` `"no"`.
    - `test_gate_fails_closed_without_answer`: a fake `ask` returning None →
      deny, with a reason saying there was no answer.
  - `test_gate_routes_to_phei_or_inbox`: `ask` sends the payload with
    `hook_event_name` replaced by `PermissionRequest`.
    - When `phei_owns_prompts()` is true, it goes to
      `stack-phei-hook --wait 55m`.
    - Otherwise it goes to `stack-inbox-hook`.
    - Stub both through `PATH`.
- [ ] **Step 2: Run them to make sure they fail**

  Run: `python3 -m pytest tests/test_codex_hooks.py -v`
  Expected: FAIL.
- [ ] **Step 3: Implement `inbox-hook.py`**
  - `phei_owns_prompts()` additionally requires `phei_speaks_codex()` when
    `AGENT_KIND=codex`.
  - `main` calls `note_codex_state` for every event before posting, only when
    `AGENT_KIND=codex`.
  - Background shells are 0 for Codex.
  - Add the `X-Agent-Kind` header.
- [ ] **Step 4: Implement `phei-hook.sh`**
  - If `phei hook --help 2>/dev/null | grep -q -- '--agent'`, then
    `exec phei hook --agent codex "$@"`.
  - Else read stdin to EOF and exit 0.
- [ ] **Step 5: Implement `codex-gate.py`**
  - The mode comes from `$STACK_PERMISSION_MODE`, default `manual`.
  - Shell commands are split on `&&`, `||`, `;`, `|` and newlines.
  - Any `>`, `<`, `$(`, a backtick, or `&` on its own means ask.
  - Each segment's first word must be in `READ_ONLY` or be `docker` without
    `needs_ask`.
  - `READ_ONLY` = `ls cat head tail wc grep rg find pwd echo which file stat du df
    tree sort uniq cut diff jq true`.
  - `git` is allowed only with `status log diff show branch rev-parse ls-files
    blame`.
  - `find` with `-exec`, `-execdir`, `-delete`, `-fprint`, `-fprintf` or `-fls`
    asks.
- [ ] **Step 6: Run all hook tests**

  Run: `python3 -m pytest tests/test_codex_hooks.py tests/test_hooks.py -v`
  Expected: PASS.
- [ ] **Step 7: Commit** with `git commit -m "agents: Codex hooks, phei probe and the shell approval gate"`.

### Task 5: The relay runs Codex sessions

**Files:**
- Modify: `agents/inbox-relay.py`:
  - `interactive_claude` :57, `alive_claudes` :109, `end_session` :279,
    `start_flags` :386, `trust_repository` :446, `running_pane` :711,
    `start_session` :747, `collect_activity` :1095.
  - The `transcript_path` callers in `start_session`.
- Modify: `agents/codex_kind.py`
- Test: `tests/test_codex_relay.py`

**Interfaces:**
- Consumes: `codex_kind.write_config`, and the registry schema from Task 4.
- Produces, in `codex_kind.py`:
  - `def interactive_codex(argv: list[str]) -> bool`
  - `def start_flags(options: dict) -> tuple[str | None, str | None]`, i.e. (flags, error).
  - `CODEX_EFFORTS = ("minimal", "low", "medium", "high", "xhigh")`
  - `def rollout_path(sid: str) -> str | None`
  - `def session_entry(reg: dict, pid: int, start: str, cwd: str, pane: str, window: str, started: int) -> dict`,
    with the same keys as a Claude entry in `collect_activity`.
  - `def trust(root: str) -> bool`: adds `root` to `stack-trusted.json` and
    re-renders the config.
- Produces, in the relay:
  - `def interactive_agent(argv) -> bool`
  - `def registry_dir() -> str`

  Both dispatch on `KIND`. Every current call of `interactive_claude` and of
  `os.path.join(CLAUDE_DIR, "sessions")` goes through them.

- [ ] **Step 1: Write the failing tests** in `tests/test_codex_relay.py`.
  - **Process detection.** `test_interactive_codex_argv`: true for:
    - `[<codex binary path from Task 1>]`
    - `[…, "-m", "x"]`
    - `[…, "resume", "<uuid>"]`
    - `[…, "fork"]`

    False for `exec`, `mcp`, `login`, `app-server`, `queue`, `doctor`, the
    node wrapper's argv (per Task 1), and `["claude"]`.
  - **Launch flags.**
    - `test_codex_flags`:
      `{"model":"gpt-5.5","effort":"high","addDirs":[<tmp dir>],"permissionMode":"plan"}`
      → `-m gpt-5.5 -c model_reasoning_effort=high --add-dir <dir> --sandbox read-only`.
    - `test_codex_flags_reject`: `effort: "max"`, `permissionMode:
      "bypassPermissions"`, a model name with a space, and a relative dir each
      give an error.
  - **Starting sessions.**
    - `test_codex_start_command`: with `tmux` patched to record argv,
      `start_session("/tmp/x", "hi", team="t1", task="k1", options={"permissionMode":"acceptEdits"})`
      gives a command matching `codex … -- "$p"; exec bash -l`. The env includes
      `PHEI_TEAM=t1`, `PHEI_TASK=k1` and `STACK_PERMISSION_MODE=acceptEdits`.
    - `test_codex_resume`: with a rollout fixture for `<uuid>` in a temp
      `~/.codex/sessions`, `start_session(…, resume=<uuid>)` runs
      `codex resume <uuid>`. An unknown uuid returns
      `"this agent has no session <uuid>"`.
  - **Activity.**
    - `test_codex_session_entry`: a registry dict with status `busy` and prompt
      `"fix the build\nmore"` gives `status == "busy"`, `title == "fix the build"`,
      `sessionId`, and `dialog is None`, `suggestion == ""`.
    - `test_codex_registry_ignores_reused_pid`: an entry whose `procStart`
      differs from the live start is treated as empty, so `sessionId` is `""`
      and `new` is True.
  - **End and trust.**
    - `test_end_refuses_busy_codex_session`: a busy registry file in a temp
      `~/.codex/stack-sessions` makes `end_session` return
      `"the session is working on a turn"`.
    - `test_spawn_trusts_codex_worktree_root`: `trust_repository(root)` with
      `KIND=codex` puts `root` in the rendered config's `projects`.
- [ ] **Step 2: Run them to make sure they fail**

  Run: `python3 -m pytest tests/test_codex_relay.py -v`
  Expected: FAIL.
- [ ] **Step 3: Implement**
  - `start_session` builds the program, the flags and the resume form by `KIND`.
  - For Codex it adds `-e STACK_PERMISSION_MODE=<mode or manual>`, and the window
    name is `codex`.
  - `collect_activity` uses `codex_kind.session_entry` for Codex and leaves
    `"dialog"` out of `features`.
  - Claude code paths are untouched apart from the dispatch.
- [ ] **Step 4: Run the whole relay suite**

  Run: `python3 -m pytest tests -v`
  Expected: PASS.
- [ ] **Step 5: Commit** with `git commit -m "relay: start, find, resume and end Codex sessions"`.

### Task 6: Broker and TUI know the Codex kind

**Files:**
- Create: `broker/agentkind.go`
- Modify:
  - `broker/spawntier.go:18-29,72-91`
  - `broker/spawn.go:85` and `broker/main.go:1290` (first prompt)
  - `broker/main.go:465-534` (`describeTool`)
  - `broker/turnreport.go:9-17` (`reportTurnTool`)
  - `broker/agentlook.go`
  - `tui/hostterm.go:69-70`, `tui/setuptab.go:152`, `tui/model.go:797-802`
- Test: `broker/agentkind_test.go`, `broker/spawntier_test.go`, `tui/hostterm_test.go`

**Interfaces:**
- Produces:
  - `func isCodex(agent string) bool`: name prefix `codex-`.
  - `func (b *Broker) firstPrompt(agent string, flow teamFlow, prompt string, spawned bool) string`:
    for Codex, `prompt` unchanged; else `flowPrompt(flow, prompt, spawned)`.
  - Env `SPAWN_TIER_CODEX_SMALL`, `SPAWN_TIER_CODEX_DEFAULT`,
    `SPAWN_TIER_CODEX_LARGE`, each defaulting to `"agent"`.
  - `codexEfforts = []string{"minimal","low","medium","high","xhigh"}`.

- [ ] **Step 1: Write the failing tests**
  - `TestIsCodex`: `codex-1` true; `claude-1` and `claude-local-1` false.
  - `TestCodexSpawnTiers`:
    - With no env, `spawnOptions("codex-1", tier)` is nil for every tier.
    - `SPAWN_TIER_CODEX_LARGE=gpt-5.5:xhigh` gives Model `gpt-5.5` and Effort
      `xhigh`.
    - `SPAWN_TIER_CODEX_SMALL=x:max` is reported and falls back to `agent`.
    - Claude agents still get `sonnet:low` / `opus:high`.
  - `TestFirstPromptCodexUnwrapped`: with a flow where `Pstack` and `Goal` are
    true, the Codex prompt is unchanged and the Claude prompt is wrapped.
  - `TestCodexNeverHeldByPlanWindow`: `spawnHold("codex-1", …)` returns `""`
    with no usage data.
  - `TestDescribeCodexTools`: the shell and patch tool names from Task 1 give a
    non-empty summary. `apply_patch` → summary `"Edit files"`, detail the patch
    text.
  - `TestCodexReportTurnCaptured`: a PostToolUse hook from `codex-1` whose
    `tool_name` is the Codex name of marathon's `report_turn` (from Task 1's
    fixture) is captured like `mcp__marathon__report_turn`. A tool merely
    containing `report_turn` from another server is not.
  - `TestCodexLoginArgs` (tui): login mode for `codex-1` gives
    `compose exec codex-1 codex login --device-auth`; `claude-1` is unchanged.
    The console-login key does nothing for Codex agents.
- [ ] **Step 2: Run them to make sure they fail**

  Run: `cd broker && go test ./... -run 'Codex|FirstPrompt' -v; cd ../tui && go test ./... -run Codex -v`
  Expected: FAIL.
- [ ] **Step 3: Implement**
  - Codex tiers go in a second table read the same way.
  - The relay maps Effort to `-c model_reasoning_effort` (Task 5).
  - The agentlook icon for Codex agents is `"openai"` if the UI's icon set has
    it, else the generic agent icon.
- [ ] **Step 4: Run the suites**

  Run: `cd broker && go test ./... && go vet ./...; cd ../tui && go test ./...`
  Expected: PASS.
- [ ] **Step 5: Commit** with `git commit -m "broker, tui: the Codex agent kind (tiers, first prompt, login)"`.

### Task 7: Team prompts and docs

**Files:**
- Create: `agents/managed-AGENTS.md`, `docs/how-to/run-codex-agents.md`
- Modify:
  - `agents/managed-CLAUDE.md` (beside the local-model section, :151-165)
  - `docs/intended-use.md:36-52`, `docs/index.md:8-13`
  - `docs/architecture/agent-relay.md`, `docs/architecture/session-inbox.md`
  - `docs/how-to/manage-agents-and-accounts.md:119-120`
  - `docs/log.md`, `README.md:134`, `.env.example`
- Test: `tests/test_docs.py`

- [ ] **Step 1: Write the failing tests**
  - `test_codex_instructions_fit`: `agents/managed-AGENTS.md` is under 32768
    bytes and names `team_task`, `team_message`, `team_spawn`, `team_status`,
    `ask_user`, `notify_progress` and `report_turn`.
  - `test_claude_instructions_name_codex_members`: `agents/managed-CLAUDE.md`
    has a heading containing "Codex" whose section names `team_task` and
    `team_spawn`.
  - `test_docs_no_longer_rule_out_codex`: `docs/intended-use.md` no longer
    contains "does not run as an agent".
  - `test_openai_key_is_documented_as_forbidden`: `.env.example` and the accounts
    how-to mention `OPENAI_API_KEY` beside `ANTHROPIC_API_KEY`.
- [ ] **Step 2: Run them to make sure they fail**

  Run: `python3 -m pytest tests/test_docs.py -v`
  Expected: FAIL.
- [ ] **Step 3: Write the texts**
  - **`managed-CLAUDE.md`, "Codex members".**
    - Codex agents (`codex-N`) are full team members.
    - Reach them with `team_task`, `team_message` and `team_spawn`.
    - They have no Claude skills, plugins or pstack modes, so tasks for them must
      say everything they need.
    - Their spawn tiers are set separately.
  - **`managed-AGENTS.md`**, the Codex counterpart of `managed-CLAUDE.md`'s rules
    that apply to Codex:
    - phei `notify_*` and `ask_user`, and `report_turn` at the end of a turn.
    - Spawned sessions answer to the leader.
    - The docker rules.
    - A "Claude members" section mirroring the one above.
  - **Docs.**
    - The how-to covers `CODEX_AGENT_COUNT`, `codex login --device-auth` per
      agent, the permission modes, and `SPAWN_TIER_CODEX_*`.
    - The architecture pages describe the two kinds and the hook-built registry.
- [ ] **Step 4: Run the docs tests**

  Run: `python3 -m pytest tests/test_docs.py -v`
  Expected: PASS.
- [ ] **Step 5: Commit** with `git commit -m "docs, agents: Codex members in the team prompts and the docs"`.

### Task 8: End-to-end check on the running stack

**Files:** none. The results go into the PR description.

- [ ] **Step 1: Deploy.** The phei PR from plan 1 is merged. Set
  `CODEX_AGENT_COUNT=1` and run `make up` with a clean environment (see the
  memory note: `make up` resumes stopped sessions). Log `codex-1` in with
  `codex login --device-auth` from the TUI.
- [ ] **Step 2: A Claude leader with a Codex worker.** Record yes/no and
  evidence for each:
  1. The leader on `claude-1` spawns a task on `codex-1` (`team_spawn`); the
     Codex session starts in a worktree and shows in the web UI.
  2. The worker runs `git status` without asking. `touch x` asks, and the prompt
     arrives on the phone; answering allow runs it.
  3. `docker compose ps` asks in `auto` mode too.
  4. The leader's `team_message` reaches the worker mid-turn.
  5. The worker's `ask_user` question reaches the phone; the reply continues it.
  6. The worker reports `team_task` done; the broker ends it after idling.
  7. Reply, interrupt (Esc) and end from the web UI work on a Codex session.
- [ ] **Step 3: The other way round.** Run the same with `codex-1` as leader
  spawning on `claude-1`.
- [ ] **Step 4: Old phei.** With an image built from a phei without the Codex
  driver, a Codex permission prompt appears in the web inbox.
- [ ] **Step 5: Open the PR** against `dateo/marathon` main with the results. Use
  the `gh` token from `.env`.
