# Codex CLI 0.167.1 spike: findings

Date: 2026-12-19. Status: phase A (no OpenAI login) done; phase B (logged-in turns) pending.

The spike ran in a throwaway container, not in the stack:

- Image `codex-spike:local`: `FROM local/claude-tmux:latest`, then
  `npm install -g "@openai/codex@0.167.1"` as root. Entrypoint cleared, `sleep infinity`.
- Container `codex-spike`, Docker's default seccomp profile (`Seccomp: 2`,
  `SecurityOpt: null`, not privileged), named volume `codex_spike_home` on `~/.codex`.
- Host: kernel 7.0, `kernel.apparmor_restrict_unprivileged_userns = 1`.
- Stub hook `spike-hook <Event> <label>` logs the stdin payload, its argv, env and the
  `/proc` ancestry to `/tmp/spike/hooks/`, and answers from control files in
  `/tmp/spike/ctl/<Event>.{sleep,out,exit,stderr}`. Stub `spike-headers` does the same
  for `http_headers_helper`. Stub `spike-mcp` is a stdio (`marathon`) and a streamable
  HTTP (`spikehttp`) MCP server with `report_turn` and `echo`, logging requests and
  headers.
- Hook events without a model call were driven through `codex app-server` (JSON-RPC on
  stdio: `initialize`, `thread/start`, `turn/start`). Before login, `thread/start`
  already starts the MCP servers and the turn fires `SessionStart` and
  `UserPromptSubmit` before the model request fails with 401. The TUI uses the same
  app-server core (feature `tui_app_server`), but each finding marked "app-server" still
  needs a TUI check in phase B.

Status per question: **done**, **partial** (phase B confirms), **pending** (needs a
logged-in turn).

## Summary of constants

| Constant | Value | Status |
|---|---|---|
| `CODEX_HOOKS_FILE` | `/etc/codex/hooks.json` | partial (app-server; TUI check pending) |
| `CODEX_REQUIREMENTS_FILE` | `/etc/codex/requirements.toml` with `allow_managed_hooks_only = true` and `[rules]`, no `[hooks]` | partial |
| `CODEX_BLOCKING_TIMEOUT` | 3600: accepted, not clamped (only `SessionEnd` and `Interrupt` are clamped to 3 s); a 660 s wait was honoured on `UserPromptSubmit` | partial (same check on `PreToolUse`/`PermissionRequest`/`Stop` pending) |
| `SANDBOX_MODE` | `danger-full-access` | done |
| `SHELL_TOOLS`, `EDIT_TOOLS`, `MCP_TOOL_RE` | — | pending |
| Rollout path | `~/.codex/sessions/YYYY/MM/DD/rollout-YYYY-MM-DDTHH-MM-SS-<uuid>.jsonl` | done |
| Process to find | native binary `…/@openai/codex-linux-x64/vendor/x86_64-unknown-linux-musl/bin/codex`, `comm` = `codex` | partial (daemon pending) |

## Findings that change the design

1. **Codex's own sandbox cannot run in our container.** `read-only` and
   `workspace-write` both need bubblewrap user namespaces, which the default seccomp
   profile and the host's AppArmor userns restriction deny. The legacy Landlock path
   refuses too. Only `danger-full-access` runs commands. The container is the boundary,
   as the design's fallback says.
2. **`approval_policy = "untrusted"` is gone in 0.167.1.** Codex rejects it:
   `approval_policy = "untrusted" is no longer supported; remove this setting`. The
   remaining policies are `on-failure`, `on-request`, `granular` and `never`. With
   `danger-full-access` there is no sandbox to escalate from, so `on-request` does not
   prompt for ordinary commands. Command rules only match token prefixes and have no
   wildcard, so "prompt for everything not allowlisted" cannot be written as rules.
   **So the "Approvals" rule (ask for every unlisted command) has to be the managed
   `PreToolUse` hook (design preference 2), not Codex's command rules (preference 1).**
   Rules still work for the pinned `docker compose` prompt (see question 6).
3. **A hook that passes its timeout fails open.** Codex kills it, marks the run
   `failed` and carries on as if the hook had not answered (see question 2). A gate in
   `PreToolUse` that runs out of time therefore lets the command run. The hook must
   answer deny itself before its timeout, never rely on Codex's timeout.
4. **`codex mcp list` shows configuration, not health.** Status is `enabled`/`disabled`
   from `config.toml`; it does not connect. Live status comes from the app-server's
   `mcpServer/startupStatus/updated` notifications (`starting` → `ready`/failed). The
   relay's "status from `codex mcp list`" can only report configured/disabled.

None of these breaks the design: each has the fallback the design already names. Item 2
makes the `PreToolUse` gate the only way to meet "ask for every unlisted command", so it
rests on phase B showing that `PreToolUse` can hold for minutes and that its deny is
honoured for shell commands.

## 1. Hook file without the `/hooks` trust prompt — partial

Both candidate files load and run without any trust step in the app-server.
User-level hooks (`~/.codex/hooks.json`) do not run without trust.

Experiments (`spike-appserver-start` starts one thread and exits, so `SessionEnd` fires):

| Setup | Hooks that ran |
|---|---|
| E1: `requirements.toml` with `allow_managed_hooks_only = true` and `[hooks]`, plus `/etc/codex/hooks.json`, plus `~/.codex/hooks.json` | `req` and `etc` (user hook did not run) |
| E2: no `requirements.toml`; `/etc/codex/hooks.json` plus `~/.codex/hooks.json` | `etc` only (user hook untrusted) |
| E3: `requirements.toml` with `allow_managed_hooks_only = true` and `[rules]`, no `[hooks]`; `/etc/codex/hooks.json`; `~/.codex/hooks.json` | `etc` only |

```
### E3
{"method":"warning","params":{…,"message":"clamping SessionEnd hook timeout to 3s in /etc/codex/hooks.json"}}
131125019-SessionEnd-etc-2478.json
```

App-server `hook/started` notifications name the source:
`"run":{"id":"session-start:4:/etc/codex/hooks.json","eventName":"sessionStart","handlerType":"command","executionMode":"sync","scope":"thread","sourcePath":"/etc/codex/hooks.json",…}`.
Hooks from `requirements.toml` are labelled with their `managed_dir` (`… in /usr/local/bin`).

`requirements.toml` `[hooks]` schema (parsed strictly; a wrong type is a hard config
error naming the requirements layer):

```toml
allow_managed_hooks_only = true
[hooks]
managed_dir = "/usr/local/bin"      # required path string
[[hooks.PreToolUse]]
matcher = "*"
[[hooks.PreToolUse.hooks]]
type = "command"
command = "exec spike-hook PreToolUse req"
timeout = 3600
```

`/etc/codex/hooks.json` is not parsed at config load (a bad `timeout` there did not stop
`codex mcp list`); it is read when a thread starts.

Recommendation: hooks in `/etc/codex/hooks.json` (`CODEX_HOOKS_FILE`), and
`/etc/codex/requirements.toml` with `allow_managed_hooks_only = true` plus the pinned
`[rules]`, no `[hooks]` table, so each hook runs once. Defining hooks in both files runs
them twice.

Pending: confirm in the interactive TUI that `/etc/codex/hooks.json` hooks run with no
`/hooks` review prompt, and that a trusted user hook is still blocked by
`allow_managed_hooks_only`.

## 2. Blocking-hook timeout — partial

- Thread start clamps only `SessionEnd` (to 3 s:
  `clamping SessionEnd hook timeout to 3s in /etc/codex/hooks.json`). With every timeout
  set to 999999 no other event was clamped, so there is no static maximum for
  `PreToolUse`, `PermissionRequest` or `Stop`.
- On timeout (`UserPromptSubmit`, `timeout = 3`, hook sleeps 8 s then prints
  `{"decision":"block",…}`): the hook is killed after 3001 ms without a SIGTERM (no
  `.signal` and no `.done` marker), the run is reported `failed`, and the turn goes on
  to the model request. The late block is ignored: fail-open.

```
   0.24s hook/started   {"eventName": "userPromptSubmit", "status": "running", …}
   3.25s hook/completed {"eventName": "userPromptSubmit", "status": "failed", "durationMs": 3001, …}
  10.24s warning        … (model request goes ahead)
```

A long timeout is honoured at run time: `UserPromptSubmit` with `timeout = 3600` and a
660 s sleep (past the 600 s default) completed normally and its output was used:

```
   0.25s hook/started   {"eventName": "userPromptSubmit", "status": "running", …}
 660.27s hook/completed {"eventName": "userPromptSubmit", "status": "completed", "durationMs": 660019, …}
```

`Interrupt` is clamped like `SessionEnd`: `clamping Interrupt hook timeout to 3s`.

Pending (phase B): the same for `PreToolUse`, `PermissionRequest` and `Stop` (sleep
past 600 s with `timeout = 3600`), and what `PermissionRequest` and `Stop` do on timeout.

## 3. Process tree — partial

- `/usr/local/bin/codex` → `codex.js` (node). On Node 24 the wrapper calls
  `process.execve`, so no node process stays: the interactive process is the native
  binary. Seen under tmux before login:

```
802  tmux new-session -d -s code …
806   \_ bash -l
811       \_ /usr/local/lib/node_modules/@openai/codex/node_modules/@openai/codex-linux-x64/vendor/x86_64-unknown-linux-musl/bin/codex
```

  `/proc/811/cmdline` = that path plus the original arguments; `comm` = `codex`;
  `exe` = the same path. Environment gains `CODEX_MANAGED_BY_NPM=1` and
  `CODEX_MANAGED_PACKAGE_ROOT=/usr/local/lib/node_modules/@openai/codex`.
- Hooks run as `/bin/bash -c "<command>"`, a direct child of the codex process. Bash
  execs a single simple command, so `exec x` and plain `x` both leave the hook itself as
  the direct child; a compound command keeps the `bash -c` in between:

```
2713 python3 /usr/local/bin/spike-hook SessionEnd shelltest
2712 /bin/bash -c SPIKE_SHELL=yes spike-hook SessionEnd shelltest; true
2620 …/bin/codex app-server
```

- Hook env: `CODEX_MANAGED_BY_NPM`, `CODEX_MANAGED_PACKAGE_ROOT`, `PWD`, `HOME`, `TERM`.
  No `CODEX_SESSION_ID`-style variable; the session id is only in the payload.

Pending: the TUI after login. `codex doctor` reports an app-server daemon
(`~/.codex/app-server-daemon`, mode `ephemeral`, feature `daemon_auto_start` on) and the
CLI has `--no-daemon`. If the logged-in TUI hands threads to a background daemon, hooks
and helpers would be children of the daemon, not of the `codex` in the tmux pane.
That decides whether `inbox-hook.py`'s ppid walk finds the pane's process.

## 4. Tool names in hook payloads — pending

Needs a turn that runs a shell command, an `apply_patch` edit and MCP calls to
`marathon.report_turn` (stdio) and `spikehttp.echo` (HTTP).

## 5. Rollout path — done

From the hook payloads (`transcript_path`) and `~/.codex/sessions`:

```
/home/<user>/.codex/sessions/2026/12/19/rollout-2026-12-19T13-11-52-01a28e6e-2288-7f41-8bde-8f7f8f6a2b54.jsonl
```

Pattern `~/.codex/sessions/YYYY/MM/DD/rollout-YYYY-MM-DDTHH-MM-SS-<session uuid>.jsonl`,
local time, UUIDv7 session id. A rollout is written for every started thread, even one
without a turn. Record types seen before login: `session_meta`, `event_msg`
(`task_started`, `thread_settings_applied`, `item_completed`, `turn_aborted`),
`response_item` (`additional_tools`, `message`, `configuration_update`), `world_state`,
`turn_context`. Each line has `timestamp`, `ordinal`, `type`, `payload`.
`session_meta.payload.base_instructions.text` holds the whole system prompt, so the
first line is large (~20 KB).

## 6. Sandbox mode — done

```
$ codex sandbox -c sandbox_mode="read-only" -- sh -c 'echo ran-ok; id -u'
bwrap: No permissions to create a new namespace, likely because the kernel does not allow non-privileged user namespaces. …
exit=1
$ codex sandbox -c sandbox_mode="workspace-write" -- …        → same bwrap error, exit=1
$ codex sandbox -c sandbox_mode="danger-full-access" -- …     → ran-ok / 1000, exit=0
$ unshare -U true                                             → Operation not permitted
$ codex sandbox --enable use_legacy_landlock -c sandbox_mode="workspace-write" -- …
panicked at linux-sandbox/src/linux_run_main.rs:385:9:
filesystem-restricted execution requires bubblewrap to isolate app-server sockets
```

`SANDBOX_MODE = "danger-full-access"`. Codex bundles its own `bwrap`
(`codex-resources/bwrap`); the failure is the namespace, not a missing binary.

Approval policies (`codex mcp list -c approval_policy=…` as a parse check):
`untrusted` → "no longer supported"; `on-failure`, `on-request`, `never` parse;
`granular` is the other accepted value (a table of which prompt kinds are allowed).

Command rules can be pinned system-wide in `requirements.toml` (strictly parsed;
decisions `allow`, `prompt`, `prompt-user`, `forbidden`):

```toml
[rules]
prefix_rules = [
  { pattern = [{ token = "docker" }, { token = "compose" }], decision = "prompt", justification = "docker compose always asks (stack rule)" },
]
```

`codex execpolicy check -r x.rules docker compose up -d` → `"decision":"prompt"`;
`… bash -lc "docker compose up -d"` → no match in the offline checker (how the live
engine splits `bash -lc` scripts is a phase B check).

Pending: that a `prompt` rule really raises an approval (and `PermissionRequest`) under
`danger-full-access` + `on-request`, and that a `PreToolUse` deny stops a shell command.

## 7. `codex mcp list` — done

Text output is two tables, stdio servers then HTTP servers, padded with trailing spaces
(fixture `tests/fixtures/codex/mcp-list.txt`):

```
Name      Command    Args   Env  Cwd  Status   Auth
marathon  spike-mcp  stdio  -    -    enabled  Unsupported

Name       Url                         Bearer Token Env Var  Status   Auth
spikehttp  http://127.0.0.1:18765/mcp  -                     enabled  Unknown
```

`--json` exists (fixture `mcp-list.json`): a list of
`{name, enabled, disabled_reason, transport{type: stdio|streamable_http, …}, startup_timeout_sec, tool_timeout_sec, auth_status}`;
`http_headers_helper` shows as `"<redacted>"`. Neither form connects to the servers
(see "Findings that change the design", item 4). `--strict-config` is rejected for
`codex mcp`.

## 8. Launch syntax — partial

All of these parse (the error is the TUI's tty check, which comes after argument
parsing; a real parse error exits 2 with clap's usage):

```
codex -m gpt-5.5 --add-dir /tmp/spike/adddir -- "hello there"          → Error: stdin is not a terminal
codex -m gpt-5.5 --add-dir /tmp/spike/adddir -- "--looks-like-flag p"  → same
codex resume <uuid> -- "hello there"                                   → same
codex resume <uuid> -m gpt-5.5 --add-dir /tmp/spike/adddir -- "hello"  → same
codex -m gpt-5.5 resume <uuid> -- "hello"                              → same
codex --bogus-flag -- "x"                                              → error: unexpected argument '--bogus-flag' found (exit 2)
```

Caveat: `codex resume -- "<prompt>"` without an id puts the prompt into `SESSION_ID`
(usage `codex resume [OPTIONS] [SESSION_ID] [PROMPT]`), so a resume must always carry
the id.

Pending: that the prompt after `--` is submitted as the first turn in both forms.

## 9. TUI in tmux — pending

Before login the TUI starts in tmux and shows the sign-in menu (ChatGPT, device code,
other). Bracketed paste + Enter and Escape need a logged-in session.

## 10. `http_headers_helper` — partial

- Value must be a string. An argv array or a table is a config error:
  `invalid type: sequence, expected a string in mcp_servers.spikehttp.http_headers_helper`.
- The string runs through `sh -c` (dash): ancestry
  `python3 spike-headers --from-string` → `sh -c spike-headers --from-string` →
  `…/bin/codex app-server`. Unlike hooks, the `sh` stays in between (dash did not exec).
  Use `http_headers_helper = "exec phei mcp-headers"` so the helper's parent is the
  codex process, or let `phei mcp-headers` skip a `sh` parent.
- Output: a JSON object of header names to values on stdout. Codex merges it with
  `http_headers` and sends it on every request (`initialize`, `notifications/initialized`,
  `tools/list`, …): `x-static: static-value`, `x-spike-helper: ok`.
- Called once per server connection (one helper run for the whole thread), with empty
  stdin and no extra env.
- It runs at `thread/start`, before any turn and before login.

Pending: the parent under the logged-in TUI (same daemon question as 3).

## 11. Device-code login — pending

`codex login --device-auth` exists (`codex login --help`). To run by the user:
`docker exec -it codex-spike codex login --device-auth`.

## 12. Stop continuations — pending

The binary has a `too_many_continuations, max = ` error, so Codex has its own cap. Its
value and whether it comes before phei's eight is a phase B test (`Stop` hook answering
`{"decision":"block","reason":…}` every time).

## 13. Hook coverage — partial

- Events in this build (from the hooks schema): `PreModelRequest`, `PreToolUse`,
  `PermissionRequest`, `PostToolUse`, `PreCompact`, `PostCompact`, `SessionStart`,
  `SessionEnd`, `SubagentStart`, `SubagentStop`, `Interrupt`, `UserPromptSubmit`,
  `Stop`. `Interrupt` may be the signal for Escape (busy → idle) that the design's state
  machine lacks; its timeout is clamped to 3 s.
- Handler fields: `type` (`command`, also an MCP-tool handler), `command`,
  `commandWindows`, `timeout`, `async`, `statusMessage`, `additionalContextLimit`.
- A matcher on `PreCompact` (`"auto"`) is accepted at load without a warning; whether it
  filters is pending.
- The binary has the message `<event>: this event cannot emit additionalContext`, so some
  events reject it; which ones is pending.
- Payloads captured so far:
  - `SessionStart`: `session_id`, `transcript_path`, `cwd`, `hook_event_name`, `model`,
    `permission_mode` (`"default"`), `source` (`"startup"`).
  - `UserPromptSubmit`: the same plus `turn_id` and `prompt`, without `source`.
  - `SessionEnd`: `session_id`, `transcript_path`, `cwd`, `hook_event_name`, `reason`
    (`"other"` when the app-server exits).

Pending: `"*"` on `PreToolUse`/`PostToolUse` for every tool kind, `additionalContext` on
`PreToolUse` and `SessionStart`, empty stdout on `Stop`.

## Phase B plan

Run after the device-code login, in the same container. `/etc/codex/hooks.json` gets the
all-events file (`hooks-phaseB.json`: every event above, `PreToolUse` with and without
a matcher, `PostToolUse` with `"*"` and `"mcp__.*"`, `PreCompact` with `auto`, `manual`
and none).

1. TUI in tmux, `codex -m <model> --add-dir /tmp/spike/adddir -- "<prompt>"`: no trust
   prompt; prompt submitted; process tree and daemon; hook and helper ancestry (Q1, Q3,
   Q8, Q10).
2. One turn running `echo`, an `apply_patch` edit, `marathon.report_turn` and
   `spikehttp.echo` (Q4, Q13 matchers).
3. `spike-prompt-me` and `docker compose version`: pinned `prompt` rule raises an
   approval and `PermissionRequest` (Q6).
4. `PreToolUse` deny for a shell command; `PreToolUse`, `PermissionRequest` and `Stop`
   sleeping 660 s with `timeout = 3600`, and one past a short timeout (Q2).
5. `Stop` answering block every time, counting continuations (Q12); empty stdout on
   `Stop` (Q13).
6. `additionalContext` on `SessionStart` and `PreToolUse` with a code word the model is
   asked to repeat (Q13).
7. `/compact` for `PreCompact` matchers (Q13).
8. Bracketed paste + Enter, Escape mid-turn, `Interrupt` event (Q9).
9. `codex resume <id> -- "<prompt>"` (Q8), and the short rollout fixture (Q5).
