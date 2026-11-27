---
type: Reference
title: "UI design: stackctl and the web UI"
description: "How stackctl and the web UI apply the dateo Design System: brand, tokens, components, wording and accessibility rules."
tags: [design, dateo, stackctl, web-ui]
status: stable
timestamp: "2026-11-27T18:00:00Z"
generated: {by: claude-code/opus-5-5, at: "2026-11-27T18:00:00Z"}
---

# Design: stackctl (TUI) and the web inbox

Both follow the **dateo Design System** (https://claude.ai/artifact/SwsQrCASVHHSvWHdvetrtD):
its core applies in full (tokens, Content, Taste, Interface rules, UX laws, Review gate, the
general components). The product rules for Testudo and molekai do not apply here.

## Brand

This stack has no mark of its own. Following the guide ("no logo means plain type"), its name is
set in plain type: **claude stack**. Do not use the Testudo or molekai marks, their terminal
banners, or the dateo mark; "by dateo" is not used.

## Tokens

Every colour comes from a token; `tui/styles.go` holds them for the TUI, the web loads the
design system's `tokens.css`. When the design system changes a value, change both.

| Token | Used for |
| --- | --- |
| `fg`, `fg-muted`, `fg-subtle` | text; secondary text, inactive tabs, help; captions, units, timestamps |
| `brand` | focus, selected option, key hints, links, the one primary action per region |
| `bg-selected` | the selected row |
| `success`, `warning`, `danger` (+ `-soft`) | state only, always with a word or symbol |
| `border`, `border-strong` | panel and table rules |
| `nav-bg`, `nav-fg`, `nav-fg-active` | the frame (TUI title bar, web top bar), dark in both themes |
| `chart-1` … `chart-8` | agents as categories: `claude-N` is `chart-N`, everywhere (TUI, web, and the tmux status bar, there with `brand-ink` text) |

## Content

- Sentence case for titles, tabs, buttons and column headers ("Last active", not "LAST ACTIVE").
- No exclamation marks, no emoji, no em dashes in sentences; `…` for "in progress"; `›` instead of
  an arrow; curly quotes in interface text.
- Errors and empty states say what happened, what it means and what to do. Never "failed" or
  "Error: …": "The session broker at http://127.0.0.1:8791 does not answer (…). Requests still
  appear in the terminals. Press b to publish it or r to retry."
- Empty states have a plural title and one sentence: "No waiting requests", "No sessions".
- Numbers: thousands separators (8,412), compact counts with a non-breaking space (611 k, 2.8 M),
  durations with units (45 s, 3 min, 2 h 5 min, 4 days); relative times end in "ago".

## State words (StatusBadge)

Colour is never the only signal: every state has its word.

| Where | Words |
| --- | --- |
| Containers | Running, Not created, Exited, Restarting · Up to date, Update available, Old image: recreate, Not built, Not pulled · In sync, Changed: apply |
| Sessions | Busy, Idle, Open, New |
| Inbox | Decision (`warning`), Question (`brand`), Idle (`success`), Interrupted (`danger`) · Sending…, Not delivered |
| Accounts | Not logged in, Not running |

## TUI specifics

- Frame: the title bar on `nav-bg`; tabs below it, the active one in `fg`, bold and underlined,
  the others `fg-muted`; a `border-strong` rule under the tabs.
- Tables: header in `fg-muted` bold; the selected row on `bg-selected` with `›`; numbers right
  aligned; empty values "—".
- Panels: rounded border in `border-strong`.
- Key hints: the key in `brand` bold, its action in `fg-muted`, separated by "·".
- Symbols: ✓ ✗ ● ○ ■ ◐ ↻ ↑ › …; nothing that terminals render as emoji.
- Agents: a `■` in the agent's chart colour, then the name in `fg`.
- Light and dark terminals both work (lipgloss picks the token's light or dark value).

## Setup (TUI)

The Setup tab is the guide's Wizard: four steps named by noun (Configuration, Images, Containers,
Accounts) under a Stepper (done steps green with a check, the current one bold, later ones subtle,
no skipping ahead), one question per step ("Are all images built and pulled?"), the step's facts,
and one primary action run in place; once a step is done, Next is primary. Long operations show
named progress in the step ("Step 1 of 2: Pulling images…") with the latest output, never a
full-screen overlay; a failure names the step, keeps the output and offers to try again. The end
state says what is now true and offers the next check.

## Web (agents and inbox)

Served by `session-broker` on `BROKER_BIND:BROKER_PORT` (stackctl, Inbox, `w` shows the address,
a sign-in link and a QR code). Source in `broker/webui/` (React, built by `make web` into
`broker/web/`, which the broker embeds):

- **Components**: shadcn/ui anatomy (Button, Badge, Card, Table, inputs, RadioGroup and Checkbox
  from `radix-ui`) and `lucide-react` icons, themed only by the dateo tokens: Tailwind's theme in
  `src/index.css` points every colour, radius and shadow at `tokens.css` (vendored unchanged with
  the IBM Plex fonts in `webui/public/vendor/dateo/`), the way molekai themes shadcn/ui.
- **Agents** (the start page): every agent as a card in its chart colour, every running Claude
  session as a bot (`bot-avatars` from Libraries.dev) at its desk with a speech bubble saying in
  plain words what it does: working bots hop, idle ones look around, after 10 minutes idle they
  fall asleep, a bot waiting for a decision raises its hand and offers Answer. `thinking-orbs`
  marks sessions that are thinking. The playfulness is in the motion and the bots only; copy
  stays plain (Content rules). Reduced motion keeps the poses and drops the motion.
- **Inbox**: the queue as a DataTable, the selected request in a SideSheet-style inspector
  (docked right, no scrim, full screen below 900px, URL holds the selection), its A2UI surface
  rendered by `src/components/a2ui.jsx` with the footer buttons (one primary).
- **Usage**: one filter row (range Today, 7 days, 30 days; measure Cost or Output tokens, both in
  the URL) scoping everything below; four KpiTiles (cost with the change against the period
  before, output tokens, share of input from the cache, highest 5-hour plan use); a ChartPanel
  with columns per day (per hour today) stacked by agent in `chart-N`, drawn as SVG under the
  dataviz rules (24 px columns, 2 px surface gap, hairline `chart-grid`, legend, one direct label,
  hover and arrow-key readout, View as table); models as ranked bar rows in `chart-8`; accounts
  with plan limits as meters (brand, warning from 75 %, danger from 90 %, the share always
  printed); sessions as a DataTable. The cost is labelled an estimate at API list prices.
  The dark `chart-1`…`chart-5` steps are lighter than the dataviz lightness band (L up to 0.78
  against 0.70); they still pass the separation and contrast checks and stay as the agents'
  identity colours.
- **Sessions**: the TUI's Sessions tab as a DataTable with a totals row (cards below `sm`), one
  filter row above it (search, agent, Running only, sort; all in the URL), state as StatusBadges
  (Working, Needs you, Idle, Background, New, Ended) merged from the agents' live activity, the
  selected session in the SideSheet with Resume (primary), Delete (danger, confirmed in a
  `<dialog>`) and New session; results as toasts, failures inline.
- **Containers**: the TUI's Containers tab as a DataTable (one card per service below `sm`), the
  status words shared with the TUI (`tui/stackops.go`: Running, Up to date, Old image: recreate,
  Changed: apply …) as StatusBadges; operations as buttons per row, the global ones in the page
  header; operations that end agent sessions confirm in a native `<dialog>` naming every
  container affected and the sessions that end (danger action, Cancel focused); the output in
  the SideSheet with step progress (Stepper style) and the log in `data` type.
- **New session**: the broker's A2UI form in the inspector, from any page.
- **Feedback**: a danger banner while the broker cannot be reached, toasts bottom left for done
  actions, errors inline at the action, a polite live region for new requests.
- **Sign-in**: the inbox token (`BROKER_TOKEN`) once, typed or from stackctl's sign-in link or QR
  code (the token sits in the URL fragment, which browsers do not send); the browser then holds a
  signed, HttpOnly, SameSite=Strict session cookie for 30 days, valid until the token changes.
- **Security**: strict Content-Security-Policy (only same-origin scripts, styles and fonts; no
  library that injects styles), every text from Claude rendered as text, cookie-authenticated
  changes must be same-origin JSON. Dependencies are pinned to releases at least two weeks old.
- **Review gate**: screenshots in light and dark at 1440, 1100, 900 and 390 wide.
