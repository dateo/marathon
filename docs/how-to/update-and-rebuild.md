---
type: Howto
title: "How do I update the stack?"
description: "Update Claude Code, the agent image, the broker and the MCP services, know which updates end running sessions, and pick up changes to .env and compose.yaml."
tags: [howto, update, rebuild, containers]
aliases: [upgrade, aktualisieren, rebuild agents]
status: stable
generated: {by: claude-code/opus-5-5, at: "2026-12-11T18:25:00Z"}
sources:
  - {id: makefile, resource: ../../Makefile, title: "make build, make up, make down and make tui-build"}
  - {id: up-script, resource: ../../scripts/up.sh, title: "Writes the agent services and phei's tokens, then recreates the containers"}
  - {id: agents-config, resource: ../../scripts/agents-config.py, title: "BROKER_HOOK_SECRET and each agent's BROKER_HOOK_TOKEN"}
  - {id: stackops, resource: ../../tui/stackops.go, title: "The container operations of stackctl and the web UI"}
  - {id: compose, resource: ../../compose.yaml, title: "The services and the named volumes"}
  - {id: env-example, resource: ../../.env.example, title: "CLAUDE_CODE_VERSION and its default"}
  - {id: rotate, resource: ../../scripts/rotate-secrets.py, title: "New values for the stack's own secrets in .env"}
---

# How do I update the stack?

Use stackctl's **Containers** tab (or the web UI's Containers page): `c` checks for updates, `u`
updates the selected service, `U` updates everything, `A` applies `.env` and compose changes.[^stackops]
From the shell: `make build` and `make up`.[^makefile]

![Containers page: state, image freshness and configuration per service](../images/containers.png)

# Which updates end my sessions?

| Update | Command | Ends tmux and sessions? |
|---|---|---|
| Broker (`session-broker`)[^compose] | `docker compose build session-broker && docker compose up -d --no-deps session-broker` | No. The inbox is rebuilt from the agents, see [State and restarts](../architecture/state-and-restarts.md). |
| An MCP service or MegaLinter | `u` on the service | No, but tools of that server fail while it restarts. |
| Agent image (Claude Code, hooks, relay, managed settings) | `u` on an agent, or `make build && make up` | **Yes**: recreating an agent ends its tmux server. Logins and transcripts stay. |
| `.env` or `compose.yaml` changes | `A`, or `./scripts/up.sh` | Only for containers whose configuration changed. |
| stackctl itself | `make tui-build`, then restart it: `systemctl --user restart stackctl-serve` for the service, or quit and start the TUI | No |
| Docker for the agents (`dind-certs`, `dind`, `docker-gate`) | `make up`; coming from a version with the `dind_certs` volume, also the steps in [Let the agents use Docker](let-agents-use-docker.md#updating-from-a-version-with-dind_certs) | No, but the agents' containers in `dind` stop while it restarts |

After `git pull`, rebuild and restart stackctl together with the broker: the host worker runs the
operations the web UI asks for, and a broker newer than the worker can ask for one it does not
know. Pages that need a newer worker say so ("The host worker … is older than the broker").

stackctl and the web UI ask before an operation that ends sessions and say how many. After an
agent update, the Agents page lists the sessions the restart stopped under **Stopped by
restart**: **Resume** (or **Resume all**) starts each again in its folder and team, and a task
whose background command was cut off continues by itself. Resumed from the **Sessions** tab or
page instead, such a session shows as **Interrupted** with **Continue the task**. See
[State and restarts](../architecture/state-and-restarts.md#what-happens-when-an-agent-container-is-recreated).

# Why does the web UI ask me to recreate an agent?

Teams, spawned sessions and Rename need the relay from the same release. An agent created from
an older image refuses them with a message such as "claude-2 cannot start team sessions yet:
recreate the agent once" or "The relay in claude-2 cannot rename sessions yet", and shows no
**Stopped by restart** list. Update the agent once (Containers, **Update**); like every agent
update, this ends its running sessions.

# Why must I run make up after an update that changes the agents' tokens?

Each agent authenticates to the broker's hook listener with its own token, `BROKER_HOOK_TOKEN`,
derived from `BROKER_HOOK_SECRET`; the shared `MCP_GATEWAY_KEY` no longer works there. Coming
from a release before that, run `make up` once: `scripts/agents-config.py` writes a random
`BROKER_HOOK_SECRET` into `.env` and every agent's token into `compose.agents.yaml` (mode 0600),
and the broker and every agent are recreated, which ends running sessions.[^agents-config]
Plain `docker compose up` stops with "Set BROKER_HOOK_SECRET"; an agent left from the old image
gets 401 "bad token" until it is recreated. Running `make up` again keeps the secret.

# Steps for a Claude Code update

1. Set `CLAUDE_CODE_VERSION` in `.env` (`latest` or a version), or leave `latest`.[^env-example]
2. Containers tab, `c`: stackctl compares the installed version with npm.
3. `u` on each agent (or `U`): rebuilds the agent image with that version and recreates the
   agents.

# Why should I use scripts/up.sh after changing the number of agents?

`scripts/up.sh` (also `make up`) first writes the agent services from `AGENT_COUNT` and
`LOCAL_AGENT_COUNT` into `compose.agents.yaml` and phei's token for each agent. Plain
`docker compose up` reads the old file. It removes agents above the number, but never their
volumes, so their logins return when you raise the number again.[^up-script] See
[How do I manage agents?](manage-agents-and-accounts.md#how-do-i-change-the-number-of-agents)

# Which .env keys are no longer used?

- `HOST_GOCACHE`: the agents no longer mount the host's Go build cache. Each agent keeps its own
  in its home volume (`~/.cache/go-build`), so no agent can put objects into a cache the host's
  `go build` uses. Delete the line from `.env` and run `make up`; the first Go build in each
  agent starts with an empty cache.[^compose]

# How do I give the stack's own secrets new values?

If someone else may have read `.env` (an agent, a backup, a shared screen), run on the host:

```bash
scripts/rotate-secrets.py      # or: scripts/rotate-secrets.py path/to/.env
make up
```

The script gives every secret the stack makes itself (`BROKER_TOKEN`, `MCP_GATEWAY_KEY`,
`DOCKER_GATE_TOKEN`, phei's tokens, the local agents' gateway tokens and the other keys
`setup.sh`, `agents-config.py` and `phei-config.py` write) a new random value. It keeps the old
file as `.env.bak-<time>` (mode 0600) and prints key names, never values.[^rotate] `make up` then
writes phei's config and the agents' tokens from the new values and recreates the services, which
ends the agents' running sessions.

Afterwards:

1. Sign in to the web UI again with the new `BROKER_TOKEN` (stackctl, `W`).
2. Revoke the tokens you made in phei's inbox (Tokens page) and update phones or scripts that use
   one of the rotated tokens.
3. Rotate the tokens other services issued where they were issued; the script lists the ones
   set in `.env` (GitHub, GitLab, Sentry, SonarQube, the OIDC client secret, the model server
   key, the APNs and App Store Connect keys).
4. Delete the backup once the stack runs.

# What must I never run?

`docker compose down -v`: it deletes every agent's home and state volume, with logins and
history. `make down` stops all profiles and keeps the volumes.

[^makefile]: `Makefile`: `make build`, `make up`, `make down` and `make tui-build`.
[^up-script]: `scripts/up.sh`: writing `compose.agents.yaml` and phei's tokens, then `docker compose up -d --build --remove-orphans`.
[^stackops]: `tui/stackops.go`: the container operations of stackctl and the web UI.
[^agents-config]: `scripts/agents-config.py`: `BROKER_HOOK_SECRET` when missing, and each agent's `BROKER_HOOK_TOKEN` in `compose.agents.yaml`.
[^compose]: `compose.yaml`: the services and the named volumes; `GOCACHE` in the agent's home, no host build cache mount.
[^env-example]: `.env.example`: `CLAUDE_CODE_VERSION=latest`.
[^rotate]: `scripts/rotate-secrets.py`: which keys it renews, the 0600 backup, and the list of tokens issued elsewhere.
