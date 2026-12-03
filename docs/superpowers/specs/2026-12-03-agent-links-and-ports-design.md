# Agent links and ports: design

Status: draft, 2026-12-03

## Intent

The user watches the agents in the web UI's terminal, from a browser on another machine (the
stack runs on a remote box without a browser). Agents print links that only make sense inside
their container: `http://localhost:3000/` for a dev server they started, or
`/home/developer/src/repos/app/report.html` and `…/main.go:42` for files they wrote. Today a click
on such a link opens the user's own `localhost`, or nothing at all.

Two features, one goal: **what an agent shows, the user can open in the browser with one click.**

1. **Agent ports.** Every agent gets a few ports. A service it runs on one of them is reachable
   from the user's browser through the session broker, behind the same access check as the web
   UI.
2. **Clickable links in the web terminal.** URLs to the agent's own ports open through those
   ports; absolute file paths open in a file viewer. A file in a mounted folder is read on the
   host; any other file is read from the container.

## Goals

- Click `http://localhost:<agent port>/…` (also `127.0.0.1`, `0.0.0.0`, the agent's hostname) in
  the web terminal: the page opens in a new tab, served from the agent's container, with
  WebSockets (dev-server hot reload) working.
- Click an absolute path, optionally with `:line` or `:line:col`: a viewer shows the file. Text
  and code with line numbers, the line highlighted and scrolled into view; images shown; HTML
  rendered, with its relative CSS, scripts and images.
- Works for Claude agents (`claude-N`) and local agents (`claude-local-N`); local agents sit on
  the internal `local-net`, which Docker cannot publish ports from, so the broker carries both.
- No new way past the access check: the ports and the viewer accept exactly who may use the
  web UI (`BROKER_ALLOW`, the login or OIDC session).
- Agents know their ports and the public URLs, so they can tell the user where to look.

## Non-goals

- The TUI (stackctl) and `make agent-N`. A later step can give stackctl's terminal OSC 8 links
  to the same broker URLs; nothing here blocks it.
- Ports of containers that agents start in `dind` (docker-in-docker). They stay unreachable.
- Relative paths (`./out/report.html`): the browser does not know the pane's working directory.
- Editing files, directory listings, downloads beyond what the viewer shows.
- Arbitrary ports: only the agent's assigned ports are forwarded.

## Anti-goals

- An agent's page that can act as the user in the web UI: answer a permission prompt, open a
  terminal, change settings. That would turn every agent-written web page into a way out.
- A port that skips the access check, or exposes an agent service on an interface the user did
  not choose for the web UI.

## Constraints

- The broker has no Docker access and no host mounts; Docker stays with the host worker
  (`stackctl serve` / the TUI, `tui/hostworker.go`), which talks to the broker through the
  bearer-only `/host/*` endpoints (`broker/main.go`).
- The broker's session cookie is `HttpOnly`, `SameSite=Strict`, `Path=/`. Browsers send cookies
  to every port of a host, so the cookie reaches the agent ports too. State-changing web-UI calls
  need `application/json` and a same-origin `Origin` (`authUI`, `sameOrigin` in `broker/web.go`);
  the terminal WebSocket checks `Origin` (`broker/term.go`). `sameOrigin` compares host *and*
  port, so a page on an agent port is a different origin.
- Agent services and site values follow the repo's rules: site values in `.env` or the
  override, `scripts/agents-config.py` generates `compose.agents.yaml`.

## Approaches

1. **Path proxy in the broker** (`/fwd/claude-1/3000/…` on the web UI's port). No new ports.
   Rejected: dev servers emit absolute paths (`/assets/…`, `/@vite/client`) that break under a
   prefix, and the agent's page would run on the web UI's origin, where its scripts can call the
   broker API as the user.
2. **A port range on the broker** (picked by the user). The broker listens on a few ports per
   agent and proxies each, at the root path, to a fixed port in the agent's container. Apps run
   unchanged; each agent port is its own origin; the broker applies the same access check;
   local agents work.
3. **Docker port publishing on the agents.** Simplest, but no access check, and impossible for
   local agents on the internal network.

## Design

### Ports

- `.env`: `AGENT_PORTS` (default `5`, `0` switches the feature off) and `AGENT_PORT_BASE`
  (default `8800`). The container side is fixed: ports `3000` to `3000+AGENT_PORTS-1` in every
  agent. *(My call: the same container ports in every agent keep instructions simple.)*
- Host ports, stable when the agent count changes *(my call)*:
  - `claude-N`: `AGENT_PORT_BASE + 10·(N-1) + k`
  - `claude-local-N`: `AGENT_PORT_BASE + 500 + 10·(N-1) + k`
  - `k` = `0 … AGENT_PORTS-1`; `AGENT_PORTS` is capped at 10.
  - `agents-config.py` refuses a configuration where the ranges overlap each other (more than 50
    agents of a kind) or `BROKER_PORT`, with a message naming `AGENT_PORT_BASE`.
- `AGENT_PORTS=0`: no ports published, no listeners, `/api/ports` returns an empty map and the
  web terminal leaves URLs as they are (file links still work).
- `scripts/agents-config.py` writes the mapping: the published port range of `session-broker`
  (`${BROKER_BIND}:<host>:<host>`, the web UI's interface) and the broker's map, as one env value
  `AGENT_PORT_MAP` (`claude-1:3000=8800,claude-1:3001=8801,…`, my call on the format), in
  `compose.agents.yaml`.
- Each agent gets `STACK_PORTS` (`3000 3001 3002 3003 3004`) and `STACK_PORT_URLS`
  (`3000=http://<host>:8800 …`). `<host>` comes from a new `BROKER_PUBLIC_URL` in `.env` (the
  address the user's browser uses for the web UI, empty: the links in the web UI still work,
  only the agents' own hints lack the host).
- `agents/managed-CLAUDE.md` tells agents: run services you want the user to see on
  `$STACK_PORTS`, bound to `0.0.0.0` (dev servers bind `localhost` by default and are then
  unreachable from the broker), and give the user the `STACK_PORT_URLS` address.

### Proxy (broker)

- One listener per host port, started from `AGENT_PORT_MAP`, each a reverse proxy to
  `http://<agent>:<container port>` (agents resolve by service name on `mcp-net`/`local-net`; the
  broker is on both). HTTP and WebSocket upgrades pass through.
- Every request passes `restrict` (`BROKER_ALLOW`) and needs a valid web-UI session from the
  cookie (password or OIDC login alike). Without one: a small page "sign in to the web UI first"
  with a link to the web UI, no redirect and no return URL, so there is no open redirect to
  validate *(my call)*. The cookie, set for the host, then works on the agent port after a
  reload.
- Plain HTTP on the agent ports, the same interface as the web UI (`BROKER_BIND`). The rewritten
  link keeps the web UI page's scheme and hostname. A site that fronts the web UI with a TLS
  proxy must forward the agent port range too; the how-to says so. The broker terminates no TLS
  on agent ports *(my call; this install reaches the web UI over plain HTTP)*.
- The proxy strips the broker's session cookie (and the OIDC flow cookie) from the forwarded
  `Cookie` header, and drops `Set-Cookie` lines that name them in the response, so the agent
  never sees the session and cannot shadow it.
- Nothing listens in the agent: a "502 nothing on claude-1:3000" page says so and reminds of
  the `0.0.0.0` binding.
- The broker API stays guarded by `sameOrigin`; this design adds a test that a request from an
  agent port's origin is refused on every state-changing web-UI route and on the terminal
  WebSocket.

### Links in the web terminal

- `Terminal.jsx` already routes links through `openLink`. It gets the agent's port map from a
  new `GET /api/ports?agent=` and rewrites URLs whose host is `localhost`, `127.0.0.1`,
  `0.0.0.0`, `[::1]` or the agent's hostname and whose port is an agent port to
  `<scheme>://<web UI hostname>:<host port><path>`. A local URL on any other port opens a short
  notice ("port 5173 is not forwarded; agent ports: 3000–3004") instead of a dead tab.
- A link provider (xterm `registerLinkProvider`) marks absolute paths: `/` followed by path
  characters, optional `:line` and `:line:col`. A click opens the viewer in a new tab.

### File viewer

- Request flow: browser → broker `GET /api/file?agent=&path=` → host worker job → bytes back.
  The worker resolves the path:
  1. **Mounted:** the container path lies under a bind mount (`Type: bind` in `docker inspect`
     of the agent's container; named volumes such as the home and state volumes do not count)
     *(my call)*. The worker reads the host file directly, after `EvalSymlinks`, and only if the
     result is still under that mount's host source. Read-only mounts behave the same.
  2. **Otherwise:** `docker compose exec -T <agent> cat -- <path>`, without `--user`: the
     image's `USER` (`${USER_NAME}`, never root) applies, for local agents too, so the
     container's own permissions apply.
  Size cap 5 MB, refused above *(my call)*. Bytes go over a new bearer-only streaming endpoint
  (`/host/file-next` to pick up requests, `POST /host/file?id=` with the raw body), the same
  pattern as the terminals, not the JSON job channel *(my call)*.
- No host worker connected, or no answer within 15 s: the viewer says so and names
  `stackctl serve`, as the Containers tab does.
- The viewer page (web UI route `/view`) shows text with line numbers and highlights the line;
  images inline; binary files: type and size only.
- HTML: the viewer links to `GET /files/<token>/<path>`, where `<token>` is a broker-signed,
  short-lived (1 h) grant for one agent and one directory. Responses carry
  `Content-Security-Policy: sandbox allow-scripts allow-forms allow-popups; default-src 'self' 'unsafe-inline' data: blob:`
  (no `allow-same-origin`): the page runs in an opaque origin, gets no cookie
  (`SameSite=Strict`), cannot call the broker API and cannot reach other hosts, while its relative CSS, scripts and images load through the
  same token. *(My call: a token instead of the cookie, so sandboxed subresources load.)* The
  grant covers the HTML file's directory and below; `..` above it and absolute-path
  subresources (`/assets/x.css`) are not served. An HTML app that needs those belongs on an
  agent port.

### Docs and tests

- How-to `docs/how-to/open-agent-links-and-ports.md`; README, `.env.example`,
  `docs/architecture/security.md` (the ports, the sandbox, the cookie stripping), `docs/log.md`.
- Broker tests: proxy access check, cookie stripping, WebSocket pass-through, origin refusal,
  token scope and expiry, sandbox header. Worker tests: mount resolution with symlinks out of the
  mount, size cap, the exec fallback command. Web UI tests: URL rewriting, path detection.
  Stack tests: the port map and the published range from `agents-config.py`.

## Left to the builder

- How the broker learns about `AGENT_PORTS` changes (recreate is fine; no hot reload needed).
- The viewer's look, syntax highlighting or not.
- Whether `/api/ports` is one call for all agents.
