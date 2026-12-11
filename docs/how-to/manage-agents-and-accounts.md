---
type: Howto
title: "How do I manage agents and their accounts?"
description: "Add and remove agents (any number, in stackctl or the web UI), give every agent this machine's extra mounts, log each agent in to its own Claude account (in stackctl or the web UI), see which account an agent uses, attach to an agent's tmux, and use the GitHub CLI in an agent."
tags: [howto, agents, accounts, login, tmux, github]
aliases: [anzahl agents, login, account label, gh]
status: stable
generated: {by: claude-code/opus-5-5, at: "2026-12-06T22:10:00Z"}
sources:
  - {id: compose, resource: ../../compose.yaml, title: "The agent templates, their volumes and the shared repositories"}
  - {id: agents-config, resource: ../../scripts/agents-config.py, title: "AGENT_COUNT, LOCAL_AGENT_COUNT, agent-mounts.yaml and compose.agents.yaml"}
  - {id: up-script, resource: ../../scripts/up.sh, title: "make up runs agents-config.py and removes agents above the count"}
  - {id: agent-script, resource: ../../scripts/agent.sh, title: "make agent-N attaches an agent's tmux session code"}
  - {id: identity, resource: ../../agents/claude-identity.py, title: "Each agent's label from AGENT_DISPLAY_MODE"}
  - {id: dockerfile, resource: ../../agents/Dockerfile, title: "The agent image and its tools, gh among them"}
  - {id: term, resource: ../../broker/term.go, title: "The web terminal and its login mode"}
  - {id: hostterm, resource: ../../tui/hostterm.go, title: "The host worker runs the web terminal and claude auth login"}
  - {id: agents-page, resource: ../../broker/webui/src/pages/Agents.jsx, title: "The Agents page, its login state and Log in button"}
  - {id: agentcount-ui, resource: ../../broker/webui/src/components/agentcount.jsx, title: "The Agents card on the Containers page"}
  - {id: agentcount, resource: ../../tui/agentcount.go, title: "Adding and removing agents, at most 64 of a kind"}
  - {id: agentlook, resource: ../../broker/agentlook.go, title: "Agent names and icons in agent-looks.json"}
  - {id: relay, resource: ../../agents/inbox-relay.py, title: "The worktree and branch of a spawned session"}
  - {id: env-example, resource: ../../.env.example, title: "The settings and their defaults"}
  - {id: agent-restart, resource: ../../scripts/agent-restart.py, title: "Waits for the team sessions, then resumes the sessions after make up"}
  - {id: simple-icons, resource: "https://simpleicons.org", title: "The source of the bundled logos"}
---

# How do I manage agents and their accounts?

Add or remove agents on the web UI's **Containers** page (**Agents** card) or in stackctl's
Containers tab (`+` and `-`). There is no fixed limit. Log each agent in separately: every agent
has its own home volume and its own Claude login.[^compose]

# How do I change the number of agents?

Two numbers in `.env` say how many agents run:

| Setting | Agents | Default |
|---|---|---|
| `AGENT_COUNT` | `claude-1` … `claude-N`, each with its own Claude login | 2 |
| `LOCAL_AGENT_COUNT` | `claude-local-1` … `claude-local-M`, on your own model server, see [Run local-model agents](run-local-model-agents.md) | 1[^env-example] |

Each can be 0 to 64.[^agentcount] Change them in one of three places:

- **Web UI**, **Containers** page, **Agents** card (admins only): **Add** and **Remove**. Each
  click saves `.env` and applies the configuration at once; the job opens on the right.[^agentcount-ui]
- **stackctl**, Containers tab: `+` adds an agent, `-` removes the last one; `>` and `<` do the
  same for local-model agents. Removing asks first.
- **`.env`** by hand, then `make up` (stackctl: Containers, `A`).

Removing always takes the highest number. Its container goes, and its running sessions end; its
volumes stay, so its login and sessions are back when you add it again.[^up-script]

`make up` runs `scripts/agents-config.py`, which writes the agent services into
`compose.agents.yaml` (generated, ignored by Git). It also sets `COMPOSE_FILE` in `.env`, so that
every `docker compose` in the stack folder reads that file, and `COMPOSE_PROFILES=agents`. Leave
both as they are. An install from before has `COMPOSE_PROFILES=instances-N`; the script turns it
into `AGENT_COUNT=N` the first time.[^agents-config]

# How do I give every agent this machine's own mounts?

Put them in `agent-mounts.yaml` next to `compose.yaml` (ignored by Git; start from
`agent-mounts.example.yaml`): a YAML list of volume
entries, as under a service's `volumes:`. `scripts/agents-config.py` copies them into every
`claude-N`, also the ones you add later, but never into a local-model agent.

```yaml
- type: bind
  source: ${HOME}/src/github.com
  target: /home/${USER_NAME:-developer}/src/github.com
  bind:
    create_host_path: false
```

Then `make up`. Do not list agents by name in `compose.override.yaml`: an agent named there that
does not run (above `AGENT_COUNT`) makes every `docker compose` fail. The override is still the
place for the other services, such as the broker's push key.

# Does `make up` interrupt the agents' work?

Recreating an agent stops its sessions: a turn that was running is cut off, and its
background shells end. So `make up`:

1. builds the images first, while everything runs;
2. waits until no team session is in a turn or has a background shell that started less than
   `UP_SHELL_AGE` minutes ago, and names the sessions it waits for. A build or a test run ends
   soon; a loop that polls a merge request runs for hours and doesn't hold the restart. It also
   waits while a spawn waits for your approval: phei restarts too and drops an open approval, so
   approve or deny it first;
3. notes which sessions run, recreates the containers, and resumes those of them the restart
   stopped, as **Resume** in the web UI does, once each agent's relay reports them. A session
   counts as resumed once its relay reports it running; one that is still stopped after 30
   seconds is resumed once more. A session a team leader spawned stays stopped when its task is
   done or failed, as it would end within 15 minutes anyway; **Resume** in the web UI brings it
   back.[^agent-restart]

| Setting (shell or `.env`) | Default | Effect |
|---|---|---|
| `UP_WAIT` | `30` | minutes to wait at most; after that `make up` stops and the agents keep running. `0` restarts at once: `UP_WAIT=0 make up` |
| `UP_SHELL_AGE` | `10` | minutes a background shell holds the restart; an older one is cut off and the session resumed |
| `UP_RESUME` | `1` | `0` leaves the stopped sessions to **Resume** in the web UI |

Only sessions in a team hold the restart: phei's team members, as the Teams page shows them.
Sessions outside a team are restarted and resumed too, but nobody waits for their turn, so finish
or pause it first. A resumed session continues its conversation and its `/goal`, not the turn the
restart cut off. A session the resume could not reach within three minutes is listed at the end;
resume it from the web UI. On the first start there is no broker yet, and nothing to wait for.

# How do I log an agent in?

- stackctl, **Accounts** tab: `l` runs `claude auth login` in the agent (`C` for a Console
  login). The login runs full screen so you can copy the URL in one piece.
- Web UI, **Agents** page: an agent without a login shows **Not logged in** and a **Log in**
  button.[^agents-page] It opens `claude auth login` in the browser terminal;[^term] copy the URL, sign in and paste
  the code back. This needs a host worker, see [Run the host worker](run-the-host-worker.md).[^hostterm]
- Or attach with `make agent-N` and run `/login` in Claude Code.

The login is stored in that agent's volumes only: `claude_N_home` (the home directory, with
`~/.claude.json`) and `claude_N_state` (`~/.claude`, with `.credentials.json`, transcripts and
history). Do not put `ANTHROPIC_API_KEY` or `CLAUDE_CODE_OAUTH_TOKEN` into the shared `.env`.

# Which account may an agent use?

One the provider's terms let you use for it. Each agent's account stays under its provider's
terms, and marathon does not change them. Do not add or rotate accounts to multiply a plan's
limits, do not switch an agent to another account when the first one reaches its limit, and do
not share one person's subscription. Holding several personal subscriptions and moving between
them at each limit counts as circumventing limits too. For many agents, use seats of a team or
enterprise plan, API billing through a Console login (`C` in stackctl), or local-model agents.
See [Who is marathon for, and how may it be used?](../intended-use.md).

# How do I see which account an agent uses?

stackctl's **Accounts** tab and the web UI's Agents page show each agent's e-mail, organization,
plan and plan-limit use. In tmux, the status bar and the shell prompt show a label:

```text
agent-1 | developer@example.org          0:bash*        2026-10-19 17:00
[node@developer@example.org workspace]$
```

`AGENT_DISPLAY_MODE` in `.env` chooses the label: `email` (default), `localpart` (without the
domain), `organization`, or `manual` (always `AGENT_N_LABEL`). `AGENT_N_LABEL` is also the
fallback before the first login. The label comes from the agent's own `~/.claude.json`; it is
display metadata, not proof of billing. `claude auth status` or `/status` in Claude Code is the
authoritative check.[^identity] For screen sharing, prefer `localpart` or `manual`.

`./scripts/agents.sh` (`make agents`) lists the active agents with their labels.

### Name and icon in the web UI

The web UI shows each agent by its name instead of its id (`claude-1`), with its login as
a badge (**Anthropic · e-mail**). An admin sets the name and an icon on the Agents page with
the pencil next to the agent: the agent's colour, the logo of Claude, Anthropic, NVIDIA or
AMD, or a generic **Other AI** sparkle (for OpenAI and other models). The broker keeps them in `agent-looks.json` in `BROKER_STATE_DIR`; no restart is needed.[^agentlook]
Without a name set there, the web UI uses `AGENT_N_LABEL` from `.env` (after the agent image
is rebuilt once, since the relay reports it), else the id. The id stays the tooltip.

The logos come from [Simple Icons](https://simpleicons.org) (CC0-1.0)[^simple-icons] and are bundled in the
web UI, so nothing is loaded from outside. They remain their owners' trademarks and only say
what an agent runs on. OpenAI is not in Simple Icons, so it gets the generic icon instead of its logo.

# How do I attach to an agent's tmux?

| From | How |
|---|---|
| Shell | `make agent-N` for any N up to `AGENT_COUNT` (`./scripts/agent.sh N`); `Ctrl-b d` detaches.[^agent-script] For `claude-local-1`: `docker compose exec claude-local-1 tmux new-session -A -s code` |
| stackctl | Accounts, `a` (embedded; `F12` returns) |
| Web UI | Agents page, **tmux**, or **Terminal** in a conversation; the session rail beside the terminal switches between sessions, see [Use the web UI from your phone](use-the-web-ui-from-your-phone.md#how-do-i-switch-between-sessions) |

A new tmux session `code` starts Claude Code in its first window; when it exits, the window drops
to a shell. `Ctrl-b C` opens another Claude Code window, `Ctrl-b c` a shell window. The tmux server
lives in the container: recreating the agent ends it.

# Can several agents work in the same repository?

They share the files, not separate checkouts: the agents `claude-1` … `claude-N` mount
`SHARED_REPOS_DIR` read and write (the local agent does not, it sees only its own folder). Give
parallel work separate repositories or separate Git worktrees, and never let two agents run
mutating Git commands in the same checkout at the same time.

Sessions a team leader starts get a worktree of their own: `<repository>.worktrees/<task>` next
to the repository, on the branch `spawn/<team>/<task>`.[^relay] See [Work in teams](work-in-teams.md).

# Can an agent use the GitHub CLI?

Yes. The agent image has `gh` (2.107.0, checked against the release checksums).[^dockerfile] Nothing in the
stack signs it in: run `gh auth login` inside the agent, or give the agent `GH_TOKEN` or
`GITHUB_TOKEN` yourself, for example in `compose.override.yaml`. The token in
`GITHUB_PERSONAL_ACCESS_TOKEN` belongs to the `github-mcp` service and does not reach `gh`.
A `gh auth login` is stored in the agent's home volume, like its Claude login.

[^compose]: `compose.yaml`: the agent templates, their own home and state volumes, and `SHARED_REPOS_DIR` mounted read and write.
[^agents-config]: `scripts/agents-config.py`: `AGENT_COUNT`, `LOCAL_AGENT_COUNT`, `COMPOSE_FILE`, `COMPOSE_PROFILES=agents`, the `instances-N` migration, `agent-mounts.yaml` and `compose.agents.yaml`.
[^up-script]: `scripts/up.sh`: runs `agents-config.py`; `--remove-orphans` removes agents above the count and keeps their volumes.
[^agent-script]: `scripts/agent.sh`: attaching `claude-N` up to `AGENT_COUNT` with `tmux new-session -A -s code`.
[^identity]: `agents/claude-identity.py`: each agent's label from `AGENT_DISPLAY_MODE` and `~/.claude.json`.
[^dockerfile]: `agents/Dockerfile`: the agent image and its tools, `gh` (`GH_VERSION`) checked against the release checksums.
[^term]: `broker/term.go`: the web terminal and its login mode.
[^hostterm]: `tui/hostterm.go`: the host worker opens the terminal and runs `claude auth login`.
[^agents-page]: `broker/webui/src/pages/Agents.jsx`: the Agents page, **Not logged in** and **Log in**.
[^agentcount-ui]: `broker/webui/src/components/agentcount.jsx`: the Agents card for admins.
[^agentcount]: `tui/agentcount.go`: adding and removing agents, at most 64 of a kind.
[^agentlook]: `broker/agentlook.go`: agent names and icons in `agent-looks.json`.
[^relay]: `agents/inbox-relay.py`: a spawned session's worktree `<root>.worktrees/<task>` on `spawn/<team>/<task>`.
[^env-example]: `.env.example`: `AGENT_COUNT=2`, `LOCAL_AGENT_COUNT=1`, `AGENT_DISPLAY_MODE=email`.
[^simple-icons]: `https://simpleicons.org`: the logos bundled in the web UI, CC0-1.0.
[^agent-restart]: `scripts/agent-restart.py`: the team sessions in a turn or with young background shells (the relay's `shellsSince`), open spawn approvals, the sessions to resume (without the spawns of finished tasks) and `POST /api/restarted/resume`, `UP_WAIT`, `UP_SHELL_AGE` and `UP_RESUME`.
