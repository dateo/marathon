---
type: Howto
title: "How do I lint the shared repositories with MegaLinter?"
description: "Run a MegaLinter scan of the shared repositories from any agent with the megalint command, and where the report ends up."
tags: [howto, megalinter, lint]
aliases: [megalint, linting]
status: stable
timestamp: "2026-12-03T10:50:00Z"
generated: {by: claude-code/opus-5-5, at: "2026-11-27T18:00:00Z"}
sources:
  - agents/megalint.sh
  - compose.yaml
---

# How do I lint the shared repositories with MegaLinter?

Run `megalint` in any agent shell, or let Claude run it with its Bash tool. It takes no
arguments.

# What does a scan cover?

The `megalinter` service scans the **whole** shared mount (`SHARED_REPOS_DIR`), not the current
folder. The report goes to `megalinter-reports` in that mount. Fixes are not applied
(`APPLY_FIXES=none`).

# How is it protected?

The service checks the calling agent with the gateway key, accepts no file paths or shell
arguments, and runs one scan at a time. It runs as your host UID and GID, so the report is not
owned by root. No Docker socket is mounted into the agents.

# Which settings apply?

| Setting | Default | Meaning |
|---|---|---|
| `MEGALINTER_TIMEOUT` | 1200 | Seconds a scan may run in the service |
| `MEGALINTER_CLIENT_TIMEOUT` | 1300 | Seconds `megalint` waits for the result |

# Limitations

- Only one scan runs at a time: a second `megalint` while one runs gets "another MegaLinter run
  is in progress" (HTTP 409). Agents share the report folder.

# Citations

1. `agents/megalint.sh`: the `megalint` command in the agents.
2. `compose.yaml`: the MegaLinter service and its report folder.
