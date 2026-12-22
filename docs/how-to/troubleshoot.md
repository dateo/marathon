---
type: Troubleshooting
title: "Troubleshoot the stack"
description: "Symptom, cause and fix for the problems seen most: the web UI not reachable, replies not delivered, sessions shown in the wrong state, the web terminal and login, teams, local-model agents, MCP tools failing, and where to find the logs."
tags: [troubleshooting, logs, inbox, web-ui, mcp, teams, local-model]
aliases: [fehlersuche, debugging, problems]
status: stable
generated: {by: claude-code/opus-5-5, at: "2026-12-11T18:25:00Z"}
sources:
  - {id: smoke, resource: ../../scripts/smoke.sh, title: "make check: containers, MCP registrations, accounts and skills"}
  - {id: relay, resource: ../../agents/inbox-relay.py, title: "The relay's delivery errors and spawned-session checks"}
  - {id: entrypoint, resource: ../../agents/agent-entrypoint.sh, title: "Starts the relay with its log file"}
  - {id: access, resource: ../../broker/access.go, title: "The access list BROKER_ALLOW"}
  - {id: errors, resource: ../../broker/errors.go, title: "The broker's error pages for clients and agent ports"}
  - {id: broker-main, resource: ../../broker/main.go, title: "The broker's handlers, including the missing-relay answers"}
  - {id: inbox, resource: ../../broker/inbox.go, title: "The headings that start a list of open points"}
  - {id: chat, resource: ../../broker/chat.go, title: "Renaming a session through the relay"}
  - {id: clipboard, resource: ../../broker/webui/src/lib/clipboard.js, title: "Copying text outside a secure context"}
  - {id: termpaste, resource: ../../broker/webui/src/lib/termpaste.js, title: "Pastes without control characters, clipboard writes only after a user action"}
  - {id: phei, resource: ../../broker/phei.go, title: "The broker's phei settings and their errors"}
  - {id: spawn, resource: ../../broker/spawn.go, title: "Starting team and spawned sessions"}
  - {id: llm, resource: ../../broker/llm.go, title: "The local agents' model gateway and its errors"}
  - {id: hookauth, resource: ../../broker/hookauth.go, title: "Each agent's own hook token and its errors"}
  - {id: compose, resource: ../../compose.yaml, title: "BROKER_BIND and the Playwright MCP flags"}
  - {id: files, resource: ../../broker/files.go, title: "The file viewer and its 15-second wait for the host worker"}
  - {id: envadmin, resource: ../../broker/envadmin.go, title: "The .env keys the web UI may change"}
  - {id: hostfile, resource: ../../tui/hostfile.go, title: "Opening a mapped folder on the host"}
  - {id: term, resource: ../../tui/term.go, title: "stackctl's terminal: held clipboard writes"}
---

# Troubleshoot the stack

Start with `make check` (`scripts/smoke.sh`): it shows container status, MCP registrations,
account labels and skills.[^smoke] The tables below go from what you see to what to do.

# Where are the logs?

| Component | Log |
|---|---|
| Any service | `docker compose logs --tail=100 <service>`, or stackctl Containers, `l` |
| session-broker | `docker compose logs session-broker`: hook events, restored items, revived MCP sessions |
| Relay in an agent | `/tmp/stack-inbox-relay.log` in the agent container[^entrypoint] |
| Host worker | `journalctl --user -u stackctl-serve` |
| MCP registrations | `docker compose exec claude-1 claude mcp list` |
| Plugins | `docker compose exec claude-1 claude plugin list` |

# Why can't I reach the web UI?

| What you see | Cause | Fix |
|---|---|---|
| Connection refused or timeout | `BROKER_BIND` is loopback or another interface, or the broker was not restarted after a change | Set the interface in stackctl (Inbox, `b`, or Setup, "Web inbox access"); stackctl restarts the broker[^compose] |
| "This device may not use the stack inbox" | The client's address is not in `BROKER_ALLOW` | Add the address or network[^access] |
| Sign-in fails | Wrong token, or `BROKER_TOKEN` changed | Open the sign-in link or QR code from stackctl (`W`) again |
| "The session broker does not answer" stays at the bottom right | The page's inbox requests have failed for more than 10 seconds: the broker is down or restarting, or the network to it is | Check `docker compose ps session-broker` and its log; the page retries every few seconds and the notice goes once it answers. A single dropped request (a phone waking up) no longer shows it |

# Why was my reply not delivered?

| What you see | Cause | Fix |
|---|---|---|
| "Not delivered: that session is no longer running in pane %N" | The agent process (Claude Code) the request belongs to has ended or was restarted | Resume the session and answer again, or answer in the terminal[^relay] |
| "Not delivered: pane %N no longer runs the agent (now: …)" | Another program runs in the pane | Answer in the terminal |
| Nothing from an agent reaches the inbox; its relay log or the broker log shows 401 "bad token" on `/hook` or `/relay/next` | The agent still sends the old shared `MCP_GATEWAY_KEY`, or its `BROKER_HOOK_TOKEN` was made from another `BROKER_HOOK_SECRET` | `make up`: it writes the secret and every agent's token and recreates the broker and the agents. See [Update the stack](update-and-rebuild.md#why-must-i-run-make-up-after-an-update-that-changes-the-agents-tokens)[^hookauth] |
| `docker compose up` stops with "Set BROKER_HOOK_SECRET" | The secret is made by `scripts/agents-config.py`, which plain `docker compose up` does not run | `make up` (or `./scripts/up.sh`) |
| 403 "X-Agent does not match the token" or "agent does not match the token" | A script or an older hook names another agent than the one its token belongs to | Use that agent's own token; the broker takes the agent from it[^hookauth] |
| "no stack-inbox-relay is running in claude-N" | The relay is not running, or the agent image predates it | Check the relay log; rebuild the agent image[^broker-main] |
| The terminal also showed the dialog and I answered there | Both work; the first answer wins | Nothing to do: the inbox item disappears |

# Why does a session show the wrong state?

| What you see | Cause | Fix |
|---|---|---|
| "Idle" although the agent said it waits for background shells | Background Bash commands still run | It shows as **Background**; the agent continues when they finish |
| "Idle" although the last message has a `Still open:` list | The item was lost and not restored yet, or the list is not in the expected form | Wait one report (a few seconds) after a restart. The list needs a heading line such as `Still open:`, `Open points` or `Open questions` (also German: `Noch offen`, `Offene Punkte`), followed by `-`, `*` or `1.` items[^inbox] |
| **Needs you**, or "Waits for you in the terminal" on the Agents page, with nothing in the inbox | A question, permission prompt or dialog is on the session's screen that the inbox does not carry (Claude Code reports the session as waiting, with the reason underneath) | Open the session's terminal and answer there. This wins over running background shells |
| A session is listed under **Stopped by restart** | Its container was recreated or restarted while it ran | **Resume** starts it again in its folder, with its team and task; an interrupted task then continues by itself. The X forgets it |
| **Interrupted** after an update | Background commands died with the old container | Sessions resumed from **Stopped by restart** continue by themselves. Otherwise **Continue the task**, or dismiss it |
| Open points show a text field instead of buttons | The point names no alternatives | Ask the agent for bracketed options: `[yes \| no]`, `[a \| b \| c]` |

# Why does the web terminal, a diagram, rename or login not work?

| What you see | Cause | Fix |
|---|---|---|
| "The diagram could not be drawn: …" under a `mermaid` code block | The diagram has a syntax error | The block's source and the reason are shown; ask the agent to fix the diagram |
| Renaming says "The relay in claude-N cannot rename sessions yet" | The agent's relay predates renaming | Rebuild the agent image once (Containers, **Update**)[^chat] |
| The terminal page shows the web UI's error page instead of tmux, or stays blank | The browser cached a broker from before the terminal was framed in the page (`frame-ancestors 'none'` on `/terminal.html`) | Reload the page once; update the broker if it is older than this change |
| A copy in the web terminal does not reach the clipboard | Over plain HTTP the browser has no clipboard API; the page falls back to a copy that only works right after you clicked or typed | Copy again with a mouse drag or the keyboard in the terminal; on HTTPS or `localhost` the clipboard API is used[^clipboard] |
| The web terminal says "The agent wanted to set the clipboard" and nothing was copied | The agent sent text to the clipboard (OSC 52) more than 2 seconds after your last key, click or touch in the terminal; only copies that follow your own action are written | **Show the agent's text** opens it in the Copy sheet; copy it from there if you expect it, or copy again in tmux right after a key or a drag[^termpaste] |
| A paste in the web terminal asks "Paste N lines?", or arrives without some characters | Every paste drops control characters (escape sequences included; tab and line breaks stay), and a paste of several lines waits for **Paste** so no line runs unseen | Check the text in the dialog and choose **Paste**; send escape sequences with the key bar or the keyboard instead[^termpaste] |
| **Log in** on the Agents page opens nothing, or the terminal says no host worker is connected | The web login runs `claude auth login` through the host worker | [Run the host worker](run-the-host-worker.md), or log in from stackctl (Accounts, `l`) |

# Why do teams or spawned sessions fail?

| What you see | Cause | Fix |
|---|---|---|
| "phei is not configured for the broker (PHEI_URL, PHEI_TOKEN)" on Teams or Channels | The broker has no phei address or token | Run `./scripts/phei-config.py`, then `make up`[^phei] |
| "phei: it does not accept the broker's token; run ./scripts/phei-config.py and recreate phei" | phei's config predates the broker's token | `./scripts/phei-config.py && docker compose up -d --force-recreate phei` |
| "claude-N cannot start team sessions yet: recreate the agent once" (or "cannot start spawned sessions yet") | The agent's relay is older than teams | Recreate the agent once (`make up`, or Containers, **Update**) |
| A team leader's `team_spawn` fails with "spawning is off: set PHEI_SPAWN_TOKEN" | The spawn token is missing for phei and the broker | Run `./scripts/phei-config.py`, then `make up`[^spawn] |
| A spawned session fails with "is not in the shared repositories" | The leader asked for a folder outside `REPOS_TARGET`, or for a local agent | Use a repository under the shared repositories; local agents cannot be spawned, start their session from the web UI |

See [Work in teams](work-in-teams.md).

# Why does a local-model agent fail?

| What you see | Cause | Fix |
|---|---|---|
| 403 "not for local-model agents" on the browser MCP servers or the artifact library | Local agents without `LOCAL_AGENT_ACCESS=shared` get neither: a browser would give them internet access | Expected; use a Claude agent for browser work, or `LOCAL_AGENT_ACCESS=shared` when the data may leave your infrastructure[^hookauth] |
| Saving a model server says "enter the key again for the new URL" | Its URL changed; the saved key goes only to the address it was entered for | Enter the key again with the new URL[^llm] |
| "no local model configured (VLLM_URL, VLLM_API_KEY)" | The broker has no model server address or key | Set both in `.env`, then `make up`[^llm] |
| "the local model server did not answer" or "no model from the local model server" | vLLM is down or unreachable from the broker | Check vLLM; the broker log shows its errors. A failure is remembered for 15 seconds |
| "bad token", or the local agent shows **Not logged in** | `LLM_TOKEN_LOCAL_1` was empty when the broker or the agent started | `make up` (it adds the token and recreates the broker and the local agent) |
| The local agent has no `phei` tools | `PHEI_TOKEN_LOCAL_1` is missing (installs older than local agents) | `python3 scripts/phei-config.py`, then `make up` |

See [Run local-model agents](run-local-model-agents.md).

# Why do the stack MCP tools fail?

| What you see | Cause | Fix |
|---|---|---|
| `stack` tools fail after a broker update | A client did not get its session revived (older broker) | Update the broker; in Claude Code, `/mcp` reconnects |
| `ask_user` returns no question after a broker restart | Open questions are kept in memory only | Ask again |
| A team leader's `team_spawn` says "only the leader of a standing team can start sessions", or `team_message` says "not in your team", though phei lists the session in the team | The MCP entry for phei (or the hooks) runs `phei mcp-headers` without `exec`: Claude Code starts it through `sh -c`, so it names that `sh` instead of the Claude process, and phei cannot link the connection to the session in the team | `make up`: it puts `exec` in front in `config/mcp-servers.json`, and the image's hooks and the bootstrap entries have it. Restart the session, or `/mcp reconnect phei` |
| The live view says the browser is not live, though the agent uses Playwright | Your `config/mcp-servers.json` entry for `playwright` or `chrome-devtools` still points at the container (you changed it, so `make up` left it), or the agent runs an older image | Point the entry at `http://session-broker:8790/browser/<name>/mcp` with `headersHelper: "exec phei mcp-headers"` (as in `config/mcp-servers.default.json`) and rebuild the agents. The screenshots the session took still show |
| `stack` missing in `claude mcp list` | The bootstrap did not run or failed. Older agent images could hang forever in the plugin install before the bootstrap (the container log ends at "Registering shared-browser-tools Claude plugin...") | Rebuild the agent image; until then, end the hung `claude plugin marketplace add` process in the agent and the entrypoint continues. The bootstrap prints `[bootstrap] Registered the stack inbox, …` |
| Playwright: "Browser is already in use for …/mcp-chrome-…, use --isolated" | All MCP sessions shared one browser profile, and another session (another agent, another session, a reconnect) still held it | `compose.yaml` starts `playwright-mcp` with `--isolated`; recreate it with `docker compose up -d --no-deps playwright-mcp` |
| Playwright or Chrome DevTools: `net::ERR_CONNECTION_REFUSED` at `http://localhost:…` | The browser runs in its own container (`playwright-mcp`, `chrome-devtools-mcp`), where `localhost` is that container, not the agent | Open the agent by name, e.g. `http://claude-2:3000`, and let the dev server listen on `0.0.0.0`, not `127.0.0.1` |
| `playwright: … Needs authentication` | Playwright MCP answers 403 to any Host header but localhost (DNS rebinding protection) | `compose.yaml` passes `--allowed-hosts playwright-mcp:8931,…`; recreate the service with `docker compose up -d --no-deps playwright-mcp` |
| The MCP page shows an agent as "does not see the stack list yet" | The agent was created before `config/` was mounted | Recreate the agent once (`make up`). Local-model agents get no stack MCP list and are never named here |
| The MCP page names an agent's relay as too old | The agent image predates the MCP list | Rebuild the agent image once |
| A server shows "Not applied yet" for long | The relay could not run `claude mcp add-json`; the reason is shown as "could not apply everything" | Fix the entry; check `/tmp/stack-inbox-relay.log` in the agent |
| `github` shows Failed | `GITHUB_PERSONAL_ACCESS_TOKEN` is empty; the `github-mcp` container waits (its log says so) | Set the token in `.env`, then `docker compose up -d github-mcp` |
| A new session sits at "Accessing workspace" or another question | A startup question on Claude Code's screen | Answer it in the inbox (Startup question); the trust question is answered Yes after 30 seconds. Older relays do not report it: rebuild the agent image |
| Sign-in page: "The host worker … is older than the broker", or a job fails with `unknown operation "oidc_save"` | The running stackctl (TUI or `stackctl serve`) was built before the broker | `make tui-build`, then `systemctl --user restart stackctl-serve` or restart the TUI |
| A fixed MCP server still fails in a running session | Sessions connect to their MCP servers when they start | `/mcp` in Claude Code reconnects; a newly registered server needs a new or resumed session |

# Why does an agent's link or file not open?

| What you see | Cause | Fix |
|---|---|---|
| "Nothing answers on this port" (502) on an agent port | Nothing runs on that port in the agent, or the app listens on `localhost` only | Start the app and bind it to `0.0.0.0`[^errors] |
| "Sign in to the web UI first" on an agent port | No web UI session for this host | Sign in at the linked address, then reload the page |
| The file viewer says no host worker answered | Neither stackctl nor `stackctl serve` runs, or it did not answer within 15 s[^files] | [Run the host worker](run-the-host-worker.md) |
| The file viewer says the host worker is older than the broker and cannot read files | The running stackctl (TUI or `stackctl serve`) was built before the file viewer | `make tui-build`, then `systemctl --user restart stackctl-serve`, or quit and start stackctl again |

| Opening a folder in the host's file manager says "the folder changed while it was checked" | The path in the agent changed (a symlink or another folder) between the worker's check and the opener | Try again; if it repeats, look at what in the agent replaces that folder[^hostfile] |

More in [Open what an agent shows me](open-agent-links-and-ports.md#troubleshooting).

# Why can't I change a setting, or why was a copy held back?

| What you see | Cause | Fix |
|---|---|---|
| A key on the web UI's **Settings** page has no field and says "Decides what the host mounts or runs: change it in stackctl on the host" | Host paths and folders, `COMPOSE_*`, the registry and image versions, `DOCKER_FOR_AGENTS`, `IOS_DEVICE`, the local agents' access, CA certificates, phei's source and the stack's own secrets change only on the host | Change it in stackctl's Env tab or in `.env`, then `make up`[^envadmin] |
| Saving on the Settings page answers "… decides what the host mounts or runs" | A script or an older page sent one of those keys; the broker and the host worker refuse it | As above |
| stackctl says "the agent wanted to set the clipboard … F2 copies it" | An agent sent a clipboard write (OSC 52) without a key or click of yours in the pane within 2 seconds | Press `F2` if you expect that text; otherwise ignore it[^term] |

# Why does the Containers page show nothing?

No host worker is connected: neither the stackctl TUI nor `stackctl serve` runs, or it cannot
reach the broker. See [Run the host worker](run-the-host-worker.md).

# Why does Docker refuse to start the stack?

| What you see | Cause | Fix |
|---|---|---|
| `Set … in .env` | A required setting is empty | Fill it in, or run `./scripts/setup.sh` |
| `bind source path does not exist` | A host path from `compose.yaml` is missing | Create it, see [Set up the stack](get-started.md) |
| HTTP 429 while pulling | Docker Hub rate limit | Set `DOCKER_REGISTRY` to a pull-through cache |
| `make up` stops in a build at `go mod download` (or `npm install`) with `lookup proxy.golang.org on <router>:53: … i/o timeout`, or `dial tcp [2a00:…]:443: connect: network is unreachable` | The build containers get no DNS answer: Docker hands them the host's name server (often the router), which they cannot reach or which does not answer them. The IPv6 error follows from it: Docker's network has no IPv6 | Test with `docker run --rm busybox nslookup proxy.golang.org` and again with `--dns 1.1.1.1`. If only the second works, add a second server in `/etc/docker/daemon.json` (`{"dns": ["<router>", "1.1.1.1"]}`), `sudo systemctl restart docker`, then `make up`. If both fail, the host's firewall or VPN keeps Docker's network off the internet. Builds can also use the host's network: `build: {network: host}` for the failing services in `compose.override.yaml` |
| `dind` stays unhealthy, or `docker-gate` cannot reach it, after an update | The certificates now come from the one-shot `dind-certs` service; `dind` and `docker-gate` must start after it with its volumes | `docker compose up -d --force-recreate dind-certs dind docker-gate`, then remove the old volume: `docker volume rm marathon_dind_certs`; see [Let the agents use Docker](let-agents-use-docker.md#updating-from-a-version-with-dind_certs) |
| TLS errors to internal services | The company CA is not trusted | Mount the CA certificate into the affected services; `NODE_EXTRA_CA_CERTS` covers Node processes only, not Java (SonarQube) or Chromium |

[^smoke]: `scripts/smoke.sh`: `make check`, with container status, MCP registrations, account display and mounted skills per agent.
[^relay]: `agents/inbox-relay.py`: the relay's "Not delivered" errors and the check that a spawned session's folder is in the shared repositories.
[^entrypoint]: `agents/agent-entrypoint.sh`: starts the relay with its log at `/tmp/stack-inbox-relay.log`.
[^access]: `broker/access.go`: the access list (`BROKER_ALLOW`).
[^errors]: `broker/errors.go`: the error pages for refused clients and agent ports ("Nothing answers on this port", "Sign in to the web UI first").
[^broker-main]: `broker/main.go`: the answers when no stack-inbox-relay runs in an agent, and the relay too old for team sessions.
[^inbox]: `broker/inbox.go`: `openHeading`, the headings that start a list of open points.
[^chat]: `broker/chat.go`: renaming a session, refused by a relay that predates it.
[^clipboard]: `broker/webui/src/lib/clipboard.js`: the clipboard API in a secure context, `execCommand("copy")` otherwise.
[^termpaste]: `broker/webui/src/lib/termpaste.js`: `sanitizePaste`, `pasteLines` and the 2-second `gestureGate` the terminal page uses for pastes and OSC 52 writes.
[^phei]: `broker/phei.go`: phei beside the broker, `PHEI_URL`, `PHEI_TOKEN` and the errors when they are missing or refused.
[^spawn]: `broker/spawn.go`: starting sessions for teams, `PHEI_SPAWN_TOKEN` and the relay check.
[^llm]: `broker/llm.go`: the local agents' model gateway, its errors and the 15-second memory of a failure; a changed server URL needs its key again.
[^hookauth]: `broker/hookauth.go`: 401 "bad token", the 403 when a request names another agent, and the 403 for fenced local agents.
[^compose]: `compose.yaml`: `BROKER_BIND` (default loopback) and `playwright-mcp` with `--isolated` and `--allowed-hosts`.
[^files]: `broker/files.go`: the file viewer and its 15-second wait for the host worker.
[^envadmin]: `broker/envadmin.go`: `webEditable` and the 422 for any other key; `tui/envreport.go` checks the same list.
[^hostfile]: `tui/hostfile.go`: `recheckHostDir` and its error.
[^term]: `tui/term.go`: the 2-second window and the held write; `tui/model.go` binds `F2` while one waits.
