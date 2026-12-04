# Demo data and screenshots

These scripts reproduce the web UI screenshots in `docs/images/`. They run a test broker on
local ports with test tokens and fill it with made-up data: a shop project (`shop-web`,
`shop-api`, `shop-infra`) worked on by alice@example.org and bob@example.org. They need no
Docker and do not touch a running stack.

| File | What it does |
|---|---|
| `start.sh` | Builds the session-broker into a temporary folder, starts it on `127.0.0.1:18790` (hooks and relay) and `127.0.0.1:18791` (web UI) with the test tokens, points its phei and vLLM settings at `127.0.0.1:18792`, and runs `demo.py`. Ctrl-C stops both. |
| `demo.py` | Plays four agents (`claude-1` to `claude-4`) and one local-model agent (`claude-local-1`), their hooks and relays, the stack MCP server and the host worker, so every page has content: sessions that work, wait or sleep with their current step, inbox requests of every kind, usage, containers, MCP status, conversations, and claude.ai artifacts of both accounts for the Artifacts page (current, outdated and link only). Its relays answer a chat file upload with the path a real relay would use, without saving anything. On `127.0.0.1:18792` it also answers as phei (two teams, two channels) and as the vLLM model server (two models), for the Teams, Channels and Containers pages. It keeps reporting until it is stopped. Python 3, standard library only. |
| `shots.mjs` | Signs in with Chrome through Playwright and writes the screenshots: desktop at 1440 × 900 (light), phone at 390 × 844 with touch at 2x (light, and the two chat shots dark). |

## Take the screenshots

You need Go, Python 3, Node.js and Google Chrome. The broker embeds `broker/web/`, so run
`make web` first if the web UI changed.

```bash
# once: playwright-core, outside the repository
npm install --no-save --prefix /tmp/shots playwright-core@1.49.1

# terminal 1: test broker with demo data
scripts/demo/start.sh

# terminal 2: after about a minute, so waiting times look real
NODE_PATH=/tmp/shots/node_modules node scripts/demo/shots.mjs
```

Look at the result in your own browser at
`http://127.0.0.1:18791/#token=uitest-0123456789abcdef`. Set `OUT=/some/folder` to write the
screenshots elsewhere.
