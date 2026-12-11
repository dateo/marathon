---
type: Howto
title: "How do I set up the stack?"
description: "First setup from a fresh checkout: prerequisites, the .env file, building and starting the agents, and logging each agent in to Claude."
tags: [howto, setup, install, env]
aliases: [installation, einrichten, quick start]
status: stable
generated: {by: claude-code/opus-5-5, at: "2026-12-04T08:00:00Z"}
sources:
  - {id: setup, resource: ../../scripts/setup.sh, title: "Creates .env and keeps existing values on a rerun"}
  - {id: up, resource: ../../scripts/up.sh, title: "make up: checks the host paths and starts the stack"}
  - {id: phei-config, resource: ../../scripts/phei-config.py, title: "phei's tokens and configuration"}
  - {id: agents-config, resource: ../../scripts/agents-config.py, title: "The agent services, local tokens and LOCAL_REPOS_DIR"}
  - {id: env-example, resource: ../../.env.example, title: "The settings and their defaults"}
  - {id: compose, resource: ../../compose.yaml, title: "The services, mounts and required settings"}
  - {id: makefile, resource: ../../Makefile, title: "The make targets"}
  - {id: smoke, resource: ../../scripts/smoke.sh, title: "make check: status, MCP registrations, accounts and skills"}
  - {id: bootstrap, resource: ../../agents/bootstrap.mjs, title: "The MCP servers each agent registers"}
---

# How do I set up the stack?

Run `make tui` and follow the Setup tab, or run `./scripts/setup.sh`, edit `.env`, then
`./scripts/up.sh`. Each Claude agent then needs its own login, to an account you may use for it
([Intended use](../intended-use.md)); the local-model agents use your own model server and need
no login. For a stack on local models only, set `AGENT_COUNT=0`.

# Before you start

- Linux with Docker Engine and Docker Compose v2.
- The Go SDK on the host: it builds stackctl, and the agents mount it (`HOST_GOROOT`).
- Network access from Docker builds to Docker Hub (or your pull-through cache in
  `DOCKER_REGISTRY`), GitHub, npm, ghcr.io, mcr.microsoft.com and gcr.io.
- Tokens for the shared MCP backends: GitLab, Sentry, SonarQube, and optionally GitHub.
- The host paths that `compose.yaml` mounts must exist, because the mounts do not create them:[^compose]

| Host path | Mounted as |
|---|---|
| `SHARED_REPOS_DIR` (default `~/src/gitlab.company.org`) | the repositories, read and write, in every agent and in MegaLinter |
| `~/.ssh`, `~/.kube`, `~/.gitconfig` | read-only in every agent |
| `SHARED_SKILLS_DIR` (default `./skills`) | `/opt/claude-shared-skills`, read-only |
| `LOCAL_REPOS_DIR` (default `~/src/local`) | `~/src/local` in `claude-local-1` only, read and write; `setup.sh` and `up.sh` create it |

Mounts only your machine has (an extra repository folder, a kubeconfig, a shell profile) go
into `compose.override.yaml`: copy `compose.override.example.yaml`, adjust it, and Compose adds
it on every start. That file is ignored by Git.

# Steps

```mermaid
flowchart LR
  a["make tui<br/>or ./scripts/setup.sh"] --> b["Edit .env"]
  b --> c["Build images<br/>make build"]
  c --> d["Start containers<br/>make up"]
  d --> e["Log in each agent<br/>make agent-1 … /login"]
  e --> f["Check<br/>make check"]
```

1. **Create `.env`.** With stackctl: `make tui` opens the **Setup** tab when `.env` is missing,
   and its first step writes `.env` with a guide. Without stackctl: `./scripts/setup.sh`. Both
   create `.env` from `.env.example` with mode 0600, a random `MCP_GATEWAY_KEY` and
   `BROKER_TOKEN`, your UID and GID, and the host paths found with `go env`. `setup.sh` also
   runs `scripts/agents-config.py` (the agent services in `compose.agents.yaml`, the local
   agents' gateway tokens `LLM_TOKEN_LOCAL_<n>` and the `LOCAL_REPOS_DIR` folder) and
   `scripts/phei-config.py` (phei's tokens and `phei/phei.yaml`).[^setup][^agents-config][^phei-config] Running `setup.sh` again keeps your values and only adds
   missing settings.
2. **Edit `.env`.** The settings that matter first:[^env-example]

   | Setting | Meaning |
   |---|---|
   | `AGENT_COUNT` | How many agents run (`claude-1` … `claude-N`, default 2). Change it later in the web UI or stackctl, see [Manage agents](manage-agents-and-accounts.md). |
   | `LOCAL_AGENT_COUNT` | How many local-model agents run (`claude-local-1` …, default 1). |
   | `SHARED_REPOS_DIR` | Absolute host path of the repositories all agents share. |
   | `USER_NAME` | User name inside the agents (default `developer`); their home is `/home/USER_NAME`. |
   | `GITLAB_API_URL`, `GITLAB_PERSONAL_ACCESS_TOKEN` | GitLab MCP backend. |
   | `SENTRY_BASE_URL`, `SENTRY_AUTH_TOKEN`, `SENTRY_ORG_SLUG` | Sentry MCP backend. |
   | `SONARQUBE_URL`, `SONARQUBE_TOKEN`, `SONARQUBE_TOOLSETS` | SonarQube MCP backend. |
   | `GITHUB_PERSONAL_ACCESS_TOKEN`, `GITHUB_TOOLSETS`, `GITHUB_HOST` | GitHub MCP backend (container `github-mcp`); empty token keeps it off. |
   | `PHEI_SRC` | Optional: phei's repository (`https://github.com/dateo/phei.git`) or a local checkout. Empty or unreachable: the stack builds and runs without phei, with a warning. |
   | `PHEI_PUBLIC_URL` | Where browsers reach phei, for its answer links and Web Push (which needs https or localhost). Empty: `http://phei:7777`, reachable only inside the stack. |
   | `REPOS_TARGET` | Where the repositories appear inside the agents (default `/home/USER_NAME/src/repos`). It also bounds where a team leader's spawned sessions may work (`STACK_REPO_ROOTS`). |
   | `VLLM_URL`, `VLLM_API_KEY` | Optional: your vLLM server for the local-model agent, without `/v1`. The key goes to the broker only. See [Run local-model agents](run-local-model-agents.md). |
   | `LOCAL_REPOS_DIR` | The local-model agent's only work folder on the host (default `~/src/local`). |
   | `CLAUDE_CODE_VERSION` | Claude Code version in the agent image (`latest` or a version). |
   | `BROKER_BIND`, `BROKER_PORT`, `BROKER_ALLOW` | Where the web UI listens and who may use it. |

   Do not put `ANTHROPIC_API_KEY` or `CLAUDE_CODE_OAUTH_TOKEN` into `.env`: every agent logs in
   by itself. `LLM_TOKEN_LOCAL_1` is written for you; leave it as it is.

   phei's channels (Matrix, mail, …) and their secrets are not in `.env`: they go into
   `phei/channels.yaml` and `phei/phei.env`, see [Set up phei's channels](set-up-phei-channels.md).
3. **Build and start.** `make build` builds all images; `./scripts/up.sh` (or `make up`) starts
   exactly the selected number of agents and the shared services.[^up] In stackctl these are the
   Setup steps **Images** and **Containers**.
4. **Log in every agent.** `make agent-1` attaches to agent 1's tmux and starts Claude Code;[^makefile] run
   `/login` there and open the URL in your browser. Repeat for each agent. In stackctl: the
   **Accounts** tab, `l` (or `C` for a Console login). In the web UI: **Log in** on the agent's
   card on the Agents page (needs the host worker). `claude-local-1` needs no login.
5. **Check.** `make check` (`scripts/smoke.sh`) shows status, MCP registrations, account labels
   and skills.[^smoke]

# How do I check it worked?

- `make ps` lists `claude-1` … `claude-N`, `claude-local-1`, the MCP services, `megalinter`,
  `phei` and `session-broker` as running (the broker as healthy).
- In an agent, `claude mcp list` shows `phei`, `marathon`, `gitlab`, `github`, `sentry`,
  `sonarqube`, `qemu` and the browser servers. In `claude-local-1` it shows only `phei` and
  `marathon` (unless `LOCAL_AGENT_ACCESS=shared`).[^bootstrap]
- stackctl's **Accounts** tab shows each agent logged in with its e-mail and plan.

# What if it does not work?

| What you see | What it means | What to do |
|---|---|---|
| `Set SONARQUBE_TOKEN in .env` (or another `Set …`) | A required setting is empty. | Fill it in `.env`, run `make up` again. |
| `bind source path does not exist` | A host path in the table above is missing. | Create it, or remove that mount from `compose.yaml`. For `LOCAL_REPOS_DIR`, `make up` creates it. |
| HTTP 429 from Docker Hub while building | Rate limit. | Set `DOCKER_REGISTRY` to a pull-through cache. |
| An agent asks for a login again after an update | Normal only after `docker compose down -v`, which deletes the home volumes. | Never use `-v`; `make down` keeps the volumes. |

More symptoms: [Troubleshoot the stack](troubleshoot.md).

# Limitations

- The Docker builds, the private MCP backends and the Claude login cannot be checked without
  your Docker host and network; `make check` is the live check.

[^setup]: `scripts/setup.sh`: creating `.env` from `.env.example` with mode 0600 and random keys, and keeping existing values on a rerun.
[^up]: `scripts/up.sh`: `make up`, the checks of the host paths, then `docker compose up`.
[^phei-config]: `scripts/phei-config.py`: phei's tokens and configuration.
[^agents-config]: `scripts/agents-config.py`: the agents in `compose.agents.yaml`, the local agents' tokens and the `LOCAL_REPOS_DIR` folder.
[^env-example]: `.env.example`: the settings and their defaults.
[^compose]: `compose.yaml`: the services, their mounts and the required settings.
[^makefile]: `Makefile`: the make targets.
[^smoke]: `scripts/smoke.sh`: `make check`.
[^bootstrap]: `agents/bootstrap.mjs`: the MCP servers an agent registers (`phei`, `marathon` for every agent; the stack list only for agents that are not fenced in) and dropping the old `stack` entry.
