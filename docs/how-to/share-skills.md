---
type: Howto
title: "How do I share skills between agents?"
description: "Give every agent the same read-only Claude skills from a host folder, while each agent keeps its own private skills."
tags: [howto, skills, agents]
aliases: [skills teilen, shared skills]
status: stable
generated: {by: claude-code/opus-5-5, at: "2026-12-04T07:00:00Z"}
sources:
  - {id: sync-skills, resource: ../../agents/sync-skills.sh, title: "Links the shared skill folders into an agent's Claude home"}
  - {id: skills-script, resource: ../../scripts/skills.sh, title: "make skills: runs the sync in every running agent"}
  - {id: compose, resource: ../../compose.yaml, title: "SHARED_SKILLS_DIR and its read-only mount"}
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
3. In Claude, `/reload-skills` if a new skill does not show yet.

Changing `SHARED_SKILLS_DIR` itself needs the containers recreated (`./scripts/up.sh`).

# Limitations

- Skills are instructions to the model, not a sandbox. Review shared skills before use.

[^sync-skills]: `agents/sync-skills.sh`: exposing the shared skill folders in an agent's Claude home, the name rule, and never overwriting a private skill.
[^skills-script]: `scripts/skills.sh`: `make skills`, the sync in every running agent.
[^compose]: `compose.yaml`: `SHARED_SKILLS_DIR` and its read-only mount at `/opt/claude-shared-skills`.
