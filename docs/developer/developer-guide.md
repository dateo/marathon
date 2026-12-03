---
type: Howto
title: "Developer guide"
description: "How to build, test and change the stack's own code (session-broker, web UI, stackctl, agent scripts), how each change reaches a running stack, and what to check before calling it done."
tags: [developer, build, test, workflow]
aliases: [entwickler, contributing, development]
status: stable
timestamp: "2026-12-03T10:50:00Z"
generated: {by: claude-code/opus-5-5, at: "2026-11-28T15:00:00Z"}
sources:
  - Makefile
  - broker/Dockerfile
  - broker/webui/vite.config.js
  - broker/go.mod
  - tui/go.mod
  - tests/test_stack.py
---

# Developer guide

The stack's own code is four parts: the **session-broker** (Go, `broker/`), its **web UI**
(React, `broker/webui/`, built into `broker/web/` and embedded in the broker), **stackctl** (Go,
`tui/`) and the **agent scripts** (Python, shell and Node, `agents/`). `make test` runs all
automated tests.

# What do I need?

| Tool | Version | For |
|---|---|---|
| Go | 1.26 (`broker/go.mod`, `tui/go.mod`) | broker, stackctl |
| Node.js and npm | 22 | web UI build and tests |
| Python | 3 | agent hook and relay, `tests/`, scripts |
| Docker Engine, Compose v2 | | building and running the stack |

# How do I build each part?

| Part | Build | Output |
|---|---|---|
| Web UI | `make web` (`npm ci` and `npm run build` in `broker/webui`) | `broker/web/` (build output the broker embeds; not in Git) |
| Broker | `cd broker && go build ./...`; image: `docker compose build session-broker` | `local/session-broker` |
| stackctl | `make tui-build` | `bin/stackctl` |
| Agent image | `make build` or `docker compose build claude-1` | `local/claude-tmux` |

The broker image builds the web UI itself in a Node stage, so a web UI change needs only a broker
image rebuild. `make web` builds it locally for `go build`, `go test` and the test broker; `make test`
runs it when `broker/web/` is missing. `broker/web/` is build output and stays out of Git (CI fails
if it is committed).

# How do I run the tests?

```bash
make test                                  # broker, stackctl, web UI
python3 -m unittest discover -s tests -v   # compose and script checks
bash -n agents/*.sh scripts/*.sh           # shell syntax
```

| Suite | Covers |
|---|---|
| `broker/*_test.go` | Hooks, actions, relay queue, restore, interrupted items, chat, terminals, containers, access list, usage pricing, MCP tools and session revival, and every A2UI surface validated against the vendored A2UI v1.0 schemas (`broker/testdata/a2ui/v1_0`) |
| `tui/*_test.go` | `.env` editing and validation, access settings, inbox buttons |
| `broker/webui/src/**/*.test.jsx` (Vitest, jsdom) | The A2UI renderer and the Markdown renderer |
| `tests/test_stack.py` | Compose structure and scripts (needs PyYAML) |

`tests/test_stack.py` has one known failure, `test_agent_mounts`: it predates the current mount
layout in `compose.yaml`.

# How does a change reach the running stack?

| You changed | Do | Ends Claude sessions? |
|---|---|---|
| `broker/*.go` | `docker compose build session-broker && docker compose up -d --no-deps session-broker` | No |
| `broker/webui/src` | `make web`, then rebuild and restart the broker as above | No |
| `tui/` | `make tui-build`; restart stackctl, and `systemctl --user restart stackctl-serve` if used | No |
| `agents/inbox-relay.py`, `inbox-hook.py`, `managed-*`, `Dockerfile`, `bootstrap.mjs` | Rebuild the agent image and recreate the agents (`make build && make up`) | **Yes** |
| `compose.yaml`, `.env` | `./scripts/up.sh` | Only for changed containers |

Agent changes are the expensive kind: plan them so a rebuild is rare, and keep the broker
compatible with older relays (see the `features` list in
[the agent relay](../architecture/agent-relay.md)).

# How do I try a change without touching the real stack?

Run a second broker on other ports with test tokens and drive it with hand-made hook calls, see
[Run a test broker](test-broker.md). Use test tokens there, never the real `BROKER_TOKEN` or
`MCP_GATEWAY_KEY`.

# How do I set up the commit hooks?

Run `make hooks` once per clone (`git config core.hooksPath scripts/hooks`). The commit-msg
hook rejects messages with attribution trailers or generator notes (it does not mind the
product's name, which marathon's own changes need); the pre-commit hook rejects added lines
with the same. CI checks the messages of
every pull request the same way, so a commit the hooks would stop also fails there.

# What do I check before calling a change done?

1. `make test` passes; new behavior has a test (Go for the broker and stackctl, Vitest for the
   renderers).
2. A UI change is looked at in a browser at phone width (390 px, touch) and at desktop width,
   against a test broker.
3. New or changed A2UI surfaces pass the schema test (`TestSurfacesConformToA2UI`); add a sample
   to `sampleItems` in `broker/a2ui_test.go`.
4. Dependencies are pinned to exact versions that are at least two weeks old.
5. The docs in `docs/` describe the new behavior; add an entry to `docs/log.md`.

See [Conventions](conventions.md) and [Repository layout](repository-layout.md).

# Citations

1. `Makefile`: `make web`, `make test` and `make hooks`.
2. `broker/Dockerfile`: the broker image, which builds the web UI.
3. `broker/webui/vite.config.js`: the web UI build into `broker/web/`.
4. `broker/go.mod` and `tui/go.mod`: the Go modules.
5. `tests/test_stack.py`: the stack tests.
