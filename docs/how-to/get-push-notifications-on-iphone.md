---
type: Howto
title: "How do I get push notifications on my iPhone?"
description: "Let the session-broker send a push notification to the marathon iOS app whenever a new item enters the inbox: the APNs key from the Apple Developer account, key ID, team ID and bundle ID, the BROKER_APNS_* settings, mounting the .p8 key read-only, checking with /api/push/test, troubleshooting and limitations."
tags: [howto, ios, push, apns, session-broker, inbox]
aliases: [apns, push notifications, iphone app]
status: stable
generated: {by: claude-code/opus-5-5, at: "2026-12-04T08:00:00Z"}
sources:
  - {id: push, resource: ../../broker/push.go, title: "Key loading, provider token, payload, sending, device file and endpoints"}
  - {id: inbox, resource: ../../broker/inbox.go, title: "Store.Add tells the pusher about new items"}
  - {id: restore, resource: ../../broker/restore.go, title: "Restored turns are added quietly"}
  - {id: main, resource: ../../broker/main.go, title: "The pusher's start and BROKER_STATE_DIR"}
  - {id: dockerfile, resource: ../../broker/Dockerfile, title: "The broker runs as distroless nonroot (uid 65532)"}
  - {id: compose, resource: ../../compose.yaml, title: "The BROKER_APNS_* settings and the broker_state volume"}
  - {id: override-example, resource: ../../compose.override.example.yaml, title: "Mounting the .p8 key read-only"}
  - {id: env-example, resource: ../../.env.example, title: "The BROKER_APNS_* keys in .env"}
---

# How do I get push notifications on my iPhone?

Create an APNs key in your Apple Developer account, mount the `.p8` file read-only into the
session-broker, set four `BROKER_APNS_*` values in `.env` and restart the broker. The marathon
iOS app registers its device token with the broker; from then on every new inbox item (a
permission prompt, a question, a finished turn, …) arrives on the phone as a notification.[^push]

```mermaid
sequenceDiagram
  participant A as iOS app
  participant B as session-broker
  participant P as Apple Push Notification service
  A->>B: POST /api/push/register (device token, environment, bundle ID)
  Note over B: a hook adds a new inbox item
  B->>B: queue the item (the hook does not wait)
  B->>P: HTTP/2 POST /3/device/TOKEN with an ES256 provider token
  P-->>A: notification "claude-2 · Permission"
```

# What do I need?

- A paid **Apple Developer Program** membership (the account that signs the iOS app).
- The app's **bundle ID**, for example `net.example.marathon`. The app sends it when it
  registers; `BROKER_APNS_TOPIC` is the fallback.
- **Outbound internet from the broker** to `api.push.apple.com` and
  `api.sandbox.push.apple.com` on port 443.
- The app must reach the broker's UI listener: the same address, `BROKER_ALLOW` entry and
  `BROKER_TOKEN` as the web UI on your phone, see
  [Use the web UI from your phone](use-the-web-ui-from-your-phone.md).

# Steps

1. **Create the key.** In the Apple Developer account, open **Certificates, Identifiers &
   Profiles**, then **Keys**, press **+**, give it a name, tick **Apple Push Notifications
   service (APNs)** and choose the environment **Sandbox & Production**. Press **Continue**,
   **Register**, then **Download**. You get `AuthKey_<KEY ID>.p8` once only: keep it safe.

2. **Note the IDs.** The **Key ID** is shown with the key (ten characters, also in the file
   name). The **Team ID** is under **Membership details**. The bundle ID is under
   **Identifiers**; that App ID needs the **Push Notifications** capability.

3. **Put the key on the host** where only you can read it, and let the broker read it: the
   broker runs as user `65532` (distroless `nonroot`).[^dockerfile]

   ```bash
   install -d -m 0700 ~/.config/marathon
   mv ~/Downloads/AuthKey_ABC123DEFG.p8 ~/.config/marathon/
   sudo chown 65532 ~/.config/marathon/AuthKey_ABC123DEFG.p8
   chmod 0400 ~/.config/marathon/AuthKey_ABC123DEFG.p8
   ```

   The bind mount needs the folder to be passable for the Docker daemon (root), which it is.

4. **Mount it read-only** in `compose.override.yaml` (copy `compose.override.example.yaml`
   if you have none; it is not in Git):[^override-example]

   ```yaml
   services:
     session-broker:
       volumes:
         - type: bind
           source: ${HOME}/.config/marathon/AuthKey_ABC123DEFG.p8
           target: /run/secrets/apns.p8
           read_only: true
           bind:
             create_host_path: false
   ```

5. **Set the values** in `.env`:[^env-example]

   ```bash
   BROKER_APNS_KEY_FILE=/run/secrets/apns.p8
   BROKER_APNS_KEY_ID=ABC123DEFG
   BROKER_APNS_TEAM_ID=TEAM123456
   BROKER_APNS_TOPIC=net.example.marathon
   ```

6. **Restart the broker**: `docker compose up -d session-broker`. Its log says
   `push: APNs on (key ABC123DEFG, team TEAM123456, N devices)`.

7. **Open the iOS app**, sign in to the stack and allow notifications. It registers itself.

# Which settings are there?

| Variable | Meaning |
|---|---|
| `BROKER_APNS_KEY_FILE` | Path of the `.p8` key inside the broker container. |
| `BROKER_APNS_KEY_ID` | The key's ID (ten characters). |
| `BROKER_APNS_TEAM_ID` | Your Apple Developer team ID; the provider token's issuer. |
| `BROKER_APNS_TOPIC` | Default `apns-topic`: the app's bundle ID, used for devices that registered without one. |
| `BROKER_STATE_DIR` | Set by `compose.yaml` to `/var/lib/session-broker` (volume `broker_state`): registered devices are kept there in `push-devices.json` and survive restarts.[^compose] Empty (a test broker): devices are kept in memory only.[^main] |

Key file, key ID and team ID all empty: push is off. The app can still register and the status shows
its device, but nothing is sent.

# How do I check that it works?

Ask the broker for its status, then send a test notification to every registered device:

```bash
curl -s -H "Authorization: Bearer $BROKER_TOKEN" http://127.0.0.1:8791/api/push/status | jq
curl -s -X POST -H "Authorization: Bearer $BROKER_TOKEN" http://127.0.0.1:8791/api/push/test | jq
```

`enabled: true` means the key is loaded. Each test result has APNs' HTTP status and reason;
`ok: true` with status 200 means Apple accepted it. To test one device, send
`{"token": "<device token>"}`. The endpoints are listed in the
[broker API](../developer/broker-api.md#which-endpoints-serve-the-ios-app).

# When is a notification sent?

The same events reach browsers that turned on **Settings** › **Notifications on this device**
(Web Push, no Apple key needed: see
[Use the web UI from your phone](use-the-web-ui-from-your-phone.md#how-do-i-get-notifications-on-this-device)).

| Event | Push? |
|---|---|
| A new permission prompt, question, `ask_user` question or finished turn | yes[^inbox] |
| A finished turn while background commands still run (shown as **Background**) | no: the agent goes on by itself |
| A finished turn restored from the transcript after a broker restart | no: it was pushed when the turn ended[^restore] |
| Interrupted sessions, startup questions and phei's questions in the first 90 seconds after the broker starts | no: the relays and phei report them again after every restart |
| An item changes (sending, failed) or is answered, dismissed or removed | no |

The notification's title is `<agent> · <kind>` (Permission, Question, Turn finished,
Interrupted, Startup question), its body the item's summary (up to 180 characters). The
notifications of one agent are grouped (`thread-id`), and a newer notification for the same
item replaces the older one (`apns-collapse-id`). APNs keeps an undelivered notification for an
hour.

# Troubleshooting

| Symptom | Cause | Fix |
|---|---|---|
| Status `enabled: false` with `error: cannot read the APNs key` | File not mounted, wrong path, or not readable for uid 65532 | Check the mount in `compose.override.yaml`, `BROKER_APNS_KEY_FILE`, and `chown 65532` on the host file |
| `error: set BROKER_APNS_KEY_FILE, … together` | One of the three values is empty | Set the key file, key ID and team ID |
| `error: … not a PEM .p8 file` or `not a P-256 EC key` | Not the file Apple gave you | Download a new key (Apple shows it once) |
| Test result `403 InvalidProviderToken` | Key ID or team ID do not belong to this key | Compare them in the Apple Developer account |
| `400 BadDeviceToken` (device removed) | A development build registered as `production`, or the other way round | Reinstall or reopen the app so it registers again with the right environment |
| `400 DeviceTokenNotForTopic` (device removed) | The topic is not the app's bundle ID | Fix `BROKER_APNS_TOPIC` or the app's bundle ID |
| `410 Unregistered` (device removed) | The app was deleted or notifications switched off | Reinstall or allow notifications; the app registers again |
| `400 TopicDisallowed` | The App ID lacks the Push Notifications capability | Enable it under **Identifiers** |
| Reason `… dial tcp …` or a timeout | The broker cannot reach Apple | Allow outbound HTTPS to `api.push.apple.com` and `api.sandbox.push.apple.com`; check a proxy |
| The app cannot register (`401` or the not-allowed page) | Wrong token, or the phone's address is not in `BROKER_ALLOW` | As for the web UI: [Use the web UI from your phone](use-the-web-ui-from-your-phone.md) |
| Devices gone after a restart | `BROKER_STATE_DIR` empty or its volume missing | Use the `compose.yaml` of this version (`broker_state` volume) |

The broker log has a `push:` line for every registration, removal and failed send.

# Limitations

- The broker needs outbound internet to Apple; a stack without internet access gets no push.
- Notifications carry the agent name and the item summary (a command description, a question,
  the first open point) through Apple's servers. Do not use it where that text must not leave
  your network.
- A push waits 5 seconds and goes out only if the item is still open then: what is settled
  meanwhile (answered in the terminal or by another agent, a turn a goal continues at once)
  sends none. A phei question its team leader answers first shows in the inbox without a push,
  and pushes when phei hands it on to you.
- An item that leaves the inbox after its push (answered anywhere, or by nobody) gets a silent
  push within about 5 seconds, and the app removes its notification. iOS may hold silent pushes
  back (Low Power Mode, an app closed from the app switcher); the app then removes them the next
  time it loads the inbox.
- Sends are queued (64 items) and run one after another with a 15-second timeout each; when
  Apple is unreachable for long, items beyond the queue send no push (the log says so).

[^push]: `broker/push.go`: key loading, provider token, payload, which items are pushed, sending, the device file, the queue, timeouts and the endpoints.
[^inbox]: `broker/inbox.go`: `Store.Add` reports new items to the pusher, except quiet ones.
[^restore]: `broker/restore.go`: restored turns are added quietly.
[^main]: `broker/main.go`: the pusher's start, and push devices kept in `BROKER_STATE_DIR`.
[^dockerfile]: `broker/Dockerfile`: the distroless `nonroot` image, uid 65532.
[^compose]: `compose.yaml`: the `BROKER_APNS_*` settings, `BROKER_STATE_DIR` and the `broker_state` volume.
[^override-example]: `compose.override.example.yaml`: the read-only mount of the key.
[^env-example]: `.env.example`: the `BROKER_APNS_*` keys.
