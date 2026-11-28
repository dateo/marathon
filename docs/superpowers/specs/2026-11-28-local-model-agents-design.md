# Local-model agents: design

Date: 2026-11-28. Status: approved; phase 1 implemented and deployed 2026-11-28 (plan: `docs/superpowers/plans/2026-11-28-local-model-agents-phase1.md`).

## Intent

Some work touches data that **must not leave our infrastructure**. That work runs in
**dedicated agent containers** (`claude-local-N`) whose Claude Code talks only to our own
model (vLLM), never to Anthropic, and whose network cannot reach the outside. The ordinary
agents (`claude-N`, Anthropic) stay as they are.

The two kinds work together through **phei's agent teams**: an Anthropic session leads or
belongs to a team, and hands work that needs the sensitive data to a local agent as a phei
task. The local agent may do anything inside its container. What it sends back towards the
Anthropic side may only be **summaries, numbers and yes/no**, never the data itself.

The session-broker manages it: it is the local agents' only model gateway, it holds the vLLM
key, and the web UI chooses which model they use (models are rotated on the vLLM server).

## Goals

1. `claude-local-N` agent containers: full Claude Code (tmux, terminal, inbox, phei), backed
   by our vLLM through the broker.
2. Their network reaches only the broker, phei and an explicit list of internal services.
3. The broker is the model gateway: per-agent tokens, the vLLM key only in the broker, the
   model chosen in the web UI and switchable without restarting anything.
4. Results leaving a local agent through phei are restricted to structured, non-sensitive
   content; free-text summaries are checked by our own model and held for the human when
   flagged.
5. Local agents appear in the web UI like the others, marked as local, with their model.

## Non-goals

- No model choice for ordinary sessions or agents. `claude-N` keep Anthropic only.
- No LiteLLM or API translation: vLLM 0.19 serves Anthropic's `/v1/messages` itself (tested,
  including tool use and thinking blocks).
- No other model servers for now (one vLLM endpoint).

## Anti-goals (failure even if it "works")

- Any path by which a local agent's data reaches Anthropic or another external service:
  model calls, telemetry, web search, browser MCPs, the shared workspace, phei channels that
  are external clouds (Teams, Outlook, Slack, WhatsApp, Signal), or free-text results.
- The vLLM key in any agent container.
- An ordinary agent able to use the `/llm` gateway, or a local agent able to reach Anthropic.

## Facts this rests on (verified 2026-11-28)

- vLLM at `http://10.208.0.101:8000`, version `0.19.0`, requires `Authorization: Bearer
  $VLLM_API_KEY`. `/v1/models` currently lists `qwen3.8-27b-abliterated`,
  `max_model_len` 32768. `/v1/messages` (Anthropic format) works, with `tool_use`.
- Real Claude Code (2.1.x) completed a Read-tool task against it in 2 turns (~19 s) with
  `ANTHROPIC_BASE_URL`, `ANTHROPIC_AUTH_TOKEN`, `ANTHROPIC_MODEL` and the
  `ANTHROPIC_DEFAULT_{HAIKU,SONNET,OPUS}_MODEL` / `CLAUDE_CODE_SUBAGENT_MODEL` all set to the
  model, `CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1`, and **`CLAUDE_CODE_MAX_OUTPUT_TOKENS=
  4096`**. Without the output cap it fails: Claude Code requests 32000 output tokens, which
  exceeds the 32k context.
- `VLLM_API_KEY` is in `.env` (not tracked, mode 600).
- The stack today: compose project `claude-dev-stack`, agents `claude-1..5` from
  `local/claude-tmux`, networks: one bridge `mcp-net`; phei service (internal); session-broker
  (hook listener :8790 inside, UI :8791 published on the WireGuard address); host worker
  `stackctl serve` as a systemd user service; phei teams with leader chosen by the user
  (`POST /api/teams/{team}/leader`, pinned).

## Approaches considered

| | How | Trade-off | Chosen |
|---|---|---|---|
| A | Local agents call vLLM directly | Least work; vLLM key in every local agent, model change needs container recreation, no central check | no |
| **B** | **The broker is the gateway** (`/llm`), pass-through to vLLM | Key in one place, model switchable in the UI, enforcement and usage in one place; the broker sits in the path of every model call and must stream reliably | **yes** (user, 2026-11-28) |
| C | LiteLLM service | Routing/keys/logging built in; extra component, model changes through its admin API; only pays off with several model servers | no |

Earlier rejected: a model choice for any session (does not meet "must not leave"); switching
the whole stack to the local model (loses Anthropic where it is allowed).

## Design

### 1. Compose: `claude-local-N`

- Services `claude-local-1` … (as many as the profile enables; start with one), same image
  `local/claude-tmux`, own named volumes `claude_local_N_home`, `claude_local_N_state`.
  Hostname `claude-local-N`.
- **No Anthropic login.** Environment, fixed in compose:
  - `ANTHROPIC_BASE_URL=http://session-broker:8790/llm`
  - `ANTHROPIC_AUTH_TOKEN=${LLM_TOKEN_LOCAL_N}` (per-agent token, generated like the phei
    tokens by a setup script into `.env`)
  - `ANTHROPIC_MODEL`, `ANTHROPIC_DEFAULT_HAIKU_MODEL`, `…_SONNET_MODEL`, `…_OPUS_MODEL`,
    `CLAUDE_CODE_SUBAGENT_MODEL` = `local` (an alias; the broker substitutes the real model)
  - `CLAUDE_CODE_MAX_OUTPUT_TOKENS=4096`, `CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1`
  - phei: `PHEI_URL`, `PHEI_AGENT=claude-local-N`, `PHEI_TOKEN=${PHEI_TOKEN_LOCAL_N}`,
    `PHEI_RESTRICTED=1` is not needed (phei knows restricted agents by name, section 4).
- **Network:** a new network `local-net` with `internal: true` (no route outside Docker).
  The local agents are only on `local-net`. `session-broker` and `phei` join `local-net` in
  addition to `mcp-net`. Further services on `local-net` only as listed in "Open", by default
  none.
- **Workspace:** not `SHARED_REPOS_DIR`. A separate host directory `LOCAL_REPOS_DIR`
  (read-write, only for local agents). Ordinary agents never mount it. Optionally, selected
  shared repos read-only (builder's call how to express the list).
- **Mounts left out** for local agents: the shared skills dir is fine (read-only, ours);
  `~/.ssh`, `~/.kube`, git config, Go paths: builder's call, but nothing that grants access to
  external services (e.g. GitHub over ssh is moot without a route anyway).
- **Bootstrap:** local agents register only `phei` as MCP server (plus internal MCP bridges if
  listed under "Open"). No browser MCPs (no playwright, chrome-devtools, chrome-devtools-local),
  no cgc/graphify unless listed. `bootstrap.mjs` decides by an env flag set only for local
  agents (e.g. `STACK_LOCAL_MODEL=1`).
- **Hooks:** as for the other agents (phei hooks + broker's non-blocking hooks).

### 2. Broker: `/llm` gateway

- On the hook listener (`:8790`, internal only): `POST /llm/v1/messages`,
  `POST /llm/v1/messages/count_tokens`. Other paths under `/llm`: 404. (Builder verifies with
  a real Claude Code run which paths it calls; add only what it needs.)
- **Auth:** `Authorization: Bearer <LLM_TOKEN_LOCAL_N>`; the broker maps token → agent. Only
  tokens of local agents exist; anything else 401. Constant-time compare.
- **Forwarding:** to `VLLM_URL` (`http://10.208.0.101:8000`) with `Authorization: Bearer
  $VLLM_API_KEY`; the agent's auth header is never forwarded. The JSON body's `model` is
  replaced by the currently selected model; the rest passes unchanged. Responses stream
  through unbuffered (SSE; `httputil.ReverseProxy` with `FlushInterval: -1` or equivalent);
  client disconnect cancels the upstream request.
- **Usage:** input/output tokens per agent and model, taken from the response (`usage` in
  non-streamed responses, `message_start` / `message_delta` in streams), added to the existing
  usage store so the Usage page shows local models too.
- **Model selection:**
  - `GET /api/llm/models` (UI listener, signed in): vLLM's `/v1/models` (id,
    `max_model_len`) plus the current selection.
  - `PUT /api/llm/model` `{model, guardModel}`: sets the agent model and the guard model
    (section 4). Must be one of the listed models.
  - Persisted in a small JSON file on a new named volume for the broker (e.g. `broker_state`
    at `/var/lib/broker`), so a broker restart keeps the choice. Default when unset: the first
    model vLLM lists.
  - When the selected model disappears from vLLM (rotation), requests use the first listed
    model and the UI shows a warning until the user chooses.
- **Config:** `VLLM_URL`, `VLLM_API_KEY`, `LLM_TOKEN_LOCAL_N` → broker environment from
  `.env`. The broker is the only container with `VLLM_API_KEY`.

### 3. Web UI

- **Models** (new section, e.g. on the Containers page or its own page): the models vLLM
  serves with their context length, the current agent model and guard model, a choice to
  change them, and the warning from 2.
- **Agents page:** local agents carry a "Local model" badge with the model name; the
  "Not logged in" / "Log in" offer (added 2026-11-28) does not apply to them.
- **New session:** works for local agents as for the others. The resume picker lists their
  sessions too (they are just agents to the host worker).
- **Teams:** using local agents in teams relies on phei's team UI work (adoption doc, Teams
  page). Not part of this design beyond what section 4 needs.

### 4. phei: restricted agents and the result guard (upstream change)

Enforcement has to sit in phei, because team messages and task results go from the local
agent to phei over MCP, not through the broker.

- **Restricted agents** are marked by a **flag on their phei token** (in phei's config), not by
  name: the agent name comes from `PHEI_AGENT` / `X-Phei-Agent`, which the agent sets itself,
  and a local agent may do anything inside its container, including claiming to be `claude-1`.
  The token comes from `.env` and cannot be changed from inside. (Decided by Claude, not
  discussed.)
- **The only way out is the structured, checked task result.** Every other way phei shows a
  restricted agent's text to unrestricted agents is closed (decided with the user,
  2026-11-28):
  - **Views:** in `team_status` and any other view for an unrestricted viewer, a restricted
    member's run (title, summary, message, step) and its tasks' free-text results appear only
    as "restricted" (role, state and pressure stay visible). Results reach the delegating
    agent only through the guarded result below.
  - **Questions:** a restricted agent's questions (`ask_user`, permission prompts and
    AskUserQuestion through phei's hooks) **always go straight to the human**, never held for
    a team leader, whoever leads.
  - **Progress** (`notify_*`): text only to internal routes (see Channels).
  - **Delegation:** a restricted agent may `team_task delegate` only to restricted agents (or
    restricted workers); `team_question answer` is refused for it.
  - **Messages:** `team_message` from a restricted to an unrestricted agent is refused.
  - Everything **between restricted agents** is not restricted.
- **The structured result** of a `team_task` completed by a restricted agent for an
  unrestricted one: `{status: done|failed, answer: yes|no|null, numbers: {name: number},
  summary: string}`. Anything else is refused. `numbers` keys are short names (letters,
  digits, `_`, up to 40 characters) and the values must be numbers; customer or account
  numbers pass as numbers, which is within "numbers" as the user defined it (decided by
  Claude; tighten if wanted).
- **The guard:** `status`, `answer` and `numbers` values pass. The `numbers` keys and the
  `summary` are checked before delivery:
  phei calls a configured check endpoint (`guard_url`, here the broker:
  `POST /llm/guard` with phei's own token) which asks the guard model whether the text
  contains sensitive content (personal or customer data, credentials, source code, raw
  records, identifiers). Pass → delivered. Flagged → held, and the human gets a phei question
  in the inbox ("Release this summary to <leader>?" with the text and the guard's reason);
  approve → delivered, deny → the leader gets the result without `summary`. Guard
  unreachable → treated as flagged.
- **Channels:** questions from restricted agents only go to routes whose driver is internal
  (inbox, and self-hosted ones such as Matrix or Rocket.Chat when configured). External-cloud
  drivers are skipped for them. Builder's call how phei marks a driver as internal (config
  flag per route or driver).
- **Leader:** a restricted agent never leads a team with unrestricted members (phei refuses;
  otherwise team questions from Anthropic agents would flow through it, and its answers out).

### 5. Phases

1. Compose `claude-local-1` + `local-net` + broker `/llm` gateway + model selection API and UI.
   Usable on its own (interactive local agent, no teams). **Phase 1 handles test data only**
   (decided with the user): until phase 2 ships, phei does not restrict local agents, so no
   real sensitive data goes into them before then.
2. phei upstream: restricted agents, structured results, guard hook, internal-only channels.
3. Broker `/llm/guard`, and the web UI showing held summaries (they are phei questions, so the
   existing phei inbox mirroring already shows them).

## Testing

- Broker: gateway auth (only local tokens), model substitution, streaming pass-through
  (a fake vLLM that streams SSE), usage accounting, model selection persistence and the
  rotation fallback.
- Stack tests: compose has `local-net` internal, local agents only on it, no `VLLM_API_KEY`
  in agent environments, no browser MCPs registered for local agents.
- Live: a local agent completes a tool task through the broker; from inside it,
  `curl https://api.anthropic.com` and any external host fail (no route).
- phei: restricted results refused unless structured; guard pass/flag/unreachable; channel
  filtering; restricted leader refused; an unrestricted viewer's `team_status` shows a
  restricted member's run and results only as "restricted"; a restricted member's question
  skips the leader; delegation and messages to unrestricted agents refused; a restricted
  token cannot pass as unrestricted by changing `X-Phei-Agent`.

## Open (to the user)

- Which internal services may local agents reach besides the broker and phei? **Answered
  2026-11-28: none for now** (broker and phei only).
- Found in phase 1's live test:
  - Claude Code does not know the model alias `local` and assumed a 1M window. `CLAUDE_CODE_MAX_CONTEXT_TOKENS=32768` is set for now; it needs adjusting when vLLM serves a model with another `max_model_len`.
  - Claude Code sends some instructions as a `system` role inside `messages`, which vLLM refuses. The gateway moves them into the `system` prompt.

## Left to the builder

Marked "builder's call" above, plus: token generation script details, UI placement and
wording of the Models section, the exact guard prompt, how many local agents the compose
profile offers.
