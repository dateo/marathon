---
type: Howto
title: "How do I add a new kind of inbox item?"
description: "The checklist for a new inbox item kind across the broker, the A2UI surface, the web UI, stackctl, tests and docs, using the interrupted kind as the worked example."
tags: [developer, inbox, a2ui, session-broker, stackctl]
status: stable
timestamp: "2026-12-03T10:50:00Z"
generated: {by: claude-code/opus-5-5, at: "2026-11-27T18:00:00Z"}
sources:
  - broker/inbox.go
  - broker/a2ui.go
  - broker/main.go
  - broker/interrupted.go
  - broker/webui/src/components/common.jsx
  - tui/inboxtab.go
---

# How do I add a new kind of inbox item?

Add the kind in the broker (item fields, where items are created and removed, the A2UI surface
and its actions), then teach the web UI and stackctl to label it, and test the surface against
the A2UI schema. The `interrupted` kind (`broker/interrupted.go`) is a complete example.

# Steps

```mermaid
flowchart LR
  a["Broker: Item fields<br/>inbox.go"] --> b["Create and remove items<br/>main.go, own file"]
  b --> c["A2UI surface<br/>a2ui.go"]
  c --> d["Actions<br/>main.go handleAction"]
  d --> e["Web UI labels<br/>common.jsx, pages"]
  e --> f["stackctl<br/>brokerclient.go, inboxtab.go"]
  f --> g["Tests and docs"]
```

1. **Item fields.** Add the kind to the `Kind` comment in `broker/inbox.go` and add the fields
   it needs to `Item` (with `omitempty` JSON tags).
2. **Creation and removal.** Decide where items come from (a hook event in `handleHook`, a relay
   report in `handleRelayActivity`, an MCP tool) and when they end: on the session's next
   prompt or tool call (`RemoveSession` in `handleHook`), when the Claude process ends
   (`PruneIdle`), on dismissal. Remember dismissed items if a report could bring them back
   (`Store.Dismiss`).
3. **Surface.** Add a `case` to `Surface` in `broker/a2ui.go`: a title Text, the body, input
   fields bound to the data model with `{"@path": …}`, and buttons whose event names are the
   action names.
4. **Actions.** Handle `"<kind>/<action>"` in `handleAction` (`broker/main.go`). The web UI
   sends qualified names such as `interrupted.continue`; `actionName` checks the kind. A reply
   into tmux is a `Delivery{Kind: "reply"}` for the item's pane and process.
5. **Web UI.** Add the badge to `KIND` in `components/common.jsx`, the toast text to `DONE` in
   `pages/Panels.jsx`, and the state on the Agents (`mood`, `Bubble`), Sessions (`stateOf`,
   `RowOps`) and Chat pages. The surface itself renders without changes.
6. **stackctl.** Add the fields to `InboxItem` (`tui/brokerclient.go`); in `tui/inboxtab.go` the
   keys, `openForm`, `submitForm`, the form keys, `kindIcon` and the detail view; the state in
   `stateCell` (`tui/sessionstab.go`).
7. **Tests.** Add samples to `sampleItems` in `broker/a2ui_test.go` (the schema test validates
   them) and a flow test like `broker/interrupted_test.go`. Build the web UI and check the item
   at phone and desktop width against a [test broker](test-broker.md).
8. **Docs.** Describe it in [The session inbox](../architecture/session-inbox.md) and
   [Answer the inbox](../how-to/answer-the-inbox.md), and add an entry to `docs/log.md`.

# What if the item needs something new from the agents?

Add a field to the relay's activity report or a new delivery kind in `agents/inbox-relay.py`.
A new delivery kind must also be listed in the relay's `features`, and the broker must offer it
only for relays that announce it: an older relay treats an unknown kind as a reply. Agent
changes reach the stack only with an agent rebuild, which ends tmux sessions.

# Citations

1. `broker/inbox.go`: `Item`, the inbox and the relay queue.
2. `broker/a2ui.go`: the A2UI surface per item.
3. `broker/main.go`: the hook listener the relay talks to.
4. `broker/interrupted.go`: an example of a kind of its own.
5. `broker/webui/src/components/common.jsx`: shared web UI components.
6. `tui/inboxtab.go`: stackctl's answer form.
