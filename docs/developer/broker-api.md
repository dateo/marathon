---
type: Reference
title: "session-broker HTTP API"
description: "Every endpoint of the session-broker's two listeners: hook and relay endpoints for the agents, the web and stackctl API, and the host worker endpoints, with authentication and purpose."
tags: [developer, api, session-broker, reference]
status: stable
timestamp: "2026-11-30T20:00:00Z"
generated: {by: claude-code/opus-5-5, at: "2026-11-30T20:00:00Z"}
sources:
  - broker/main.go
  - broker/web.go
  - broker/oidc.go
  - broker/oidcapp.go
  - broker/chat.go
  - broker/containers.go
  - broker/term.go
  - broker/usage.go
---

# session-broker HTTP API

The broker has two listeners. The hook listener (`BROKER_HOOK_ADDR`, default `:8790`) serves the
agents on `mcp-net`. The UI listener (`BROKER_UI_ADDR`, default `:8791`) serves the web UI,
stackctl and the host worker, and is the one published on the host.

# Which endpoints serve the agents?

All need `Authorization: Bearer <BROKER_HOOK_TOKEN>` (in compose: `MCP_GATEWAY_KEY`).

| Method and path | Caller | Does |
|---|---|---|
| `POST /hook` | `stack-inbox-hook` | A Claude Code hook payload. Headers `X-Agent`, `X-Tmux-Pane`, `X-Claude-Proc` (`pid:starttime`), `X-Background-Shells`. Blocking events wait for the decision. |
| `GET /relay/next?agent=&alive=` | relay | Long poll (25 s) for the next delivery; `alive` lists the agent's running Claude processes. |
| `POST /relay/done` | relay | Result of a delivery: `{id, ok, error, pane, data}`. |
| `POST /relay/activity` | relay | Activity report, every 4 s. |
| `POST /relay/usage` | relay | Usage report, every minute. |
| `POST /relay/mcp` | relay | MCP status report: every server with status, detail and source. |
| `/mcp` | Claude Code | The stack MCP server (streamable HTTP), with `X-Agent`. |
| `GET /healthz` | Docker | Health check. |

# Which endpoints serve the web UI and stackctl?

Each needs the access list to allow the client, then `Authorization: Bearer <BROKER_TOKEN>`,
the sign-in cookie, or the cookie's value as `Authorization: Bearer <session value>` (the iOS
app, after its [SSO sign-in](#how-does-the-ios-app-sign-in)). The session value is checked like
the cookie: signature and expiry, and an OIDC one only while OIDC is on. Writing requests with
the cookie need `Content-Type: application/json` and a same-origin `Origin`; with either Bearer
they do not, since browsers never send an `Authorization` header by themselves.

| Method and path | Does |
|---|---|
| `POST /api/login`, `POST /api/logout` | Exchange the token for the sign-in cookie, or end it. |
| `GET /api/node` | Public: which stack this is (shown on the sign-in page): `node`, `address`, `client`, and the sign-in methods `sso`, `ssoApp` (the iOS app's SSO sign-in is available) and `tokenSignIn`. |
| `GET /api/session` | 204 if signed in. |
| `GET /api/inbox?since=&wait=` | Items and a version; with `since` equal to the current version, waits up to `wait` seconds (at most 60) for a change. |
| `POST /api/action` | An A2UI v1.0 action message `{version, action: {name, surfaceId, sourceComponentId, context}}`; `name` is qualified by the item kind, for example `idle.reply`. |
| `GET /api/new-session` | The A2UI surface for starting a session; its action goes to `/api/action` with surface `new-session`. |
| `GET /api/activity` | Every agent's sessions with the inbox state merged in, runs, identity and relay `features`. |
| `GET /api/chat?agent=&session=&cursor=` | A session's conversation from a byte position, read through the relay. |
| `POST /api/chat/send` | `{agent, session, text}`: typed into the running session, or resumes an ended one. |
| `POST /api/chat/interrupt` | `{agent, session}`: Esc into the session's pane (Stop). |
| `GET /api/mcp` | The stack MCP list (from the host worker), every agent's MCP report, and agents whose relay cannot report yet. |
| `POST /api/mcp/save` | `{servers, hash}`: a new stack MCP list, written by the host worker (job `mcp_save`); refused if the list changed since `hash`. |
| `GET /api/oidc/settings` | The OIDC settings the broker runs with (`hasSecret` instead of the secret), whether OIDC is on, a suggested redirect URL and whether a host worker is connected. |
| `POST /api/oidc/discover` | `{source}`: issuer, Well-Known URL or the discovery document itself; returns the checked issuer, endpoints and warnings. Saves nothing. |
| `POST /api/oidc/save` | The settings (`issuer`, `clientId`, `clientSecret` (empty keeps it), `redirectUrl`, `allowRoles`, `allowGroups`, `allowEmails`, `only`, `sessionHours`) or `{disable: true}`; checked, then written by the host worker (job `oidc_save`), which recreates the broker. |
| `GET /api/oidc/login`, `GET /api/oidc/callback` | Public: the OIDC sign-in flow (browser navigation). `?app=<challenge>` on the login starts [the iOS app's flow](#how-does-the-ios-app-sign-in). |
| `POST /api/oidc/app-session` | Public, only with OIDC on (else 404): `{code, verifier}` from the iOS app's sign-in; returns `{session, expires, user}`. |
| `POST /api/mcp/check` | Asks every agent's relay (or `{agent}`) to check its MCP servers now. |
| `POST /api/mcp/remove` | `{agent, name}`: removes a server the agent added itself. |
| `GET /api/usage?tz=` | Token usage per day, hour, agent, model and session, plan limits and the API-price estimate. |
| `GET /api/sessions` | Every agent's sessions, as reported by the host worker. |
| `GET /api/containers` | Container status from the host worker. |
| `POST /api/containers/action` | Queue an operation: `check`, `update`, `restart`, `logs`, `update_all`, `apply`, `session_resume`, `session_delete` (`mcp_save` and `oidc_save` go through `/api/mcp/save` and `/api/oidc/save`). |
| `GET /api/containers/job` | Output and result of the current or last operation. |
| `GET /api/term?agent=&pane=&cols=&rows=` | WebSocket: the agent's tmux through the host worker. |

# Which endpoints serve the host worker?

Bearer `BROKER_TOKEN` only; a cookie or a session value as Bearer is not accepted.

| Method and path | Does |
|---|---|
| `POST /host/report` | Container status, every 20 s. |
| `GET /host/next` | Long poll for the next operation. |
| `POST /host/job` | Output and result of an operation. |
| `POST /host/sessions` | Session list, every 30 s. |
| `GET /host/term-next` | Long poll for the next terminal to open. |
| `GET /host/term?id=` | WebSocket: the worker's end of a terminal. |

# How does the iOS app sign in?

With SSO, after RFC 8252 (OAuth 2.0 for native apps), in `broker/oidcapp.go`. The app never
gets the cookie; it gets the same signed session value and sends it as Bearer.

1. The app makes a random `verifier` and opens
   `GET /api/oidc/login?app=<challenge>` in an `ASWebAuthenticationSession`, where `challenge`
   is base64url without padding of SHA-256(`verifier`): exactly 43 characters of
   `A-Z a-z 0-9 - _`, anything else is answered with 400. The broker keeps the challenge in the
   signed flow cookie and runs the usual flow with the provider (its own PKCE towards the
   provider, unchanged).
2. `GET /api/oidc/callback` sets no cookie for such a flow. It redirects (303) to the app
   redirect, `com.dateo.marathon://oidc` unless `BROKER_OIDC_APP_REDIRECT` says otherwise:
   - success: `<app redirect>?code=<one-time code>`; the code (32 random bytes, base64url) is
     kept in memory for 2 minutes, at most 1000 at a time;
   - failure: `<app redirect>?error=<code>`, with the codes the sign-in page knows: `denied`,
     `state`, `provider`, `exchange`, `token`, `forbidden`. When the flow cookie is missing or
     expired, the broker cannot know the sign-in came from the app and sends the sheet to the
     web sign-in page (`/?signin_error=state`); the app gets no callback and sees the user
     close the sheet.
3. `POST /api/oidc/app-session` with `{"code": "…", "verifier": "…"}`. The code is used up by
   any attempt. When it is known, younger than 2 minutes and base64url(SHA-256(verifier))
   equals its challenge, the answer is 200
   `{"session": "<session value>", "expires": "<RFC 3339>", "user": "<who>"}`, valid for
   `BROKER_OIDC_SESSION_HOURS`; otherwise 400 `{"error": "…"}`.
4. The app sends `Authorization: Bearer <session value>` to the `/api/*` endpoints above;
   `GET /api/session` answers 204 while it is valid. Signing in again is the only renewal;
   like the cookie, the value cannot be revoked one by one (changing an allow list,
   `BROKER_TOKEN`, the issuer or the client ID ends every OIDC session).

The flow works with `BROKER_OIDC_ONLY=true`.

# How do I call the API from a shell?

```bash
# inbox of a broker on 127.0.0.1:8791 (stackctl's way: Bearer token)
curl -s -H "Authorization: Bearer $BROKER_TOKEN" http://127.0.0.1:8791/api/inbox | jq '.items[].summary'
```

Use a test broker and test tokens for experiments, see [Run a test broker](test-broker.md).
