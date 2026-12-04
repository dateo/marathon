---
type: Howto
title: "How do I choose how phei reaches me?"
description: "See which channels phei runs on the Channels page, add Matrix, Rocket.Chat, mail, Teams and Outlook, Slack, Signal or WhatsApp in phei/channels.yaml and phei/phei.env, apply the change, and set PHEI_PUBLIC_URL so answer links work in a browser."
tags: [howto, phei, channels, matrix, mail, web-ui]
aliases: [channel, phei channels, channels.yaml, PHEI_PUBLIC_URL]
status: stable
generated: {by: claude-code/opus-5-5, at: "2026-12-03T12:40:00Z"}
sources:
  - {id: channels-page, resource: ../../broker/webui/src/pages/Channels.jsx, title: "The Channels page"}
  - {id: channels-lib, resource: ../../broker/webui/src/lib/channels.js, title: "Snippets, secrets, internal and external channels, the apply command"}
  - {id: phei-go, resource: ../../broker/phei.go, title: "handlePheiChannels and the broker's phei errors"}
  - {id: phei-config, resource: ../../scripts/phei-config.py, title: "channels_blocks and public_url"}
  - {id: compose, resource: ../../compose.yaml, title: "phei's env_file phei/phei.env, no published port"}
  - {id: env-example, resource: ../../.env.example, title: "PHEI_PUBLIC_URL and phei's settings"}
  - {id: gitignore, resource: ../../.gitignore, title: "phei's local files stay out of Git"}
---

# How do I choose how phei reaches me?

phei sends the agents' questions and notices over channels: its own inbox, and chat or mail
services you add. The **Channels** page in the web UI shows which channels run and how to add
the others.[^channels-page] You add a channel in two files in the stack directory, `phei/channels.yaml` and
`phei/phei.env`, and recreate phei.

![The Channels page: phei's inbox and Matrix running, and the channels that can be added](../images/channels.png)

The page only reads: nothing on it changes phei.[^phei-go] It needs phei and its token for the broker,
see [How do agents work in teams?](work-in-teams.md#which-settings-does-this-need).

# What does the Channels page show?

- **Running now:** every channel phei runs, with what it can do (buttons, free text, forms,
  threads, edits in place, answers back, secure) and where it lives:
  - **internal**: phei's inbox and log, Matrix, Rocket.Chat and mail, on servers you run;
  - **external cloud**: Teams and Outlook, Slack, Signal and WhatsApp;
  - **unknown**: a channel the page does not know yet.
- The question mode phei uses, in the page's subtitle.
- **Add a channel:** for each channel that does not run, a ready snippet for
  `phei/channels.yaml`, the secrets it needs in `phei/phei.env`, and a link to phei's guide for
  it. The page also says that external clouds are never used for local agents.[^channels-lib]

**Refresh** asks phei again.

# How do I add a channel?

1. Open the channel under **Add a channel** and copy its snippet into `phei/channels.yaml`. A
   snippet has up to three sections: `drivers:` (the channel's settings), `addresses:` (where it
   reaches you) and `routes:` (which channels get which events, in order).
2. Put the secrets it lists in `phei/phei.env`, one `NAME=value` per line. phei reads them by
   the `*_env` names in the snippet; no other container gets them.[^compose]
3. Apply:

   ```bash
   ./scripts/phei-config.py && docker compose up -d --force-recreate phei
   ```

   `scripts/phei-config.py` merges `phei/channels.yaml` into `phei/phei.yaml`. phei reads its
   config only when it starts, and Compose does not notice a changed config file, hence the
   recreate.

A Matrix channel, for example:

```yaml
drivers:
  matrix:
    homeserver: https://matrix.example.org
    user_id: "@phei:example.org"
    access_token_env: PHEI_MATRIX_TOKEN
addresses:
  matrix: "@you:example.org"
routes:
  - driver: inbox
  - driver: matrix
```

with `PHEI_MATRIX_TOKEN=…` in `phei/phei.env`. `phei/channels.yaml`, `phei/phei.env` and the
generated `phei/phei.yaml` stay out of Git.[^gitignore]

The details of each channel (the bot account, app registration or webhook it needs) are in
phei's own guides, [github.com/dateo/phei/docs](https://github.com/dateo/phei/tree/main/docs).

# Which rules does phei/channels.yaml follow?

`scripts/phei-config.py` copies the file as text, without a YAML parser:[^phei-config]

- Each section starts with a bare line of its own: `drivers:`, `addresses:` or `routes:`, each at
  most once. Everything below it is indented.
- Anything else at the left margin stops the script before it writes, with the file and line, so
  a channel is never dropped or misplaced.
- `addresses` and `routes` go under your user in `phei/phei.yaml`, `drivers` at the top. Without
  `routes`, phei uses only its inbox.

# What is PHEI_PUBLIC_URL for?

phei puts its own address into answer links, and Web Push needs it too. `PHEI_PUBLIC_URL` in
`.env` sets that address (`public_url` in `phei/phei.yaml`).[^env-example] Empty, it is `http://phei:7777`,
which works only inside the stack.

To open answer links in a browser, set it to an address the browser reaches, and for Web Push
one with `https` (or `localhost`). The stack does not publish phei's port, so make phei reachable
at that address yourself, for example behind your reverse proxy. Teams and Outlook, and WhatsApp,
also need it reachable by Microsoft or Meta. After a change, run `./scripts/phei-config.py` and
recreate phei.

# What if it does not work?

| What you see | What it means | What to do |
|---|---|---|
| "phei is not configured for the broker (PHEI_URL, PHEI_TOKEN)" | The broker has no phei token | Run `./scripts/phei-config.py`, then `make up` |
| "phei: it does not accept the broker's token; …" | phei and the broker hold different tokens | Run `./scripts/phei-config.py` and recreate phei and the broker |
| `phei/channels.yaml:3: "…" cannot be merged: …` | A line at the left margin is not one of the three sections | Indent it below its section |
| `"routes:" appears twice; …` | A section is there twice | Put all its entries in one section |
| The new channel is not under **Running now** | phei still runs the old config, or a secret is missing | Recreate phei and read `docker compose logs phei` |

[^channels-page]: `broker/webui/src/pages/Channels.jsx`: the Channels page.
[^channels-lib]: `broker/webui/src/lib/channels.js`: the snippets, secrets, internal and external channels, and the apply command.
[^phei-go]: `broker/phei.go`: `handlePheiChannels` reads phei's `/api/drivers` and `/api/me`; the errors when phei is not configured or refuses the token.
[^phei-config]: `scripts/phei-config.py`: `channels_blocks` and `public_url`.
[^compose]: `compose.yaml`: phei's `env_file` `phei/phei.env`; phei publishes no port.
[^env-example]: `.env.example`: phei's settings and the tokens `scripts/phei-config.py` adds.
[^gitignore]: `.gitignore`: `phei/phei.yaml`, `phei/channels.yaml` and `phei/phei.env`.
