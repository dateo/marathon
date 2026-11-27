---
type: Troubleshooting
title: "Troubleshoot the stack"
description: "Symptom, cause and fix for the problems seen most: the web UI not reachable, replies not delivered, sessions shown in the wrong state, MCP tools failing, and where to find the logs."
tags: [troubleshooting, logs, inbox, web-ui, mcp]
aliases: [fehlersuche, debugging, problems]
status: stable
timestamp: "2026-11-27T18:00:00Z"
generated: {by: claude-code/opus-5-5, at: "2026-11-27T18:00:00Z"}
sources:
  - agents/inbox-relay.py
  - broker/main.go
  - broker/access.go
  - scripts/smoke.sh
---

# Troubleshoot the stack

Start with `make check` (`scripts/smoke.sh`): it shows container status, MCP registrations,
account labels and skills. The tables below go from what you see to what to do.

# Where are the logs?

| Component | Log |
|---|---|
| Any service | `docker compose logs --tail=100 <service>`, or stackctl Containers, `l` |
| session-broker | `docker compose logs session-broker`: hook events, restored items, revived MCP sessions |
| Relay in an agent | `/tmp/stack-inbox-relay.log` in the agent container |
| Host worker | `journalctl --user -u stackctl-serve` |
| MCP registrations | `docker compose exec claude-1 claude mcp list` |
| Plugins | `docker compose exec claude-1 claude plugin list` |

# Why can't I reach the web UI?

| What you see | Cause | Fix |
|---|---|---|
| Connection refused or timeout | `BROKER_BIND` is loopback or another interface, or the broker was not restarted after a change | Set the interface in stackctl (Inbox, `b`, or Setup, "Web inbox access"); stackctl restarts the broker |
| "This device may not use the stack inbox" | The client's address is not in `BROKER_ALLOW` | Add the address or network |
| Sign-in fails | Wrong token, or `BROKER_TOKEN` changed | Open the sign-in link or QR code from stackctl (`W`) again |

# Why was my reply not delivered?

| What you see | Cause | Fix |
|---|---|---|
| "Not delivered: that Claude session is no longer running in pane %N" | The Claude process the request belongs to has ended or was restarted | Resume the session and answer again, or answer in the terminal |
| "Not delivered: pane %N no longer runs Claude (now: …)" | Another program runs in the pane | Answer in the terminal |
| "No stack-inbox-relay is running in claude-N" | The relay is not running, or the agent image predates it | Check the relay log; rebuild the agent image |
| The terminal also showed the dialog and I answered there | Both work; the first answer wins | Nothing to do: the inbox item disappears |

# Why does a session show the wrong state?

| What you see | Cause | Fix |
|---|---|---|
| "Idle" although Claude said it waits for background shells | Background Bash commands still run | It shows as **Background**; Claude continues when they finish |
| "Idle" although the last message has a `Still open:` list | The item was lost and not restored yet, or the list is not in the expected form | Wait one report (a few seconds) after a restart. The list needs a heading line such as `Still open:`, `Open points` or `Open questions` (also German: `Noch offen`, `Offene Punkte`), followed by `-`, `*` or `1.` items |
| **Interrupted** after an update | Background commands died with the old container | **Continue the task**, or dismiss it |
| Open points show a text field instead of buttons | The point names no alternatives | Ask the agent for bracketed options: `[yes \| no]`, `[a \| b \| c]` |

# Why do the stack MCP tools fail?

| What you see | Cause | Fix |
|---|---|---|
| `stack` tools fail after a broker update | A client did not get its session revived (older broker) | Update the broker; in Claude, `/mcp` reconnects |
| `ask_user` returns no question after a broker restart | Open questions are kept in memory only | Ask again |
| `stack` missing in `claude mcp list` | The bootstrap did not run or failed | Check the container log; the bootstrap prints `[bootstrap] Registered the stack inbox, …` |

# Why does the Containers page show nothing?

No host worker is connected: neither the stackctl TUI nor `stackctl serve` runs, or it cannot
reach the broker. See [Run the host worker](run-the-host-worker.md).

# Why does Docker refuse to start the stack?

| What you see | Cause | Fix |
|---|---|---|
| `Set … in .env` | A required setting is empty | Fill it in, or run `./scripts/setup.sh` |
| `bind source path does not exist` | A host path from `compose.yaml` is missing | Create it, see [Set up the stack](get-started.md) |
| HTTP 429 while pulling | Docker Hub rate limit | Keep `DOCKER_REGISTRY` on a pull-through cache |
| TLS errors to internal services | The company CA is not trusted | Mount the CA certificate into the affected services; `NODE_EXTRA_CA_CERTS` covers Node processes only, not Java (SonarQube) or Chromium |
