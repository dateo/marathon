---
type: Concept
title: "Security model"
description: "Who can reach what in the stack: the two broker listeners and their tokens, the web access list, browser protections, secrets in .env, the local-model agent's boundary, and the limits of agent isolation."
tags: [architecture, security, tokens, access, csp]
status: stable
generated: {by: claude-code/opus-5-5, at: "2026-12-11T18:05:00Z"}
sources:
  - {id: compose, resource: ../../compose.yaml, title: "Published ports, networks, environment per service, no-new-privileges"}
  - {id: broker-main, resource: ../../broker/main.go, title: "The two listeners and bearerOnly for /host/*"}
  - {id: access, resource: ../../broker/access.go, title: "BROKER_ALLOW and the local exceptions"}
  - {id: web, resource: ../../broker/web.go, title: "The session cookie, the same-origin checks and the CSP"}
  - {id: oidc, resource: ../../broker/oidc.go, title: "The OIDC flow, ID token checks and allow lists"}
  - {id: oidcapp, resource: ../../broker/oidcapp.go, title: "The iOS app's sign-in with a one-time code"}
  - {id: llm, resource: ../../broker/llm.go, title: "The /llm gateway, its per-agent tokens and the vLLM key"}
  - {id: spawn, resource: ../../broker/spawn.go, title: "/hook/spawn and PHEI_SPAWN_TOKEN"}
  - {id: docker-hook, resource: ../../broker/docker.go, title: "/hook/docker and DOCKER_GATE_TOKEN"}
  - {id: gate-policy, resource: ../../docker-gate/policy.go, title: "docker-gate's refuse list and bind checks"}
  - {id: compose-docker, resource: ../../compose.docker.yaml, title: "dind with its TLS-only API and docker-gate"}
  - {id: inbox-relay, resource: ../../agents/inbox-relay.py, title: "Spawned sessions in a git worktree, with the git safety options"}
  - {id: dialog, resource: ../../broker/dialog.go, title: "The folder-trust question's default after 30 seconds"}
  - {id: setup, resource: ../../scripts/setup.sh, title: ".env with mode 0600 and a random gateway key"}
  - {id: rotate, resource: ../../scripts/rotate-secrets.py, title: "New values for the stack's own secrets"}
  - {id: envadmin, resource: ../../broker/envadmin.go, title: "The .env keys the web UI may change"}
  - {id: hostfile, resource: ../../tui/hostfile.go, title: "Opening a mapped folder on the host, checked twice"}
  - {id: term, resource: ../../tui/term.go, title: "stackctl's terminal: clipboard writes and pastes"}
  - {id: phei-config, resource: ../../scripts/phei-config.py, title: "phei's tokens and which may change teams"}
  - {id: agents-config, resource: ../../scripts/agents-config.py, title: "Each local agent's own gateway token"}
  - {id: live, resource: ../../broker/live.go, title: "The browser MCP traffic through the hook port"}
  - {id: ports, resource: ../../broker/ports.go, title: "The agent ports' access check and cookie stripping"}
  - {id: files, resource: ../../broker/files.go, title: "The file grants, the size limit and the sandbox header"}
  - {id: artifacts, resource: ../../broker/artifacts.go, title: "The artifact library's signed view and its CSP"}
  - {id: chat, resource: ../../broker/chat.go, title: "Files for chat messages and their size limit"}
  - {id: compose-ios, resource: ../../compose.ios.yaml, title: "xtools-mcp: one container with the repositories, the Apple sign-in and usbmuxd"}
  - {id: supply-tests, resource: ../../tests/test_stack.py, title: "SupplyChainTests: no :latest images, exact global npm versions"}
---

# Security model

Anyone who can use the web UI can approve commands in your agents, write into their sessions
and open a shell in them. The stack therefore keeps that surface small: one published port,
loopback by default, a token, an access list and a strict browser policy.

# Which ports and tokens are there?

```mermaid
flowchart LR
  subgraph lan["Your network or VPN"]
    phone(["Phone / browser"])
  end
  subgraph hostbox["Docker host"]
    stackctl["stackctl / host worker"]
    subgraph net["mcp-net (not published)"]
      agents["Agents: hook, relay, MCP client"]
      hook[":8790 hook listener"]
      mcps["MCP services, megalinter"]
      phei["phei"]
    end
    subgraph lnet["local-net (internal, no route out)"]
      local["claude-local-1"]
    end
    ui[":8791 UI listener<br/>published on BROKER_BIND:BROKER_PORT"]
  end
  vllm(["vLLM (VLLM_URL)"])
  agents -->|"Bearer MCP_GATEWAY_KEY"| hook
  agents -->|"Bearer MCP_GATEWAY_KEY"| mcps
  local -->|"Bearer LLM_TOKEN_LOCAL_1 on /llm,<br/>MCP_GATEWAY_KEY on /hook, /relay"| hook
  local -->|"PHEI_TOKEN_LOCAL_1"| phei
  phei -->|"Bearer PHEI_SPAWN_TOKEN on /hook/spawn"| hook
  hook -->|"Bearer VLLM_API_KEY"| vllm
  phone -->|"BROKER_ALLOW, then BROKER_TOKEN or OIDC<br/>(sign-in cookie)"| ui
  idp(["OIDC provider (optional)"])
  phone -.->|"sign in"| idp
  ui -.->|"discovery, keys, code exchange"| idp
  stackctl -->|"Bearer BROKER_TOKEN"| ui
```

| Listener | Reachable from | Authentication | Serves |
|---|---|---|---|
| `:8790` (hook) | `mcp-net` and `local-net`, never published | `Authorization: Bearer MCP_GATEWAY_KEY` | `/hook`, `/relay/*`, `/mcp`, `/browser/*/mcp` (passed on to the browser MCP containers)[^broker-main][^live] |
| | | `Bearer PHEI_SPAWN_TOKEN` (phei only; agents never get it) | `/hook/spawn`: phei starts a team leader's spawned session[^spawn] |
| | | `Bearer DOCKER_GATE_TOKEN` (docker-gate only, with `DOCKER_FOR_AGENTS=on`; agents never get it) | `/hook/docker`: docker-gate asks before an agent's pull, load, build, new container, or exec into a container it did not approve[^docker-hook] |
| | | Each local agent's own `LLM_TOKEN_LOCAL_<n>` (as Bearer or `X-Api-Key`, compared in constant time) | `/llm/v1/messages`, `/llm/v1/messages/count_tokens`: the gateway to vLLM[^llm] |
| `:8791` (UI) | `BROKER_BIND:BROKER_PORT` on the host, `127.0.0.1:8791` by default[^compose] | Access list first, then `BROKER_TOKEN` as Bearer (stackctl, host worker) or a signed session cookie (browser, after the token or an OIDC sign-in) | Web UI, `/api/*`, `/host/*` |

The `/host/*` endpoints accept only the Bearer token, so a browser session cannot act as a host
worker.[^broker-main] `MCP_GATEWAY_KEY` also protects the stdio-to-HTTP MCP bridges and MegaLinter.

`/hook/spawn` has its own token so that an agent cannot start sessions past phei: phei asks you
first (or not, as the team says) and keeps the team's limit, and only then calls the broker. With
an empty `PHEI_SPAWN_TOKEN` spawning is off.

# Who may connect to the web UI?

`BROKER_ALLOW` lists the IP addresses and CIDR networks allowed besides this machine, for example
`10.8.0.11` for a phone on a WireGuard interface. Everyone else gets a 403 page before any
sign-in. Docker keeps the source address of other hosts on a published port; connections from
this machine (and its containers) arrive from the Docker gateway or from the bound address and
always count as local.[^access] An empty `BROKER_ALLOW` allows everyone who can reach `BROKER_BIND`.

Prefer loopback or a VPN interface for `BROKER_BIND`, and list the clients. See
[Use the web UI from your phone](../how-to/use-the-web-ui-from-your-phone.md).

# How is the browser protected?

- **Sign-in** exchanges the token for a cookie: `HttpOnly`, `SameSite=Strict`, `Secure` over TLS,
  valid 30 days, signed with `BROKER_TOKEN` (changing the token signs everyone out).[^web]
- **OIDC sign-in** (optional, `BROKER_OIDC_*`) lets people sign in through a provider such as
  Keycloak instead of knowing the token: Authorization Code flow with PKCE, state and nonce, a
  verified ID token, and only verified e-mail addresses, groups or roles (Keycloak client or realm
  roles) from the allow lists. Its
  session cookie names the user, lasts 12 hours by default and ends when the allow lists change.[^oidc]
  `BROKER_OIDC_ONLY=true` switches the token sign-in off in the browser. See
  [Sign in with OIDC](../how-to/sign-in-with-oidc.md).
- **The iOS app** signs in through the same OIDC flow, but gets no cookie: the callback sends
  its browser sheet to the app's URL scheme with a one-time code (two minutes, single use), which
  only the app instance that started the sign-in can exchange, because the exchange needs the
  verifier of the PKCE challenge it started with.[^oidcapp] It gets the same signed session value as the
  cookie and sends it as `Authorization: Bearer`; like the `BROKER_TOKEN` Bearer, that skips the
  cross-site checks below (browsers never send the header by themselves). The host worker
  endpoints still take `BROKER_TOKEN` only.
- **Changing the sign-in from the web UI** (page Sign-in) is as powerful as editing the MCP list:
  whoever is signed in can change who may sign in. The broker checks the settings and that it
  can reach the provider; the host worker writes only `BROKER_OIDC_*` keys into `.env`, refuses
  line breaks and `$`, and recreates the broker. The client secret is write-only: the page never
  gets it back, and the broker hands it to the worker once without keeping a copy. If a change
  locks you out, stackctl still signs in with `BROKER_TOKEN` and can switch OIDC off in Setup.
- **Changing `.env` from the web UI** (page Settings) covers only keys that do not decide what
  the host mounts, builds or runs: agents, ports, speech, plugins, the MCP backends' URLs and
  tokens, the broker's address and access list, sign-in, push and the model server. Host paths and
  folders, `COMPOSE_*`, the registry and image versions, Docker and iPhone for the agents, the
  local agents' access, CA certificates, phei's source and the secrets the stack generates show
  read-only there and change only in stackctl on the host. The broker and the host worker both
  refuse the other keys, so a web admin cannot reach the host through `.env`.[^envadmin]
- **Cross-site requests** are refused: writing API calls need `Content-Type: application/json`
  and a same-origin `Origin` header; the terminal WebSocket checks the origin too.
- **Content Security Policy**: `default-src 'self'`, scripts and styles only from the broker,
  `frame-ancestors 'none'`, plus `X-Frame-Options: DENY` and `X-Content-Type-Options: nosniff`.
  Only the terminal page (`/terminal.html`) allows inline styles, because xterm.js draws with
  `<style>` elements; its scripts stay `'self'`. The web UI shows it in a frame, so its
  `frame-ancestors` is `'self'` (`X-Frame-Options: SAMEORIGIN`); every other page refuses frames. Elsewhere, the three inline styles of the
  Agents page's BoopFace faces are allowed by their SHA-256 hash (`'unsafe-hashes'`, so the hash
  also matches a style attribute); any other inline style stays blocked. A test recomputes the
  hashes from the installed `boopface`, so an update that changes them fails the build.

# What can an agent's port or file do?

The agent ports and the file viewer ([Open what an agent shows me](../how-to/open-agent-links-and-ports.md))
let what an agent shows reach your browser. They are kept narrow:

- **Same access check.** Every agent port applies `BROKER_ALLOW` strictly and needs a web UI
  session; without one it shows "sign in first", with no redirect.[^ports]
- **No session for the agent.** The proxy removes the broker's session and sign-in cookies from
  the request and from `Set-Cookie` answers, so the agent never sees or shadows them.
- **Another origin.** An agent port is not the web UI's origin: the web UI's API refuses
  requests from other origins, and the terminal WebSocket checks `Origin`. A page on an agent
  port cannot act as you there.
- **Files.** Only the host worker reads them: under a bind mount only if the resolved path is
  still inside it, else in the container as the agent's own user, up to 5 MB. HTML never opens
  on the web UI's origin: a one-hour link for one agent and one folder serves it with
  `Content-Security-Policy: sandbox allow-scripts allow-forms allow-popups; default-src 'self' 'unsafe-inline' data: blob:; frame-ancestors 'self'`,
  so it has no cookie, no API and no way to load from or call other hosts. Only the web UI
  may frame it: the file viewer shows it in an iframe that is sandboxed the same way, without
  `allow-same-origin`. A PDF takes the same link and header, but its frame has no sandbox
  attribute, because Chromium shows no PDF in a sandboxed frame; the header alone keeps it in
  an opaque origin. **Open in the host's file manager** opens only a real folder inside one of the
  agent's bind mounts: the worker resolves symlinks first, refuses a path that leads out of
  the mount, holds the folder open and checks right before the opener runs that the path still
  leads to it ("the folder changed while it was checked" otherwise).[^hostfile] Markdown previews are built as React elements, never as HTML. The link itself is
  the credential for that hour: it works without a sign-in, it survives a logout, and only
  `BROKER_ALLOW` limits who can use it. Anyone who gets the link can read that folder of that
  agent until it expires. Without `BROKER_TOKEN` no link is made at all.[^files]
- **Artifact copies.** The artifact library serves a copy of an account's claude.ai artifact
  with the same sandbox CSP plus `frame-ancestors 'self'` (only the web UI's Artifacts page may
  frame it) from a one-hour link for one artifact, so the page has no cookie and no API. Everyone
  signed in to the web UI, and every agent with the gateway key, can read every artifact in the
  library; agents get its text marked as data, not instructions.[^artifacts]
- **Files in chat messages.** Up to 20 MB each, sent as JSON to the broker, which hands them to
  the agent's relay; the relay keeps only the base name (no folders), saves under
  `~/chat-uploads/<session>/` without overwriting, and the agent may read that folder without a
  prompt (`Read(~/chat-uploads/**)`). The web UI's CSP allows `blob:` images, made by the page
  itself, for the previews.[^chat]
- Only the agent's own ports are forwarded; `dind` containers are not.

**Residual risk.** A page an agent serves on its port, or an HTML file it wrote, runs in your
browser, and your browser has network access. While the page is open, an agent has a two-way
channel through your browser: a local agent without internet can send data out and get answers
back. A page served on one agent's port can also reach the ports of other agents with your
cookie, because they share the same site, so it can talk to another agent's app. Open pages
from local agents with that in mind. To switch
the feature off, set `AGENT_PORTS=0` in `.env` and run `make up`: no port is published and no
listener starts. File links still work.

# Where are the secrets?

`.env` holds the shared MCP backend tokens (GitLab, Sentry, SonarQube), `MCP_GATEWAY_KEY`,
`BROKER_TOKEN` and, with OIDC, `BROKER_OIDC_CLIENT_SECRET` (passed to the broker only). `scripts/setup.sh` creates it with mode 0600 and a random gateway key;[^setup] stackctl's
Environment tab keeps that mode, masks secrets and can generate new keys. `.env` is ignored by
Git. If someone else may have read it, `scripts/rotate-secrets.py` gives the stack's own secrets
new values (with a 0600 backup) and lists the tokens to rotate where they were issued; see
[Update the stack](../how-to/update-and-rebuild.md#how-do-i-give-the-stacks-own-secrets-new-values).[^rotate] The Sentry token goes only to the Sentry MCP container. The GitLab token
(`GITLAB_PERSONAL_ACCESS_TOKEN`, also as `GITLAB_TOKEN`) and the SonarQube token are in the
agents' environment as well, so tools in the agents' shells can use them; `claude-local-1` gets
neither.

phei's tokens are in `.env` too, written by `scripts/phei-config.py`: `PHEI_SECRET`, the
broker's `PHEI_BROKER_TOKEN` (phei's admin token: the only one that may make and change teams),
one `PHEI_TOKEN_<n>` per agent plus `PHEI_TOKEN_LOCAL_1` (they may read teams), and
`PHEI_SPAWN_TOKEN` (phei and the broker only).[^phei-config] phei's channel secrets are not in `.env`: they
are in `phei/phei.env`, which only the phei container reads. `phei/phei.yaml`,
`phei/channels.yaml` and `phei/phei.env` are ignored by Git.

`phei/phei.yaml` is world-readable (mode 0644), because phei runs as uid 65532 and must read the
bind-mounted file; it holds only the SHA-256 of the tokens. `PHEI_SECRET`, which signs phei's
answer links and inbox cookies, goes into it only for a phei that cannot read it from its
environment. With a phei that knows `secret_env` (phei advisory PR #3, not on phei main yet),
`phei-config.py` writes `secret_env: PHEI_SECRET` instead, and compose passes `PHEI_SECRET` to
the phei container only. `PHEI_SECRET_ENV` in `.env` decides: `auto` (the default) switches it
on when `PHEI_SRC` is a local checkout whose config knows `secret_env`; for a Git URL set `on`
once that phei is merged. Until then, anyone who can read files in the stack's folder on the
host can read the secret and forge answer links.[^phei-config]

The model servers' keys go to the broker only: `VLLM_API_KEY` from `.env`, and the keys of servers added in the web UI, which the broker keeps in its state volume (`llm.json`, mode 0600) and never returns to the page. Each local agent has its
own gateway token, `LLM_TOKEN_LOCAL_<n>` (written by `scripts/agents-config.py`), that is
good for `/llm` and nothing else.[^agents-config]

Claude's own logins are not in `.env` at all: each agent logs in by itself and keeps its
credentials in its own home volume. Do not put `ANTHROPIC_API_KEY` or `CLAUDE_CODE_OAUTH_TOKEN`
into `.env`. Plan limits are read inside each agent; only percentages leave it. The one
exception is the local-model agent: `compose.yaml` sets its `ANTHROPIC_BASE_URL` to the
broker's `/llm` and its `ANTHROPIC_AUTH_TOKEN` to its gateway token, so it never talks to
Anthropic and needs no login.

# What can a local-model agent reach?

`claude-local-1` is for work on data that must not leave your infrastructure, so it is fenced in
more tightly than the other agents:

- It is only on `local-net`, an `internal` Docker network with no route out. It reaches the
  session-broker and phei and nothing else: no internet, no Anthropic, no MCP bridges, no
  MegaLinter, no browser containers. The broker reaches vLLM for it over `mcp-net`.
- Its only work folder is `LOCAL_REPOS_DIR` (at `~/src/local`). It does not mount the shared
  repositories, `~/.ssh`, `~/.kube` or the stack MCP list.
- With `LOCAL_AGENT_ACCESS=shared` in `.env` none of this holds: it uses the template
  `local-agent-shared-base` and works like `claude-N` with your model. It is on `mcp-net`
  (internet, the MCP bridges, the browsers), holds the Claude agents' tokens (GitLab,
  SonarQube, …), gets the stack MCP list and mounts their folders (shared repositories,
  `~/.ssh`, `~/.kube`, Go, `agent-mounts.yaml`). Its data can then leave your
  infrastructure like the Claude agents' data; the vLLM key still stays in the broker.
- It registers only the `phei` MCP server.
- It holds `MCP_GATEWAY_KEY` like every agent, for its hooks and relay. That key also opens the
  MCP bridges, but they are not reachable from `local-net`.

See [Run local-model agents](../how-to/run-local-model-agents.md).

# How far does isolation between agents go?

- Agents share the repositories (read and write) and the shared skills (read-only). Separate
  logins and histories are separate volumes, not a security boundary against someone with Docker
  access on the host.
- No Docker socket is mounted into any container; Docker work is done by the host worker.
- Agents get the host's Go SDK and `GOPATH` read-only and no host build cache: each keeps its
  `GOCACHE` in its own home volume, so nothing an agent builds is linked by the host's `go build`.[^compose]
- stackctl's embedded terminal passes an agent's clipboard write (OSC 52) on only within 2
  seconds of your key or click in that pane; otherwise it holds it and `F2` copies it. Pastes
  lose their control characters.[^term]
- With `DOCKER_FOR_AGENTS=on` (off by default) a privileged `dind` runs the agents' containers.
  Its API needs a client certificate only `docker-gate` has; the gate asks you before every
  pull, build and new container and refuses privileged options and bind mounts outside the
  repositories.[^compose-docker][^gate-policy] A symlink race between its check and the mount is the risk left, see
  [Let the agents use Docker](../how-to/let-agents-use-docker.md).
- All containers but `dind` run with `no-new-privileges`; Claude Code runs as a non-root user.
- The browser containers run Chromium with `--no-sandbox`; never publish their ports.
- **The iPhone service runs agent code next to your Apple credentials.** With `IOS_DEVICE=on`,
  `xtools-mcp` builds the projects in `config/xtools-mcp.json` with `xtool dev build`, in the
  same container and as the same user that holds the `xtools-data` volume (xtool's Apple sign-in,
  the App Store Connect key or session, the signing certificates) and the usbmuxd socket.[^compose-ios]
  A SwiftPM `Package.swift` is Swift code that runs at build time, and so do build plugins; on
  Linux, SwiftPM does not sandbox either. An agent (or a prompt injection that reaches one) that
  can edit a listed project can therefore read or use the Apple credentials, talk to the phone
  through usbmuxd, and send all of it out over the MCP network. Only list projects whose
  contents you would let an agent sign and upload under your Apple account, and keep
  `IOS_DEVICE=off` otherwise. A fix needs xtools-mcp to split the build from the signing: compile
  (`xtool dev build`, which neither signs nor uses the device) in a separate container or user
  with the repository and a read-only SDK, but without `/data`'s sign-in, the usbmuxd socket or
  the MCP token; then sign, install and upload the finished `.app` in the privileged container,
  which never runs project code. See [Build iOS apps](../how-to/build-ios-apps-on-an-iphone.md#what-can-a-project-reach-during-a-build).
- Service images that are pulled are pinned by tag and multi-arch digest, global npm packages
  by exact version and git sources by commit; `tests/test_stack.py` fails on a `:latest` image
  or an unpinned `npm install -g`.[^supply-tests] Base images (`node:22-bookworm-slim`, `golang`,
  `debian:trixie-slim`, `distroless`, MegaLinter `v10`) follow their tag and are not pinned by
  digest.
- Shared skills are instructions to the model, not a sandbox: review them before use.
- Claude Code's folder-trust question is answered Yes after 30 seconds if nobody answers it in
  the inbox.[^dialog] The container is the isolation boundary; a repository's pre-approved permissions
  then apply inside that container only.
- Tokens of the shared MCP backends belong in the MCP containers, not in the agents. The GitHub
  MCP server follows that: `GITHUB_PERSONAL_ACCESS_TOKEN` is passed only to `github-mcp`.
- A `stdio` server in the stack MCP list runs its command in every agent. Editing the list
  (stackctl, or the web UI through the host worker) is therefore as powerful as a shell in the
  agents; secrets in the list are written as `${VAR}` and stay in `.env`.
- A team leader's spawned session starts only in a git worktree of a repository strictly below
  `STACK_REPO_ROOTS` (from `REPOS_TARGET`), at `<repository>.worktrees/<task>`. The relay runs
  every git call with the repository's hooks and fsmonitor switched off, so no code from the
  repository runs, and gives up on `git worktree add` after 20 seconds. The folder name is
  checked so tmux cannot read it as a command.[^inbox-relay] See [Work in teams](../how-to/work-in-teams.md).

[^compose]: `compose.yaml`: published ports, `local-net`, environment per service, `no-new-privileges`.
[^broker-main]: `broker/main.go`: the listeners `:8790` and `:8791`, and `bearerOnly` for `/host/*`.
[^access]: `broker/access.go`: `BROKER_ALLOW` parsing and the local exceptions.
[^web]: `broker/web.go`: the 30-day cookie, `sameOrigin`, the CSP and its relaxation for `/terminal.html`.
[^oidc]: `broker/oidc.go`: the OIDC flow, ID token checks, allow lists and `BROKER_OIDC_SESSION_HOURS` (default 12).
[^oidcapp]: `broker/oidcapp.go`: the iOS app's sign-in: its redirect, the two-minute code and the PKCE challenge.
[^llm]: `broker/llm.go`: the `/llm` gateway, its per-agent tokens (Bearer or `X-Api-Key`, constant-time) and the vLLM key.
[^spawn]: `broker/spawn.go`: `/hook/spawn` and `PHEI_SPAWN_TOKEN`.
[^docker-hook]: `broker/docker.go`: `/hook/docker` and `DOCKER_GATE_TOKEN`.
[^gate-policy]: `docker-gate/policy.go`: the refuse list and bind checks.
[^compose-docker]: `compose.docker.yaml`: `dind` with its TLS-only API and the client certificate mounted into `docker-gate` alone.
[^inbox-relay]: `agents/inbox-relay.py`: `make_worktree`, the repository roots, the git safety options and the 20-second timeout.
[^dialog]: `broker/dialog.go`: `trustDefaultAfter`, the folder-trust answer after 30 seconds.
[^setup]: `scripts/setup.sh`: `.env` with mode 0600 and a random gateway key.
[^rotate]: `scripts/rotate-secrets.py`: new random values for the stack's own secrets, the backup, and the tokens issued elsewhere.
[^envadmin]: `broker/envadmin.go`: `webEditable`, the keys the web UI may change; `tui/envreport.go` keeps the same list on the host worker.
[^hostfile]: `tui/hostfile.go`: `openOnHost`, `pinHostDir` and `recheckHostDir`.
[^term]: `tui/term.go`: the 2-second window for clipboard writes, the held write that `F2` copies, and the paste filter.
[^phei-config]: `scripts/phei-config.py`: phei's tokens and which may change teams; `secret_env` or the inline secret (`phei_reads_secret_env`).
[^compose-ios]: `compose.ios.yaml`: `xtools-mcp` as `HOST_UID`, with the repositories (read and write), `xtools-data` at `/data` and the usbmuxd socket in one container.
[^supply-tests]: `tests/test_stack.py`: `SupplyChainTests`.
[^agents-config]: `scripts/agents-config.py`: each local agent's own gateway token, `LLM_TOKEN_LOCAL_<n>`.
[^live]: `broker/live.go`: the browser MCP traffic through the hook port, without the `X-Phei-*` headers.
[^ports]: `broker/ports.go`: the agent ports' access check and cookie stripping.
[^files]: `broker/files.go`: the file grants (one hour, 5 MB) and the sandbox header.
[^artifacts]: `broker/artifacts.go`: the one-hour link of an artifact copy, its CSP and `frame-ancestors 'self'`.
[^chat]: `broker/chat.go`: `POST /api/chat/upload` and its 20 MB limit; `agents/inbox-relay.py` `save_upload`.
