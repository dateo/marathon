---
type: Concept
title: "The host worker"
description: "How the web UI's Containers, Sessions and terminal features work although the broker has no Docker access: stackctl on the host reports status, runs a fixed set of operations and bridges tmux into the browser."
tags: [architecture, stackctl, host-worker, containers, terminal]
status: stable
generated: {by: claude-code/opus-5-5, at: "2026-12-11T17:55:00Z"}
sources:
  - {id: hostworker, resource: ../../tui/hostworker.go, title: "The worker: report and session intervals, operations"}
  - {id: hostterm, resource: ../../tui/hostterm.go, title: "The worker side of terminals"}
  - {id: terminalframe, resource: ../../broker/webui/src/components/terminalframe.jsx, title: "The terminal inside the web UI"}
  - {id: sessions, resource: ../../tui/sessions.py, title: "The host's session list"}
  - {id: hostfile, resource: ../../tui/hostfile.go, title: "The worker side of the file viewer"}
  - {id: envreport, resource: ../../tui/envreport.go, title: "env_save and the keys the web UI may change"}
  - {id: stackops, resource: ../../tui/stackops.go, title: "The steps of update, apply, restart and logs"}
  - {id: containers, resource: ../../broker/containers.go, title: "The operations, unclaimedAfter and the /host/* handlers"}
  - {id: term, resource: ../../broker/term.go, title: "The WebSocket bridge"}
  - {id: files, resource: ../../broker/files.go, title: "The file viewer's queue for the worker"}
  - {id: main, resource: ../../broker/main.go, title: "The /host/* routes, Bearer token only"}
  - {id: serve-unit, resource: ../../scripts/stackctl-serve.service, title: "The systemd user unit of stackctl serve"}
---

# The host worker

The session-broker runs in a container without the Docker socket, on purpose. Everything the web
UI does with Docker (update or restart a service, list or delete sessions, open a terminal) is
done by a **host worker**: stackctl on the host, either `stackctl serve` (for example as a systemd
user service) or the stackctl TUI while it is open. It connects to the broker with
`BROKER_TOKEN` as a Bearer token on the `/host/*` endpoints; a browser session cannot act as a
worker.[^main]

# What does the worker do?

| Job | How | Interval |
|---|---|---|
| Container status | `POST /host/report`: state, image freshness, config drift, Claude Code version per service | every 20 seconds, and after each operation[^hostworker] |
| Operations | Long-polls `GET /host/next`, runs the operation, streams output to `POST /host/job` | on demand, one at a time |
| Session list | `POST /host/sessions`: every agent's sessions from stackctl's `sessions.py`: folder, branch, title, prompts, tokens per model, context, the skills each session loaded, and whether it runs[^sessions] | every 30 seconds, and after each operation |
| Terminals | Long-polls `GET /host/term-next`, opens a pty and connects it to `GET /host/term` (WebSocket)[^hostterm] | on demand |
| Files | Long-polls `GET /host/file-next`, reads the file or lists the folder for the web UI's file viewer and posts it to `POST /host/file`; opens a mapped folder in the host's file manager on request, after checking again right before the opener runs that the path still leads to the same folder[^hostfile][^files] | on demand |

The operations are a fixed list for services that exist in the stack: `check` (look for newer
images and a newer Claude Code), `update` (rebuild or pull,
then recreate every container on that image), `restart`, `logs`, `update_all` and `apply`
(apply `.env` and compose changes through `scripts/up.sh`), plus the session operations
`session_resume` and `session_delete` (a running session whose turn has finished is ended first:
its agent process (Claude Code) gets SIGTERM and its tmux pane is closed; one working on a turn is refused), `mcp_save`, which validates and writes the
stack MCP list (`config/mcp-servers.json`) that the web UI sends, and `oidc_save` and `env_save`,
which write the Settings page's changes into `.env`.[^stackops] `env_save` takes only keys that
do not decide what the host mounts, builds or runs, the same list the broker checks; host paths,
`COMPOSE_*`, image versions, Docker and iPhone for the agents and the stack's own secrets change
only in stackctl's Env tab.[^envreport] The status report also carries
that list, so the web UI can show it. New sessions do not need the worker: the agent's relay
starts them. An operation that no worker picks up within 30 seconds fails with an
explanation.[^containers]

```mermaid
sequenceDiagram
  participant U as Web UI
  participant B as session-broker
  participant W as host worker (stackctl)
  participant D as Docker
  U->>B: POST /api/containers/action {update, claude-1}
  B->>B: queue the operation
  W->>B: GET /host/next (long poll, Bearer BROKER_TOKEN)
  B-->>W: operation
  W->>D: docker compose build / up -d …
  W->>B: POST /host/job (output, then the result)
  U->>B: GET /api/containers/job (streamed output)
  W->>B: POST /host/report (new status)
```

# How does tmux get into the browser?

The worker attaches the agent's tmux in a pty, the same way stackctl's embedded terminal does,
and the broker joins two WebSockets: the browser's and the worker's. In the web UI the terminal
is the page `#/terminal/<agent>`, which frames `/terminal.html` beside the navigation (that
page alone may use the inline styles xterm.js draws with). The frame opens the WebSocket; it
tells the page around it which tmux window it shows, so the address follows without a new
connection, and a terminal picked in the navigation reaches it as a message.[^terminalframe]

```mermaid
sequenceDiagram
  participant P as Browser (terminal frame)
  participant B as session-broker
  participant W as host worker
  participant A as agent container
  P->>B: WebSocket /api/term?agent=claude-1&pane=%3&cols&rows
  B->>B: pending terminal request
  W->>B: GET /host/term-next (long poll)
  B-->>W: {id, agent, pane, cols, rows}
  W->>A: docker compose exec claude-1 … tmux attach (in a pty)
  W->>B: WebSocket /host/term?id=…
  B-->>P: bytes both ways, resize messages as JSON text frames
  Note over P,A: Detach closes the browser side only. tmux and the session keep running.
```

Frames pass through unchanged: binary frames carry terminal bytes, text frames carry control
JSON such as `{"type":"resize","cols":…,"rows":…}`. If no worker opens the terminal within 15
seconds, the browser gets a clear error.[^term]

# How do I keep the worker running without stackctl open?

Install it as a systemd user service with `make serve-install`, then
`systemctl --user enable --now stackctl-serve`.[^serve-unit] Add `loginctl enable-linger $USER` to keep it
running after you log out. See [Run the host worker](../how-to/run-the-host-worker.md).

[^hostworker]: `tui/hostworker.go`: `reportEvery`, `sessionsEvery`, `steps`, `sessionOp`, `workerOps`, and the `mcp_save`, `oidc_save` and `env_save` operations.
[^hostterm]: `tui/hostterm.go`: the worker side of terminals.
[^terminalframe]: `broker/webui/src/components/terminalframe.jsx` and `broker/webui/src/pages/Terminal.jsx`: the frame, its `marathon-terminal` and `marathon-terminal-go` messages, and the terminal page's embedded mode.
[^sessions]: `tui/sessions.py`: `scan` reads each transcript once per change (cached by size and time) and counts tokens, models and the skills loaded with the Skill tool or a typed `/command`.
[^hostfile]: `tui/hostfile.go`: the worker side of the file viewer; `openOnHost` pins the folder and rechecks it before the opener runs.
[^envreport]: `tui/envreport.go`: `saveEnvChange` and `webEditableKeys`.
[^stackops]: `tui/stackops.go`: the steps of update, apply, restart and logs that the worker runs.
[^containers]: `broker/containers.go`: `hostOps`, `unclaimedAfter`, the `/host/*` handlers.
[^term]: `broker/term.go`: the WebSocket bridge and its 15-second wait for a worker.
[^files]: `broker/files.go`: the file viewer's requests, queued for the worker.
[^main]: `broker/main.go`: the `/host/*` routes, which take only the Bearer token.
[^serve-unit]: `scripts/stackctl-serve.service`: the systemd user unit that keeps the worker running.
