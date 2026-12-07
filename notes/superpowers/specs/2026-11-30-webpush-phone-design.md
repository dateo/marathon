# Web Push to the phone from the stack's web UI

Date: 2026-11-30 · Size: a project · Approach chosen: A (the broker sends Web Push itself)

## Intent

The user wants their phone to tell them when something in the stack waits for
them, and to answer right on the notification when the phone allows it; where
it doesn't, the notification just says a question is open and a tap opens it.
They turn it on in marathon's own web UI (the broker), not in phei's inbox.

## Goals

- **One switch in the web UI**: a "Notifications on this device" card (Inbox
  page; see "Left to the builder") with Turn on, Send a test, the list of this
  user's devices, and Remove per device.
- **Every new inbox item that waits for the user** reaches every registered
  browser: phei questions (`ask`), `AskUserQuestion` (`question`), permission
  prompts (`permission`), finished turns **with open points** (`idle` with
  `OpenItems`), interrupted sessions, startup dialogs. Filter: `pusher.wants`
  plus "an `idle` item only with open points" (my call: the phone should not
  buzz at the end of every turn; APNs keeps its own rule).
- **Answer from the notification where the platform allows actions** (Android
  Chrome/Edge show up to two buttons; iOS Safari shows none):
  - permission → **Allow** / **Deny**
  - question or ask with yes/no, or exactly two options → one button each
  - anything else → no buttons
- **A tap** opens the item in the stack UI (the inbox entry for it).
- **A settled item is handled on tap, not by a follow-up push** (my call):
  Chrome must show a notification for every push and Safari revokes
  subscriptions that push silently, so the broker sends no "settled" push. A
  notification for an item already answered stays until touched; a tap opens
  the item (the inbox shows it as settled), a button gets 409 and the service
  worker replaces the notification with "Already answered".

## Non-goals

- phei's own `webpush` driver stays as it is (desktop on localhost); nothing
  is routed through phei.
- The native iOS app's APNs path (Noah's `broker/push.go`) is unchanged and
  keeps working alongside.
- No free-text answers from the notification (no inline reply).

## Anti-goals

- No weaker CSP: no `'unsafe-inline'` scripts or styles on the app page.
- No answering without proof: a notification button may act only through a
  signed, single-use, expiring token bound to one item and one choice.
- No secrets on a lock screen: notification text is the item's summary
  (`pushPayload` title/body, already trimmed); no command lines, file
  contents or tool input details.

## Constraints

- **HTTPS is a prerequisite.** Browsers allow service workers and push only on
  https (or localhost). The phone reaches the broker over the VPN at
  `http://192.0.2.4:8791` today. Part 0 below puts TLS in front of it.
- **iPhone**: Web Push only for a site added to the Home Screen (iOS 16.4+),
  which needs a web app manifest; no action buttons there.
- **Push services** must be reachable from the broker container over https
  (`fcm.googleapis.com`, `*.push.apple.com` / `web.push.apple.com`,
  `updates.push.services.mozilla.com`, `*.notify.windows.com`).
- **marathon is public-bound**: no internal hosts, IPs or names in code,
  defaults, docs or commit messages; site values go in `.env` /
  `compose.override.yaml`. No co-author trailer in commits.
- Encryption (RFC 8291, aes128gcm) and VAPID (RFC 8292) are written in Go in
  the broker, modelled on phei's `drivers/webpush`; the VAPID JWT (ES256) is
  signed by hand as `push.go` already does for APNs. No new third-party push
  library.

## Approaches considered

- **A. The broker sends Web Push (chosen).** Hooks in next to the APNs pusher,
  which already fires on every new inbox item; covers all item kinds; one
  address and one app on the phone; buttons answer through signed links to the
  broker. Cost: the most new code (service worker, encryption, VAPID, signed
  actions).
- B. The stack UI registers the phone with phei through the broker. Less code,
  but only phei's events (no permission prompts, finished turns), and phei's
  answer links need their own HTTPS address on the phone.
- C. Put phei's inbox on HTTPS and use it on the phone. No stack code, but a
  second app and only phei's events.

## Design

### Part 0: HTTPS for the web UI

**The user's choice: a public DNS name and a Let's Encrypt certificate.** A
name in a domain the user controls (e.g. `marathon.<their domain>`) has an A
record pointing at the host's VPN address; because the host is reachable only
over the VPN, the certificate comes through the **DNS-01** challenge. A small
**Caddy** container (built with the DNS provider's module) terminates TLS on
the VPN interface and proxies to the broker's UI listener; nothing needs to be
installed on the phone.

- Shipped generically: a commented `caddy` service and Caddyfile template in
  `compose.override.example.yaml` plus a how-to
  (`docs/how-to/use-https-for-the-phone.md`); `compose.yaml` stays generic
  (my call). Site values in `.env`: `BROKER_PUBLIC_URL`
  (`https://marathon.<domain>`), the DNS provider token (e.g.
  `CADDY_DNS_TOKEN`), the ACME e-mail. stackctl's Setup tab is not extended
  for now (my call).
- **Network gate behind the proxy** (my call): new `BROKER_TRUSTED_PROXIES`
  (addresses/CIDRs). Only for requests from those addresses does
  `access.go` take the client address from `X-Forwarded-For` (rightmost
  untrusted hop); `BROKER_ALLOW` then keeps applying to the phone itself,
  including for the session-less `POST /api/webpush/act`. Caddy passes the
  Host header through (`sameOrigin`), and the sign-in cookie gets `Secure`
  when `X-Forwarded-Proto: https` comes from a trusted proxy.
- `BROKER_PUBLIC_URL` is the https address the phone uses; links in
  notifications and the manifest's `start_url` derive from it.

### Part 1: Registration

- `GET /api/webpush` (authUI): the VAPID public key and this browser's state.
- `POST /api/webpush/subscriptions` (authUI): stores a browser's
  `PushSubscription` (endpoint, `p256dh`, `auth`) with a label (user agent
  summary) and the signed-in user; `DELETE /api/webpush/subscriptions/{id}`.
- `POST /api/webpush/test` (authUI): one test notification to this browser.
- Storage: next to the APNs devices in `BROKER_STATE_DIR` (own file,
  `webpush.json`, mode 0600). VAPID key pair made on first start in the same
  directory (`webpush-vapid.pem`, 0600); keep it, or every browser must turn
  on again.
- A subscription the push service answers 404/410 is dropped.

### Part 2: Sending

- `store.onAdd` today calls the APNs pusher; it fans out to both (APNs and
  Web Push), each with its own queue, never on the hook path.
- Payload (encrypted, ≤ 4 KB): `{tag: item id, title, body, url, actions:
  [{action, title, token}]}`; `url` = `BROKER_PUBLIC_URL` + the inbox route of
  the item; `title`/`body` from `pushPayload`.
- `urgency: high` for permission/question/ask, `normal` otherwise; TTL 24 h.
- No follow-up push when an item settles (see Goals).

### Part 3: Answering from the notification

- `POST /api/webpush/act` (no session; CSRF-exempt by design) with `{token}`.
  The token is an HMAC (key in the state dir) over item id, action name,
  choice and expiry (the item's deadline, else 24 h: permission items have none), single use (the
  broker remembers used tokens until expiry).
- The broker applies it exactly as `POST /api/action` would for that item and
  choice (permission allow/deny, question/ask answer), with "via push" in the
  log; a stale item (already settled) returns 409 and the service worker shows
  "Already answered".
- The service worker posts to it with `fetch` from `notificationclick`, then
  closes or replaces the notification; without network it opens the item.

### Part 4: The web UI

- `public/sw.js` (service worker, same origin, `script-src 'self'`): `push`
  shows/replaces notifications by tag; `notificationclick` posts the action
  token or opens `url` (focusing an open stack tab when there is one).
- `public/manifest.webmanifest` + `<link rel="manifest">`, icons from the
  marathon brand, `display: standalone`, so iPhone can add it to the Home
  Screen.
- The Notifications card: support check (service worker + PushManager + secure
  context), on iPhone outside the Home Screen app a hint to add it first,
  Turn on (permission prompt, subscribe with the VAPID key, register), Send a
  test, this user's devices with Remove.

## Left to the builder

- Where the card lives (Inbox page header vs. its own Settings section): the
  builder's call; Inbox keeps it next to what it notifies about.
- Notification icon/badge images (from `public/brand`).
- Exact wording of titles/bodies beyond reusing `pushPayload`.

- The DNS provider for the DNS-01 challenge (decides Caddy's module and the
  token variable): asked when the HTTPS part is built.
- The deep link is the existing route `#/inbox/r/<item id>`.
