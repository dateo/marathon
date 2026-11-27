---
name: pre-merge-quality
description: Prepare a change for review using git diff, the shared SonarQube MCP, and the on-demand MegaLinter tool.
---

# Pre-merge quality gate

1. Locate the active repository and summarize the git diff. Identify untracked, staged and unstaged changes.
2. Avoid concurrent Git index mutations if other Claude agents are using the same checkout.
3. Inspect SonarQube quality gate, hotspot, duplication and coverage findings relevant to the project.
4. Offer to run `megalint` when a full scan is justified; it scans the entire shared `/workspace` mount and writes reports to `megalinter-reports`.
5. Summarize failures by severity, evidence, effort and owner; avoid silently applying automatic fixes.
6. Do not commit, push or merge without instruction.
