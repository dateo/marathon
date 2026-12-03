---
type: Howto
title: "How do I open what an agent shows me?"
description: "Click a dev server's URL or a file path in the web terminal and see it in your browser: the ports every agent gets, BROKER_PUBLIC_URL, a TLS front proxy, the file viewer and its host worker, how HTML opens, the limits, the remaining risk, and switching it off with AGENT_PORTS=0."
tags: [howto, ports, links, web-ui, file-viewer, security]
aliases: [agent-ports, AGENT_PORTS, AGENT_PORT_BASE, BROKER_PUBLIC_URL, STACK_PORTS, file-viewer]
status: stable
timestamp: "2026-12-03T16:30:00Z"
generated: {by: claude-code/sonnet-5-5, at: "2026-12-03T16:30:00Z"}
sources:
  - scripts/agents-config.py
  - broker/ports.go
  - broker/files.go
  - broker/errors.go
  - broker/web.go
  - tui/hostfile.go
  - tui/term.go
  - tui/agentlinks.go
  - broker/webui/src/lib/agentlinks.js
  - broker/webui/src/pages/Viewer.jsx
  - agents/managed-CLAUDE.md
  - .env.example
  - docs/superpowers/specs/2026-12-03-agent-links-and-ports-design.md
---

# How do I open what an agent shows me?

An agent prints `http://localhost:3000/` for a dev server it started, or
`/home/developer/src/repos/app/report.html:42` for a file it wrote. Both only make sense inside
its container. In the web UI's terminal a click on either opens the right thing in a new tab:

- A **URL** on one of the agent's ports opens the app itself, served from the agent's container.
- An **absolute file path**, with `:line` or `:line:col` if given, opens the file viewer.

Both sit behind the web UI's access check (`BROKER_ALLOW`, then the sign-in). This works for
`claude-N` and for `claude-local-N`: the broker carries the ports of both. The terminal in
stackctl makes the same links, see [In stackctl](#in-stackctl).

# In stackctl

The terminal that stackctl opens on an agent finds the same two kinds of text and turns
them into links your terminal program can open (iTerm2 underlines one when you hold Cmd over it). In iTerm2, hold Cmd and click. While stackctl's
mouse mode is on, hold Option and Cmd. Other terminals that support hyperlinks (OSC 8) work
the same way with their own key.

- It needs `BROKER_PUBLIC_URL` in `.env`. Without it, stackctl draws no links, because it
  cannot know the address your browser uses. The value must be plain ASCII.
- A URL link opens the agent's app through the broker, so the browser asks for the web UI's
  sign-in. Sign in there first. Links do not work in `make agent-N`, which is a plain `tmux`
  attach with no stackctl in between.
- A URL or path that the agent's output wraps over two screen rows is not linked. Make the
  terminal wider or ask the agent for a shorter path.
- Stackctl reads `.env` when it opens the terminal. After a change, close the terminal and open
  it again.

# Which ports does an agent have?

Every agent has the ports 3000 up to `3000+AGENT_PORTS-1` inside its container (default 3000 to
3004). The broker listens on one host port for each, on `BROKER_BIND`, the interface of the web
UI, and passes the traffic on at the root path, so apps run unchanged. WebSockets (hot reload)
pass too.

| Agent | Container ports | Host ports (defaults) |
|---|---|---|
| `claude-N` | 3000 to 3004 | `AGENT_PORT_BASE + 10*(N-1) + k`: `claude-1` 8800 to 8804, `claude-2` 8810 to 8814 |
| `claude-local-N` | 3000 to 3004 | `AGENT_PORT_BASE + 500 + 10*(N-1) + k`: `claude-local-1` 9300 to 9304 |

The numbers do not change when you add or remove agents. In `.env`:

| Setting | Meaning |
|---|---|
| `AGENT_PORTS` | Ports per agent, default `5`, at most `10`. `0` switches the feature off |
| `AGENT_PORT_BASE` | First host port, default `8800` |
| `BROKER_PUBLIC_URL` | The address your browser uses for the web UI, e.g. `http://10.0.0.4:8791`. Empty is fine |

`make up` recreates the broker and the agents with the new ports. `agents-config.py` refuses a
setup where the ranges overlap each other (more than 50 agents of a kind) or `BROKER_PORT`, and
names `AGENT_PORT_BASE`. Open the host ports in your firewall if you reach the box from another
machine, like the web UI's own port.

`BROKER_PUBLIC_URL` does two things. The agents get `STACK_PORT_URLS` (`3000=http://10.0.0.4:8800
…`) to tell you where to look, and the "sign in first" page links to it. Empty: the links in the
web terminal still work, because the page knows its own host; only the agents' hints lack it.

# How does an agent serve something to me?

The agent starts the service on one of `$STACK_PORTS` and **binds it to `0.0.0.0`**. Dev servers
bind `localhost` by default, and the broker cannot reach that:

```bash
vite --host 0.0.0.0 --port 3000
python3 -m http.server 3000 --bind 0.0.0.0
```

`agents/managed-CLAUDE.md` tells the agents this. Then click the link in the terminal. A URL
whose host is `localhost`, `127.0.0.1`, `0.0.0.0`, `[::1]` or the agent's own name, on one of the
agent's ports, opens as `<scheme>://<web UI host>:<host port>/…`. A local URL on any other port
opens a short notice ("Port 5173 is not forwarded; agent ports: 3000–3004") instead of a dead tab.

If you are not signed in to the web UI on that machine, the port shows "Sign in to the web UI
first" with a link to the web UI. Sign in, then reload. There is no redirect back.

# What do the ports not allow?

- **No cookie reaches the agent.** The broker removes its own session and sign-in cookies from
  what it forwards and drops a `Set-Cookie` of the same name coming back. The agent's app cannot
  see or replace your session.
- **The web UI's API refuses other origins.** A page served on an agent port is another origin,
  so it cannot call the API as you: no answering a prompt, no terminal, no settings.
- **The access list applies strictly.** `BROKER_ALLOW` is checked on every request to an agent
  port, with no public files like the web UI's error page assets.
- Plain HTTP only. The broker does not terminate TLS on agent ports.

If a TLS front proxy serves the web UI, it must forward the agent port range too, as plain HTTP
to `BROKER_BIND`. A link keeps the web UI page's scheme (`https://`) and host, so a proxy that
forwards only the web UI's port leaves the links dead.

# How do I look at a file?

Click an absolute path in the terminal. The viewer shows:

- text and code with line numbers; with `:line` the line is highlighted and scrolled into view,
- images inline,
- HTML as a page, see below,
- anything else as its type and size only.

The broker has no Docker access and no host mounts, so the **host worker** reads the file:
`stackctl` running, or `stackctl serve` as a service ([Run the host worker](run-the-host-worker.md)).
A file under a bind-mounted folder of the agent (the repositories) is read on the host, after
symlinks are resolved and only if it is still inside that mount. Any other file is read in the
container with the agent's own user, so its permissions apply. Named volumes, like the home
folder, count as the container.

Limits:

- Files up to 5 MB. Larger ones are refused.
- The host worker has to pick the request up and answer within 15 seconds each. Without a
  connected worker the viewer says so at once and names `stackctl serve`.
- After you update the stack, rebuild stackctl with `make tui-build` and restart it
  (`systemctl --user restart stackctl-serve`, or quit and start stackctl again). A worker built
  before the file viewer cannot read files; the viewer says so at once and names this step.
- The HTML link needs `BROKER_TOKEN` to be set, because the token signs it. Without one the file
  shows as text.
- Absolute paths only, without spaces. A relative path like `./out/report.html` is not linked,
  because the browser does not know the pane's working directory.
- Containers the agent starts in `dind` are not reachable.

## How does HTML open?

The viewer links an HTML file to a page of its own, in a new tab, through a link that works for
one hour for one agent and the HTML file's folder. The page runs in a `sandbox` (a
`Content-Security-Policy` without `allow-same-origin`): it has no cookie and cannot call the
web UI's API. Its relative CSS, scripts and images load; files above the folder, and paths that
start with `/` (`/assets/app.css`), do not. An app that needs those belongs on an agent port.

# What is the remaining risk?

A page an agent serves on its port, or an HTML file it wrote, runs in **your** browser, and your
browser has network access. A local agent has none, but a page it wrote can send data out
once you open it. Open pages from local agents with that in mind. If you do not want any of
this, set `AGENT_PORTS=0` in `.env` and run `make up`: no port is published, no listener starts,
URLs stay as the agent printed them. File links keep working. See [Security model](../architecture/security.md).

# Troubleshooting

| What you see | Cause | Fix |
|---|---|---|
| "Nothing answers on this port" (502) | Nothing runs on that port in the agent, or the app listens on `localhost` only | Start the app and bind `0.0.0.0` |
| "Sign in to the web UI first" | No web UI session for this host | Sign in at the linked address, then reload |
| Port connection refused | The host port is not open, or `AGENT_PORTS=0`, or a TLS proxy forwards only the web UI port | Open the range; check `.env`; forward the range |
| "Port … is not forwarded" | The app runs on a port outside `$STACK_PORTS` | Move it to one of them |
| Viewer: no host worker answered | Neither stackctl nor `stackctl serve` runs | [Run the host worker](run-the-host-worker.md) |
| Viewer: no such file | The path is not in that agent, or it is another agent's | Check the agent and the path |
| Viewer: larger than 5 MB | The file is over the cap | Open a part of it in the terminal |
