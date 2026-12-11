<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="docs/images/brand/marathon-wordmark-by-dateo-dark.svg">
    <img src="docs/images/brand/marathon-wordmark-by-dateo-light.svg" alt="marathon by dateo" width="360">
  </picture>
</p>

<p align="center"><strong>Let your coding agents run, on Claude or on your own models, and answer them from your phone.</strong></p>

<p align="center">
  <a href="https://github.com/dateo/marathon/actions/workflows/ci.yml"><img src="https://github.com/dateo/marathon/actions/workflows/ci.yml/badge.svg?branch=main" alt="CI"></a>
  <a href="LICENSE"><img src="https://img.shields.io/badge/license-Apache--2.0-1f5fd1" alt="License: Apache-2.0"></a>
  <a href="docs/developer/openssf-baseline.md"><img src="https://img.shields.io/badge/OpenSSF%20Baseline-Level%201-1f5fd1" alt="OpenSSF Baseline: Level 1"></a>
</p>

marathon runs Claude Code agents in Docker, each with its own tmux and history, all working on
the same repositories. An agent uses a Claude account, a hosted provider such as OpenAI (GPT and
Codex models) through its API, or your own model server (vLLM, Ollama or any OpenAI-compatible
server) with no cloud account at all. Shared MCP services (GitLab, GitHub, Sentry,
SonarQube, Playwright, Chrome DevTools) and MegaLinter run in their own containers, so their tokens
stay out of the agents. Everything the agents wait for lands in one inbox that you answer from a
web UI built for the phone, or from stackctl in the terminal. It is self-hosted and open source
(Apache-2.0): it runs on your own Linux machine, and the web UI, its fonts and scripts are served
from there.

marathon is for personal, business and fully local use. Every account you connect stays under
its provider's terms: marathon is not a way to pool accounts or get around plan limits. See
[Intended use](#intended-use).

<table>
  <tr>
    <td width="70%"><img src="docs/images/agents.png" alt="Agents page: every agent as a card, every Claude session saying what it does"></td>
    <td><img src="docs/images/phone-inbox.png" alt="Inbox on a phone with open points as buttons"></td>
  </tr>
</table>

## What it does

### Answer from your phone

- **One inbox for every agent.** Permission prompts, `AskUserQuestion` questions, finished turns
  with their `Still open:` points, interrupted background tasks and `ask_user` questions from phei.
  Every item is an [A2UI](docs/architecture/session-inbox.md) v1.0 surface; yes/no and either/or
  points become buttons.
- **The terminal keeps working.** You can answer in tmux as before; the first answer wins.
- **Startup questions too.** When Claude Code asks before a session starts, for example whether to
  trust a folder, the question shows in the inbox; the trust question is answered Yes after
  30 seconds, because each agent is isolated in its own container.

### Watch your agents

- **Agents page.** Every agent as a card, every running session saying in plain words what it does
  and which step of its to-do list it is on. An agent that is not logged in yet has a Log in button
  that opens `claude auth login` in the browser.
- **Conversations.** Markdown, tables and highlighted code with a Copy button; type or dictate a
  reply, add photos and files (paperclip, drop or paste), rename the session or stop a turn. The agent's tmux opens in the browser when you need the real
  terminal, with clickable links and copy to your clipboard.
- **Switch sessions fast.** A rail beside the conversation and the terminal lists every session;
  on a keyboard, Alt+` goes back to the last one and Alt+K searches them all.
- **Sessions and usage.** Every session with its tokens and state; usage per day, agent and model,
  plan limits, and a cost estimate at API list prices.

### Work in teams, on your own model too

- **Teams.** Agents work together through phei: a standing team has a leader that hands on tasks
  and can start sessions on the other agents, each in its own git worktree: after you allow each one,
  or without asking if you set the team so.
  See [Work in teams](docs/how-to/work-in-teams.md).
- **Artifacts of every account.** The Artifacts page and the agents' library tools show the
  claude.ai artifacts all accounts in the stack published, edited or read, without sharing each
  one ([See the artifacts of the other accounts](docs/how-to/share-artifacts-between-accounts.md)).
- **Channels.** The Channels page shows how phei reaches you, and how to add Matrix,
  Rocket.Chat, mail or a cloud channel ([Choose how phei reaches you](docs/how-to/set-up-phei-channels.md)).
- **Local-model agents.** `claude-local-1` … run Claude Code on your own model server (vLLM,
  Ollama, LM Studio, llama.cpp, TGI, LiteLLM) through the broker, on a network with no way out,
  for data that must not leave your infrastructure. The same gateway reaches hosted providers
  with an OpenAI-compatible API, such as OpenAI with its Codex models, with an API key the
  agents never see. They need no Claude login, and a stack
  can run on local models only (`AGENT_COUNT=0`)
  ([Run an agent on our own model server](docs/how-to/run-local-model-agents.md)).
- **Agent links and ports.** Every agent has ports 3000 to 3004 that the broker forwards behind
  the web UI's sign-in, and the web terminal opens a dev server's URL or an absolute file path
  with one click, the file in a viewer
  ([Open what an agent shows me](docs/how-to/open-agent-links-and-ports.md)).
- **Docker for the agents.** With `DOCKER_FOR_AGENTS=on` the agents run `docker pull`, `run`,
  `build` and testcontainers on a Docker daemon of the stack's own, shared by the agents and
  never with root on the repositories; each download and new container waits for your
  approval in the inbox
  ([Let the agents use Docker](docs/how-to/let-agents-use-docker.md)).

### Manage MCP servers

- **One list for all agents.** `config/mcp-servers.json` (starting from the shipped default) holds
  the MCP servers every agent gets. The MCP page and stackctl show each server's status in every
  agent and add, edit, switch off or delete servers for all agents at once.

### Operate the containers

- **Containers page.** Status, update checks, restarts, logs and updates; operations that end agent
  sessions name them and ask first.
- **stackctl.** The same features in the terminal, plus a setup wizard. On the host it runs the
  Docker operations the web UI asks for; the broker itself has no Docker socket.
- **Robust to restarts.** Sessions a container restart stopped are listed on the Agents page and
  come back with one tap, in their team, continuing an interrupted task by themselves. Finished
  turns are restored from the transcripts, and agents keep their MCP session when the broker is
  redeployed.

| Inbox | Usage | MCP servers |
|---|---|---|
| ![Inbox with a selected request](docs/images/inbox.png) | ![Usage with plan limits and cost](docs/images/usage.png) | ![MCP servers with their status per agent](docs/images/mcp.png) |
| **Sessions** | **Containers** | **Conversation on a phone** |
| ![Sessions with tokens and state](docs/images/sessions.png) | ![Containers with update status and the local model](docs/images/containers.png) | ![Open points in a conversation, with the session rail](docs/images/phone-chat-answer.png) |
| **Teams** | **Channels** | **Artifacts** |
| ![Teams with their leader, members and spawned sessions](docs/images/teams.png) | ![Channels phei runs and how to add others](docs/images/channels.png) | ![Artifacts of every account with the state of their copy](docs/images/artifacts.png) |

## Quick start

```bash
make tui            # builds stackctl; its Setup tab writes .env, builds, starts, logs in
```

or without stackctl:

```bash
./scripts/setup.sh  # creates .env (mode 0600) with random keys and your host paths
$EDITOR .env        # agent count, repository folder, MCP backend tokens
make build          # build the images
make up             # start the selected agents and services
make agent-1        # attach to agent 1's tmux, then /login in Claude (or Log in in the web UI)
make check          # status, MCP registrations, account labels, skills
```

Every Claude agent logs in by itself to an account you may use for it (the local-model agents
need no login); never put `ANTHROPIC_API_KEY` or `CLAUDE_CODE_OAUTH_TOKEN` into
`.env`. To use the web UI from your phone, choose a VPN interface for the broker and allow your
phone's address in stackctl (Setup, "Web inbox access"), then press `W` and scan the QR code. The
full walkthrough is in [Set up the stack](docs/how-to/get-started.md) and
[Use the web UI from your phone](docs/how-to/use-the-web-ui-from-your-phone.md).

## Requirements

| You need | For |
|---|---|
| Linux with Docker Engine and Docker Compose v2 | the agents, the broker and the MCP services |
| The Go SDK on the host (Go 1.27.4 or newer) | building stackctl; the agents mount it as `HOST_GOROOT` |
| A Claude account per Claude agent (optional) | each agent logs in with `/login` in its own container, under that account's terms ([Intended use](docs/intended-use.md)) |
| A model server or provider API key (optional) | the local-model agents: vLLM, Ollama, an OpenAI-compatible server, or a hosted provider such as OpenAI, through the broker |
| Network access from Docker builds | Docker Hub (or `DOCKER_REGISTRY`), GitHub, npm, ghcr.io, mcr.microsoft.com, gcr.io |
| Tokens for the MCP backends you use | GitLab, Sentry, SonarQube, GitHub (an empty token keeps a backend off) |
| Node.js 22 (development only) | building and testing the web UI (`make web`, `make test`) |

## Everyday commands

| Command | Does |
|---|---|
| `make tui` | Build and start stackctl |
| `make up` | Write the agents from `AGENT_COUNT` and `LOCAL_AGENT_COUNT`, then start or reconcile the stack |
| `make agent-N` | Attach to agent N's tmux (`Ctrl-b d` detaches) |
| `make ps`, `make logs`, `make check` | Status, logs, smoke check |
| `make build` | Rebuild the images (recreating agents ends their tmux sessions) |
| `make down` | Stop everything, keep the logins (never use `docker compose down -v`) |
| `make serve-install` | Install the host worker as a systemd user service |

## How it fits together

- **session-broker** (Go, `broker/`) collects what the agents wait for and serves the web UI
  (React, `broker/webui/`, built into `broker/web/` by `make web` and by the broker image).
- **Agent relay** (`agents/inbox-relay.py`) runs in every agent: it types replies into tmux and
  reports activity, usage and MCP status.
- **stackctl** (Go, `tui/`) is the terminal UI and the host worker for Docker operations.
- **phei** (optional, [github.com/dateo/phei](https://github.com/dateo/phei)) lets agents report work
  and ask you questions. Set `PHEI_SRC` in `.env` to build it; without it, marathon builds a
  placeholder.

The [architecture overview](docs/architecture/overview.md) has the Mermaid diagrams: services,
data flows, the [session inbox](docs/architecture/session-inbox.md), the
[agent relay](docs/architecture/agent-relay.md), the [host worker](docs/architecture/host-worker.md)
and [state and restarts](docs/architecture/state-and-restarts.md). All documentation is in
[docs/](docs/index.md), an [OKF](https://github.com/GoogleCloudPlatform/knowledge-catalog/blob/main/okf/SPEC.md)
bundle.

## Codebases

marathon is this repository. [phei](https://github.com/dateo/phei) lives in its own repository and
is optional: set `PHEI_SRC` in `.env` to build it into the stack. Everything else the stack runs
(Claude Code, the MCP servers, MegaLinter) comes from its upstream project, at the versions set in
`compose.yaml` and the Dockerfiles.

## Security in short

Only the broker's web listener is published, on loopback by default. Anyone who can reach it and
holds `BROKER_TOKEN` can approve commands and open a shell in your agents, so keep it on loopback
or a VPN and list the allowed clients in `BROKER_ALLOW`. Instead of sharing the token, people can
[sign in through an OIDC provider](docs/how-to/sign-in-with-oidc.md) such as Keycloak, limited to
the roles, groups and e-mail addresses you allow. The web UI runs under a strict Content
Security Policy, no container gets the Docker socket; with `DOCKER_FOR_AGENTS=on` a privileged
`dind` runs the agents' containers, behind docker-gate. `.env` is mode 0600 and ignored by Git.
See [Security model](docs/architecture/security.md). Report vulnerabilities privately, as
[SECURITY.md](SECURITY.md) explains.

### OpenSSF Baseline Level 1

marathon meets Level 1 of the [OpenSSF Open Source Project Security Baseline](https://baseline.openssf.org/)
(OSPS Baseline, version 2026.08.28): CI treats pull request input as untrusted and scans every
commit for secrets, build output and binaries stay out of Git, dependencies are pinned and listed,
and the project documents its contribution process, defect reporting and security contact. The
ruleset lets `main` change only through pull requests, and private vulnerability reporting is on;
`scripts/github-settings.sh` applies both, and secret scanning with push protection. [OpenSSF Baseline Level 1](docs/developer/openssf-baseline.md)
shows how each of the 24 controls is met.

### What security scanners report

Automated scanners for MCP servers (such as m8ven.ai) grade marathon C. These are the findings
they are likely to report, and why each one stays:

- **A hard-coded client secret and passwords.** `scripts/keycloak/marathon-realm.json` sets the
  client secret `marathon-local-keycloak-test` and test users whose password is their name (`ada`,
  `bob`, …). They exist only for the local Keycloak test in `scripts/keycloak/`, whose client
  accepts only `127.0.0.1` callbacks. `.gitleaks.toml` lists the secret as known. Never import this
  realm into a Keycloak that others can reach.
- **A key sent over plain HTTP.** The `marathon` MCP server (`agents/turn-mcp.py`) sends
  `MCP_GATEWAY_KEY` as a Bearer token to `http://session-broker:8790`. Port 8790 is not published:
  the request stays on the stack's internal Docker network, between its own containers.
- **Tool text that tells the model what to do.** `report_turn`'s description and the server's
  instructions ask Claude to call it before ending a turn. That is the tool's whole purpose, not
  a hidden instruction: the tool only checks its arguments and has no network, file or shell access.
- **A privileged container.** With `DOCKER_FOR_AGENTS=on`, `compose.docker.yaml` runs `dind` with
  `privileged: true`. No agent gets that container or the Docker socket; they reach it only through
  docker-gate, which asks you before every pull, build and new container and refuses privileged
  options. See [Let agents use Docker](docs/how-to/let-agents-use-docker.md).

The GitHub Actions in CI are pinned to commit SHAs, and Dependabot keeps them current.

## Contributing

Questions, bugs and proposals go into [GitHub issues](https://github.com/dateo/marathon/issues);
[CONTRIBUTING.md](CONTRIBUTING.md) explains how to report a bug and how a change gets in.

```bash
make hooks   # commit hooks: no tooling attribution in commit messages or added lines
make test    # session-broker, stackctl and web UI tests (builds the web UI if missing)
python3 -m unittest discover -s tests   # compose, scripts and relay
make web     # rebuild the web UI into broker/web (build output, not in Git)
```

CI runs the same tests, checks the commit messages of every pull request, scans for secrets and
rejects build output and binaries in Git. The
[developer guide](docs/developer/developer-guide.md) explains the parts, how a change reaches a
running stack and how to try it against a [test broker](docs/developer/test-broker.md);
[scripts/demo/](scripts/demo/README.md) fills a test broker with demo data and retakes the
screenshots above. The interface follows the dateo Design System, see
[UI design](docs/developer/ui-design.md).

## Intended use

marathon is for personal use, for business use on a team's or company's own server, and for
local use on your own model servers. It works with Claude accounts, with hosted providers such as
OpenAI (Codex models) through their API, and with self-hosted models; a stack can mix them.

Each account you connect is used under its provider's terms; marathon changes nothing about
them. Do not use it to get around plan or usage limits: no rotating or adding accounts to
multiply a limit, no switching an agent to another account when one runs out, and no sharing
one person's subscription. Holding several personal subscriptions and moving between them at
each limit is also circumventing limits. When many agents need Claude, use a plan or API
billing meant for that, or run the work on your own models.
[Who is marathon for, and how may it be used?](docs/intended-use.md) explains this.

## License

marathon is licensed under the [Apache License 2.0](LICENSE) (Apache-2.0). [NOTICE](NOTICE) lists
the third-party code and fonts it includes and their licences. Versions up to v1.0.0 were released
under AGPL-3.0-only.

marathon is a dateo project. It is independent of Anthropic and not affiliated with or endorsed by
Anthropic. Claude and Claude Code are trademarks of Anthropic.
