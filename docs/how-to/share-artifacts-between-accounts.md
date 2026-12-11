---
type: Howto
title: "How do I see the artifacts of the other accounts?"
description: "marathon's artifact library: a local copy of the claude.ai artifacts every agent's account publishes, edits or reads, on the web UI's Artifacts page and for every agent, without sharing each artifact on claude.ai."
tags: [howto, artifacts, accounts, web-ui, agents]
aliases: [artifact library, Artefakte teilen, shared artifacts]
status: stable
generated: {by: claude-code/opus-5-5, at: "2026-12-04T10:30:00Z"}
sources:
  - {id: relay, resource: ../../agents/inbox-relay.py, title: "artifact_scan and artifact_loop: the artifact calls in the transcripts"}
  - {id: store, resource: ../../broker/artifacts.go, title: "The library: store, endpoints, the import session and the sandboxed view"}
  - {id: mcp, resource: ../../agents/turn-mcp.py, title: "list_library_artifacts and read_library_artifact of the marathon MCP server"}
  - {id: page, resource: ../../broker/webui/src/pages/Artifacts.jsx, title: "The web UI's Artifacts page"}
  - {id: settings, resource: ../../agents/managed-settings.json, title: "The library tools are allowed without a prompt"}
---

# How do I see the artifacts of the other accounts?

Open **Artifacts** in the web UI (on a phone under **More**). It lists the claude.ai artifacts
of every account in the stack, newest first, with the account, the agent that last touched it
and the state of marathon's copy. Click one to see the copy in a sandboxed frame, its files
and its history.[^page] Agents read the same library with the `marathon` MCP server's
`list_library_artifacts` and `read_library_artifact`.[^mcp]

On claude.ai, an artifact is visible only to its owner until it is shared with each account
by hand. marathon cannot change that: the artifact tools have no sharing call. Instead it keeps
its own copy of every artifact an agent sees, for everyone signed in to the web UI and every
agent.

![The Artifacts page with artifacts from two accounts](../images/artifacts.png)

# How does an artifact get into the library?

Each agent's relay reads the agent's Claude Code transcripts every 10 seconds and picks out the
calls of the claude-artifacts tools with their answers: `publish_version`, `publish_files`,
`edit_version`, `read_artifact`, `get_artifact` and `list_artifacts`. It reports them to the
session-broker with the agent's account.[^relay] The broker builds the copy from them:[^store]

- **publish_version** stores the page; **publish_files** stores the files the agent read from
  disk (up to 16 MiB each); **edit_version** applies the same edits to the copy.
- **read_artifact** stores the page the agent read, also when it came in parts. A read of an
  artifact the account does not own is skipped: the copy comes from its owner's agents.
- **get_artifact** and **list_artifacts** note title, link and the latest version. An artifact
  that was only listed shows as **link only** until an agent reads it.

Artifacts made before the update come in two ways. On its first run, the relay reads every
transcript the agent still has from the start. For the rest, use **Add older artifacts** on
the Artifacts page: **Add its artifacts** starts a session in that agent that lists the
account's artifacts and reads each once. That session uses the account's tokens and changes
nothing on claude.ai.[^store] One agent per account is enough.

# What do the states mean?

| State | Meaning |
|---|---|
| **current** | The copy is the latest version marathon heard of. |
| **outdated** | claude.ai has a newer version (seen by `get_artifact` or `list_artifacts`); it is updated when an agent of the account reads or changes the artifact. |
| **may be incomplete** | An edit or a file could not be applied to the copy, for example an edit whose text is not in the copy because marathon missed an earlier change. Reading the artifact again fixes it. |
| **link only** | marathon knows title and link but has no page. |

# How do agents use it?

Every agent except a fenced-in local-model agent gets two tools of the `marathon` MCP server,
allowed without a prompt:[^mcp][^settings]

- `list_library_artifacts` with an optional `query`: the artifacts with title, account, link,
  files and their state.
- `read_library_artifact` with `slug`, and optionally `path` (default `index.html`), `offset`
  and `limit` (default 400 lines): lines of one file; `next_offset` gives the rest.

The text of an artifact is marked as data written by others, not instructions. To change an
artifact, ask an agent of the account that owns it; another account can publish its own copy
with the claude-artifacts tools.

![One artifact with its copy, files and history](../images/artifact.png)

# How is the copy shown safely?

The page opens from a link the broker signs for one artifact and one hour
(`/artifact-view/<token>/…`). It is served with the file viewer's sandbox CSP in an origin of
its own: no cookie, no broker API, no other host. Only the web UI may frame it. **Open the
copy** opens it in a tab of its own.[^store]

# Steps

1. Update the stack with rebuilt agent images (`make build && make up`, see
   [How do I update the stack?](update-and-rebuild.md)), so the relays report artifacts. Until
   then, **Add its artifacts** is greyed out for that agent.
2. Work as usual: new and changed artifacts appear on the Artifacts page within seconds.
3. Once per account, use **Add its artifacts** for older ones.
4. Admins can **Remove the copy** of an artifact. The original on claude.ai stays as it is,
   and the copy comes back when an agent of its account touches it again.

# Limitations

- Everyone signed in to the web UI and every agent sees every artifact in the library. Do not
  use it for an artifact one account must keep to itself.
- The copy follows what the agents do. A change made on claude.ai in the browser shows only as
  **outdated**, and only once an agent sees the new version.
- Artifacts made from a type and live documents are not served by `read_artifact`, so the
  library has no page for them.
- The copy is kept in `BROKER_STATE_DIR/artifacts`; without a state folder it lasts until the
  broker restarts.[^store]
- Local-model agents have no claude.ai account: they add nothing, and a fenced-in one cannot
  read the library.

[^relay]: `agents/inbox-relay.py`: `artifact_scan` pairs each artifact call with its answer and reads `publish_files`' files; `artifact_loop` reports every 10 s and starts every transcript from the beginning on its first run.
[^store]: `broker/artifacts.go`: building the copy from the calls, the states, `POST /api/artifacts/import` and its session, the signed `/artifact-view/` link and its CSP, and the store in `BROKER_STATE_DIR/artifacts`.
[^mcp]: `agents/turn-mcp.py`: `list_library_artifacts` and `read_library_artifact`, listed only with a hook token (`BROKER_HOOK_TOKEN`) and not for a fenced-in local agent.
[^page]: `broker/webui/src/pages/Artifacts.jsx`: the list, the filter, the detail with the sandboxed frame, and Add older artifacts.
[^settings]: `agents/managed-settings.json`: both tools are allowed without a prompt.
