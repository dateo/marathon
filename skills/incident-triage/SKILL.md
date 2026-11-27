---
name: incident-triage
description: Investigate self-hosted Sentry issues alongside GitLab code and SonarQube findings, with reproducible evidence and a bounded fix plan.
---

# Incident triage

1. Ask for an issue ID, project, time window or error signature if not already provided.
2. Use the self-hosted `sentry` MCP to locate affected releases, stack traces, event examples and frequency trends. Minimize personal information in your summary.
3. Connect stack frames to source files and GitLab merge requests or recent commits using the `gitlab` MCP.
4. Inspect SonarQube security and quality findings related to those code paths, without treating unrelated issues as root causes.
5. Distinguish evidence from inference; describe the suspected mechanism and recommend a small testable patch.
6. Never resolve, delete or silence Sentry events or post code changes without an explicit request.
