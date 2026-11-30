---
type: Howto
title: "How do I use the web UI from my phone?"
description: "Publish the web UI on a VPN interface, allow your phone's address, sign in with the QR code, and find your way around the Agents, Sessions, Inbox, Usage and Containers pages."
tags: [howto, web-ui, phone, vpn, access]
aliases: [mobile, handy, wireguard, qr code]
status: stable
timestamp: "2026-11-30T12:00:00Z"
generated: {by: claude-code/opus-5-5, at: "2026-11-30T12:00:00Z"}
sources:
  - broker/access.go
  - broker/web.go
  - broker/oidc.go
  - tui/webpanel.go
  - tui/wizard.go
---

# How do I use the web UI from my phone?

Publish the broker on an interface your phone can reach (best a VPN such as WireGuard), add
the phone's address to the access list, then scan the QR code from stackctl (`W`) to sign in.

# Before you start

- The stack runs, and stackctl is built (`make tui-build`).
- Your phone reaches the Docker host over a network you trust, for example WireGuard on `wg0`.
- For Containers, Sessions operations and the terminal, a host worker must run, see
  [Run the host worker](run-the-host-worker.md).

# Steps

1. In stackctl, open **Setup**, step **Configuration**, "Web inbox access" (or the **Inbox**
   tab, `b`). Pick the interface, for example `wg0` with `10.8.0.2`. This sets `BROKER_BIND`.
2. In the same step, enter the addresses allowed to connect besides this machine, for example
   `10.8.0.11` for the phone, or a network like `10.8.0.0/24`. This sets `BROKER_ALLOW`.
3. stackctl restarts the broker with the new settings.
4. Press `W` in stackctl. It shows the address (`http://10.8.0.2:8791/`), a sign-in link
   (`c` copies it, `o` opens it here) and a QR code. Scan the QR code with the phone.
5. The link carries the token once (`#token=…`); the page exchanges it for a sign-in cookie that
   lasts 30 days, and removes the token from the address bar.

# Can I sign in without the token?

Yes, when the stack is set up for OIDC: the sign-in page then shows **Sign in with SSO**, and the
phone signs in through your provider (Keycloak, ...) with its own password and second factor
instead of the shared `BROKER_TOKEN`. Only the roles, groups and e-mail addresses you allow get in, and
the session lasts 12 hours by default. With `BROKER_OIDC_ONLY=true` the QR code and sign-in
link no longer sign in; open the address and choose **Sign in with SSO**. The redirect URL must
use the address the phone opens, for example `http://10.8.0.2:8791/api/oidc/callback`, and the
phone must reach the provider too. See [Sign in with OIDC](sign-in-with-oidc.md).

# How do I check it worked?

The phone shows the **Agents** page with every agent and its sessions. If it shows "This device may
not use the stack inbox" instead, the phone's address is not in `BROKER_ALLOW`.

# What is on the pages?

| Agents | Inbox | Conversation |
|---|---|---|
| ![Agents page on a phone](../images/phone-agents.png) | ![Open points as buttons](../images/phone-inbox.png) | ![Conversation with a table](../images/phone-chat.png) |

| Page | Shows | Does |
|---|---|---|
| **Agents** | Every Claude session as a bot that works, waits for you, idles or sleeps, with the current tool, runs from `notify_*` and the account per agent | Answer or continue a waiting session, **Stop** a working one, open the conversation or tmux, start a new session |
| **Sessions** | All sessions, running and ended, with tokens, context, search and filters | Resume, delete, open the conversation; a waiting session links to its request |
| **Inbox** | The same requests as stackctl's Inbox tab | Answer, see [Answer the inbox](answer-the-inbox.md) |
| **Conversation** | Your messages, Claude's answers (Markdown with tables, code highlighted in its language with a Copy button), its steps in words (a step's command and output as copyable code), and waiting requests | Write into the session; resumes an ended session with your message |
| **Terminal** | The agent's tmux in the browser, with a key bar for Esc, Tab, Ctrl, arrows and the tmux prefix | Detach ends only the view |
| **Usage** | Tokens per day, hour, agent, model and session, plan limits per account, and an API-price estimate | |
| **MCP** | The stack's MCP servers with their status in each agent, and servers agents added themselves | Add, edit, switch off, delete for all agents; check now; remove an agent's own server |
| **Containers** | State, image freshness, config sync and Claude Code version per service | Check, update, restart, logs, update all, apply configuration |

The pages are built for touch: inputs use 16-pixel text so the phone does not zoom, buttons are
large enough to tap, and wide tables scroll sideways instead of squeezing.

# What if it does not work?

| What you see | What it means | What to do |
|---|---|---|
| The page does not load at all | The broker listens on another interface, or a firewall blocks the port | Check `BROKER_BIND` and `BROKER_PORT`; from the phone, the address must be on its network |
| "This device may not use the stack inbox" (403) | The phone's address is not in `BROKER_ALLOW` | Add it in Setup, "Web inbox access" |
| Sign-in fails | Wrong or changed token | Scan the QR code again; a changed `BROKER_TOKEN` signs everyone out |
| **Sign in with SSO** comes back with an error | The provider refused, or your account is not allowed | The message says which; see [Sign in with OIDC](sign-in-with-oidc.md#troubleshooting) |
| Containers or Terminal say no host worker is connected | Neither stackctl nor `stackctl serve` runs | [Run the host worker](run-the-host-worker.md) |
| No **Stop** button on a working session | The agent's relay predates Stop | Rebuild the agent image once |

# Limitations

- The broker speaks plain HTTP. Keep it on loopback or a VPN; anyone with network access and the
  token can approve commands and open a shell in your agents.
