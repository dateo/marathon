---
type: Howto
title: "How do I open what an agent shows me?"
description: "Click a dev server's URL or a file path in the web terminal and see it in your browser: the ports every agent gets, BROKER_PUBLIC_URL, a TLS front proxy, the file viewer and its host worker, how HTML opens, the limits, the remaining risk, and switching it off with AGENT_PORTS=0."
tags: [howto, ports, links, web-ui, file-viewer, security]
aliases: [agent-ports, AGENT_PORTS, AGENT_PORT_BASE, BROKER_PUBLIC_URL, STACK_PORTS, file-viewer]
status: stable
generated: {by: claude-code/opus-5-5, at: "2026-12-05T19:20:00Z"}
sources:
  - {id: agents-config, resource: ../../scripts/agents-config.py, title: "The port ranges per agent, their limits and the overlap checks"}
  - {id: env-example, resource: ../../.env.example, title: "AGENT_PORTS, AGENT_PORT_BASE and BROKER_PUBLIC_URL"}
  - {id: ports, resource: ../../broker/ports.go, title: "The broker's listener per agent port and its cookie rules"}
  - {id: errors, resource: ../../broker/errors.go, title: "The error pages on agent ports"}
  - {id: web, resource: ../../broker/web.go, title: "The web UI API's origin check"}
  - {id: files, resource: ../../broker/files.go, title: "The file viewer, its limits and the signed HTML grant"}
  - {id: hostfile, resource: ../../tui/hostfile.go, title: "The host worker reads a file on the host or in the container"}
  - {id: tui-links, resource: ../../tui/agentlinks.go, title: "stackctl's terminal links and BROKER_PUBLIC_URL"}
  - {id: term, resource: ../../tui/term.go, title: "stackctl's terminal draws the links row by row"}
  - {id: web-links, resource: ../../broker/webui/src/lib/agentlinks.js, title: "The web terminal's URL rewrite and the links in agents' messages"}
  - {id: portlink, resource: ../../broker/portlink.go, title: "The spare slots and /port-link"}
  - {id: viewer, resource: ../../broker/webui/src/pages/Viewer.jsx, title: "The file viewer page"}
  - {id: managed-claude, resource: ../../agents/managed-CLAUDE.md, title: "What the agents are told about ports and paths"}
---

# How do I open what an agent shows me?

An agent prints `http://localhost:3000/` for a dev server it started, or
`/home/developer/src/repos/app/report.html:42` for a file it wrote. Both only make sense inside
its container. In the web UI a click on either opens the right thing in a new tab. URLs work in
the terminal and in an agent's chat messages, inbox items and requests; file paths in the terminal:

- A **URL** of the agent's own machine opens the app itself, served from the agent's container,
  on any port (see [Spare slots](#what-if-the-app-runs-on-another-port)).
- An **absolute file path**, with `:line` or `:line:col` if given, opens the file viewer.[^viewer]

Both sit behind the web UI's access check (`BROKER_ALLOW`, then the sign-in). This works for
`claude-N` and for `claude-local-N`: the broker carries the ports of both.[^ports] The terminal in
stackctl makes the same links, see [In stackctl](#in-stackctl).

# In stackctl

The terminal that stackctl opens on an agent finds the same two kinds of text and turns
them into links your terminal program can open (iTerm2 underlines one when you hold Cmd over it). In iTerm2, hold Cmd and click. While stackctl's
mouse mode is on, hold Option and Cmd. Other terminals that support hyperlinks (OSC 8) work
the same way with their own key.

- It needs `BROKER_PUBLIC_URL` in `.env`. Without it, stackctl draws no links, because it
  cannot know the address your browser uses. The value must be plain ASCII.[^tui-links]
- A URL link opens the agent's app through the broker, so the browser asks for the web UI's
  sign-in. Sign in there first. Links do not work in `make agent-N`, which is a plain `tmux`
  attach with no stackctl in between.
- A URL or path that the agent's output wraps over two screen rows is not linked. Make the
  terminal wider or ask the agent for a shorter path.[^term]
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

The numbers do not change when you add or remove agents.[^agents-config] In `.env`:

| Setting | Meaning |
|---|---|
| `AGENT_PORTS` | Ports per agent, default `5`, at most `10`; the rest of the ten are spare slots. `0` switches the feature off |
| `AGENT_PORT_BASE` | First host port, default `8800` |
| `BROKER_PUBLIC_URL` | The address your browser uses for the web UI, e.g. `http://10.0.0.4:8791`. Empty is fine[^env-example] |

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

`agents/managed-CLAUDE.md` tells the agents this.[^managed-claude] Then click the link in the terminal. A URL
whose host is `localhost`, `127.0.0.1`, `0.0.0.0`, `[::1]` or the agent's own name, on one of the
agent's ports, opens as `<scheme>://<web UI host>:<host port>/…`.[^web-links]

## What if the app runs on another port?

Agents do not always follow the rule: "running at http://localhost:8080" in a chat message is
common. Such a link still opens. The rest of the agent's block of ten host ports (with
`AGENT_PORTS=5`: `claude-1` 8805 to 8809) are **spare slots**. A click goes to the broker
(`/port-link`), which lends one of the agent's spare slots to port 8080 and sends the browser on
to `<scheme>://<web UI host>:8805/`.[^portlink]

- A port keeps its slot while the broker runs; the same link opens the same slot again.
- When all of an agent's slots are lent, the slot whose link was opened longest ago goes to the
  new port.
- A broker restart forgets the loans: an old `:8805` address shows "This port is not connected
  to an app" until you open the link from the message again.
- With `AGENT_PORTS=10` an agent has no spare slots, and the link answers 409.

If you are not signed in to the web UI on that machine, the port shows "Sign in to the web UI
first" with a link to the web UI. Sign in, then reload. There is no redirect back.[^errors]

# What do the ports not allow?

- **No cookie reaches the agent.** The broker removes its own session and sign-in cookies from
  what it forwards and drops a `Set-Cookie` of the same name coming back. The agent's app cannot
  see or replace your session.
- **The web UI's API refuses other origins.** A page served on an agent port is another origin,
  so it cannot call the API as you: no answering a prompt, no terminal, no settings.[^web]
- **The access list applies strictly.** `BROKER_ALLOW` is checked on every request to an agent
  port, with no public files like the web UI's error page assets.
- Plain HTTP only. The broker does not terminate TLS on agent ports.

If a TLS front proxy serves the web UI, it must forward the agent port range too, as plain HTTP
to `BROKER_BIND`. A link keeps the web UI page's scheme (`https://`) and host, so a proxy that
forwards only the web UI's port leaves the links dead.

# How do I look at a file?

Click an absolute path in the terminal. The viewer shows:

- text and code with line numbers, coloured by language (from the file name); with `:line` the
  line is highlighted and scrolled into view,
- Markdown (`.md`) rendered as a document, with headings, lists, tables and code blocks,
- HTML rendered as a page in the viewer, see below,
- PDFs in the browser's PDF viewer, from the same signed link as an HTML page,
- folders as a list of their entries, folders first; a click opens an entry, `..` goes up,
- images inline,
- anything else as its type and size only.

Markdown and HTML have a **Preview | Code** switch in the viewer's top bar: Preview shows the
rendered document or page, Code the source with line numbers. They open in Preview; a link with
`:line` opens in Code at that line.[^viewer]

A folder mapped from the host (under a bind mount, like the repositories) asks first where to
open it: **List it here**, or **Open in the host's file manager**, which shows the folder on the
host's desktop (`xdg-open`, `open` on a Mac). That needs someone logged in to a desktop on the
host; without one the viewer shows the opener's error. Inside a listing, folders are listed at
once and **Open on host** stays in the top bar.[^viewer][^hostfile]

The broker has no Docker access and no host mounts, so the **host worker** reads the file:
`stackctl` running, or `stackctl serve` as a service ([Run the host worker](run-the-host-worker.md)).
A file under a bind-mounted folder of the agent (the repositories) is read on the host, after
symlinks are resolved and only if it is still inside that mount. Any other file is read in the
container with the agent's own user, so its permissions apply. Named volumes, like the home
folder, count as the container.[^hostfile]

Limits:

- Files up to 5 MB. Larger ones are refused.[^files]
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

The viewer shows an HTML file in a frame from a link that works for one hour for one agent and
the HTML file's folder; **Open page** opens the same link in a tab of its own. The page runs in
a `sandbox` (a `Content-Security-Policy` without `allow-same-origin`, and a sandboxed frame
without it too): it has scripts, but no cookie, and cannot call the web UI's API. Only the web
UI may frame it (`frame-ancestors 'self'`). Its relative CSS, scripts and images load; files above the folder, and paths that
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
| "This port is not connected to an app" | A spare slot after a broker restart, or a typed address | Open the link from the agent's message again |
| `… has no host port for its port …` (409) | `AGENT_PORTS` is `0` or `10`: no spare slots | Lower `AGENT_PORTS`, or move the app to one of `$STACK_PORTS` |
| Viewer: no host worker answered | Neither stackctl nor `stackctl serve` runs | [Run the host worker](run-the-host-worker.md) |
| Viewer: no such file | The path is not in that agent, or it is another agent's | Check the agent and the path |
| Viewer: larger than 5 MB | The file is over the cap | Open a part of it in the terminal |

[^agents-config]: `scripts/agents-config.py`: ports 3000 and up per agent, 10 host ports per agent from `AGENT_PORT_BASE`, local agents 500 above, and the checks against overlaps and `BROKER_PORT`.
[^env-example]: `.env.example`: `AGENT_PORTS=5` (at most 10, 0 is off), `AGENT_PORT_BASE=8800`, `BROKER_PUBLIC_URL`.
[^ports]: `broker/ports.go`: one listener per agent port behind the sign-in and access list, without the broker's cookies either way.
[^errors]: `broker/errors.go`: "Nothing answers on this port" and "Sign in to the web UI first".
[^web]: `broker/web.go`: the API refuses cross-origin requests.
[^files]: `broker/files.go`: the 5 MB cap, the 15-second wait for the host worker, and the one-hour HTML grant signed with `BROKER_TOKEN` and served with a sandbox CSP.
[^hostfile]: `tui/hostfile.go`: a file under a bind mount is read on the host through an `os.Root`; any other file with `docker compose exec`.
[^tui-links]: `tui/agentlinks.go`: stackctl's OSC 8 links, only with a printable ASCII `BROKER_PUBLIC_URL`.
[^term]: `tui/term.go`: links are found per terminal row.
[^web-links]: `broker/webui/src/lib/agentlinks.js`: local hosts, the rewrite to the page's scheme and host, and `portLinkHref` for links in messages and unforwarded ports.
[^portlink]: `broker/portlink.go`: `/port-link` redirects to a forwarded port or lends a spare slot, reusing the slot of the same port and else the free one or the one asked for longest ago.
[^viewer]: `broker/webui/src/pages/Viewer.jsx`: the file viewer page.
[^managed-claude]: `agents/managed-CLAUDE.md`: agents serve on `$STACK_PORTS` bound to `0.0.0.0` and print absolute paths.
