# Claude Code Docker Compose v3: 1-5 agents, shared repos & skills, separate logins

Runs 1 through 5 Claude Code containers (default **2**) with tmux and a **single shared
host bind mount** at `/workspace`. Each Claude instance has a **different named home
volume** for its own login, credentials, CLI settings, user MCP registrations,
installed plugins, and chat history. Each container runs a separate tmux
server (running tmux sessions themselves do not survive container recreation).
No Claude login tokens are
injected from the shared `.env` file.

A shared read-only skills directory is loaded in every agent, while agent-local
skills and Claude authentication remain independent. The shared MCP services are GitLab, *self-hosted Sentry* (the community `srcgrp`
implementation, not Sentry's official hosted MCP), SonarQube, Playwright,
Chrome DevTools; Claude also connects to your two existing external SSE MCPs
(`cgc-mcp` and `graphify-mcp`). MegaLinter is available on demand as `megalint`.

## 1. Set up

You need Linux with Docker Engine and Docker Compose v2, and a checked-out
repository folder on the Docker host. Docker needs network/DNS/TLS access to
your private services and registry/GitHub/npm during builds.

```bash
unzip claude-code-compose-stack-v3.zip
cd claude-compose-stack-v3
./scripts/setup.sh
$EDITOR .env
```

The most important settings in `.env`:

```dotenv
# Exactly one of instances-1 through instances-5. Default is 2.
COMPOSE_PROFILES=instances-2

# All Claude agents and MegaLinter mount this host directory at /workspace.
# setup.sh writes a fully expanded, absolute default path.
SHARED_REPOS_DIR=/home/YOUR_USER/src/gitlab.company.org

# Shared MCP credentials: provide URLs, organization and service tokens below.
GITLAB_API_URL=https://gitlab.example.internal/api/v4
GITLAB_PERSONAL_ACCESS_TOKEN=...
SENTRY_BASE_URL=https://sentry.example.internal/api/0/
SENTRY_AUTH_TOKEN=...
SENTRY_ORG_SLUG=my-org
SONARQUBE_URL=https://sonarqube.example.internal
SONARQUBE_TOKEN=...
```

**Do not** insert `ANTHROPIC_API_KEY` or `CLAUDE_CODE_OAUTH_TOKEN` in the shared
`.env`: each instance should log in independently. The `setup.sh` script creates
`.env` mode 0600 with a random `MCP_GATEWAY_KEY` and your host UID/GID.
Existing `.env` files are preserved; missing settings are added.

The host repository directory must exist. To select another checkout root,
change `SHARED_REPOS_DIR` (an absolute path; `~/...` is not portable in Compose).
All agents have read/write access to the **same files**, not separate checkouts.

## 2. Start and attach

```bash
./scripts/up.sh             # build and start exactly the selected 1-5 agents
./scripts/agent.sh 1        # terminal 1: independent tmux session in Claude 1
./scripts/agent.sh 2        # terminal 2: independent tmux session in Claude 2
./scripts/smoke.sh          # status, MCP registration, account labels, skills
```

Inside **each** tmux session:

```bash
cd /workspace
claude
# At the Claude prompt: /login  (first run only)
```

For headless containers, Claude can display an authentication URL to open in
your host browser; follow CLI instructions. Claude Code can also offer
`claude auth login` as a non-interactive-shell entry point to the browser login
flow, depending on CLI version. Authenticate separately in each container.

Detach from tmux with `Ctrl-b d`; attach again with `./scripts/agent.sh N`.
New tmux window: `Ctrl-b c`. `./scripts/agent.sh a` / `b` remain aliases for
instances 1 / 2. From the project directory you may also run `make up`,
`make agent-1`, ... `make agent-5`, `make check`, `make logs`.

### Changing the number of instances

Edit one `.env` line:

| Desired count | Value in `.env` |
|---|---|
| 1 | `COMPOSE_PROFILES=instances-1` |
| **2 (default)** | `COMPOSE_PROFILES=instances-2` |
| 3 | `COMPOSE_PROFILES=instances-3` |
| 4 | `COMPOSE_PROFILES=instances-4` |
| 5 | `COMPOSE_PROFILES=instances-5` |

Then run `./scripts/up.sh` again. The script removes higher-numbered agent
containers when you *decrease* the count, but **never deletes their named home
volumes**, so logins persist if you later increase the count again. Normal
`docker compose up -d --build` also starts selected-profile services, but use
`./scripts/up.sh` when **downsizing**, because Compose can leave old profile
containers running. You may safely rebuild the images without losing logins.

## 3. Where authentication is stored

On Linux, Claude Code normally stores login credentials in:

```text
/home/node/.claude/.credentials.json   # OAuth credentials (mode 0600)
/home/node/.claude/                    # CLI user state and history
/home/node/.claude.json                # CLI metadata, MCP registrations
```

Each agent's **entire `/home/node`** is a DIFFERENT named Docker volume:

| Agent | Home volume in Compose |
|---|---|
| `claude-1` | `claude_a_home` (name kept for compatibility) |
| `claude-2` | `claude_b_home` (name kept for compatibility) |
| `claude-3` | `claude_3_home` |
| `claude-4` | `claude_4_home` |
| `claude-5` | `claude_5_home` |

These are independent even when all instances run as the same Linux UID.
They are **not** mounted into `/workspace` and are not exposed to the other
agent services. Each user-level plugin installation also stays in its own home
volume. They are persistent storage, not a hard security boundary against
someone with Docker daemon/admin access.

**Never** run `docker compose down -v` unless you want to delete all stored
Claude logins. `make down` stops all active/inactive profile containers without
removing volumes. `docker compose down` without `-v` also preserves volumes.

The `.env` file contains shared **MCP backend** tokens, distinct from Claude
Code's own subscription login. SonarQube MCP receives its backend token;
GitLab and Sentry tokens are injected only into their respective MCP server
containers, not into Claude shells. An internal gateway key protects the
stdio-to-HTTP bridges and MegaLinter.

## 4. Architecture

| Compose service | How it is used |
|---|---|
| `claude-1` ... `claude-5` | Claude Code + tmux, all mount `${SHARED_REPOS_DIR}:/workspace`, separate `/home/node` |
| `gitlab-mcp` | `@zereight/mcp-gitlab` bridged from stdio to authenticated HTTP |
| `sentry-mcp` | Self-hosted-compatible `srcgrp/sentry-mcp-server` bridged to HTTP |
| `sonarqube-mcp` | `mcp/sonarqube` HTTP on internal Compose network |
| `playwright-mcp` | Microsoft's Playwright MCP, Chromium, headless |
| `chrome-devtools-mcp` | Google's Chrome DevTools MCP, Chromium, headless |
| `megalinter` | MegaLinter v10 plus narrow HTTP command wrapper, called by `megalint` |
| External | `cgc-mcp` and `graphify-mcp`, existing HTTPS SSE URLs |

No service publishes a host port; agents reach service names on `mcp-net`.

`agents/bootstrap.mjs` registers the core shared MCP endpoints in each
agent's **own** `~/.claude.json`, preserving manually configured entries.
A local Claude Code plugin named `shared-browser-tools@docker-local` installs
per agent and registers Playwright/Chrome DevTools. If plugin installation
fails, direct user-level MCP registrations are used as a fallback.
The browser implementations are the actual upstream MCP servers, configured
for Docker/headless operation; the package does **not** install the unmodified
official marketplace plugin entries (which expect different local launch
semantics). The shared browser endpoints may have shared state across clients;
for strict per-agent browser session isolation, run separate browser sidecars.

MCP addresses inside the containers:

```text
gitlab            http://gitlab-mcp:8000/mcp           Authorization: Bearer MCP_GATEWAY_KEY
sentry            http://sentry-mcp:8000/mcp           Authorization: Bearer MCP_GATEWAY_KEY
sonarqube         http://sonarqube-mcp:8080/mcp        Authorization: Bearer SONARQUBE_TOKEN
playwright        http://playwright-mcp:8931/mcp
chrome-devtools   http://chrome-devtools-mcp:8000/mcp  Authorization: Bearer MCP_GATEWAY_KEY
cgc-mcp           ${CGC_MCP_URL}                       SSE
graphify-mcp      ${GRAPHIFY_MCP_URL}                  SSE
```

`127.0.0.1` from inside an agent is *not* the host machine. The stack uses
Docker service DNS names instead of host localhost ports.

## 5. MegaLinter and multi-agent shared repos

In any agent shell (or via Claude's Bash tool):

```bash
cd /workspace
megalint
```

MegaLinter scans the **whole shared mount**, not the current subdirectory.
Its server validates the calling agent name, accepts no arbitrary file paths
or shell arguments, and runs a single read-only-by-default scan at a time.
The report folder is `/workspace/megalinter-reports` on the shared host mount.
Adjust scanner settings in Compose / `.env` as required for your repository
layout. `APPLY_FIXES=none` is set by default. No Docker socket is mounted into
the Claude containers.

**Concurrent writers:** agents share the Git working tree, Git index and lock
files. Assign distinct repositories or separate Git worktrees under the shared
root when doing parallel edits; never let two agents run Git mutating commands
against the same checkout at the same time. The same caution applies to
MegaLinter's shared reports and browser sessions.

## 6. Debugging and security

```bash
docker compose ps
docker compose logs --tail=100 gitlab-mcp sentry-mcp sonarqube-mcp
docker compose logs --tail=100 playwright-mcp chrome-devtools-mcp megalinter
docker compose exec claude-1 claude mcp list
docker compose exec claude-1 claude plugin list
./scripts/smoke.sh
```

To trust internal TLS CA certificates, mount your company CA certificate into
the affected service(s) and configure their appropriate trust stores.
`NODE_EXTRA_CA_CERTS` applies to Node processes but does not configure Java
(SonarQube) or Chromium. The `certs/` directory is ignored by Git.

All containers run with `no-new-privileges`; Claude processes are non-root.
The browser containers use `--no-sandbox` for compatibility with the chosen
Docker environment: use only in trusted environments and do not publish their
ports. `.env` is mode 0600 and ignored by Git; keep its secrets out of backups,
repository mounts and logs. Server-specific permissions are shared across all
agents; only **Claude's own login** is agent-local in this design.

## Status

Static YAML, JSON, shell and Python tests were run when packaging. Docker image
builds, upstream image assumptions, private Sentry/GitLab/SonarQube protocol
handshakes and live Claude login cannot be verified without your Docker host
and private backend connectivity. Verify with `./scripts/smoke.sh` after build.

## 7. Account-aware tmux display (v3)

The **Docker Compose service/container name stays stable**, e.g. `claude-1`.
Docker cannot rename a running container when a user logs in to Claude Code.
Instead, tmux's **left status bar and terminal title** dynamically show the
account label for that specific container, and the interactive Bash prompt
also includes the label:

```text
agent-1 | developer@example.org          0:bash*        2026-10-19 17:00
[node@developer@example.org workspace]$
```

The label comes from that agent's local `~/.claude.json` field
`oauthAccount.emailAddress` (or `organizationName` in the relevant mode), **not
from the shared .env or the OAuth credential file**. This is profile *display
metadata* and may be missing or stale until Claude has refreshed it; it is not
an authoritative proof of which account was billed. `claude auth status` or
Claude's `/status` is the appropriate additional check.

Configure it centrally in `.env`:

```dotenv
AGENT_DISPLAY_MODE=email       # email | localpart | organization | manual
AGENT_1_LABEL=work             # fallback before login / always in manual mode
AGENT_2_LABEL=personal
AGENT_3_LABEL=review
AGENT_4_LABEL=qa
AGENT_5_LABEL=ci
```

When the mode is `email` (default), the account email takes precedence over
`AGENT_N_LABEL`. `localpart` omits `@domain`; `organization` uses the account's
organization name if present. `manual` always shows `AGENT_N_LABEL`. The mode
and fallback labels are NOT authorization settings and do not affect which
account Claude actually uses. For privacy when screen sharing, prefer
`localpart` or `manual`.

```bash
./scripts/agents.sh  # shows each active service and its cached account label
./scripts/agent.sh 1 # prints the label and attaches to tmux
```

Refresh the prompt by pressing Enter; tmux's status bar refreshes about every
five seconds. Account login and credentials stay agent-local in the existing
named home volumes. **If you upgrade from v2, their volumes are retained.**

## 8. Shared read-only skills plus agent-local skills (v3)

The additional shared skill directory is configurable in `.env`:

```dotenv
SHARED_SKILLS_DIR=./skills
# or SHARED_SKILLS_DIR=/home/YOUR_USER/src/claude-skills
```

`./skills` is relative to the Compose project and contains example skills
included with this ZIP. Each directory must have a `SKILL.md` entry point:

```text
skills/
  cross-repo-impact/SKILL.md
  incident-triage/SKILL.md
  pre-merge-quality/SKILL.md
  browser-debug/SKILL.md
  my-own-skill/SKILL.md
```

The entire host directory is mounted **read-only** at
`/opt/claude-shared-skills` in every agent container. At agent startup,
`sync-claude-skills` creates symlinks from each shared skill into that
agent's **own** `/home/node/.claude/skills/<name>/` directory. This avoids
copying skills and preserves their sibling resources/files. The symlinks
change when the host files change; container image rebuilds are not needed.

All agents therefore see the same shared skills, but each may also create
private/custom skills in its own `/home/node/.claude/skills`. If a local skill
has the same directory name as a shared one, the agent-local skill wins; the
sync script **does not overwrite** it. Skills bundled directly in GitLab
repositories at `.claude/skills/` remain discoverable through `/workspace`
under Claude Code's project-level skill loading rules.

To pick up newly created/removed skill directories in already running agents:

```bash
./scripts/skills.sh
# Within Claude, run /reload-skills if a new skill is not visible yet.
```

Shared skills should be reviewed before use: they are instructions supplied
as context to the model, not a security sandbox. Changing `SHARED_SKILLS_DIR`
requires container recreation (`./scripts/up.sh`); editing an existing skill
usually does not. Run `./scripts/setup.sh` after upgrading an existing v2
installation so new `.env` settings are appended without overwriting tokens.

### Optional local verification

```bash
python3 -m unittest discover -s tests -v
bash -n agents/*.sh scripts/*.sh
# Live verification after starting Docker containers:
./scripts/smoke.sh
```

The optional Compose structure test uses PyYAML. Docker daemon access is
required for the live smoke test, but not for unit tests.
