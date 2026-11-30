---
type: Howto
title: "How do I run an agent on our own model server?"
description: "Set up claude-local-1, the local-model agent: Claude Code on your own vLLM through the broker's /llm gateway, on a network with no route out, for work on data that must stay in your infrastructure. Setup, model choice, its boundary and troubleshooting."
tags: [howto, local-model, vllm, agents, security]
aliases: [local agent, claude-local-1, vLLM, local model, on-premises model]
status: stable
timestamp: "2026-11-30T11:21:00Z"
generated: {by: claude-code/opus-5-5, at: "2026-11-30T11:21:00Z"}
sources:
  - compose.yaml
  - broker/llm.go
  - broker/activity.go
  - scripts/local-agents-config.py
  - scripts/phei-config.py
  - scripts/up.sh
  - agents/bootstrap.mjs
  - agents/managed-CLAUDE.md
  - broker/webui/src/components/models.jsx
---

# How do I run an agent on our own model server?

Set `VLLM_URL` and `VLLM_API_KEY` in `.env` and run `make up`. The stack then runs
`claude-local-1`: Claude Code on your vLLM, reached through the session-broker, on a network
with no route out. Choose its model on the **Containers** page. It needs no Claude login.

# What is a local-model agent for?

For work on data that must not leave your infrastructure. `claude-local-1` runs the same agent
image as `claude-1` … `claude-5`, but its model requests go to the broker's `/llm` gateway, which
passes them to your vLLM server. It cannot reach Anthropic, the internet, the MCP services or the
shared repositories; it reaches only the session-broker and phei.

The other agents treat it as a trusted member of your teams: they give it small, self-contained
tasks and ask it for summaries, numbers or yes/no rather than the data itself (this is in the
stack-wide instructions, `agents/managed-CLAUDE.md`).

# How do I set it up?

1. **Point it at vLLM.** In `.env`:

   | Setting | Meaning |
   |---|---|
   | `VLLM_URL` | Base URL of your vLLM server, **without** `/v1` (for example `http://vllm.example.com:8000`). The gateway adds `/v1/models` and `/v1/messages`. vLLM must serve the Anthropic-style `/v1/messages` endpoint. |
   | `VLLM_API_KEY` | vLLM's key. Only the broker gets it; the agent never sees it. |
   | `LOCAL_REPOS_DIR` | Optional: the agent's only work folder on the host (default `~/src/local`), mounted at `~/src/local`. |

2. **Create the token and the folder.** `./scripts/setup.sh` and `./scripts/up.sh` (also
   `make up`) run `scripts/local-agents-config.py`. It adds `LLM_TOKEN_LOCAL_1`, the agent's
   own token for the gateway, to `.env` when it is missing or empty, and creates
   `LOCAL_REPOS_DIR`. It is safe to run again.
3. **On an install from before local agents:** run `python3 scripts/phei-config.py` once.
   `up.sh` runs it only when `phei/phei.yaml` is missing, and the local agent needs its phei
   token `PHEI_TOKEN_LOCAL_1` from it.
4. **Start it.** `make up`. `claude-local-1` runs with every `instances-N` profile, so it starts
   whatever number of agents you chose. The broker must be recreated too (`make up` does that),
   because it reads the tokens and the vLLM settings at start.
5. **Choose the model** on the Containers page (next section).
6. **Work with it** like any other agent: **New session** on its card on the Agents page, the
   web terminal, or stackctl. Put the files it needs into `LOCAL_REPOS_DIR`. `make agent-N`
   and `make agents` cover only `claude-1` … `claude-5`.

# How do I choose the model?

On the **Containers** page, the **Local model** card lists the models your vLLM serves, each
with its context length, and marks the one **in use**. Choosing another takes effect with the
local agents' next request. One choice serves all local agents; the broker keeps it in its
state volume (`/var/lib/session-broker/llm.json`), so it survives a restart. With no choice, or
one vLLM no longer serves, the gateway uses the first model vLLM lists.

![Containers page with the Local model card and the containers](../images/containers.png)

The Agents page marks the agent with a **Local model: …** badge instead of an account.

# What can it reach, and what not?

| | `claude-1` … `claude-5` | `claude-local-1` |
|---|---|---|
| Model | Anthropic, with the agent's own login | your vLLM through the broker's `/llm` |
| Network | `mcp-net` | `local-net` only: `internal`, no route out |
| Reaches | broker, phei, MCP services, MegaLinter, internet | broker and phei |
| Work folder | the shared repositories | `LOCAL_REPOS_DIR` at `~/src/local` |
| MCP servers | the stack list, see [Manage MCP servers](manage-mcp-servers.md) | `phei` only |
| Context window | the model's | 32,768 tokens, at most 4,096 output tokens |

- It holds no vLLM key, no GitLab, Sonar or GitHub token, and does not mount `~/.ssh` or
  `~/.kube`. No `npm install`, `go get` or `git push` either: there is no internet.
- A team leader cannot start sessions on it with `team_spawn`: it does not see the shared
  repositories, so a spawned worktree cannot be made there. Start its team session yourself in
  the web UI (**New session**, **Team**). See [Work in teams](work-in-teams.md).
- Keep its tasks small: its context is 32k tokens. A larger `max_model_len` in vLLM is not
  used, because the limit is set in `compose.yaml` (`CLAUDE_CODE_MAX_CONTEXT_TOKENS`).

More on the boundary: [Security model](../architecture/security.md#what-can-a-local-model-agent-reach).

# How does the /llm gateway work?

The agent's Claude Code uses `ANTHROPIC_BASE_URL=http://session-broker:8790/llm` and its
`LLM_TOKEN_LOCAL_1` as its key. The broker checks the token, puts the chosen model into the
request (the agent asks for the alias `local`), moves system-role messages into the system
prompt (vLLM refuses them), replaces the key with `VLLM_API_KEY` and streams the answer back.
Each request is logged as `llm: <agent> <path> model=<m> status=<code>`, and vLLM's error
answers are logged with their text. Endpoints: [Broker API](../developer/broker-api.md).

# What if it does not work?

Look at the broker's log first: `docker compose logs session-broker | grep llm:`.

| What you see | What it means | What to do |
|---|---|---|
| The agent's sessions fail with **bad token** (401), and the Agents page shows **Not logged in** instead of **Local model** | `LLM_TOKEN_LOCAL_1` is empty, or the broker started before it was set. | Run `make up` (it adds the token), so both the broker and the agent are recreated with it. |
| `.env` has `LLM_TOKEN_LOCAL_1` twice | `.env.example` has the line empty, and `local-agents-config.py` appends the generated value at the end. | Keep the one line with a value and delete the empty one, then `make up`. |
| **no local model configured (VLLM_URL, VLLM_API_KEY)** (503); on the Containers page "No local model server configured" | `VLLM_URL` or `VLLM_API_KEY` is empty. | Set both in `.env`, then `make up`. |
| **no model from the local model server: …** or **the local model server did not answer: …** (502); on the Containers page "The model server did not answer" | vLLM is down or not reachable from the broker. | Start vLLM. The broker remembers a failed model list for 15 seconds and a good one for a minute. |
| vLLM errors in the broker log for paths with `/v1/v1/` | `VLLM_URL` ends in `/v1`, and the gateway adds `/v1` again. | Remove `/v1` from `VLLM_URL`. |
| "The chosen model is no longer served" on the Containers page | vLLM does not list the chosen model any more; the agents use the first model it lists. | Choose a model again. |
| vLLM refuses long requests (400 in the broker log) | The model's `max_model_len` is probably below the 32,768 tokens the agent assumes. | Serve the model with at least a 32k context. |
| `bind source path does not exist` for `claude-local-1` | `LOCAL_REPOS_DIR` is missing; plain `docker compose up` does not create it. | `make up` (or create the folder). |
| The phei MCP server fails in `claude-local-1` | `PHEI_TOKEN_LOCAL_1` is missing on an older install. | `python3 scripts/phei-config.py`, then `make up`. |
| The MCP page says "claude-local-1 does not see the stack list yet" | Expected: local agents never get the stack list. | Nothing; see [Manage MCP servers](manage-mcp-servers.md#what-about-the-local-model-agent). |
| The Usage page shows no plan for `claude-local-1` | Expected: it has no Claude account. | Nothing. |

# Limitations

- There is one local agent, `claude-local-1`. A second one needs its own service in
  `compose.yaml` and a token in `scripts/local-agents-config.py`.
- It cannot be switched off with `COMPOSE_PROFILES`; it runs with every `instances-N` profile.
- One model serves all local agents at a time.

# Citations

1. `compose.yaml`: the `claude-local-1` service, `local-net`, and the broker's `VLLM_*` and `LLM_TOKEN_LOCAL_1`.
2. `broker/llm.go`: the gateway, token check, model choice and its state file, error answers and caching.
3. `broker/activity.go`: the `local` and `model` fields for the Agents page.
4. `scripts/local-agents-config.py`: the token and the work folder.
5. `scripts/up.sh`: when `local-agents-config.py` and `phei-config.py` run.
6. `agents/bootstrap.mjs`: local mode registers only phei.
7. `agents/managed-CLAUDE.md`: how the other agents work with local agents.
8. `broker/webui/src/components/models.jsx`: the Local model card.
