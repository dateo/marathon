---
type: Howto
title: "How do I run an agent on our own model server?"
description: "Set up local-model agents that run Claude Code on your own model server (vLLM, Ollama or OpenAI-compatible) through the broker's /llm gateway, for work on data that must stay in your infrastructure."
tags: [howto, local-model, vllm, agents, security]
aliases: [local agent, claude-local-1, vLLM, local model, on-premises model]
status: stable
generated: {by: claude-code/opus-5-5, at: "2026-12-11T18:10:00Z"}
sources:
  - {id: compose, resource: ../../compose.yaml, title: "The local-agent templates, local-net, the context limits and the broker's VLLM_*"}
  - {id: llm, resource: ../../broker/llm.go, title: "The /llm gateway, servers, model choices and their state file"}
  - {id: llmapi, resource: ../../broker/llmapi.go, title: "The web UI's model server endpoints"}
  - {id: llmopenai, resource: ../../broker/llmopenai.go, title: "The translation for OpenAI-compatible servers"}
  - {id: llmstats, resource: ../../broker/llmstats.go, title: "The per-agent answer times and their medians"}
  - {id: activity, resource: ../../broker/activity.go, title: "The local and model fields for the Agents page"}
  - {id: term, resource: ../../broker/term.go, title: "No web terminal for a local agent"}
  - {id: agents-config, resource: ../../scripts/agents-config.py, title: "The local agents' services, tokens and work folder"}
  - {id: hookauth, resource: ../../broker/hookauth.go, title: "Each agent's own hook token, and what a fenced local agent may not reach"}
  - {id: phei-config, resource: ../../scripts/phei-config.py, title: "phei's PHEI_TOKEN_LOCAL_<n> tokens"}
  - {id: up, resource: ../../scripts/up.sh, title: "make up runs agents-config.py and phei-config.py"}
  - {id: env-example, resource: ../../.env.example, title: "LOCAL_AGENT_COUNT, LOCAL_REPOS_DIR and LOCAL_AGENT_ACCESS"}
  - {id: bootstrap, resource: ../../agents/bootstrap.mjs, title: "A fenced local agent registers only phei"}
  - {id: managed-claude, resource: ../../agents/managed-CLAUDE.md, title: "How the other agents work with local agents"}
  - {id: models, resource: ../../broker/webui/src/components/models.jsx, title: "The Local models card"}
---

# How do I run an agent on our own model server?

Set `VLLM_URL` and `VLLM_API_KEY` in `.env` and run `make up`, or add a model server on the
**Containers** page (admins). The stack then runs `claude-local-1`: Claude Code on your own
model, reached through the session-broker, on a network with no route out.[^compose] Choose its model on
the same page. It needs no Claude login. For more local agents, raise `LOCAL_AGENT_COUNT`
(Containers page, **Agents** card); each can use another model.[^agents-config]

# What is a local-model agent for?

For work on data that must not leave your infrastructure, and for running agents without a cloud
account: a stack can run on local models only (`AGENT_COUNT=0`). It is also where work goes when
a Claude account reaches its limit, instead of another account
([Intended use](../intended-use.md)).

The model server can also be a hosted provider with an OpenAI-compatible API, such as OpenAI
(GPT and Codex models): add it on the **Containers** page as an OpenAI-compatible server with
the provider's API key. The broker sends the requests, so the agent still has no route out, but
the data then goes to that provider. `claude-local-1` runs the same agent
image as `claude-1` … `claude-N`, but its model requests go to the broker's `/llm` gateway, which
passes them to your vLLM server. It cannot reach Anthropic, the internet, the MCP services or the
shared repositories; it reaches only the session-broker and phei.

The other agents treat it as a trusted member of your teams: they give it small, self-contained
tasks and ask it for summaries, numbers or yes/no rather than the data itself (this is in the
stack-wide instructions, `agents/managed-CLAUDE.md`).[^managed-claude]

# How do I set it up?

1. **Point it at vLLM.** In `.env`:

   | Setting | Meaning |
   |---|---|
   | `VLLM_URL` | Base URL of your vLLM server (for example `http://vllm.example.com:8000`). The gateway adds `/v1/models` and `/v1/messages`; a trailing `/v1` is ignored. vLLM must serve the Anthropic-style `/v1/messages` endpoint. |
   | `VLLM_API_KEY` | vLLM's key. Only the broker gets it; the agent never sees it. |
   | `LOCAL_REPOS_DIR` | Optional: the agent's own work folder on the host (default `~/src/local`), mounted at `~/src/local`. |
   | `LOCAL_AGENT_ACCESS` | `isolated` (default): the local agents see only `LOCAL_REPOS_DIR`. `shared`: they work like `claude-N`, only with your model: the Claude agents' network (internet, the MCP servers such as GitLab, the browsers), their tokens and stack MCP list, and their folders (shared repositories, SSH, kube, Go, `agent-mounts.yaml`), so you can share files with them. Their data is then no longer kept on your infrastructure: use `shared` only when the local agents do not handle data that must stay there. `make up` applies a change.[^env-example] |

2. **Create the tokens and the folder.** `./scripts/setup.sh` and `./scripts/up.sh` (also
   `make up`) run `scripts/agents-config.py` and `scripts/phei-config.py`.[^up] They add
   `LLM_TOKEN_LOCAL_<n>`, each local agent's own token for the gateway, and its phei token
   `PHEI_TOKEN_LOCAL_<n>` to `.env` when missing or empty, and create `LOCAL_REPOS_DIR`.[^phei-config]
   They are safe to run again.
3. **Start it.** `make up`. `LOCAL_AGENT_COUNT` (default 1) says how many local agents run;
   0 switches them off. The broker must be recreated too (`make up` does that), because it
   reads the tokens and the vLLM settings at start.
4. **Choose the model** on the Containers page (next section).
5. **Work with it** in its conversation: **New session** on its card on the Agents page opens
   the new session as a conversation once it has started. The web UI has no terminal for a
   local agent (no **tmux** button, no **Terminal** in the conversation; the broker refuses
   `/api/term` for it), so answer and write to it there.[^term] Put the files it needs into
   `LOCAL_REPOS_DIR`. `make agent-N`
   and `make agents` cover only `claude-1` … `claude-N`.

# Which model servers can I use?

The vLLM from `.env` is the first server. Admins add more on the **Containers** page, **Local
models** card, **Add a model server**: a name, the type, the URL and, if the server wants one, an
API key. The key is write-only: the page shows only that one is set, and only the broker holds
it. Changing a server's URL needs its key again: the saved key goes only to the address it was
entered for. The broker must reach the URL; the agents never do. Add only servers in your own
infrastructure: everything a local agent works on goes to its server, and local agents are for
data that must not leave it.[^llmapi]

| Type | For | How the broker talks to it |
|---|---|---|
| vLLM | vLLM | Claude Code's `/v1/messages` as it is |
| Ollama | Ollama 0.14 or newer | the same: Ollama answers `/v1/messages` itself |
| OpenAI-compatible | LM Studio, llama.cpp's server, TGI, LiteLLM, … | translated to `/v1/chat/completions` and back, streamed, with tool calls[^llmopenai] |

A trailing `/v1` in a URL is ignored. The models come from the server's `/v1/models`. Through
an OpenAI-compatible server, thinking and images in tool results are dropped, and token counts
are estimated. Tool calls need a model that supports them (in vLLM's OpenAI mode, start it with
tool calling enabled).

Edit and **Remove** are on each server; the one from `.env` is changed in `.env`. Removing a
server sends the agents that used it back to the default.

# How do I choose the model?

The **Local models** card's lower part sets the **Default**, which every local agent uses, and
lets each agent have its own: choose a model on its row, or **Default** to follow the default
again. The choice takes effect with the agent's next request; choosing a model needs no admin.
The broker keeps servers and choices in its state volume (`/var/lib/session-broker/llm.json`,
mode 0600, with the servers' keys), so they survive a restart. With no choice, or one whose
model is gone, the agent uses the first model of the first server.[^llm][^models]

![Containers page with the Local model card and the containers](../images/containers.png)

The Agents page marks each local agent with a **Local agent · …** badge (with its model), its own model,
instead of an account.[^activity]

# How fast does it answer?

The Containers page, **Local models** card, **How fast they answer**, shows for each local agent
the medians of its last 50 requests since the broker started: the time to the first token, the
whole answer, the prompt size, how fast the server reads the prompt and writes the answer
(tokens per second), and how much of the prompt came from the server's prefix cache. Below the
numbers it says what they suggest, for example that prefix caching seems off or that writing is
slow. Each request is also in the broker's log:[^llmstats]

```text
llm: claude-local-1 /llm/v1/messages server=vllm model=qwen status=200 first=2140ms total=6930ms in=17842 cached=16384 out=212
```

What helps where:

- **First token slow, little from the cache:** Claude Code sends a long system prompt and tool
  list each time. With prefix caching (`--enable-prefix-caching`, on by default in vLLM's V1
  engine) the server reads it once; give it GPU memory for the cache (`--gpu-memory-utilization`).
- **Writing slow:** a smaller or quantized model (FP8, AWQ), more GPUs (`--tensor-parallel-size`)
  or speculative decoding on the server.
- **Many compactions:** a larger `max_model_len`, if the GPU has room. The local agents assume
  32,768 tokens.

The numbers come from the answers the broker passes on, so they also cover servers whose
OpenAI-style answers the broker translates. A server that does not report cached tokens shows
**not reported**.

# What can it reach, and what not?

The table is the default, `LOCAL_AGENT_ACCESS=isolated`. With `shared` a local agent is like
`claude-N` in every row except the model and the context window.

| | `claude-1` … `claude-N` | `claude-local-1` … `claude-local-M` |
|---|---|---|
| Model | Anthropic, with the agent's own login | your vLLM through the broker's `/llm` |
| Network | `mcp-net` | `local-net` only: `internal`, no route out |
| Reaches | broker, phei, MCP services, MegaLinter, internet | broker and phei |
| Work folder | the shared repositories | `LOCAL_REPOS_DIR` at `~/src/local` |
| MCP servers | the stack list, see [Manage MCP servers](manage-mcp-servers.md) | `phei` only[^bootstrap] |
| Context window | the model's | 32,768 tokens, at most 4,096 output tokens |

- It holds no vLLM key, no GitLab, Sonar or GitHub token, no `MCP_GATEWAY_KEY`, and does not
  mount `~/.ssh` or `~/.kube`. For its hooks and relay it has its own hook token
  (`BROKER_HOOK_TOKEN`), which reads only its own deliveries; the broker refuses it the browser
  MCP servers (`/browser/*/mcp`) and the artifact library (403).[^hookauth] No `npm install`, `go get` or `git push` either: there is no internet.
- A team leader cannot start sessions on it with `team_spawn`: it does not see the shared
  repositories, so a spawned worktree cannot be made there. Start its team session yourself in
  the web UI (**New session**, **Team**). See [Work in teams](work-in-teams.md).
- Keep its tasks small: its context is 32k tokens. A larger `max_model_len` in vLLM is not
  used, because the limit is set in `compose.yaml` (`CLAUDE_CODE_MAX_CONTEXT_TOKENS`).

More on the boundary: [Security model](../architecture/security.md#what-can-a-local-model-agent-reach).

# How does the /llm gateway work?

The agent's Claude Code uses `ANTHROPIC_BASE_URL=http://session-broker:8790/llm` and its
`LLM_TOKEN_LOCAL_<n>` as its key. The broker checks the token, finds the agent's server and
model, puts the model into the request (the agent asks for the alias `local`), moves
system-role messages into the system prompt (vLLM refuses them), replaces the key with the
server's (or sends none) and streams the answer back; for an OpenAI-compatible server it
translates both ways. Each request is logged as
`llm: <agent> <path> server=<id> model=<m> status=<code>`, and the server's error answers are
logged with their text. Endpoints: [Broker API](../developer/broker-api.md).

# What if it does not work?

Look at the broker's log first: `docker compose logs session-broker | grep llm:`.

| What you see | What it means | What to do |
|---|---|---|
| The agent's sessions fail with **bad token** (401), and the Agents page shows **Not logged in** instead of **Local agent** | `LLM_TOKEN_LOCAL_1` is empty, or the broker started before it was set. | Run `make up` (it adds the token), so both the broker and the agent are recreated with it. |
| `.env` has `LLM_TOKEN_LOCAL_1` twice | An install from before the fix: the script appended the value after the empty line from `.env.example`. It now fills the empty line in. | Nothing needed, the line with the value counts; you can delete the empty one. |
| **no local model configured** (503); on the Containers page "No model server yet" | No server: `VLLM_URL` or `VLLM_API_KEY` is empty and none was added on the page. | Add a server on the Containers page, or set both in `.env`, then `make up`. |
| A server shows **Not reachable** | The broker cannot reach its URL, or its `/v1/models` fails (a wrong key, a wrong path). | Check the URL and key from the host: `curl -H 'Authorization: Bearer <key>' <url>/v1/models`. The broker's log has the reason. |
| An agent on an OpenAI-compatible server stops after a tool call, or writes the call as text | The model or the server does not do tool calls in OpenAI's format. | Use a model with tool calling, and turn it on in the server (vLLM: `--enable-auto-tool-choice`). |
| **no model from the local model server: …** or **the local model server did not answer: …** (502); on the Containers page "The model server did not answer" | vLLM is down or not reachable from the broker. | Start vLLM. The broker remembers a failed model list for 15 seconds and a good one for a minute. |
| "The default model is no longer served", or **Gone: uses …** on an agent | The server does not list the chosen model any more (or was removed); the agent uses the first model of the first server. | Choose a model again. |
| vLLM refuses long requests (400 in the broker log) | The model's `max_model_len` is probably below the 32,768 tokens the agent assumes. | Serve the model with at least a 32k context. |
| `bind source path does not exist` for `claude-local-1` | `LOCAL_REPOS_DIR` is missing; plain `docker compose up` does not create it. | `make up` (or create the folder). |
| The phei MCP server fails in `claude-local-1` | `PHEI_TOKEN_LOCAL_1` is missing on an older install. | `make up` (it runs `scripts/phei-config.py`, which adds the token). |
| The Usage page shows no plan for `claude-local-1` | Expected: it has no Claude account. | Nothing. |

# Limitations

- The local agents assume a context of 32,768 tokens and at most 4,096 output tokens
  (`compose.yaml`), whatever model they use.
- Claude agents (`claude-1` …) still run on Anthropic only.

[^compose]: `compose.yaml`: the `local-agent-base` and `local-agent-shared-base` templates, `local-net`, `ANTHROPIC_MODEL: local`, the 32,768 and 4,096 token limits, and the broker's `VLLM_*`.
[^llm]: `broker/llm.go`: the gateway, token check, server types, model choices and their state file, error answers and caching (a minute, 15 s after a failure).
[^llmapi]: `broker/llmapi.go`: the web UI's endpoints for model servers and choices.
[^llmopenai]: `broker/llmopenai.go`: the translation for OpenAI-compatible servers.
[^llmstats]: `broker/llmstats.go`: the last 50 requests per agent and their medians.
[^activity]: `broker/activity.go`: the `local` and `model` fields for the Agents page.
[^term]: `broker/term.go`: `/api/term` refused for a local agent.
[^agents-config]: `scripts/agents-config.py`: the local agents' services, their tokens (with `BROKER_HOOK_SECRET` and each agent's `BROKER_HOOK_TOKEN`) and the work folder.
[^hookauth]: `broker/hookauth.go`: the agent taken from its hook token, and `notFenced`, the 403 on the browsers and the artifact library for a local agent without `LOCAL_AGENT_ACCESS=shared`.
[^phei-config]: `scripts/phei-config.py`: `PHEI_TOKEN_LOCAL_<n>`, added when missing.
[^up]: `scripts/up.sh`: runs `agents-config.py` and `phei-config.py` on every `make up`.
[^env-example]: `.env.example`: `LOCAL_AGENT_COUNT`, `LOCAL_REPOS_DIR` and `LOCAL_AGENT_ACCESS`.
[^bootstrap]: `agents/bootstrap.mjs`: local mode registers only phei, unless `LOCAL_AGENT_ACCESS=shared`.
[^managed-claude]: `agents/managed-CLAUDE.md`: how the other agents work with local agents.
[^models]: `broker/webui/src/components/models.jsx`: the Local models card.
