---
type: Howto
title: "How do I set up Keycloak for marathon?"
description: "Click-by-click setup of a Keycloak client for the web UI's OIDC sign-in: realm, confidential client with PKCE, redirect and logout URLs, the client role inbox-user, the mappers that put roles and groups into the ID token, assigning the role to users or groups, the matching .env, and checking the ID token."
tags: [howto, keycloak, oidc, sso, roles, security]
aliases: [keycloak client, keycloak roles, client role, sso setup]
status: stable
generated: {by: claude-code/opus-5-5, at: "2026-11-30T18:00:00Z"}
sources:
  - {id: oidc, resource: ../../broker/oidc.go, title: "Which ID token claims count, the callback path and the refusal log"}
  - {id: discover, resource: ../../broker/oidcdiscover.go, title: "The Well-Known import keeps only the issuer"}
  - {id: login, resource: ../../broker/webui/src/pages/Login.jsx, title: "The sign-in error messages"}
  - {id: realm, resource: ../../scripts/keycloak/marathon-realm.json, title: "The client, role, group and mappers of this guide as an import"}
---

# How do I set up Keycloak for marathon?

Create a confidential client `marathon` with PKCE, give it a client role `inbox-user`, add a
mapper that puts that role into the ID token, assign the role to the people (or groups) who may
use the web UI, and set `BROKER_OIDC_ALLOW_ROLES=inbox-user`. The steps below follow the
Keycloak 26 admin console; `scripts/keycloak/marathon-realm.json` is the same setup as an
importable file.[^realm]

```mermaid
flowchart LR
  user(["User"]) -->|member of| group["Group marathon-operators"]
  user -.->|or directly| role
  group -->|role mapping| role["Client role inbox-user<br/>(client marathon)"]
  role -->|mapper: User Client Role,<br/>Add to ID token| token["ID token<br/>resource_access.marathon.roles"]
  token -->|BROKER_OIDC_ALLOW_ROLES=inbox-user| broker["session-broker"]
```

# Before you start

- You know the address the web UI is opened at, for example `https://inbox.example` or, over a
  VPN, `http://10.8.0.2:8791`. Below it is written as `https://inbox.example`.
- Keycloak is reachable under the **same URL** from the browser (the phone too) and from the
  `session-broker` container; that URL is part of the issuer the broker checks. Set
  `KC_HOSTNAME` in Keycloak if it runs behind a proxy.
- For anything but a test, Keycloak runs over HTTPS. If its certificate comes from a company CA,
  see [Sign in with OIDC](sign-in-with-oidc.md#what-if-the-provider-uses-a-company-ca).

# Steps

## 1. Choose or create a realm

Use the realm your users already live in, or create one: realm drop-down at the top left,
**Create realm**, name `marathon`, **Create**. Do not use the `master` realm for applications.
The issuer is then `https://keycloak.example/realms/marathon`.

## 2. Create the client

**Clients**, **Create client**:

| Page | Setting | Value |
|---|---|---|
| General settings | Client type | `OpenID Connect` |
| | Client ID | `marathon` |
| | Name | `marathon web UI` (shown on the consent and account pages) |
| Capability config | Client authentication | **On** (confidential client with a secret) |
| | Authorization | Off |
| | Authentication flow | only **Standard flow**; Direct access grants, Implicit flow, Service accounts, Device grant and CIBA off |
| | PKCE Method | `S256` (on this page in recent versions; otherwise step 3) |
| Login settings | Root URL, Home URL | `https://inbox.example` |
| | Valid redirect URIs | `https://inbox.example/api/oidc/callback` (exactly, no wildcard) |
| | Valid post logout redirect URIs | `https://inbox.example/` |
| | Web origins | `https://inbox.example` |

**Save**. If you open the web UI under more than one address, add one redirect URI and one
post-logout URI per address; `BROKER_OIDC_REDIRECT_URL` names the one the broker uses.

## 3. Check PKCE and copy the secret

- If the PKCE Method was not on the Capability config page: client `marathon`, tab
  **Advanced**, section **Advanced settings**, **Proof Key for Code Exchange Code Challenge
  Method** `S256`, **Save**. Keycloak then refuses any sign-in without PKCE.
- Tab **Credentials**: Client Authenticator `Client Id and Secret`; copy the **Client secret**.
  It goes into `.env` as `BROKER_OIDC_CLIENT_SECRET` and nowhere else.

## 4. Create the client role

Client `marathon`, tab **Roles**, **Create role**: Role name `inbox-user`, Description
`May use the marathon web UI`, **Save**.

A client role belongs to this client only, so its name cannot clash with other applications, and
the broker only accepts `inbox-user` from `resource_access.marathon`, never from another client.[^oidc]
Use a realm role (step 5, optional part) only if the role is meant to cover several
applications.

## 5. Put the role into the ID token

Keycloak's default `roles` scope puts roles into the access token only; the broker reads the
**ID token**. Add a mapper to the client's own scope:

Client `marathon`, tab **Client scopes**, **marathon-dedicated**, **Configure a new mapper** (or
**Add mapper**, **By configuration**), **User Client Role**:

| Setting | Value |
|---|---|
| Name | `client roles in ID token` |
| Client ID | `marathon` |
| Multivalued | On |
| Token Claim Name | `resource_access.${client_id}.roles` |
| Claim JSON Type | `String` |
| Add to ID token | **On** |
| Add to access token | On |
| Add to userinfo | On |

**Save**. Optional, in the same place:

- **Realm roles** (`BROKER_OIDC_ALLOW_ROLES=realm:<name>`): mapper **User Realm Role**, Token
  Claim Name `realm_access.roles`, Multivalued on, Add to ID token on.
- **Groups** (`BROKER_OIDC_ALLOW_GROUPS`): mapper **Group Membership**, Token Claim Name
  `groups`, Full group path on or off (the broker ignores a leading `/`), Add to ID token on.

Leave **Full scope allowed** (tab **Client scopes**, **marathon-dedicated**, tab **Scope**) on.
If you turn it off to keep tokens small, assign `inbox-user` there, or the role is left out of
the token.

## 6. Give people the role

Either directly or, easier to manage, through a group:

- **Through a group**: **Groups**, **Create group** `marathon-operators`; in the group, tab
  **Role mapping**, **Assign role**, filter **by clients**, choose `marathon` `inbox-user`,
  **Assign**. Then **Users**, the user, tab **Groups**, **Join group**. Members get the role,
  and leaving the group takes it away.
- **Directly**: **Users**, the user, tab **Role mapping**, **Assign role**, filter **by
  clients**, `marathon` `inbox-user`, **Assign**.

## 7. Ask for a second factor (recommended)

Whoever signs in can approve commands in your agents, so ask for more than a password. Per
user: **Users**, the user, **Required user actions**, **Configure OTP**; the user sets it up at
the next sign-in. For everyone: **Authentication**, a copy of the **browser** flow with its
conditional OTP step set to **Required**, bound as the browser flow (Keycloak's step names
differ between versions). Passkeys (WebAuthn) are another option.

## 8. Configure the broker

Copy the Well-Known URL: **Realm settings**, tab **General**, **Endpoints**, link **OpenID
Endpoint Configuration** (`https://keycloak.example/realms/marathon/.well-known/openid-configuration`).
Then, in the web UI, page **Sign-in**: paste it, **Import**, enter client ID `marathon`, the
secret from step 3 and the role `inbox-user`, and **Save and restart the broker**. The same
import is in stackctl, **Setup**, configuration guide, step **Web inbox sign-in (OIDC)**. Only
the issuer is taken from the document; client ID and secret are always typed in.[^discover]

Or by hand in `.env` (stackctl, Environment tab):

```bash
BROKER_OIDC_ISSUER=https://keycloak.example/realms/marathon
BROKER_OIDC_CLIENT_ID=marathon
BROKER_OIDC_CLIENT_SECRET=<client secret from step 3>
BROKER_OIDC_REDIRECT_URL=https://inbox.example/api/oidc/callback
BROKER_OIDC_ALLOW_ROLES=inbox-user
# optional: BROKER_OIDC_ONLY=true   (no more token sign-in in the browser)
```

then `docker compose up -d session-broker`. Open the web UI and choose **Sign in with SSO**. The
other settings are in [Sign in with OIDC](sign-in-with-oidc.md#which-settings-are-there), the
import in [What does the import take from the provider?](sign-in-with-oidc.md#what-does-the-import-take-from-the-provider).

# How do I check what the broker sees?

Client `marathon`, tab **Client scopes**, sub-tab **Evaluate**, choose a user, then **Generated
ID token**. For a user with the role it contains:

```json
"resource_access": {
  "marathon": { "roles": ["inbox-user"] }
}
```

No `resource_access.marathon` there means the mapper of step 5 is missing or has Add to ID token
off, or the user does not have the role (step 6). The broker log names every refused sign-in:
`OIDC sign-in from … refused (forbidden): "user@example.org" matches none of …`.

# How do I take access away?

Remove the role (or the group membership). It takes effect at the user's next sign-in; an open
web UI session lasts until it expires (`BROKER_OIDC_SESSION_HOURS`, 12 by default). To end every
session at once, change any `BROKER_OIDC_ALLOW_*` value or `BROKER_TOKEN` and restart the broker.

# Troubleshooting

| What you see | Cause | Fix |
|---|---|---|
| Keycloak: "Invalid parameter: redirect_uri" | `BROKER_OIDC_REDIRECT_URL` is not in Valid redirect URIs | Make both exactly the same, scheme and port included |
| Sign-out stops at Keycloak with "Invalid redirect uri" | Valid post logout redirect URIs lacks `https://inbox.example/` | Add it |
| "this stack does not allow your account"[^login] | The role is not in the ID token | Check with **Evaluate** (above) |
| "The sign-in provider cannot be reached" | The broker cannot reach the issuer URL | Check DNS, the CA and `KC_HOSTNAME` from inside the `session-broker` container |
| "could not complete the sign-in" | Wrong client secret | Copy it again from **Credentials** |

# How do I try this without a real Keycloak?

`scripts/keycloak/` imports exactly this setup into a throwaway Keycloak, with test users for
each case; see [Sign in with OIDC](sign-in-with-oidc.md#how-do-i-try-it-against-a-local-keycloak).

[^oidc]: `broker/oidc.go`: which claims count (`resource_access.<client ID>.roles`, `realm_access.roles`, `groups` without a leading `/`, verified `email`), the `/api/oidc/callback` path, the session hours and the refusal log line.
[^discover]: `broker/oidcdiscover.go`: the import of the discovery document keeps only the issuer; client ID and secret are typed in.
[^login]: `broker/webui/src/pages/Login.jsx`: the messages for a refused, unreachable or failed sign-in.
[^realm]: `scripts/keycloak/marathon-realm.json`: the client, role, group and mappers of this guide as an import.
