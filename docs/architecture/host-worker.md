---
type: Concept
title: "The host worker"
description: "How the web UI's Containers, Sessions and terminal features work although the broker has no Docker access: stackctl on the host reports status, runs a fixed set of operations and bridges tmux into the browser."
tags: [architecture, stackctl, host-worker, containers, terminal]
status: stable
timestamp: "2026-12-03T12:40:00Z"
generated: {by: claude-code/opus-5-5, at: "2026-11-27T18:00:00Z"}
sources:
  - tui/hostworker.go
  - tui/hostterm.go
  - tui/stackops.go
  - broker/containers.go
  - broker/term.go
  - scripts/stackctl-serve.service
---

# The host worker

The session-broker runs in a container without the Docker socket, on purpose. Everything the web
UI does with Docker (update or restart a service, list or delete sessions, open a terminal) is
done by a **host worker**: stackctl on the host, either `stackctl serve` (for example as a systemd
user service) or the stackctl TUI while it is open. It connects to the broker with
`BROKER_TOKEN` as a Bearer token on the `/host/*` endpoints; a browser session cannot act as a
worker.

# What does the worker do?

| Job | How | Interval |
|---|---|---|
| Container status | `POST /host/report`: state, image freshness, config drift, Claude Code version per service | every 20 seconds, and after each operation |
| Operations | Long-polls `GET /host/next`, runs the operation, streams output to `POST /host/job` | on demand, one at a time |
| Session list | `POST /host/sessions`: every agent's sessions from stackctl's `sessions.py` | every 30 seconds, and after each operation |
| Terminals | Long-polls `GET /host/term-next`, opens a pty and connects it to `GET /host/term` (WebSocket) | on demand |

The operations are a fixed list for services that exist in the stack: `check` (look for newer
images and a newer Claude Code), `update` (rebuild or pull,
then recreate every container on that image), `restart`, `logs`, `update_all` and `apply`
(apply `.env` and compose changes through `scripts/up.sh`), plus the session operations
`session_resume` and `session_delete` (a running session whose turn has finished is ended first:
its Claude process gets SIGTERM and its tmux pane is closed; one working on a turn is refused), and `mcp_save`, which validates and writes the
stack MCP list (`config/mcp-servers.json`) that the web UI sends. The status report also carries
that list, so the web UI can show it. New sessions do not need the worker: the agent's relay
starts them. An operation that no worker picks up within 30 seconds fails with an
explanation.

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
and the broker joins two WebSockets: the browser's and the worker's.

```mermaid
sequenceDiagram
  participant P as Browser (terminal.html)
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
  Note over P,A: Detach closes the browser side only. tmux and Claude keep running.
```

Frames pass through unchanged: binary frames carry terminal bytes, text frames carry control
JSON such as `{"type":"resize","cols":…,"rows":…}`. If no worker opens the terminal within 15
seconds, the browser gets a clear error.

# How do I keep the worker running without stackctl open?

Install it as a systemd user service with `make serve-install`, then
`systemctl --user enable --now stackctl-serve`. Add `loginctl enable-linger $USER` to keep it
running after you log out. See [Run the host worker](../how-to/run-the-host-worker.md).

# Citations

1. `tui/hostworker.go`: `reportEvery`, `sessionsEvery`, `steps`, `sessionOp`.
2. `tui/hostterm.go`: the worker side of terminals.
3. `broker/containers.go`: `unclaimedAfter`, the `/host/*` handlers.
4. `broker/term.go`: the WebSocket bridge.
5. `tui/stackops.go`: the steps of update, apply, restart and logs that the worker runs.
6. `scripts/stackctl-serve.service`: the systemd user unit that keeps the worker running.
