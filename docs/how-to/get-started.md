---
type: Howto
title: "How do I set up the stack?"
description: "First setup from a fresh checkout: prerequisites, the .env file, building and starting the agents, and logging each agent in to Claude."
tags: [howto, setup, install, env]
aliases: [installation, einrichten, quick start]
status: stable
timestamp: "2026-11-27T18:00:00Z"
generated: {by: claude-code/opus-5-5, at: "2026-11-27T18:00:00Z"}
sources:
  - scripts/setup.sh
  - scripts/up.sh
  - .env.example
  - compose.yaml
  - Makefile
---

# How do I set up the stack?

Run `make tui` and follow the Setup tab, or run `./scripts/setup.sh`, edit `.env`, then
`./scripts/up.sh`. Each agent then needs its own Claude login.

# Before you start

- Linux with Docker Engine and Docker Compose v2.
- The Go SDK on the host: it builds stackctl, and the agents mount it (`HOST_GOROOT`).
- Network access from Docker builds to Docker Hub (or your pull-through cache in
  `DOCKER_REGISTRY`), GitHub, npm, ghcr.io, mcr.microsoft.com and gcr.io.
- Tokens for the shared MCP backends: GitLab, Sentry, SonarQube, and optionally GitHub.
- The host paths that `compose.yaml` mounts must exist, because the mounts do not create them:

| Host path | Mounted as |
|---|---|
| `SHARED_REPOS_DIR` (default `~/src/gitlab.company.org`) | the repositories, read and write, in every agent and in MegaLinter |
| `~/.ssh`, `~/.kube`, `~/.gitconfig` | read-only in every agent |
| `SHARED_SKILLS_DIR` (default `./skills`) | `/opt/claude-shared-skills`, read-only |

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
   `BROKER_TOKEN`, your UID and GID, and the host paths found with `go env`. Running
   `setup.sh` again keeps your values and only adds missing settings.
2. **Edit `.env`.** The settings that matter first:

   | Setting | Meaning |
   |---|---|
   | `COMPOSE_PROFILES` | How many agents run: `instances-1` … `instances-5` (default `instances-2`). |
   | `SHARED_REPOS_DIR` | Absolute host path of the repositories all agents share. |
   | `USER_NAME` | User name inside the agents (default `developer`); their home is `/home/USER_NAME`. |
   | `GITLAB_API_URL`, `GITLAB_PERSONAL_ACCESS_TOKEN` | GitLab MCP backend. |
   | `SENTRY_BASE_URL`, `SENTRY_AUTH_TOKEN`, `SENTRY_ORG_SLUG` | Sentry MCP backend. |
   | `SONARQUBE_URL`, `SONARQUBE_TOKEN`, `SONARQUBE_TOOLSETS` | SonarQube MCP backend. |
   | `GITHUB_PERSONAL_ACCESS_TOKEN`, `GITHUB_TOOLSETS`, `GITHUB_HOST` | GitHub MCP backend (container `github-mcp`); empty token keeps it off. |
   | `PHEI_SRC` | Optional: phei's repository (`https://github.com/dateo/phei.git`) or a local checkout. Empty or unreachable: the stack builds and runs without phei, with a warning. |
   | `REPOS_TARGET` | Where the repositories appear inside the agents (default `/home/USER_NAME/src/repos`). |
   | `CLAUDE_CODE_VERSION` | Claude Code version in the agent image (`latest` or a version). |
   | `BROKER_BIND`, `BROKER_PORT`, `BROKER_ALLOW` | Where the web UI listens and who may use it. |

   Do not put `ANTHROPIC_API_KEY` or `CLAUDE_CODE_OAUTH_TOKEN` into `.env`: every agent logs in
   by itself.
3. **Build and start.** `make build` builds all images; `./scripts/up.sh` (or `make up`) starts
   exactly the selected number of agents and the shared services. In stackctl these are the
   Setup steps **Images** and **Containers**.
4. **Log in every agent.** `make agent-1` attaches to agent 1's tmux and starts Claude; run
   `/login` there and open the URL in your browser. Repeat for each agent. In stackctl: the
   **Accounts** tab, `l` (or `C` for a Console login).
5. **Check.** `make check` (`scripts/smoke.sh`) shows status, MCP registrations, account labels
   and skills.

# How do I check it worked?

- `make ps` lists `claude-1` … `claude-N`, the MCP services, `megalinter` and `session-broker`
  as running (the broker as healthy).
- In an agent, `claude mcp list` shows `stack`, `gitlab`, `sentry`, `sonarqube`, the browser
  servers and `phei`.
- stackctl's **Accounts** tab shows each agent logged in with its e-mail and plan.

# What if it does not work?

| What you see | What it means | What to do |
|---|---|---|
| `Set SONARQUBE_TOKEN in .env` (or another `Set …`) | A required setting is empty. | Fill it in `.env`, run `make up` again. |
| `bind source path does not exist` | A host path in the table above is missing. | Create it, or remove that mount from `compose.yaml`. |
| HTTP 429 from Docker Hub while building | Rate limit. | Set `DOCKER_REGISTRY` to a pull-through cache. |
| An agent asks for a login again after an update | Normal only after `docker compose down -v`, which deletes the home volumes. | Never use `-v`; `make down` keeps the volumes. |

More symptoms: [Troubleshoot the stack](troubleshoot.md).

# Limitations

- The Docker builds, the private MCP backends and the Claude login cannot be checked without
  your Docker host and network; `make check` is the live check.
