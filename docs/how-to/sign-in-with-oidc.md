---
type: Howto
title: "How do I sign in to the web UI with OIDC?"
description: "Let people sign in to the web UI through an OpenID Connect provider such as Keycloak instead of sharing BROKER_TOKEN: the BROKER_OIDC_* settings, who may sign in (e-mail addresses, groups, roles), switching the token sign-in off, and trying it against a local Keycloak."
tags: [howto, web-ui, security, oidc, sso, keycloak]
aliases: [sso, single sign-on, keycloak, openid connect]
status: stable
generated: {by: claude-code/opus-5-5, at: "2026-12-03T12:40:00Z"}
sources:
  - {id: oidc, resource: ../../broker/oidc.go, title: "OIDC settings, the sign-in flow, ID token checks, allow lists and sign-out"}
  - {id: oidc-app, resource: ../../broker/oidcapp.go, title: "The iOS app's OIDC sign-in with a one-time code"}
  - {id: web, resource: ../../broker/web.go, title: "Session cookies, BROKER_OIDC_ONLY and /api/node"}
  - {id: discover, resource: ../../broker/oidcdiscover.go, title: "Reading and checking the provider's discovery document"}
  - {id: oidc-admin, resource: ../../broker/oidcadmin.go, title: "The web UI's Sign-in settings and the oidc_save job"}
  - {id: host-worker, resource: ../../tui/hostworker.go, title: "The host worker writing BROKER_OIDC_* into .env"}
  - {id: oidc-import, resource: ../../tui/oidcimport.go, title: "stackctl's import of a provider"}
  - {id: wizard, resource: ../../tui/wizardoidc.go, title: "The setup guide's sign-in steps"}
  - {id: login, resource: ../../broker/webui/src/pages/Login.jsx, title: "The sign-in page and its error messages"}
  - {id: compose, resource: ../../compose.yaml, title: "The BROKER_OIDC_* variables of session-broker"}
  - {id: keycloak, resource: ../../scripts/keycloak/, title: "A local Keycloak and a test broker"}
---

# How do I sign in to the web UI with OIDC?

Create a confidential client at your OpenID Connect provider, put its issuer, client ID, secret
and redirect URL into `.env`, say who may sign in, and restart the broker. The sign-in page then
shows **Sign in with SSO**.[^login] stackctl and the host worker are not affected: they keep using
`BROKER_TOKEN` as a Bearer token.[^web]

```mermaid
sequenceDiagram
  participant B as Browser
  participant S as session-broker
  participant P as OIDC provider
  B->>S: GET /api/oidc/login
  S-->>B: 302 to the provider (state, nonce, PKCE S256) + state cookie
  B->>P: sign in (password, second factor, ...)
  P-->>B: 302 to /api/oidc/callback?code&state
  B->>S: callback with the state cookie
  S->>P: code + PKCE verifier + client secret
  P-->>S: ID token
  S->>S: verify signature, iss, aud, exp and nonce
  S->>S: allowed e-mail, group or role?
  S-->>B: session cookie, 303 to /
```

# Steps

1. **Create the client** at the provider: a confidential client with the Authorization Code
   flow, PKCE `S256`, the redirect URI `https://inbox.example/api/oidc/callback` (the address you
   open the web UI at plus `/api/oidc/callback`) and the post-logout redirect URI
   `https://inbox.example/`. For Keycloak, [Set up Keycloak for marathon](set-up-keycloak-for-marathon.md)
   goes through it click by click, with a client role, the mappers and how to check the ID token.

2. **Import the provider and enter the client**, in one of three places:

   - **Web UI**, page **Sign-in**: paste the provider's Well-Known URL (or choose a saved
     `openid-configuration` file) and press **Import**, then enter client ID, secret and who may
     sign in, and **Save and restart the broker**. Needs a connected host worker.[^oidc-admin]
   - **stackctl**, tab **Setup**, configuration guide, step **Web inbox sign-in (OIDC)**: the same
     import, then the step **OIDC client**. The guide writes `.env`; the next Setup steps
     (re)start the stack.[^wizard]
   - **By hand** in `.env` (stackctl Environment tab, or an editor; the file stays mode 0600),
     then `docker compose up -d session-broker`:

     ```bash
     BROKER_OIDC_ISSUER=https://keycloak.example/realms/marathon
     BROKER_OIDC_CLIENT_ID=marathon
     BROKER_OIDC_CLIENT_SECRET=<from the Credentials tab>
     BROKER_OIDC_REDIRECT_URL=https://inbox.example/api/oidc/callback
     BROKER_OIDC_ALLOW_ROLES=inbox-user
     ```

3. **Check the broker log**: it says `web inbox: OIDC sign-in through <issuer>`; a line starting
   with `WARNING: OIDC sign-in is off` names what is missing.[^oidc]

4. Open the web UI and choose **Sign in with SSO**.

# What does the import take from the provider?

The import reads the provider's discovery document (`/.well-known/openid-configuration`) from
the issuer, the Well-Known URL, a saved file or pasted JSON, and checks it:

- its `issuer` is an http(s) URL and, when fetched, exactly the address it was fetched from (OpenID
  Connect Discovery requires that; for Keycloak behind a proxy, set `KC_HOSTNAME`);
- it has authorization, token and key (`jwks_uri`) endpoints;
- it offers the authorization code flow, PKCE `S256` and an ID token signature the broker can
  verify (RS, ES, PS or EdDSA; HMAC alone is refused).[^discover]

It shows the endpoints and warnings (plain HTTP, no logout endpoint, PKCE not declared).
**Only the issuer is kept**; the endpoints, keys and everything else in the document are
discarded, and the broker reads the document again itself when it starts, so changes at the
provider apply without a new import. The client ID and secret are not part of the document and
are always entered by hand.

Where the result goes:

| From | Writes | Notes |
|---|---|---|
| Web UI | `BROKER_OIDC_*` in `.env`, through the host worker (operation `oidc_save`), then recreates `session-broker`[^host-worker] | The broker fetches the document, so the provider must be reachable from the stack. It refuses to save an issuer it cannot reach. The client secret is write-only: the page shows only whether one is set; leave the field empty to keep it. The broker hands the secret to the host worker once and keeps no copy. The worker writes only `BROKER_OIDC_*` keys. |
| stackctl Setup | `BROKER_OIDC_*` in `.env` | stackctl fetches the document from the host; the broker must reach the same issuer URL too.[^oidc-import] An empty provider switches OIDC off. |

`.env` is git-ignored and mode 0600, and nothing else is stored: no copy of the document ends up
in the repository. `BROKER_OIDC_ISSUER` also accepts the Well-Known URL; the broker strips
`/.well-known/openid-configuration`.

# Which settings are there?

| Variable | Meaning |
|---|---|
| `BROKER_OIDC_ISSUER` | The provider's issuer URL (or its Well-Known URL). The broker reads `/.well-known/openid-configuration` below it at start. Empty: OIDC is off. |
| `BROKER_OIDC_CLIENT_ID`, `BROKER_OIDC_CLIENT_SECRET` | The confidential client. |
| `BROKER_OIDC_REDIRECT_URL` | Exactly `http(s)://<address of the web UI>/api/oidc/callback`. It is configured, not taken from the request's `Host` header. |
| `BROKER_OIDC_ALLOW_EMAILS` | E-mail addresses that may sign in, comma separated, case-insensitive. Only counts when the provider says `email_verified: true`. |
| `BROKER_OIDC_ALLOW_GROUPS` | Groups from the ID token's `groups` claim. A leading `/` (Keycloak's full group path) is ignored, so `marathon-users` matches `/marathon-users`. |
| `BROKER_OIDC_ALLOW_ROLES` | Roles, as Keycloak puts them into the ID token. A plain name is a client role of this client (`resource_access.<client ID>.roles`); a role of the same name on another client does not count. `realm:<name>` is a realm role (`realm_access.roles`). Example: `inbox-user realm:marathon-admin`. |
| `BROKER_OIDC_ADMIN_EMAILS`, `BROKER_OIDC_ADMIN_GROUPS`, `BROKER_OIDC_ADMIN_ROLES` | Admins among those who may sign in, in the same forms as the allow lists. Admins see **Settings** (the phone sign-in code and `.env`) and **Sign-in** in the web UI. Whoever signs in with the token is always an admin; empty lists: no SSO user is one. A session from the iOS app's SSO sign-in is never an admin's. Changing the lists ends existing SSO sessions. |
| `BROKER_OIDC_ONLY` | `true`: the browser can no longer sign in with the token, and existing token sessions end; stackctl's sign-in link and QR code then no longer work in the browser. stackctl and the host worker keep the Bearer token. |
| `BROKER_OIDC_SESSION_HOURS` | How long an OIDC session lasts, 1 to 720 hours, default 12. |
| `BROKER_OIDC_SCOPES` | Scopes to ask for, default `openid email profile`.[^compose] |
| `BROKER_OIDC_APP_REDIRECT` | Where the [iOS app's sign-in](#sign-in-from-the-ios-app) returns to, default `com.dateo.marathon://oidc`. Must be a URL with the app's own scheme (not http or https); anything else is logged and the default is used. |

At least one of the allow lists must be set; without them OIDC stays off, so that everyone with
an account at the provider is never let in by accident. A user gets in when any one of them
matches.

# What does the broker check?

- **Before sign-in**, `BROKER_ALLOW` still applies: a device outside it gets the 403 page and
  never reaches the provider.
- **The flow**: Authorization Code with PKCE (S256), a random `state` and `nonce` kept in a
  signed, `HttpOnly`, `SameSite=Lax` cookie for ten minutes, limited to `/api/oidc/`, and used
  once.
- **The ID token**: signature against the provider's published keys, issuer, audience (the
  client ID), expiry and nonce. A token that fails any of these signs nobody in.
- **The user**: a verified e-mail address in `BROKER_OIDC_ALLOW_EMAILS`, a group in
  `BROKER_OIDC_ALLOW_GROUPS` or a role in `BROKER_OIDC_ALLOW_ROLES`.
- **The session**: the broker's own cookie (`HttpOnly`, `SameSite=Strict`, `Secure` over HTTPS or
  with an `https` redirect URL), naming the user and signed with a key derived from
  `BROKER_TOKEN`. Changing `BROKER_TOKEN`, the issuer, the client ID or any allow list ends
  every OIDC session; so does switching OIDC off. Taking a role away in the provider takes
  effect at the next sign-in; to lock someone out at once, also change the allow list.
- **Sign-out** ends the broker session and, when the provider has an `end_session_endpoint`,
  sends the browser there so the provider session ends too.

The broker log names every OIDC sign-in and, for a refused one, why. The page shows only a short
reason.

# Sign in from the iOS app

The app opens the broker's own sign-in in a system browser sheet, and the broker sends the sheet
back to the app with a one-time code instead of setting a cookie.[^oidc-app] The app exchanges the code,
together with a secret only it knows (PKCE), for a session that it sends with every request
([details in the API reference](../developer/broker-api.md#how-does-the-ios-app-sign-in)).

- **Nothing changes at the provider.** The redirect URI stays the broker's
  `https://inbox.example/api/oidc/callback`; the app's URL scheme is never registered there.
- **Open the broker in the app at that same address**, the one in `BROKER_OIDC_REDIRECT_URL`.
  The flow cookie is set for the address the sheet starts at and must come back with the
  callback; another address (an IP instead of the host name, another port) fails with `state`.
- The phone must be in `BROKER_ALLOW`, as for the web UI.
- `BROKER_OIDC_APP_REDIRECT` is only needed for a build of the app with another URL scheme.
- It also works with `BROKER_OIDC_ONLY=true`. The session lasts `BROKER_OIDC_SESSION_HOURS`;
  the app then asks you to sign in again.

The broker log says `app: <user> passed OIDC sign-in` at the callback and
`<user> signed in through OIDC from the app` when the app collects its session.

| What the app shows | Cause | Fix |
|---|---|---|
| No SSO sign-in offered | OIDC is off (`/api/node` has no `ssoApp: true`) | The broker log's `WARNING: OIDC sign-in is off` line says why |
| The sheet shows the web sign-in page, and closing it cancels the sign-in | The flow cookie did not come back: the app opened the broker at another address than the redirect URL, or the sign-in took longer than ten minutes. The broker cannot tell the app, so the app sees a cancel | Use the redirect URL's address in the app; try again |
| "this stack does not allow your account" (`error=forbidden`) | No allow list matches | As for the web UI, see [Troubleshooting](#troubleshooting) |
| The sign-in finished but the session was refused | The one-time code is older than two minutes, was used already, or the broker restarted in between (codes are kept in memory) | Sign in again |
| The sheet does not return to the app | `BROKER_OIDC_APP_REDIRECT` does not match the app's URL scheme | Leave it empty for the released app; the broker log shows the value it uses when it is invalid |

# What if the provider uses a company CA?

The broker image trusts the public CAs only. Mount the CA bundle into the `session-broker`
container in `compose.override.yaml` and point `SSL_CERT_FILE` at it, for example:

```yaml
services:
  session-broker:
    environment:
      SSL_CERT_FILE: /etc/ssl/certs/company-ca.pem
    volumes:
      - /usr/local/share/ca-certificates/company-ca.crt:/etc/ssl/certs/company-ca.pem:ro
```

The provider must be reachable under the same issuer URL from the broker container and from
your browser.

# How do I try it against a local Keycloak?

`scripts/keycloak/` has a throwaway Keycloak (development mode, loopback only) with the realm
`marathon`, the client with the role `inbox-user` and its mappers, test users, and a script that
starts a test broker against it:[^keycloak]

```bash
docker compose -f scripts/keycloak/compose.yaml up -d   # Keycloak on 127.0.0.1:18180
make web                                                 # if the web UI changed
scripts/keycloak/test-broker.sh                          # broker on 127.0.0.1:18791
```

Keycloak needs some seconds after `up -d` to start and import the realm; the script waits up to
two minutes for it (`KEYCLOAK_WAIT=<seconds>` changes that). The realm is imported only when
the container starts: after changing `marathon-realm.json`, run `down` and `up -d` again.

Open `http://127.0.0.1:18791/` and choose **Sign in with SSO**:

| User / password | Expected |
|---|---|
| `ada` / `ada` | signed in (allowed e-mail) |
| `bob` / `bob` | signed in (group `marathon-users`) |
| `rita` / `rita` | signed in (client role `inbox-user`) |
| `otto` / `otto` | signed in (client role `inbox-user` through the group `marathon-operators`) |
| `ray` / `ray` | signed in (realm role `marathon-admin`) |
| `eve` / `eve` | refused: "this stack does not allow your account" |
| `mal` / `mal` | refused: e-mail address not verified |

`BROKER_OIDC_ONLY=true scripts/keycloak/test-broker.sh` hides the token field.
`docker compose -f scripts/keycloak/compose.yaml down` removes Keycloak again. Never use this
Keycloak or its client secret for a real stack.

# Troubleshooting

| Message on the sign-in page | Cause | Fix |
|---|---|---|
| "this stack does not allow your account" | No allow list matches: e-mail not verified, or the `groups`, `resource_access` or `realm_access` claim is missing from the ID token | Assign the role or group; check the mappers have Add to ID token on ([check the ID token](set-up-keycloak-for-marathon.md#how-do-i-check-what-the-broker-sees)) |
| "The sign-in provider cannot be reached" | The broker cannot read the issuer's discovery document | Check `BROKER_OIDC_ISSUER` from inside the container, the CA, DNS |
| "could not complete the sign-in" | Wrong client secret, or the redirect URL differs from the registered one | Compare `BROKER_OIDC_REDIRECT_URL` with the client's Valid redirect URIs |
| "took too long or was started in another tab" | The state cookie expired (10 minutes) or was not sent back | Try again; open the web UI under the address of the redirect URL |
| No **Sign in with SSO** button | OIDC is off | The broker log's `WARNING: OIDC sign-in is off` line says why |

[^oidc]: `broker/oidc.go`: the settings and their defaults, the flow with state, nonce and PKCE, the ID token checks, the allow and admin lists, the session cookie and sign-out.
[^oidc-app]: `broker/oidcapp.go`: the iOS app's sign-in, the default app redirect and the two-minute one-time code.
[^web]: `broker/web.go`: session cookies, the session value as Bearer, `BROKER_OIDC_ONLY` and the sign-in methods in `/api/node`.
[^discover]: `broker/oidcdiscover.go`: reading the discovery document, the issuer match and the accepted signature algorithms.
[^oidc-admin]: `broker/oidcadmin.go`: the Sign-in page's settings, the write-only client secret and the `oidc_save` job.
[^host-worker]: `tui/hostworker.go`: the `oidc_save` operation, writing only `BROKER_OIDC_*` keys and recreating `session-broker`.
[^oidc-import]: `tui/oidcimport.go`: stackctl's import of the provider from the host.
[^wizard]: `tui/wizardoidc.go`: the configuration guide's steps Web inbox sign-in (OIDC) and OIDC client.
[^login]: `broker/webui/src/pages/Login.jsx`: the Sign in with SSO button and the messages for a refused or failed sign-in.
[^compose]: `compose.yaml`: the `BROKER_OIDC_*` variables of `session-broker` and their defaults.
[^keycloak]: `scripts/keycloak/`: the throwaway Keycloak, its realm with test users, and `test-broker.sh`.
