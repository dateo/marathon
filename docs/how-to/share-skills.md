---
type: Howto
title: "How do I share skills between agents?"
description: "Give every agent the same read-only Claude skills from a host folder, while each agent keeps its own private skills; and the plugins the image brings, like pstack, context-mode and the Go and TypeScript language servers."
tags: [howto, skills, agents]
aliases: [skills teilen, shared skills]
status: stable
generated: {by: claude-code/opus-5-5, at: "2026-12-06T20:00:00Z"}
sources:
  - {id: sync-skills, resource: ../../agents/sync-skills.sh, title: "Links the shared skill folders into an agent's Claude home"}
  - {id: skills-script, resource: ../../scripts/skills.sh, title: "make skills: runs the sync in every running agent"}
  - {id: compose, resource: ../../compose.yaml, title: "SHARED_SKILLS_DIR and its read-only mount; STACK_PLUGINS and PSTACK_SESSION_HOOK"}
  - {id: dockerfile, resource: ../../agents/Dockerfile, title: "The plugin marketplaces, pinned by commit, and the language servers"}
  - {id: plugin-market, resource: ../../agents/plugin-market.py, title: "Keeps only the named plugins of a repository"}
  - {id: entrypoint, resource: ../../agents/agent-entrypoint.sh, title: "Installing and removing the image's plugins at start"}
  - {id: managed, resource: ../../agents/managed-settings.json, title: "The deny rule for context-mode's ctx_upgrade and the docker ask hook's matcher"}
---

# How do I share skills between agents?

Put each skill in its own folder with a `SKILL.md` under `SHARED_SKILLS_DIR` (default
`./skills` in the project), then run `./scripts/skills.sh` (`make skills`) to link new folders
into the running agents.[^skills-script]

# How does it work?

The folder is mounted read-only at `/opt/claude-shared-skills` in every agent.[^compose] At start,
`sync-claude-skills` links each shared skill into the agent's own `~/.claude/skills/<name>/`.
Links follow the host files, so edits need no rebuild. A folder name must be lower case letters,
digits and dashes, starting with a letter; others are skipped with a message.[^sync-skills]

```text
skills/
  cross-repo-impact/SKILL.md
  incident-triage/SKILL.md
  pre-merge-quality/SKILL.md
  browser-debug/SKILL.md
```

Each agent can also have private skills in its own `~/.claude/skills`. If a private skill has
the same folder name as a shared one, the private one wins; the sync never overwrites it, and it
removes only the links it made itself once their skill is gone.[^sync-skills] Skills
in a repository's `.claude/skills/` are found through the repository as usual.

# Steps

1. Create `skills/<name>/SKILL.md` (or point `SHARED_SKILLS_DIR` at another host folder).
2. `make skills` links new or removed folders in the running agents.
3. In Claude Code, `/reload-skills` if a new skill does not show yet.

Changing `SHARED_SKILLS_DIR` itself needs the containers recreated (`./scripts/up.sh`).

# Which plugins come with the image?

The image holds four plugin repositories as local marketplaces under `/opt/claude-plugins`,
each pinned to one commit in `agents/Dockerfile` and cut down to the plugins below:[^dockerfile][^plugin-market]

| Plugin | From | What it gives |
|---|---|---|
| `pstack` | [pstack-claude](https://github.com/michael-denyer/pstack-claude) (MIT) | Lauren Tan's skill pack: `/poteto-mode`, `/arena`, `/swarm`, `/interrogate`, `/how`, `/why`, `/architect`, `/tdd`, `/blast-radius`, `/deslop`, `/thermos` and more |
| `gopls-lsp` | [claude-plugins-official](https://github.com/anthropics/claude-plugins-official) (Apache-2.0) | The Go language server: definitions, references and type errors for `.go` |
| `typescript-lsp` | the same | The TypeScript language server for `.ts`, `.tsx`, `.js`, `.jsx`; it uses the project's own TypeScript when it has one |
| `frontend-design` | the same | A skill for distinctive, production-grade web interfaces |
| `anthropic-skills` | [anthropics/skills](https://github.com/anthropics/skills) (Apache-2.0) | `skill-creator`, `mcp-builder` and `claude-api` |
| `context-mode` | [context-mode](https://github.com/mksglu/context-mode) v2.2.1 (Elastic License 2.0) | Tools that run commands and code and return only what matters (`ctx_execute`, `ctx_batch`), with the full output indexed for `ctx_search`; its hooks point the agent at them for large output. Needs Node 24.15 or newer, which is why the image is on Node 24 |

The image also brings the servers the language plugins start: `gopls` (`GOPLS_VERSION`, built
with `go install`, which checks the Go checksum database) and `typescript-language-server`
with a fallback `typescript` (`TYPESCRIPT_LANGUAGE_SERVER_VERSION`, `TYPESCRIPT_VERSION`).
Changing a pinned commit or version needs `docker compose build`.[^dockerfile]

At start each agent installs the plugins that `STACK_PLUGINS` names (default: all six); a
plugin dropped from the list is uninstalled at the next start. The local-model agents get none.[^entrypoint]

pstack's routing hook, which tells the agent to use `/poteto-mode` for any bigger task, is off:
its skills work when you call them. `PSTACK_SESSION_HOOK=on` in `.env` turns routing on.[^compose]

| Setting in `.env` | Default | Effect |
|---|---|---|
| `STACK_PLUGINS` | `pstack gopls-lsp typescript-lsp frontend-design anthropic-skills context-mode` | The image's plugins to install; empty for none |
| `PSTACK_SESSION_HOOK` | `off` | `on`: bigger tasks go to `/poteto-mode` by themselves |

Both take effect when the agents are recreated (`./scripts/up.sh`).

context-mode's `ctx_upgrade` is denied in the managed settings, so the plugin stays at the
image's commit, and `stack-docker-ask-hook` reads the code its tools run like a Bash command
(see [Let agents use Docker](let-agents-use-docker.md)).[^managed]

# Limitations

- Skills are instructions to the model, not a sandbox. Review shared skills before use.
- The plugins' skill lists cost context in every session; pstack's is the longest. Its `/arena`, `/swarm` and `/interrogate`
  run several subagents and use more of the account's plan.

[^sync-skills]: `agents/sync-skills.sh`: exposing the shared skill folders in an agent's Claude home, the name rule, and never overwriting a private skill.
[^skills-script]: `scripts/skills.sh`: `make skills`, the sync in every running agent.
[^compose]: `compose.yaml`: `SHARED_SKILLS_DIR` and its read-only mount at `/opt/claude-shared-skills`; `STACK_PLUGINS` and `PSTACK_SESSION_HOOK`.
[^dockerfile]: `agents/Dockerfile`: the marketplaces pinned by `PSTACK_REF`, `ANTHROPIC_PLUGINS_REF`, `ANTHROPIC_SKILLS_REF` and `CONTEXT_MODE_REF` (cut down by `agents/plugin-market.py`), `gopls` and `typescript-language-server`.
[^plugin-market]: `agents/plugin-market.py`: keeps only the named plugins of a repository and names the marketplace after its folder.
[^entrypoint]: `agents/agent-entrypoint.sh`: installing the plugins `STACK_PLUGINS` names, and removing the others.
[^managed]: `agents/managed-settings.json`: the deny rule for `ctx_upgrade` and the ask hook's matcher.
