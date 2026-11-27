---
type: Concept
title: "A2UI clean-up: assessment and plan"
description: "Assessment of the broker's A2UI v1.0 surfaces against the specification, with the plan, its decisions and what is done."
tags: [a2ui, plan, session-broker]
status: stable
timestamp: "2026-11-27T18:00:00Z"
generated: {by: claude-code/opus-5-5, at: "2026-11-27T18:00:00Z"}
---

# A2UI clean-up: assessment and plan

Status (27 Nov 2026): items 1, 2, 3 and 5 of the plan are done (see "Done" below); the rest
waits for the open questions. Checked against the A2UI v1.0 specification
(current per `specification/versions.json`) in the A2UI repository (`specification/v1_0/json/`:
`agent_to_renderer.json`, `renderer_to_agent.json`, `common_types.json`, and the Basic Catalog
at `https://a2ui.org/specification/v1_0/catalogs/basic/catalog.json`), 27 Nov 2026. phei
([phei-adoption.md](phei-adoption.md)) renders A2UI v0.9 in its terminal; v0.9.1 is the previous version.

## Done

- **1 Schema tests**: `broker/a2ui_test.go` checks every surface variant (each kind, with and
  without open points, tmux, defaults, every form field type, new session) against the official
  v1.0 schemas vendored in `broker/testdata/a2ui/v1_0/` (`SOURCE.md` names the commit), plus ids,
  root, children and bindings; it also checks the action message, and that broken surfaces fail.
  It found one bug at once: an idle request without open points bound `/open`, which did not
  exist in its data model (fixed). The loader adapts two things the Go validator cannot read as
  published: `\p{XID_Start}`/`\p{XID_Continue}` (approximated per UAX #31) and the catalog's
  `components` map (moved into `$defs`); the files stay unchanged.
- **2 Spec details**: TextField `placeholder` (deny reason, other answer, next prompt, text
  answer) and the `number` variant for number fields (numeric keyboard on phones); the renderer
  accepts only `@path` bindings (D2) and the `borderless` button variant; stackctl sends the id
  of the button it triggers (D3), found in the item's surface.
- **3 Action names**: events are `<kind>.<action>` (`permission.allow`, `ask.answer`,
  `new_session.start` …); the broker refuses an action for another kind; undotted names from
  older clients are still accepted.
- **5 Renderer tests**: Vitest + Testing Library on jsdom (`npm test` in `broker/webui`,
  `make test` runs all three suites): bindings, rendering, typed input reaching the action
  context, literal contexts, the footer rule, placeholders, number fields, Markdown never
  becoming HTML.

## 1. Current state (as assessed before the work above)

### Solid

- One surface per inbox item, `surfaceId` = item ID, `catalogId` = the v1.0 Basic Catalog, a
  `root` component (`broker/a2ui.go:45`, `:213`). The spec requires a component with id `root`;
  ours is a Card.
- Data binding uses `{"@path": "/…"}` (`broker/a2ui.go:39`), exactly the spec's `DataBinding`.
- Button actions are `action.event{name, context}` with literals or bindings in `context`
  (`broker/a2ui.go:29`); that matches `common_types.json#/$defs/Action`. Literal context values
  (Yes/No `{"value": true}`) are what the spec recommends for static values.
- The action message the web and stackctl send has every required field of
  `renderer_to_agent.json` (`name`, `surfaceId`, `sourceComponentId`, `timestamp`, `context`).
- ChoicePicker values are bound to string arrays, as `DynamicStringList` requires; Text uses only
  the `caption` / `body` variants; Markdown stays inside the allowed subset (no HTML, images,
  links).
- The broker decides everything server side (validation, coercion, `kind/name` dispatch at
  `broker/main.go:484`), so a renderer cannot make an answer the broker would not accept.

### Deviates from the spec

| # | Where | What | Spec |
|---|---|---|---|
| D1 | `broker/inbox.go:137`, `broker/main.go:414` | Every long-poll answer re-sends `createSurface` for every open item | "It is an error to try to create a surface with an existing ID without first deleting it"; surface IDs are unique for the renderer's lifetime. Our renderer rebuilds from scratch, so it works; an official renderer would reject the second message. |
| D2 | `broker/webui/src/components/a2ui.jsx:22-23` | The renderer also accepts `{"path": …}` as a binding | Only `@path` is a binding; `path` belongs to the ChildList template. Harmless now, but it hides producer mistakes. |
| D3 | `tui/inboxtab.go` (`sendAction` via `brokerclient.go` `Action`) | `sourceComponentId` is the action name, not the clicked component's id | Must be "the id of the component that triggered the event". |
| D4 | `broker/webui/src/components/a2ui.jsx:90` | A Row of only Buttons becomes the inspector footer | Not in the spec; a layout decision of our renderer. Fine if documented as a renderer convention; producers must not rely on it. |
| D5 | `broker/a2ui.go` (forms) | Required fields, numbers and options are checked only on the server after Send | The Basic Catalog has `@checks` with `required`, `numeric`, `regex` functions, and TextField has a `number` variant and `placeholder`. Renderers could flag mistakes before sending. |
| D6 | `broker/a2ui.go:104`, ask surfaces | Explanatory text is put into Text components that start with the agent name in bold | Allowed, but the same facts (agent, folder, deadline) also live in item fields that the web shows as Facts: two places say the same thing (see F1). |

### Duplicated or fragile

| # | Where | What |
|---|---|---|
| F1 | `tui/brokerclient.go:16`, `tui/inboxtab.go:225` (`openForm`), `:511` (`kindIcon`), `:721` (idle text) | **Two sources of truth.** stackctl renders inbox items from `Item` fields with its own forms and wording; the web renders the A2UI surface. Every new kind (ask, Background) had to be built twice; the Background wording exists in `broker/a2ui.go:104`, `tui/inboxtab.go:722` and `broker/webui/src/pages/Agents.jsx:46`. |
| F2 | `broker/webui/src/components/common.jsx` (`KindBadge`), `tui/inboxtab.go:511` | Kind labels and tones are defined per client. |
| F3 | `broker/main.go:484` | Action names are only unique together with the item kind (`answer` means different things for `question` and `ask`); the surface does not say which kind it belongs to. |
| F4 | `broker/webui/src/pages/Containers.jsx`, `Sessions.jsx`, the confirmations | The newer pages use plain JSON and hand-built dialogs, not A2UI. That is the right call for data pages, but their *forms* (confirmations, new session) are a second form system next to A2UI. |
| F5 | no tests | No test checks a surface against the spec's JSON Schemas; the web renderer has no tests at all. A broken surface shows up only in a browser. |

## 2. Recommendations on the two big questions

**One source of truth (F1): stackctl renders the A2UI surface.** Write a small v1.0 renderer in
Go for exactly the Basic Catalog subset the broker emits (Card, Column, Row, Text, TextField,
ChoicePicker, Button; later `@checks`), in its own package (`tui/a2ui/`), with Bubble Tea
components: Text as wrapped lines with the same Markdown subset, TextField as `textinput` /
`textarea`, ChoicePicker as numbered options, buttons as keys. Then `openForm`, the per-kind form
code and the per-kind wording in `inboxtab.go` go away; the list row keeps a badge and the summary.
Why not phei's library: it speaks v0.9 (different message names and component shapes), and the
subset we need is small (about 400 lines in Go, judging by `a2ui.jsx` at 143 lines). If a v1.0
Bubble Tea renderer appears upstream, swap it in behind the same package boundary.

**Incremental updates (D1): yes, but in two steps.** First, make the current transport
conformant without changing the wire much: the inbox response carries each surface once per
client session, and the client tracks which surface IDs it has created, sending
`deleteSurface` (or simply dropping) when an item disappears. Second, if the phone use grows,
switch the inbox to an SSE stream of A2UI messages (`createSurface` once, `updateDataModel` for
status changes such as "sending", `deleteSurface` when answered). On a phone that saves the
full re-send every 25 seconds and every change (now each change re-sends every open item's
components, typically 2-10 KB each), and it lets an official renderer be dropped in.

## 3. Plan

Quick wins first. Effort: S < half a day, M about a day, L several days.

| # | Change | Files | Risk | Test | Effort |
|---|---|---|---|---|---|
| 1 | **Schema tests for every surface**: validate each kind's surface (and the new-session surface) against `agent_to_renderer.json` + Basic Catalog in Go tests, with `github.com/google/jsonschema-go` (already in `go.sum` through the MCP SDK). Vendor the schemas under `broker/testdata/a2ui/v1_0/` with their source commit. | `broker/a2ui_test.go`, `broker/testdata/` | none | the test itself; also run the spec's `specification/v1_0/test` cases against the vendored schemas once | S |
| 2 | **Spec details**: TextField `placeholder` for the idle prompt and the text answer, `number` variant for number fields, Button `borderless` for secondary actions; drop the `path` alias (D2); stackctl sends the real `sourceComponentId` (D3) | `broker/a2ui.go`, `a2ui.jsx`, `tui/brokerclient.go` | low | tests from 1, renderer test from 5 | S |
| 3 | **Name the kind in the action**: action names `permission.allow`, `question.answer`, `ask.answer`, `idle.reply` … (or the surface's `metadata`), dispatched by name only; keep the old names accepted for one release | `broker/main.go`, `broker/a2ui.go`, clients | low | broker tests for every name | S |
| 4 | **`@checks` for forms**: `required` and `numeric` on ask form fields and the question "Other" field; the web renderer evaluates them and blocks Send with the check's message; the broker keeps validating | `broker/a2ui.go`, `a2ui.jsx` | low | tests 1 and 5 | M |
| 5 | **Web renderer tests**: Vitest + Testing Library for `a2ui.jsx`: every component, bindings, action context resolution, footer convention | `broker/webui/` (dev dependencies, pinned) | none | itself | M |
| 6 | **stackctl renders surfaces** (recommendation above): `tui/a2ui/` package, then remove per-kind forms and wording from `inboxtab.go`; kind badges come from one table the broker sends with each item (`badge: {word, tone}`), used by web and TUI (F2) | `tui/a2ui/*`, `tui/inboxtab.go`, `broker/inbox.go`, `common.jsx` | medium (keyboard flows change) | golden-file tests: surface → rendered text; key sequences → action messages | L |
| 7 | **Conformant transport, step 1**: the client creates each surface once and deletes it when the item goes; the broker sends `createSurface` only for new or changed items (by version per item) | `broker/main.go` (`handleInbox`), `App.jsx`, `tui` inbox poll | medium | broker test: same item twice → one createSurface; web test | M |
| 8 | **Agent-made surfaces for `ask_user`** (phei point 6): accept A2UI v1.0 Basic Catalog surfaces from agents, validate with 1, render with the same renderers; answer `{action, values}` | `broker/mcp.go`, renderers | medium (untrusted input: validate, size limits, Text only Markdown) | tests 1, MCP tests | M |
| 9 | **Transport, step 2 (optional)**: SSE stream of A2UI messages with `updateDataModel` for status changes | broker, web, TUI | medium | e2e | L |
| 10 | **Forms on the data pages via A2UI (F4)**: confirmations and new-session forms as broker-built surfaces, rendered in a modal by the same renderer | `Containers.jsx`, `Sessions.jsx`, broker | low | renderer tests | M |

Recommended order: 1, 2, 3, 5 (one short week of small steps, all behind tests), then 6 and 7
together (they touch the same code), then 4, 8, 10; 9 only when needed.

## Decisions (27 Nov 2026)

- Live stream: yes (items 7 and 9 together).
- Agent-made forms for `ask_user`: yes (item 8), Basic Catalog only, validated.
- stackctl's own A2UI renderer (item 6): not for now.

## 4. Open questions for you

1. **TUI renderer**: own small v1.0 renderer in stackctl (recommended), or wait for / contribute
   v1.0 support to the Bubble Tea A2UI renderer phei uses?
2. **Action naming**: dotted names in `event.name` (simple, visible in logs) or the kind in
   `metadata` (keeps names short, less visible)? Old names accepted for how long?
3. **Transport**: is step 1 (create once, delete on removal) enough for now, or do you want the
   SSE stream (step 2) because the phone is the main way you answer?
4. **Data pages**: keep Containers and Sessions as plain JSON pages with hand-built dialogs, or
   move their forms to A2UI too (plan item 10)?
5. **Agent-made surfaces**: allow them at all? They make `ask_user` richer, but every agent can
   then shape what you see; Basic Catalog only, validated, with a size limit, is the proposal.
6. **Persistence** (from the phei review): does it come before the A2UI work? It affects how
   surfaces are restored after a broker restart (plan item 7).

## 5. Other tooling notes (secondary)

- The broker keeps everything in memory (inbox, asks, runs, usage, jobs); persistence is the
  biggest robustness gain (see [phei-adoption.md](phei-adoption.md), point 1).
- Several things are restarted by hand during development (test broker, fake relays). A
  `make dev` target with the test broker on 18790/18791, the fake feeders and the host worker
  against a throwaway compose project would make UI work reproducible.
- `tests/test_stack.py::test_agent_mounts` fails independently of these changes; fix or update it
  so the suite is green and failures mean something.
- `.env` has `SONARQUBE_URL=https://https://sonarqube.example.com` (doubled scheme); the
  Environment tab flags it, but nothing fixes it.
- Web bundle is 503 KB (Vite warns above 500 KB); splitting the Usage and Containers pages into
  lazily loaded chunks keeps the first load small on phones.
