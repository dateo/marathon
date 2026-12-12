---
type: Howto
title: "How do I run a test broker?"
description: "Run a second session-broker on local ports with test tokens, feed it hook events and relay reports by hand, and look at the web UI on phone and desktop widths without touching the real stack."
tags: [developer, testing, session-broker, web-ui]
aliases: [local broker, dev server]
status: stable
generated: {by: claude-code/opus-5-5, at: "2026-12-11T18:10:00Z"}
sources:
  - {id: main, resource: ../../broker/main.go, title: "The broker's settings, listeners and hook routes"}
  - {id: vite, resource: ../../broker/webui/vite.config.js, title: "The web UI's dev server proxy and build"}
  - {id: makefile, resource: ../../Makefile, title: "make web"}
  - {id: keycloak, resource: ../../scripts/keycloak/, title: "Throwaway Keycloak and its test broker"}
  - {id: demo, resource: ../../scripts/demo/, title: "Test broker with demo data and the screenshots"}
  - {id: activity, resource: ../../broker/activity.go, title: "Activity reports and when an agent counts as disconnected"}
---

# How do I run a test broker?

Build the broker and start it on free local ports with test tokens. It needs no Docker and no
agents: you play the hooks and the relay with `curl`.

# Steps

1. Build the web UI and the broker (the binary embeds `broker/web/`):[^makefile]

   ```bash
   make web
   cd broker && go build -o /tmp/test-broker .
   ```

2. Start it on other ports than the real stack, with test tokens:[^main]

   ```bash
   BROKER_HOOK_SECRET=hooktest BROKER_UI_TOKEN=uitest-0123456789abcdef \
   BROKER_HOOK_ADDR=127.0.0.1:18790 BROKER_UI_ADDR=127.0.0.1:18791 /tmp/test-broker
   ```

3. Open `http://127.0.0.1:18791/#token=uitest-0123456789abcdef` to sign in.

# How do I try the OIDC sign-in?

`scripts/keycloak/compose.yaml` starts a throwaway Keycloak on `127.0.0.1:18180` with test users,
and `scripts/keycloak/test-broker.sh` starts a test broker on the ports above that signs in
through it.[^keycloak] [Sign in with OIDC](../how-to/sign-in-with-oidc.md) lists the users and what each
should see.

# How do I fill it with demo data?

`scripts/demo/start.sh` builds and starts a test broker on these ports and runs `demo.py`, which
plays four agents and a local-model agent, their hooks and relays, the stack MCP server and the
host worker with a fictional shop project, and answers as phei and as the vLLM server on
`127.0.0.1:18792`, so every page has content. `scripts/demo/shots.mjs` then retakes the
screenshots in `docs/images/`; see `scripts/demo/README.md`.[^demo]

# How do I create inbox items by hand?

Each agent has its own token, made from `BROKER_HOOK_SECRET` (`broker/hookauth.go`). Make
claude-3's, then send hook payloads to `/hook` as the agent's hook would:

```bash
T="claude-3.$(printf 'marathon-hook:claude-3' | openssl dgst -sha256 -hmac hooktest -r | cut -d' ' -f1)"
H=(-H "Authorization: Bearer $T" -H "Content-Type: application/json" -H "X-Agent: claude-3" -H "X-Tmux-Pane: %4")

# a finished turn with open points
curl -s "${H[@]}" http://127.0.0.1:18790/hook -d '{
  "hook_event_name": "Stop", "session_id": "7a1b0c11-0000-4000-8000-000000000031", "cwd": "/home/dev/src/demo",
  "last_assistant_message": "Done.\n\nStill open:\n- Keep both targets? [both | web only]\n- Which port should the API use?"}'

# a permission prompt (blocks until answered; run it in the background)
curl -s "${H[@]}" http://127.0.0.1:18790/hook -d '{
  "hook_event_name": "PermissionRequest", "session_id": "7a1b0c11-0000-4000-8000-000000000032",
  "tool_name": "Bash", "tool_input": {"command": "make migrate", "description": "Run the migration"}}' &
```

# How do I play the relay?

Post an activity report every few seconds, so the Agents and Sessions pages have sessions, and
answer deliveries from `/relay/next`:

```bash
curl -s -H "Authorization: Bearer $T" -H "Content-Type: application/json" \
  http://127.0.0.1:18790/relay/activity -d '{"agent": "claude-3", "features": ["interrupt"],
  "sessions": [{"sessionId": "9d2b0c11-0000-4000-8000-000000000041", "pid": 77, "pane": "%4",
  "proc": "77:1234", "cwd": "/home/dev/src/demo", "title": "Demo", "status": "busy",
  "tool": {"name": "Bash", "detail": "Run the tests"}}]}'

# take one delivery and report it done
d=$(curl -s -H "Authorization: Bearer $T" "http://127.0.0.1:18790/relay/next?alive=77:1234")
echo "$d"
curl -s -H "Authorization: Bearer $T" -H "Content-Type: application/json" \
  http://127.0.0.1:18790/relay/done -d "{\"id\": $(echo "$d" | jq .id), \"ok\": true}"
```

A report replaces the agent's previous one; a session missing from the next report is gone.
Without a fresh report the agent counts as disconnected after a minute.[^activity]

# How do I work on the web UI with hot reload?

`cd broker/webui && npm run dev` starts Vite; it proxies `/api` to `127.0.0.1:8791`.[^vite] Point it at
the test broker by changing the proxy target locally, or run the test broker's UI listener on
`127.0.0.1:8791` while the real stack's broker is published elsewhere.

# How do I check a page at phone width?

Use a browser's device mode (or Playwright) at 390 × 844 with touch, and check that the page has
no sideways scroll, inputs use at least 16-pixel text, and tap targets are large enough.

# Limitations

- Terminals and container operations need a host worker; the test broker has none unless you run
  `stackctl serve` against it.
- Never use the real `BROKER_TOKEN`, `BROKER_HOOK_SECRET` or `MCP_GATEWAY_KEY` for tests.

[^main]: `broker/main.go`: the broker's settings (`BROKER_HOOK_SECRET`, `BROKER_UI_TOKEN`, `BROKER_HOOK_ADDR`, `BROKER_UI_ADDR`), its listeners and the `/hook` and `/relay/*` routes.
[^vite]: `broker/webui/vite.config.js`: the web UI's dev server, its `/api` proxy, and the build.
[^makefile]: `Makefile`: `make web`.
[^keycloak]: `scripts/keycloak/`: `compose.yaml` (Keycloak on `127.0.0.1:18180`) and `test-broker.sh`.
[^demo]: `scripts/demo/`: `start.sh`, `demo.py`, `shots.mjs` and `README.md`.
[^activity]: `broker/activity.go`: an agent counts as connected while its last report is younger than a minute.
