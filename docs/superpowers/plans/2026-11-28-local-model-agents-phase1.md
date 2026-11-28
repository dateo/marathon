# Local-Model Agents, Phase 1 Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** One agent container `claude-local-1` runs full Claude Code against our vLLM through a broker gateway, on a network with no route outside Docker, with the model chosen in the web UI.

**Architecture:** The session-broker gets `/llm/v1/messages` (+ `count_tokens`) on its hook listener: per-agent bearer tokens, the `model` field replaced by the selected model, streamed pass-through to vLLM with the broker's key. `claude-local-1` sits only on a new `internal: true` network `local-net`, which the broker and phei join as well. The web UI lists vLLM's models, sets the selection, and marks local agents.

**Tech Stack:** Go (broker, stdlib `net/http/httputil`), Python (config script, relay untouched), Node (bootstrap), Bash (entrypoint), React/Vitest (web UI), Go (tui host worker regexes), compose.

**Spec:** `docs/superpowers/specs/2026-11-28-local-model-agents-design.md` (sections 1–3 and "5. Phases", phase 1).

## Global Constraints

- **Phase 1 is test data only** (user decision). phei does not restrict local agents yet.
- Local agents reach **only the broker and phei** (user decision 2026-11-28, the spec's "Open" question). No MCP bridges, no shared repos, no browser MCPs, no cgc/graphify.
- `VLLM_API_KEY` exists only in the broker's environment. No agent container gets it.
- vLLM: `VLLM_URL` default `http://10.208.0.101:8000`, `Authorization: Bearer $VLLM_API_KEY`.
- Local agent environment (fixed in compose):
  - `ANTHROPIC_BASE_URL=http://session-broker:8790/llm`
  - `ANTHROPIC_AUTH_TOKEN=${LLM_TOKEN_LOCAL_1}`
  - `ANTHROPIC_MODEL`, `ANTHROPIC_DEFAULT_HAIKU_MODEL`, `ANTHROPIC_DEFAULT_SONNET_MODEL`, `ANTHROPIC_DEFAULT_OPUS_MODEL` and `CLAUDE_CODE_SUBAGENT_MODEL`, all set to `local`
  - `CLAUDE_CODE_MAX_OUTPUT_TOKENS=4096`
  - `CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1`
  - `STACK_LOCAL_MODEL=1`
  - `PHEI_URL=http://phei:7777`, `PHEI_AGENT=claude-local-1`, `PHEI_TOKEN=${PHEI_TOKEN_LOCAL_1}`
- Gateway auth: only `LLM_TOKEN_LOCAL_<n>` tokens, mapped to agent `claude-local-<n>`, compared in constant time. Anything else gets 401. The agent's `Authorization` header is never forwarded.
- Other paths under `/llm/` answer 404. Without `VLLM_URL` or `VLLM_API_KEY`, `/llm/*` answers 503 "no local model configured".
- Model selection persists in `/var/lib/broker/llm.json` (`{"model": "<id>"}`) on a new volume `broker_state`.
  - Default: the first model vLLM lists.
  - If the selected model is no longer listed: requests use the first listed model, and the API reports `stale: true`.
- The spec's `guardModel` (in `PUT /api/llm/model`) belongs to the guard, which is phase 3. Phase 1 sets only `model`.
- Usage: the relay already reports the transcript's tokens per model (`/relay/usage`). Phase 1 relies on that and adds no gateway accounting. Task 5's live test checks the Usage page.

## Review Focus

1. **A streamed response must reach Claude Code chunk by chunk, not buffered until the end.** Claude Code would sit idle for the whole answer otherwise. Covered by `TestLLMStreamsUnbuffered` in Task 1.
2. **A client that disconnects mid-stream must cancel the upstream vLLM request.** Otherwise the GPU keeps generating for nobody. Covered by `TestLLMClientGoneCancelsUpstream` in Task 1.
3. **An ordinary agent's tokens on `/llm` get 401.**
   - The tokens: `MCP_GATEWAY_KEY` (the hook token), a phei token, an empty bearer.
   - Covered by `TestLLMAuth` in Task 1.
4. **No path out from a local agent.**
   - It is attached to no network but `local-net`.
   - `local-net` is internal.
   - No env var of the local agent carries an external credential (GitLab, SonarQube, Sentry, vLLM).
   - Covered by `LocalAgentComposeTests` in Task 3, and live in Task 5.
5. **A rotated-away model.** The selected id vanished from `/v1/models`: requests still work on the first listed model, and the UI warns. Covered by `TestLLMSelectedModelRotatedAway` in Task 2.

---

### Task 1: Broker `/llm` gateway

**Files:**
- Create: `broker/llm.go`, `broker/llm_test.go`
- Modify: `broker/main.go` (field `llm *llmGateway` on `Broker`; construct in `main()` from env; route in `hookMux()`)

**Interfaces:**
- Produces:
  - `newLLMGateway(vllmURL, key, statePath string, environ []string) *llmGateway`. Tokens come from `environ` entries `LLM_TOKEN_LOCAL_<n>=<tok>` (non-empty), mapped to `claude-local-<n>`.
  - `(g *llmGateway) agentOf(r *http.Request) (string, bool)`
  - `(g *llmGateway) ServeHTTP(w, r)`: the proxy, mounted as `POST /llm/v1/messages` and `POST /llm/v1/messages/count_tokens`; `/llm/` gets 404.
  - `(g *llmGateway) IsLocal(agent string) bool`
  - `(g *llmGateway) configured() bool`
  - The model lookup used by the proxy, `(g *llmGateway) Current(ctx) (model string, stale bool, err error)`. Task 1 stubs it to the first listed model; Task 2 completes it.

- [ ] **Step 1: Write the failing tests** in `broker/llm_test.go`. A fake vLLM `httptest.Server` records the requests it receives.
  - `TestLLMAuth`:
    - no header → 401;
    - `Bearer <MCP_GATEWAY_KEY value>` → 401;
    - `Bearer wrong` → 401;
    - `Bearer <LLM_TOKEN_LOCAL_1>` → 200, and the fake saw `Authorization: Bearer <VLLM key>`, never the agent token.
  - `TestLLMReplacesModel`: body `{"model":"local","max_tokens":10,"messages":[…],"stream":false}`. The fake receives `"model":"<first listed id>"`, and every other field is byte-equal after JSON decoding.
  - `TestLLMOnlyKnownPaths`: `POST /llm/v1/complete` and `GET /llm/v1/messages` → 404 (or 405); `POST /llm/v1/messages/count_tokens` → forwarded to `/v1/messages/count_tokens`.
  - `TestLLMNotConfigured`: gateway built without key or URL → 503 with "no local model configured".
  - `TestLLMStreamsUnbuffered`:
    - The fake writes an SSE `event: message_start` and flushes, then blocks on a channel.
    - The client reads the first event before the test releases the channel (deadline 2 s).
  - `TestLLMClientGoneCancelsUpstream`: the client cancels its request after the first event, and the fake's `r.Context().Done()` fires within 2 s.

- [ ] **Step 2: Run the tests to make sure they fail**
  - Run: `cd broker && go test -run 'TestLLM' ./...`
  - Expected: FAIL (undefined `newLLMGateway`).

- [ ] **Step 3: Implement `broker/llm.go`**
  - Use `httputil.ReverseProxy` with `Rewrite`: set the URL to `VLLM_URL` + the path with the `/llm` prefix stripped; delete `Authorization`, `X-Api-Key` and `Anthropic-*` auth headers, then set `Authorization: Bearer <key>`. Use `FlushInterval: -1`.
  - The body is read with a 32 MiB limit, decoded into `map[string]json.RawMessage`, and `model` is set from `Current`. `Content-Length` must match the new body.
  - Use `subtle.ConstantTimeCompare` for tokens.
  - Log one line per request: agent, path, model, status.
  - Wire it in `main.go`:
    - config `VLLM_URL`, `VLLM_API_KEY`, `os.Environ()`, state `env("BROKER_STATE_DIR", "/var/lib/broker") + "/llm.json"`;
    - in `hookMux()`, add the two routes plus `mux.HandleFunc("/llm/", 404)`. They are not wrapped in the hook-token `auth`: the gateway has its own tokens, like `/hook/spawn`.

- [ ] **Step 4: Run the tests to make sure they pass**
  - Run: `cd broker && go test -race ./...`
  - Expected: PASS, the whole broker suite.

- [ ] **Step 5: Commit**
  - `gtt chore -m "Broker: /llm gateway to vLLM for local agents" -t 2h`

### Task 2: Model selection and local agents in activity

**Files:**
- Modify: `broker/llm.go`, `broker/llm_test.go`, `broker/main.go` (UI routes), `broker/activity.go` (`handleActivity`), `broker/Dockerfile` (state dir)

**Interfaces:**
- Consumes: the `llmGateway` from Task 1.
- Produces:
  - `type llmModel struct { ID string \`json:"id"\`; MaxLen int \`json:"maxModelLen"\` }`
  - `(g *llmGateway) Models(ctx) ([]llmModel, error)`: vLLM `GET /v1/models` (`data[].id`, `data[].max_model_len`), cached 60 s.
  - `(g *llmGateway) Current(ctx) (model string, stale bool, err error)`
  - `(g *llmGateway) Select(id string) error`: refuses an id that isn't listed; writes `llm.json` atomically (temp file + rename).
  - `GET /api/llm/models` (UI auth) returns `{configured, models: [llmModel], model, stale, error}`. `error` is set when vLLM can't be reached; the status is still 200, so the UI can show it.
  - `PUT /api/llm/model` takes `{model}` and returns 204; 400 if the model isn't listed; 503 if not configured.
  - Each agent in `/api/activity` gains `local: bool` and, when local, `model: string` (the current model).

- [ ] **Step 1: Write the failing tests**
  - `TestLLMSelectPersists`: `Select("b")` with the fake listing `a, b`, then a fresh gateway on the same state path → `Current` is `b`, not stale.
  - `TestLLMSelectRefusesUnknown`: `Select("zzz")` → error, and the file is unchanged.
  - `TestLLMSelectedModelRotatedAway`: the state says `b`, the fake now lists only `a` → `Current` = `a`, stale = true, and a proxied request carries `"model":"a"`.
  - `TestLLMModelsAPI`: `GET /api/llm/models` returns both models with `maxModelLen`; `PUT /api/llm/model {"model":"b"}` → 204; `{"model":"x"}` → 400.
  - `TestActivityMarksLocalAgents`: activity reports for `claude-1` and `claude-local-1` → only the second has `local: true` and `model: "a"`.

- [ ] **Step 2: Run the tests to make sure they fail**
  - Run: `cd broker && go test -run 'TestLLM|TestActivityMarksLocal' ./...`
  - Expected: FAIL.

- [ ] **Step 3: Implement.**
  - The models cache is guarded by the gateway mutex.
  - `handleActivity` adds the two keys from `b.llm.IsLocal(act.Agent)`. Read `Current` once per request, with a 3 s context, so a dead vLLM never blocks activity.
  - Dockerfile: create `/var/lib/broker` owned by `65532:65532` in the final image, so the named volume inherits that owner. Distroless has no shell: build the directory in the build stage and `COPY --chown=65532:65532` it.

- [ ] **Step 4: Run the tests to make sure they pass**
  - Run: `cd broker && go test -race ./...`
  - Expected: PASS.

- [ ] **Step 5: Commit**
  - `gtt chore -m "Broker: choose the local model; activity marks local agents" -t 1h30m`

### Task 3: Compose, tokens, agent image and host worker

**Files:**
- Modify:
  - `compose.yaml`
  - `.env.example`
  - `agents/agent-entrypoint.sh`
  - `agents/bootstrap.mjs`
  - `scripts/phei-config.py` (`PHEI_TOKEN_LOCAL_1` in `TOKENS`, with its hash under `token_sha256`)
  - `tui/docker.go` (`agentRe` becomes `^claude-(local-)?\d+$`)
  - `tui/hostterm.go` (`termAgentRe` likewise)
- Create: `scripts/local-agents-config.py` (adds `LLM_TOKEN_LOCAL_1=llm_<urlsafe 32>` to `.env` if missing, mode 600, and creates `LOCAL_REPOS_DIR` if missing)
- Tests: `tests/test_stack.py` (new class `LocalAgentComposeTests`; bootstrap and entrypoint tests), `tui/*_test.go`

**Interfaces:**
- Consumes: the broker env names from Tasks 1–2 (`VLLM_URL`, `VLLM_API_KEY`, `LLM_TOKEN_LOCAL_1`, `BROKER_STATE_DIR`).
- Produces: service `claude-local-1`, network `local-net`, volumes `claude_local_1_home`, `claude_local_1_state`, `broker_state`.

- [ ] **Step 1: Write the failing tests** in `tests/test_stack.py`. `LocalAgentComposeTests` loads `compose.yaml` with PyYAML.
  - `test_local_net_is_internal`: `networks['local-net']['internal'] is True`.
  - `test_local_agent_only_on_local_net`: `claude-local-1` has `networks == ['local-net']`; `session-broker` and `phei` have both `mcp-net` and `local-net`. No other service is on `local-net`.
  - `test_local_agent_environment`:
    - every Global Constraints value is present;
    - none of `VLLM_API_KEY`, `GITLAB_PERSONAL_ACCESS_TOKEN`, `GITLAB_TOKEN`, `SONARQUBE_TOKEN`, `SENTRY_AUTH_TOKEN`, `GITHUB_PERSONAL_ACCESS_TOKEN` is present;
    - `MCP_GATEWAY_KEY` is present (the broker's hooks and relay need it).
  - `test_only_the_broker_holds_the_vllm_key`: across all services, `VLLM_API_KEY` appears only in `session-broker`.
  - `test_local_agent_mounts`:
    - targets include `/opt/claude-shared-skills` (ro) and `…/src/local` (the `LOCAL_REPOS_DIR` bind);
    - nothing targets `.ssh`, `.kube`, `env.sh`, `src/gitlab.autonubil.net`, `src/github.com` or `/etc/claude-stack`.
  - `test_local_agent_runs_with_every_instances_profile`: the profiles list `instances-1` … `instances-5`.
  - `test_broker_state_volume`: `broker_state:/var/lib/broker` is among the session-broker volumes.
  - `PheiAgentTests.test_bootstrap_local_registers_only_phei`: `STACK_LOCAL_MODEL=1` → `mcpServers` keys are exactly `['phei']`, and `hasCompletedOnboarding` is `true`.
  - `test_entrypoint_skips_browser_plugin_for_local_agents`: `grep` that the plugin block is guarded by `STACK_LOCAL_MODEL`.
  - `test_phei_config_has_a_token_for_the_local_agent`: run `phei-config.py` on a temp `.env` → `PHEI_TOKEN_LOCAL_1` added, and its sha256 is in `token_sha256`.
  - `test_local_agents_config_adds_token_once`: running twice leaves one `LLM_TOKEN_LOCAL_1` line, the file is mode 600, and `LOCAL_REPOS_DIR` gets created.
  - tui: `agentRe` matches `claude-local-1` and `claude-3`, not `claude-local-x` or `session-broker`. The same for `termAgentRe`.

- [ ] **Step 2: Run the tests to make sure they fail**
  - Run: `python3 -m pytest tests/test_stack.py -k 'Local or local' -q; (cd tui && go test ./...)`
  - Expected: FAIL on the new tests. The pre-existing failure `ComposeTests.test_agent_mounts` is known; leave it alone.

- [ ] **Step 3: Implement.**
  - `claude-local-1`:
    - `extends: agent-base` with its own `environment` (not `*agent-env`), `networks: [local-net]`, `hostname: claude-local-1`;
    - `depends_on: [session-broker, phei]`;
    - volumes: the two named volumes, `*shared-skills`, `*git-config`, `*go-sdk`, and `${LOCAL_REPOS_DIR:-${HOME}/src/local}` → `/home/${USER_NAME:-developer}/src/local`.
    - `extends` merges the base's `volumes` and `depends_on`. Override both explicitly, and check with `docker compose config` that the merged service has no bridge `depends_on` and none of the shared mounts.
    - If `extends` can't drop them, give the service its own build/image keys instead of `extends`. Record that choice as a Ruling.
  - Broker:
    - add `VLLM_URL: ${VLLM_URL:-http://10.208.0.101:8000}`, `VLLM_API_KEY: ${VLLM_API_KEY:-}`, `LLM_TOKEN_LOCAL_1: ${LLM_TOKEN_LOCAL_1:-}`;
    - volume `broker_state:/var/lib/broker`;
    - networks `[mcp-net, local-net]`.
  - phei: networks `[mcp-net, local-net]`.
  - Entrypoint: wrap the plugin block in `if [[ "${STACK_LOCAL_MODEL:-}" != 1 ]]`.
  - Bootstrap: with `STACK_LOCAL_MODEL=1`, register only `managed.phei` (remove the other managed and fallback entries it added before), and set `settings.hasCompletedOnboarding = true`.
  - `.env.example`: document `VLLM_URL`, `VLLM_API_KEY`, `LLM_TOKEN_LOCAL_1`, `LOCAL_REPOS_DIR`.

- [ ] **Step 4: Run the tests to make sure they pass**
  - Run: `python3 -m pytest tests/test_stack.py -q; (cd tui && go test ./...); docker compose config -q`
  - Expected: all new tests pass. The only failure is the known `test_agent_mounts`. `compose config` exits 0.

- [ ] **Step 5: Commit**
  - `gtt chore -m "Compose: claude-local-1 on internal local-net, broker holds the vLLM key" -t 2h`

### Task 4: Web UI, Models section and local agents

**Files:**
- Create: `broker/webui/src/components/models.jsx`, `broker/webui/src/components/models.test.jsx`
- Modify:
  - `broker/webui/src/pages/Containers.jsx` (Models section above the services card)
  - `broker/webui/src/pages/Agents.jsx`, `Agents.test.jsx`
  - the API helper that the other pages use for `fetch`
- Then rebuild the bundle into `broker/web`.

**Interfaces:**
- Consumes: `GET /api/llm/models`, `PUT /api/llm/model`, and activity `local`/`model` (Task 2).
- Produces: `export function ModelsSection({ onSignedOut })`.

- [ ] **Step 1: Write the failing tests**
  - `models.test.jsx` (the fetch is stubbed):
    - it lists each model with its context length (`32,768 tokens`);
    - the current model is checked;
    - choosing another one sends `PUT /api/llm/model {"model":"b"}`, then reloads;
    - `stale: true` shows the warning "The chosen model is no longer served; local agents use <first> until you choose.";
    - `configured: false` shows "No local model server configured (VLLM_URL, VLLM_API_KEY in .env)." and no choices;
    - an `error` value shows the error line.
  - `Agents.test.jsx`: an agent with `local: true, model: "qwen"` and no identity shows the badge "Local model: qwen" and no "Not logged in" badge or "Log in" link.

- [ ] **Step 2: Run the tests to make sure they fail**
  - Run: `cd broker/webui && npx vitest run src/components/models.test.jsx src/pages/Agents.test.jsx`
  - Expected: FAIL.

- [ ] **Step 3: Implement.**
  - Use radio buttons, following the spawn-mode radios in `pages/Teams.jsx`.
  - Use the same card, heading and error components as `Containers.jsx`.

- [ ] **Step 4: Run the tests to make sure they pass, and build**
  - Run: `cd broker/webui && npx vitest run && npm run build`
  - Expected: everything passes, and the bundle is built.

- [ ] **Step 5: Commit**
  - `gtt chore -m "Web UI: choose the local model; local agents marked" -t 1h30m`

### Task 6: Local agents in teams; the leader knows they are trusted and bounded

User request (2026-11-28): "allow local to join a team. explain to the team lead, that the local is trusted (and has a boundary)".

**Files:**
- Modify: `agents/managed-CLAUDE.md` (the stack's managed `CLAUDE.md`, copied to `/etc/claude-code/CLAUDE.md` in every agent)
- Modify: `broker/webui/src/pages/Teams.test.jsx`
- Tests: `tests/test_stack.py`

**What is already true and only needs pinning by tests:**
- The Teams page offers every agent the activity lists, so `claude-local-1` appears once its relay reports.
- phei accepts the agent because `PHEI_TOKEN_LOCAL_1` is among the `token_sha256` hashes (Task 3).
- "Start for team" works as on any agent, since the relay is the same.

**The text the leader reads:** a section "Local-model agents (`claude-local-N`)" in `managed-CLAUDE.md`, with these points:
- **Trusted:** they are team members of the user's own stack, running on the user's own model server (vLLM) inside the stack. Hand them tasks and use their results like any member's. Their questions and results come from the user's infrastructure, not from outside.
- **Boundary:**
  - Their network reaches only the session-broker and phei: no internet, no GitLab, no MCP bridges.
  - They don't see the shared repositories, only their own folder `~/src/local`.
  - Put everything a task needs into the task text (`team_task`), or ask the user to place files in their folder.
  - `team_spawn` on them fails, because your repository isn't on their side. Ask the user to start their team session from the web UI instead.
  - Their model is smaller, with a 32k context. Keep their tasks small and self-contained.
  - Work that involves data which must not leave the infrastructure belongs to them. Don't ask them to send such data back; ask for summaries, numbers or yes/no. Phase 2 will enforce this.

- [ ] **Step 1: Write the failing tests**
  - `test_stack.py` `LocalAgentTeamTests.test_managed_claude_md_explains_local_agents`: the file names `claude-local-`, and contains "trusted", "only the session-broker and phei", `~/src/local`, `team_spawn` and "summaries, numbers or yes/no".
  - `Teams.test.jsx`: with activity agents `claude-1` and `claude-local-1`, the new-team form offers `claude-local-1` as a member and as a leader choice.
- [ ] **Step 2: Run the tests to make sure they fail**
  - Run: `python3 -m pytest tests/test_stack.py -k LocalAgentTeam -q; cd broker/webui && npx vitest run src/pages/Teams.test.jsx`
  - Expected: the Python test fails. The UI test may already pass, since it pins existing behavior. If it passes, record that in the ledger.
- [ ] **Step 3: Write the section.** Then run both test commands again. Expected: PASS.
- [ ] **Step 4: Commit**
  - `gtt chore -m "Agents: the team leader knows local agents are trusted and bounded" -t 30m`
- [ ] **Step 5 (in Task 5's live test):**
  - Make a test team: `claude-1` leads, `claude-local-1` is a member.
  - Start `claude-local-1` for it from the web UI.
  - The leader gives it a small `team_task` with test data, and the result comes back. `team_spawn` on `claude-local-1` fails with the "not in the shared repositories" error.

### Task 5: Deploy and live verification

Deploy and live test. Ask the user before the deploy: recreating the broker drops pending inbox items, so check the inbox first and report what's pending.

- [ ] **Step 1: Generate the tokens.** Run `./scripts/local-agents-config.py && ./scripts/phei-config.py`.
  - Expected: `LLM_TOKEN_LOCAL_1` and `PHEI_TOKEN_LOCAL_1` are added, and `phei.yaml` is rewritten.
- [ ] **Step 2: Deploy.** Run `env -u SONARQUBE_TOKEN -u SENTRY_AUTH_TOKEN SHARED_REPOS_DIR=/home/czeumer/src/gitlab.autonubil.net ./scripts/up.sh`.
  - Expected: phei, session-broker and claude-local-1 are created or recreated. The other agents are recreated only if their config changed (compose decides).
- [ ] **Step 3: Check that there's no way out.** In `claude-local-1`:
  - `curl -sS -m 5 https://api.anthropic.com` fails (no route or DNS);
  - `curl -m 5 http://10.208.0.101:8000/v1/models` fails;
  - `curl -m 5 http://gitlab-mcp:8000/mcp` fails (name unknown);
  - `curl -sS -m 5 http://phei:7777/healthz` and `http://session-broker:8790/healthz` succeed.
- [ ] **Step 4: Check that the gateway works.**
  - Start a session in the web UI on `claude-local-1`, prompting "Read README.md in your home and tell me its first line" (or any file).
  - Expected:
    - it completes with a tool call;
    - the broker log shows `/llm/v1/messages` lines for `claude-local-1` with the selected model;
    - no `/llm/` 404 lines. If there are any, add the paths Claude Code needs and ledger a Ruling.
- [ ] **Step 5: Check the UI.**
  - The Models section lists vLLM's models. Switching the model takes effect on the next request without a restart (broker log).
  - The Agents page shows "Local model: <id>".
  - The Usage page lists the local model's tokens. If the relay doesn't report them, ledger it as a finding for a follow-up.
- [ ] **Step 6: Update the spec.**
  - Status: "approved; phase 1 implemented".
  - Under "Open", record the answer: broker and phei only.
  - Commit with gtt.
