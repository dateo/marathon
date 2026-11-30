---
type: Concept
title: "Security model"
description: "Who can reach what in the stack: the two broker listeners and their tokens, the web access list, browser protections, secrets in .env, and the limits of agent isolation."
tags: [architecture, security, tokens, access, csp]
status: stable
timestamp: "2026-11-30T20:00:00Z"
generated: {by: claude-code/opus-5-5, at: "2026-11-30T20:00:00Z"}
sources:
  - compose.yaml
  - broker/main.go
  - broker/web.go
  - broker/access.go
  - broker/oidc.go
  - broker/oidcapp.go
  - scripts/setup.sh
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
    end
    ui[":8791 UI listener<br/>published on BROKER_BIND:BROKER_PORT"]
  end
  agents -->|"Bearer MCP_GATEWAY_KEY"| hook
  agents -->|"Bearer MCP_GATEWAY_KEY"| mcps
  phone -->|"BROKER_ALLOW, then BROKER_TOKEN or OIDC<br/>(sign-in cookie)"| ui
  idp(["OIDC provider (optional)"])
  phone -.->|"sign in"| idp
  ui -.->|"discovery, keys, code exchange"| idp
  stackctl -->|"Bearer BROKER_TOKEN"| ui
```

| Listener | Reachable from | Authentication | Serves |
|---|---|---|---|
| `:8790` (hook) | `mcp-net` only, never published | `Authorization: Bearer MCP_GATEWAY_KEY` | `/hook`, `/relay/*`, `/mcp` |
| `:8791` (UI) | `BROKER_BIND:BROKER_PORT` on the host, `127.0.0.1:8791` by default | Access list first, then `BROKER_TOKEN` as Bearer (stackctl, host worker) or a signed session cookie (browser, after the token or an OIDC sign-in) | Web UI, `/api/*`, `/host/*` |

The `/host/*` endpoints accept only the Bearer token, so a browser session cannot act as a host
worker. `MCP_GATEWAY_KEY` also protects the stdio-to-HTTP MCP bridges and MegaLinter.

# Who may connect to the web UI?

`BROKER_ALLOW` lists the IP addresses and CIDR networks allowed besides this machine, for example
`10.8.0.11` for a phone on a WireGuard interface. Everyone else gets a 403 page before any
sign-in. Docker keeps the source address of other hosts on a published port; connections from
this machine (and its containers) arrive from the Docker gateway or from the bound address and
always count as local. An empty `BROKER_ALLOW` allows everyone who can reach `BROKER_BIND`.

Prefer loopback or a VPN interface for `BROKER_BIND`, and list the clients. See
[Use the web UI from your phone](../how-to/use-the-web-ui-from-your-phone.md).

# How is the browser protected?

- **Sign-in** exchanges the token for a cookie: `HttpOnly`, `SameSite=Strict`, `Secure` over TLS,
  valid 30 days, signed with `BROKER_TOKEN` (changing the token signs everyone out).
- **OIDC sign-in** (optional, `BROKER_OIDC_*`) lets people sign in through a provider such as
  Keycloak instead of knowing the token: Authorization Code flow with PKCE, state and nonce, a
  verified ID token, and only verified e-mail addresses, groups or roles (Keycloak client or realm
  roles) from the allow lists. Its
  session cookie names the user, lasts 12 hours by default and ends when the allow lists change.
  `BROKER_OIDC_ONLY=true` switches the token sign-in off in the browser. See
  [Sign in with OIDC](../how-to/sign-in-with-oidc.md).
- **The iOS app** signs in through the same OIDC flow, but gets no cookie: the callback sends
  its browser sheet to the app's URL scheme with a one-time code (two minutes, single use), which
  only the app instance that started the sign-in can exchange, because the exchange needs the
  verifier of the PKCE challenge it started with. It gets the same signed session value as the
  cookie and sends it as `Authorization: Bearer`; like the `BROKER_TOKEN` Bearer, that skips the
  cross-site checks below (browsers never send the header by themselves). The host worker
  endpoints still take `BROKER_TOKEN` only.
- **Changing the sign-in from the web UI** (page Sign-in) is as powerful as editing the MCP list:
  whoever is signed in can change who may sign in. The broker checks the settings and that it
  can reach the provider; the host worker writes only `BROKER_OIDC_*` keys into `.env`, refuses
  line breaks and `$`, and recreates the broker. The client secret is write-only: the page never
  gets it back, and the broker hands it to the worker once without keeping a copy. If a change
  locks you out, stackctl still signs in with `BROKER_TOKEN` and can switch OIDC off in Setup.
- **Cross-site requests** are refused: writing API calls need `Content-Type: application/json`
  and a same-origin `Origin` header; the terminal WebSocket checks the origin too.
- **Content Security Policy**: `default-src 'self'`, scripts and styles only from the broker,
  `frame-ancestors 'none'`, plus `X-Frame-Options: DENY` and `X-Content-Type-Options: nosniff`.
  Only the terminal page (`/terminal.html`) allows inline styles, because xterm.js draws with
  `<style>` elements; its scripts stay `'self'`.

# Where are the secrets?

`.env` holds the shared MCP backend tokens (GitLab, Sentry, SonarQube), `MCP_GATEWAY_KEY`,
`BROKER_TOKEN` and, with OIDC, `BROKER_OIDC_CLIENT_SECRET` (passed to the broker only). `scripts/setup.sh` creates it with mode 0600 and a random gateway key; stackctl's
Environment tab keeps that mode, masks secrets and can generate new keys. `.env` is ignored by
Git. The Sentry token goes only to the Sentry MCP container. The GitLab token
(`GITLAB_PERSONAL_ACCESS_TOKEN`, also as `GITLAB_TOKEN`) and the SonarQube token are in the
agents' environment as well, so tools in the agents' shells can use them.

Claude's own logins are not in `.env` at all: each agent logs in by itself and keeps its
credentials in its own home volume. Do not put `ANTHROPIC_API_KEY` or `CLAUDE_CODE_OAUTH_TOKEN`
into `.env`. Plan limits are read inside each agent; only percentages leave it.

# How far does isolation between agents go?

- Agents share the repositories (read and write) and the shared skills (read-only). Separate
  logins and histories are separate volumes, not a security boundary against someone with Docker
  access on the host.
- No Docker socket is mounted into any container; Docker work is done by the host worker.
- All containers run with `no-new-privileges`; Claude runs as a non-root user.
- The browser containers run Chromium with `--no-sandbox`; never publish their ports.
- Shared skills are instructions to the model, not a sandbox: review them before use.
- Claude Code's folder-trust question is answered Yes after 30 seconds if nobody answers it in
  the inbox. The container is the isolation boundary; a repository's pre-approved permissions
  then apply inside that container only.
- Tokens of the shared MCP backends belong in the MCP containers, not in the agents. The GitHub
  MCP server follows that: `GITHUB_PERSONAL_ACCESS_TOKEN` is passed only to `github-mcp`.
- A `stdio` server in the stack MCP list runs its command in every agent. Editing the list
  (stackctl, or the web UI through the host worker) is therefore as powerful as a shell in the
  agents; secrets in the list are written as `${VAR}` and stay in `.env`.

# Citations

1. `compose.yaml`: published ports, environment per service, `no-new-privileges`.
2. `broker/access.go`: `BROKER_ALLOW` parsing and the local exceptions.
3. `broker/web.go`: cookie, `sameOrigin`, the CSP and its relaxation for `/terminal.html`.
4. `broker/oidc.go`: the OIDC flow, ID token checks and allow lists.
5. `broker/main.go`: listeners and `bearerOnly` for `/host/*`.
