---
type: Howto
title: "Developer guide"
description: "How to build, test and change the stack's own code (session-broker, web UI, stackctl, agent scripts), how each change reaches a running stack, and what to check before calling it done."
tags: [developer, build, test, workflow]
aliases: [entwickler, contributing, development]
status: stable
generated: {by: claude-code/opus-5-5, at: "2026-12-04T08:00:00Z"}
sources:
  - {id: makefile, resource: ../../Makefile, title: "make web, make test, make tui-build and make hooks"}
  - {id: broker-dockerfile, resource: ../../broker/Dockerfile, title: "The broker image, which builds the web UI in a Node stage"}
  - {id: vite, resource: ../../broker/webui/vite.config.js, title: "The web UI build into broker/web/"}
  - {id: broker-go-mod, resource: ../../broker/go.mod, title: "The broker's Go module and version"}
  - {id: tui-go-mod, resource: ../../tui/go.mod, title: "stackctl's Go module and version"}
  - {id: tests, resource: ../../tests/, title: "The Python tests: compose, scripts, hooks, relay, docs"}
  - {id: test-requirements, resource: ../../tests/requirements.txt, title: "PyYAML, the Python tests' only dependency"}
  - {id: ci, resource: ../../.github/workflows/ci.yml, title: "CI: commit messages, build output, tests"}
  - {id: hooks, resource: ../../scripts/hooks/, title: "The commit-msg and pre-commit hooks"}
  - {id: a2ui-test, resource: ../../broker/a2ui_test.go, title: "sampleItems and TestSurfacesConformToA2UI"}
---

# Developer guide

The stack's own code is four parts: the **session-broker** (Go, `broker/`), its **web UI**
(React, `broker/webui/`, built into `broker/web/` and embedded in the broker), **stackctl** (Go,
`tui/`) and the **agent scripts** (Python, shell and Node, `agents/`). `make test` runs all
automated tests.[^makefile]

# What do I need?

| Tool | Version | For |
|---|---|---|
| Go | 1.27.4 (`broker/go.mod`, `tui/go.mod`)[^broker-go-mod][^tui-go-mod] | broker, stackctl, docker-gate |
| Node.js and npm | 22 | web UI build and tests |
| Python | 3 | agent hook and relay, `tests/`, scripts |
| Docker Engine, Compose v2 | | building and running the stack |

# How do I build each part?

| Part | Build | Output |
|---|---|---|
| Web UI | `make web` (`npm ci` and `npm run build` in `broker/webui`) | `broker/web/` (build output the broker embeds; not in Git)[^vite] |
| Broker | `cd broker && go build ./...`; image: `docker compose build session-broker` | `local/session-broker` |
| stackctl | `make tui-build` | `bin/stackctl` |
| Agent image | `make build` or `docker compose build claude-1` | `local/claude-tmux` |

The broker image builds the web UI itself in a Node stage, so a web UI change needs only a broker
image rebuild.[^broker-dockerfile] `make web` builds it locally for `go build`, `go test` and the test broker; `make test`
runs it when `broker/web/` is missing. `broker/web/` is build output and stays out of Git (CI fails
if it is committed).[^ci]

# How do I run the tests?

```bash
make test                                  # broker, docker-gate, stackctl, web UI
pip install -r tests/requirements.txt      # once: PyYAML for the Python tests
python3 -m unittest discover -s tests -v   # compose, scripts, relay, docs
bash -n agents/*.sh scripts/*.sh           # shell syntax
```

| Suite | Covers |
|---|---|
| `broker/*_test.go` | Hooks, actions, relay queue, restore, interrupted items, chat, terminals, containers, access list, usage pricing, MCP tools and session revival, and every A2UI surface validated against the vendored A2UI v1.0 schemas (`broker/testdata/a2ui/v1_0`) |
| `docker-gate/*_test.go` | The Docker gate's checks of Docker API calls |
| `tui/*_test.go` | `.env` editing and validation, access settings, inbox buttons |
| `broker/webui/src/**/*.test.jsx` (Vitest, jsdom) | The web UI's components and pages, the A2UI and Markdown renderers among them |
| `tests/*.py` | Compose structure and scripts, the agent hook and relay, the stack MCP tools, and the docs (`test_docs.py`: frontmatter, sources and footnotes, links); needs PyYAML from `tests/requirements.txt`[^test-requirements] |

# How does a change reach the running stack?

| You changed | Do | Ends sessions? |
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
[Run a test broker](test-broker.md). Use test tokens there, never the real `BROKER_TOKEN`,
`BROKER_HOOK_SECRET` or `MCP_GATEWAY_KEY`.

# How do I set up the commit hooks?

Run `make hooks` once per clone (`git config core.hooksPath scripts/hooks`). The commit-msg
hook rejects messages with attribution trailers or generator notes (it does not mind the
product's name, which marathon's own changes need); the pre-commit hook rejects added lines
with the same, environment files and lines that look like keys or tokens.[^hooks] CI checks the messages of
every pull request the same way, so a commit the hooks would stop also fails there.

# What do I check before calling a change done?

1. `make test` and the Python tests pass; new behavior has a test (Go for the broker and
   stackctl, Vitest for the web UI).[^tests]
2. A UI change is looked at in a browser at phone width (390 px, touch) and at desktop width,
   against a test broker.
3. New or changed A2UI surfaces pass the schema test (`TestSurfacesConformToA2UI`); add a sample
   to `sampleItems` in `broker/a2ui_test.go`.[^a2ui-test]
4. Dependencies are pinned to exact versions that are at least two weeks old.
5. The docs in `docs/` describe the new behavior; add an entry to `docs/log.md`.

See [Conventions](conventions.md) and [Repository layout](repository-layout.md).

[^makefile]: `Makefile`: `make web`, `make test` (broker, docker-gate, stackctl, web UI), `make tui-build` and `make hooks`.
[^broker-dockerfile]: `broker/Dockerfile`: the broker image, which builds the web UI in a Node 22 stage.
[^vite]: `broker/webui/vite.config.js`: the web UI build into `broker/web/`.
[^broker-go-mod]: `broker/go.mod`: the broker's Go module, Go 1.27.4.
[^tui-go-mod]: `tui/go.mod`: stackctl's Go module, Go 1.27.4.
[^tests]: `tests/`: the Python tests, among them `test_stack.py` (compose and scripts) and `test_docs.py` (the docs).
[^test-requirements]: `tests/requirements.txt`: the pinned PyYAML.
[^ci]: `.github/workflows/ci.yml`: the commit message check, the check for build output in `broker/web/`, and the tests.
[^hooks]: `scripts/hooks/`: `commit-msg` and `pre-commit`.
[^a2ui-test]: `broker/a2ui_test.go`: `sampleItems` and `TestSurfacesConformToA2UI`.
