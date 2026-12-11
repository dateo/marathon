---
type: Howto
title: "How do I lint the shared repositories with MegaLinter?"
description: "Run a MegaLinter scan of the shared repositories from any agent with the megalint command, and where the report ends up."
tags: [howto, megalinter, lint]
aliases: [megalint, linting]
status: stable
generated: {by: claude-code/opus-5-5, at: "2026-12-04T10:00:00Z"}
sources:
  - {id: megalint, resource: ../../agents/megalint.sh, title: "The megalint command in the agents"}
  - {id: server, resource: ../../megalinter/server.py, title: "The scan service: key check, allowed agents, one scan at a time"}
  - {id: compose, resource: ../../compose.yaml, title: "The megalinter service, its user, settings and mount"}
---

# How do I lint the shared repositories with MegaLinter?

Run `megalint` in an agent's shell, or let the agent run it with its Bash tool. It takes no
arguments.[^megalint] Every `claude-N` can; a local-model agent only with `LOCAL_AGENT_ACCESS=shared`,
because a fenced-in one cannot reach the service.

# What does a scan cover?

The `megalinter` service scans the **whole** shared mount (`SHARED_REPOS_DIR`, at the agents'
`REPOS_TARGET` path), not the current folder. The report goes to `megalinter-reports` in that mount. Fixes are not applied
(`APPLY_FIXES=none`).[^compose]

# How is it protected?

The service checks the calling agent with the gateway key, accepts no file paths or shell
arguments, and runs one scan at a time.[^server] It runs as your host UID and GID, so the report is not
owned by root. No Docker socket is mounted into the agents.

# Which settings apply?

| Setting | Default | Meaning |
|---|---|---|
| `MEGALINTER_TIMEOUT` | 1200 | Seconds a scan may run in the service |
| `MEGALINTER_CLIENT_TIMEOUT` | 1300 | Seconds `megalint` waits for the result |

# Limitations

- Only one scan runs at a time: a second `megalint` while one runs gets "another MegaLinter run
  is in progress" (HTTP 409). Agents share the report folder.
- A fenced-in local-model agent (the default) has no connection to the service.

[^megalint]: `agents/megalint.sh`: the `megalint` command in the agents: no arguments, `AGENT_ID` and the gateway key, `MEGALINTER_CLIENT_TIMEOUT`.
[^server]: `megalinter/server.py`: the gateway key check, the accepted `AGENT_ID`s (`agent-N`, `agent-local-N`), the folder it scans (`MEGALINTER_WORKSPACE`), the lock and the 409 answer.
[^compose]: `compose.yaml`: the MegaLinter service, its host UID and GID, `APPLY_FIXES=none`, `MEGALINTER_WORKSPACE` set to the mount's target, the report folder and the timeouts.
