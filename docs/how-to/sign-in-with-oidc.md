---
type: Howto
title: "How do I sign in to the web UI with OIDC?"
description: "Let people sign in to the web UI through an OpenID Connect provider such as Keycloak instead of sharing BROKER_TOKEN: the client to create, the BROKER_OIDC_* settings, who may sign in, switching the token sign-in off, and trying it against a local Keycloak."
tags: [howto, web-ui, security, oidc, sso, keycloak]
aliases: [sso, single sign-on, keycloak, openid connect]
status: stable
timestamp: "2026-11-30T12:00:00Z"
generated: {by: claude-code/opus-5-5, at: "2026-11-30T12:00:00Z"}
sources:
  - broker/oidc.go
  - broker/web.go
  - compose.yaml
  - scripts/keycloak/
---

# How do I sign in to the web UI with OIDC?

Create a confidential client at your OpenID Connect provider, put its issuer, client ID, secret
and redirect URL into `.env`, say who may sign in, and restart the broker. The sign-in page then
shows **Sign in with SSO**. stackctl and the host worker are not affected: they keep using
`BROKER_TOKEN` as a Bearer token.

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
  S->>S: verify signature, iss, aud, exp, nonce; allowed e-mail or group?
  S-->>B: session cookie, 303 to /
```

# Steps

1. **Create the client** at the provider. For Keycloak: Clients, Create client, OpenID Connect,
   client ID `marathon`, Client authentication on, only Standard flow. Then:

   | Setting | Value |
   |---|---|
   | Valid redirect URIs | `https://inbox.example/api/oidc/callback`, the address you open the web UI at plus `/api/oidc/callback` |
   | Valid post logout redirect URIs | `https://inbox.example/` |
   | Advanced, Proof Key for Code Exchange method | `S256` |

   To allow people by group, add a mapper: Client scopes, `marathon-dedicated`, Add mapper,
   By configuration, Group Membership, token claim name `groups`, Add to ID token on. Copy the
   secret from the Credentials tab.

2. **Fill in `.env`** (stackctl, Environment tab, or an editor; the file stays mode 0600):

   ```bash
   BROKER_OIDC_ISSUER=https://keycloak.example/realms/marathon
   BROKER_OIDC_CLIENT_ID=marathon
   BROKER_OIDC_CLIENT_SECRET=<from the Credentials tab>
   BROKER_OIDC_REDIRECT_URL=https://inbox.example/api/oidc/callback
   BROKER_OIDC_ALLOW_EMAILS=ada@example.org
   BROKER_OIDC_ALLOW_GROUPS=marathon-users
   ```

3. **Restart the broker**: `docker compose up -d session-broker`. Its log says
   `web inbox: OIDC sign-in through <issuer>`; a line starting with `WARNING: OIDC sign-in is off`
   names what is missing.

4. Open the web UI and choose **Sign in with SSO**.

# Which settings are there?

| Variable | Meaning |
|---|---|
| `BROKER_OIDC_ISSUER` | The provider's issuer URL. The broker reads `/.well-known/openid-configuration` below it. Empty: OIDC is off. |
| `BROKER_OIDC_CLIENT_ID`, `BROKER_OIDC_CLIENT_SECRET` | The confidential client. |
| `BROKER_OIDC_REDIRECT_URL` | Exactly `http(s)://<address of the web UI>/api/oidc/callback`. It is configured, not taken from the request's `Host` header. |
| `BROKER_OIDC_ALLOW_EMAILS` | E-mail addresses that may sign in, comma separated, case-insensitive. Only counts when the provider says `email_verified: true`. |
| `BROKER_OIDC_ALLOW_GROUPS` | Groups from the ID token's `groups` claim. A leading `/` (Keycloak's full group path) is ignored, so `marathon-users` matches `/marathon-users`. |
| `BROKER_OIDC_ONLY` | `true`: the browser can no longer sign in with the token, and existing token sessions end; stackctl's sign-in link and QR code then no longer work in the browser. stackctl and the host worker keep the Bearer token. |
| `BROKER_OIDC_SESSION_HOURS` | How long an OIDC session lasts, 1 to 720 hours, default 12. |
| `BROKER_OIDC_SCOPES` | Scopes to ask for, default `openid email profile`. |

At least one of the two allow lists must be set; without them OIDC stays off, so that everyone
with an account at the provider is never let in by accident.

# What does the broker check?

- **Before sign-in**, `BROKER_ALLOW` still applies: a device outside it gets the 403 page and
  never reaches the provider.
- **The flow**: Authorization Code with PKCE (S256), a random `state` and `nonce` kept in a
  signed, `HttpOnly`, `SameSite=Lax` cookie for ten minutes, limited to `/api/oidc/`, and used
  once.
- **The ID token**: signature against the provider's published keys, issuer, audience (the
  client ID), expiry and nonce. A token that fails any of these signs nobody in.
- **The user**: a verified e-mail address in `BROKER_OIDC_ALLOW_EMAILS` or a group in
  `BROKER_OIDC_ALLOW_GROUPS`.
- **The session**: the broker's own cookie (`HttpOnly`, `SameSite=Strict`, `Secure` over HTTPS or
  with an `https` redirect URL), naming the user and signed with a key derived from
  `BROKER_TOKEN`. Changing `BROKER_TOKEN`, the issuer, the client ID or either allow list ends
  every OIDC session; so does switching OIDC off.
- **Sign-out** ends the broker session and, when the provider has an `end_session_endpoint`,
  sends the browser there so the provider session ends too.

The broker log names every OIDC sign-in and, for a refused one, why. The page shows only a short
reason.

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
`marathon`, the client and four test users, and a script that starts a test broker against it:

```bash
docker compose -f scripts/keycloak/compose.yaml up -d   # Keycloak on 127.0.0.1:18180
make web                                                 # if the web UI changed
scripts/keycloak/test-broker.sh                          # broker on 127.0.0.1:18791
```

Open `http://127.0.0.1:18791/` and choose **Sign in with SSO**:

| User / password | Expected |
|---|---|
| `ada` / `ada` | signed in (allowed e-mail) |
| `bob` / `bob` | signed in (group `marathon-users`) |
| `eve` / `eve` | refused: "this stack does not allow your account" |
| `mal` / `mal` | refused: e-mail address not verified |

`BROKER_OIDC_ONLY=true scripts/keycloak/test-broker.sh` hides the token field.
`docker compose -f scripts/keycloak/compose.yaml down` removes Keycloak again. Never use this
Keycloak or its client secret for a real stack.

# Troubleshooting

| Message on the sign-in page | Cause | Fix |
|---|---|---|
| "this stack does not allow your account" | Not in either allow list, e-mail not verified, or no `groups` claim | Add the address or group; check the group mapper puts `groups` into the ID token |
| "The sign-in provider cannot be reached" | The broker cannot read the issuer's discovery document | Check `BROKER_OIDC_ISSUER` from inside the container, the CA, DNS |
| "could not complete the sign-in" | Wrong client secret, or the redirect URL differs from the registered one | Compare `BROKER_OIDC_REDIRECT_URL` with the client's Valid redirect URIs |
| "took too long or was started in another tab" | The state cookie expired (10 minutes) or was not sent back | Try again; open the web UI under the address of the redirect URL |
| No **Sign in with SSO** button | OIDC is off | The broker log's `WARNING: OIDC sign-in is off` line says why |

# Citations

1. `broker/oidc.go`: settings, the flow, ID token checks, allow lists, sign-out.
2. `broker/web.go`: session cookies, `BROKER_OIDC_ONLY`, `/api/node`.
3. `compose.yaml`: the `BROKER_OIDC_*` variables of `session-broker`.
4. `scripts/keycloak/`: the local Keycloak and the test broker script.
