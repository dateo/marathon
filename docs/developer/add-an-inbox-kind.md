---
type: Howto
title: "How do I add a new kind of inbox item?"
description: "The checklist for a new inbox item kind across the broker, the A2UI surface, the web UI, stackctl, tests and docs, using the interrupted kind as the worked example."
tags: [developer, inbox, a2ui, session-broker, stackctl]
status: stable
generated: {by: claude-code/opus-5-5, at: "2026-12-03T10:50:00Z"}
sources:
  - {id: inbox, resource: ../../broker/inbox.go, title: "Item, its kinds, the store and the relay queue"}
  - {id: a2ui, resource: ../../broker/a2ui.go, title: "The A2UI surface per item kind"}
  - {id: main, resource: ../../broker/main.go, title: "Hook handling, relay reports and actions"}
  - {id: interrupted, resource: ../../broker/interrupted.go, title: "The interrupted kind, a complete example"}
  - {id: common, resource: ../../broker/webui/src/components/common.jsx, title: "The web UI's kind badges"}
  - {id: brokerclient, resource: ../../tui/brokerclient.go, title: "stackctl's InboxItem"}
  - {id: inboxtab, resource: ../../tui/inboxtab.go, title: "stackctl's inbox tab and answer form"}
  - {id: a2ui-test, resource: ../../broker/a2ui_test.go, title: "Sample items validated against the A2UI schema"}
  - {id: relay, resource: ../../agents/inbox-relay.py, title: "The relay's activity report, deliveries and features"}
---

# How do I add a new kind of inbox item?

Add the kind in the broker (item fields, where items are created and removed, the A2UI surface
and its actions), then teach the web UI and stackctl to label it, and test the surface against
the A2UI schema. The `interrupted` kind (`broker/interrupted.go`) is a complete example.[^interrupted]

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
   it needs to `Item` (with `omitempty` JSON tags).[^inbox]
2. **Creation and removal.** Decide where items come from (a hook event in `handleHook`, a relay
   report in `handleRelayActivity`, an MCP tool) and when they end: on the session's next
   prompt or tool call (`RemoveSession` in `handleHook`), when the Claude process ends
   (`PruneIdle`), on dismissal. Remember dismissed items if a report could bring them back
   (`Store.Dismiss`).
3. **Surface.** Add a `case` to `Surface` in `broker/a2ui.go`: a title Text, the body, input
   fields bound to the data model with `{"@path": …}`, and buttons whose event names are the
   action names.[^a2ui]
4. **Actions.** Handle `"<kind>/<action>"` in `handleAction` (`broker/main.go`). The web UI
   sends qualified names such as `interrupted.continue`; `actionName` checks the kind. A reply
   into tmux is a `Delivery{Kind: "reply"}` for the item's pane and process.[^main]
5. **Web UI.** Add the badge to `KIND` in `components/common.jsx`, the toast text to `DONE` in
   `pages/Panels.jsx`, and the state on the Agents (`mood`, `Bubble`), Sessions (`stateOf`,
   `RowOps`) and Chat pages. The surface itself renders without changes.[^common]
6. **stackctl.** Add the fields to `InboxItem` (`tui/brokerclient.go`);[^brokerclient] in `tui/inboxtab.go` the
   keys, `openForm`, `submitForm`, the form keys, `kindIcon` and the detail view;[^inboxtab] the state in
   `stateCell` (`tui/sessionstab.go`).
7. **Tests.** Add samples to `sampleItems` in `broker/a2ui_test.go` (the schema test validates
   them)[^a2ui-test] and a flow test like `broker/interrupted_test.go`. Build the web UI and check the item
   at phone and desktop width against a [test broker](test-broker.md).
8. **Docs.** Describe it in [The session inbox](../architecture/session-inbox.md) and
   [Answer the inbox](../how-to/answer-the-inbox.md), and add an entry to `docs/log.md`.

# What if the item needs something new from the agents?

Add a field to the relay's activity report or a new delivery kind in `agents/inbox-relay.py`.
A new delivery kind must also be listed in the relay's `features`, and the broker must offer it
only for relays that announce it: an older relay treats an unknown kind as a reply.[^relay] Agent
changes reach the stack only with an agent rebuild, which ends tmux sessions.

[^inbox]: `broker/inbox.go`: `Item` and its `Kind` list, `RemoveSession`, `PruneIdle` and the relay's `Delivery` queue.
[^a2ui]: `broker/a2ui.go`: `Surface` with one `case` per kind, and `actionName`, which checks the kind of a qualified action.
[^main]: `broker/main.go`: `handleHook`, and `handleAction` with its `"<kind>/<action>"` cases and reply deliveries.
[^interrupted]: `broker/interrupted.go`: the `interrupted` kind, `Store.Dismiss` and its continue delivery.
[^common]: `broker/webui/src/components/common.jsx`: the `KIND` badges.
[^brokerclient]: `tui/brokerclient.go`: `InboxItem`.
[^inboxtab]: `tui/inboxtab.go`: `openForm`, `submitForm`, `kindIcon` and the detail view.
[^a2ui-test]: `broker/a2ui_test.go`: `sampleItems`, one item of every kind, validated against the schema.
[^relay]: `agents/inbox-relay.py`: the activity report and the `features` list of delivery kinds the relay understands.
