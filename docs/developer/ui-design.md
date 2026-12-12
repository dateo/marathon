---
type: Reference
title: "UI design: stackctl and the web UI"
description: "How stackctl and the web UI apply the dateo Design System: the marathon mark and its rules, tokens, components, wording and accessibility rules."
tags: [design, dateo, stackctl, web-ui]
status: stable
generated: {by: claude-code/opus-5-5, at: "2026-12-11T17:55:00Z"}
---

# Design: stackctl (TUI) and the web inbox

Both follow the **dateo Design System** (https://claude.ai/artifact/SwsQrCASVHHSvWHdvetrtD):
its core applies in full (tokens, Content, Taste, Interface rules, UX laws, Review gate, the
general components). marathon is listed there as a dateo product, with its mark in the asset group
**marathon**. The product rules for Testudo and molekai do not apply here.

## Brand

marathon is a dateo product. Its mark is **Waypoint m**: a lowercase m in mid-stride, its last leg
lifted off the ground and a point where it lands. The name says what the stack does (it lets your
agents run); the point is where you come in, the one request that needs you. The point is the
family trait it shares with the dateo mark and molekai, drawn its own way. The mark was made with
the logo-design method the guide asks for (concepts, black first, tests at 16 px, one colour,
reversed) and follows the guide's Logo and DateoMark rules.

**Files** in `docs/images/brand/` (masters; the web UI serves copies from `broker/webui/public/brand/`):

| Use | File |
| --- | --- |
| README, docs, slides on light grounds; outside dateo's own channels | `marathon-wordmark-by-dateo-light.svg` (PNG: `…-light.png`) |
| The same on dark grounds, and the sign-in pane (`nav-bg`) | `marathon-wordmark-by-dateo-dark.svg` (PNG: `…-dark.png`) |
| Product header on light grounds | `marathon-wordmark-light.svg` |
| Web side navigation, the phone's top bar and error pages (`nav-bg`), dark mode | `marathon-wordmark-dark.svg` |
| Photos and colour you cannot control; one-colour print | `marathon-wordmark-white.svg`, `marathon-wordmark-black.svg` (and the `-by-dateo-` versions) |
| Symbol alone, 48 px and larger | `marathon-symbol-light.svg`, `-dark`, `-white`, `-black` |
| Symbol at 32 px and below (top bar on phones) | `marathon-symbol-small-light.svg`, `-dark`, `-white`, `-black` |
| Favicon, app and home-screen icon | `marathon-app-icon.svg`, `marathon-app-icon-180.png`, `-512.png`, `marathon-favicon-32.png` |

**Colour.** The m and its point in `brand` (`#1F5FD1`), "arathon" in `fg` (`#121823`), "by dateo"
in `fg-muted` (`#465163`). Dark grounds and `nav-bg`: the m in the dark `brand` (`#5C95F2`), the
text in the dark `fg` (`#E8ECF2`), "by dateo" in the dark `fg-muted` (`#B3BDCB`). One colour: all
`fg` (black file) or all white, "by dateo" at 75 % white. The app icon is the small cut in white on a
`brand` tile with a 22 % corner radius.

**Type.** The wordmark is IBM Plex Sans SemiBold (600), "by dateo" IBM Plex Sans Medium (500), both
outlined. The m replaces the first letter of the word and is drawn on Plex SemiBold's own stem,
x-height and spacing; never retype the wordmark or set the m next to a typed "marathon".

**Clear space** on every side: the point's diameter. **Minimum size**: symbol 16 px (the small cut
from 32 px down), wordmark 96 px wide, the lockup with "by dateo" 120 px wide (25 mm in print).

**Endorsement.** "by dateo" right-aligned under the wordmark, as the guide sets it: on the sign-in
page, in the README and wherever marathon appears outside dateo's own channels. Not in the top bar.

**Don't**: recolour the point apart from the m, move the point away from the last leg or join it to
the leg, give the m a third full leg, stretch or rotate, add gradients, shadows or outlines, put the
mark in a circle or shield, use the colour version on photos or busy grounds, or merge it with the
dateo mark. Do not use the Testudo, molekai or dateo marks for marathon, and never Anthropic's or
Claude's logos.

**TUI.** Terminals show no images: stackctl keeps the name in plain type, **marathon**, in its title
bar.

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
| `nav-bg`, `nav-fg`, `nav-fg-active` | the frame (TUI title bar, web side navigation and the phone's top bar), dark in both themes |
| `chart-1` … `chart-8` | agents as categories: `claude-N` is `chart-N`, everywhere (TUI, web, and the tmux status bar, there with `brand-ink` text). The local-model agents follow the five: `claude-local-1` … `claude-local-3` are `chart-6` … `chart-8` (in the tmux bar `agent-local-N`), so no two agents share a colour |

## Content

- Sentence case for titles, tabs, buttons and column headers ("Last active", not "LAST ACTIVE").
- No exclamation marks, no emoji, no em dashes in sentences; `…` for "in progress"; `›` instead of
  an arrow; curly quotes in interface text.
- Errors and empty states say what happened, what it means and what to do. Never "failed" or
  "Error: …": "The session broker at http://127.0.0.1:8791 does not answer (…). Requests still
  appear in the terminals. Press b to publish it or r to retry."
- Name the session's agent "the agent", never "Claude": agents may run on other providers
  ("Send to the agent", "Message to the agent"). Claude accounts, Claude Code and the Claude API
  keep their names.
- Empty states have a plural title and one sentence: "No waiting requests", "No sessions".
- Numbers: thousands separators (8,412), compact counts with a non-breaking space (611 k, 2.8 M),
  durations with units (45 s, 3 min, 2 h 5 min, 4 days); relative times end in "ago".

## State words (StatusBadge)

Colour is never the only signal: every state has its word.

| Where | Words |
| --- | --- |
| Containers | Running, Not created, Exited, Restarting · Up to date, Update available, Old image: recreate, Not built, Not pulled · In sync, Changed: apply |
| Sessions | Needs you, Interrupted, N open points, Ended, New, Working, Background, Idle (in that order of precedence; one definition in `lib/sessionstate.js` for the Sessions page, the conversation, the Agents page's faces and the team board's dots) |
| Inbox | Decision (`warning`), Question (`brand`), Idle (`success`), Interrupted (`danger`) · Sending…, Not delivered |
| Accounts | Not logged in, Not running · Local model: … (a local agent, in `info`) |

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
- **Navigation**: from 640 px a side navigation on the left (`src/components/sidenav.jsx`, `nav-bg`)
  instead of a top bar. Expanded (240 px): the wordmark, the pages with a lucide icon and their
  name (the current one `nav-hover` with a 2 px `brand` edge, Inbox with its count in `warning`;
  under **Sessions** one indented subitem per agent with a tmux, SquareTerminal icon and "tmux",
  the open one `nav-hover`; Sessions counts as current on a conversation and a terminal too),
  then **Running sessions** (on a terminal, the session tmux shows is the current row), then the connection state and Sign out. Collapsed (56 px): icons
  with tooltips, the count as a dot badge, one dot per session as in the session rail. The
  collapse button sits at the top; the choice is kept per browser, and screens below 1100 px start
  collapsed. **Running sessions** is the session rail's list (agents by chart colour, titles,
  current steps, "waiting"; team actions stay in the rail): a row opens the conversation, its terminal icon the
  session's tmux window, the agent's name its whole tmux session, from every page. Below 640 px
  the top bar (symbol and Sign out on the conversation) and the bottom tab bar stay; the tab
  bar's **More** sheet lists the running sessions too.
- **Agents** (the start page): every agent as a card in its chart colour, every running
  session as a face (`<boop-face>` from `boopface`, flat 2D) at its desk with a speech bubble
  saying in plain words what it does, and its current step under the title. The head takes the
  agent's chart colour (`fg-muted` grey until the theme's colour is known); the expression
  follows the session: working `think` and background `waiting-wave` loop until the mood
  changes, waiting `wary`, interrupted `failure`, finished `success`, new `wake`, idle `idle`,
  after 10 minutes idle it sleeps. A waiting session also gets a Hand badge and offers Answer;
  one waiting only on its screen says "Waits for you in the terminal" with Claude Code's reason.
  `thinking-orbs` marks sessions that are thinking. Per agent: **Not logged in** with **Log in**,
  or **Local model: …**, and a **Stopped by restart** box (warning tint) with Resume, Resume all
  and Forget. The playfulness is in the motion and the faces only; copy stays plain (Content
  rules). Reduced motion keeps the expressions and drops the motion.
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
  printed); team tasks (shown once a session in the range worked on a phei task) with a
  definition list of cost per done task, the same with the failed tasks' cost, the cost of failed
  tasks and the share of finished tasks that were done, above a DataTable of tasks with their
  state as a StatusBadge (Done success, Failed danger, Working and Starting info, Needs approval
  warning, Open, Cancelled and Unknown neutral); sessions as a DataTable. The cost is labelled an
  estimate at API list prices.
  The dark `chart-1`…`chart-5` steps are lighter than the dataviz lightness band (L up to 0.78
  against 0.70); they still pass the separation and contrast checks and stay as the agents'
  identity colours.
- **Sessions**: the TUI's Sessions tab as a DataTable with a totals row (cards below `sm`), one
  filter row above it (search, agent, Running only, sort; all in the URL), state as StatusBadges
  (see [State words](#state-words-statusbadge)) merged from the agents' live activity, the
  selected session in the SideSheet with Resume (primary), Delete (danger, confirmed in a
  `<dialog>`; also for a running session whose turn has finished, which is ended first, never
  for one that is working) and New session; the SideSheet title renames in place (pencil, Enter saves, Esc
  cancels, empty goes back to Claude Code's title) and a running session shows "Now:" with its
  current step; results as toasts, failures inline.
- **Containers**: the TUI's Containers tab as a DataTable (one card per service below `sm`), the
  status words shared with the TUI (`tui/stackops.go`: Running, Up to date, Old image: recreate,
  Changed: apply …) as StatusBadges; operations as buttons per row, the global ones in the page
  header; operations that end agent sessions confirm in a native `<dialog>` naming every
  container affected and the sessions that end (danger action, Cancel focused); the output in
  the SideSheet with step progress (Stepper style) and the log in `data` type.
- **Containers, Local model**: a card above the services, one radio per model the local model
  server offers (with its context length and an "in use" badge); a stale choice and an
  unreachable server are said in a sentence.
- **New session**: the broker's A2UI form in the inspector, from any page, in the order you decide:
  the agent (by its given name with the id, "Shop builder (claude-2)"; without one in the link,
  the one with the most plan usage left before its reset, with a short note why), the Team (chips, when phei has standing teams for the agent), then Tabs
  **New session** (Folder: the agent's working folder, recent session folders, its repositories,
  searchable; a path typed in the search that is in no folder of the list is the folder) and **Continue earlier** (the agent's
  sessions that do not run, searchable, the newest chosen), "Also give access to" (checkboxes for
  the suggested folders; its search adds typed paths with Enter or Add), the first prompt, and chips for
  Model, Permission mode and Effort (Default first). Each tab has its own primary button (Start
  session, Continue session); only the shown tab's reaches the footer. Choosing another agent
  loads its form and carries over what was typed and chosen. After the start the page goes to the
  new session's terminal window. The A2UI renderer draws `Tabs`, `filterable` ChoicePickers (a
  search field; chosen options stay listed) and a visible label on chip pickers that have one
  (open-point answers name themselves through `@accessibility` instead). The side panel moves
  above an on-screen keyboard that covers the page (iOS Safari, `visualViewport`).
- **Teams**: phei's teams as Cards: standing teams (Badge `info`) with their agents as chips,
  leader, spawn rule and open tasks, Edit and Delete (confirmed); teams the agents formed
  (Badge `neutral`) read-only. Members as rows: agent chip, role badge (leader `success`), peer
  state, and a "spawned" badge with the task title. New team and Edit in the SideSheet.
- **Channels**: read-only. "Running now" lists phei's channels with an internal (`success`),
  external cloud (`warning`) or unknown (`neutral`) badge and their capabilities in words; "Add a
  channel" has one collapsed section per missing channel with the `phei/channels.yaml` snippet,
  the secrets for `phei/phei.env` and a link to phei's docs.
- **Artifacts**: the library as rows (title, account, agent, relative time, file count) with a
  StatusBadge for the copy (`success` current, `warning` outdated or may be incomplete, `neutral`
  link only) and a filter field; "Add older artifacts" is a Card with one row per agent and a
  ConfirmDialog, since it spends that account's tokens. An artifact opens on its own route
  (`#/artifacts/<slug>`): title with its badge, On claude.ai, Open the copy and, for admins,
  Remove the copy (`danger`, confirmed); the copy in a sandboxed iframe (75 dvh, no
  `allow-same-origin`), Files and History as two Cards.
- **Composer files**: a ghost icon button (Paperclip) left of the box opens the file picker
  (photo library and camera on a phone); files dropped anywhere on the conversation (a dashed
  `brand` overlay says "Drop to add to your message") or pasted into the box join the message.
  Each is a chip above the box with a 36 px thumbnail (a `blob:` URL) or a file icon, its name
  and size, a spinner while it uploads, a `danger` ground with the reason when it failed, and
  ×; two chips share a row on a phone. Send waits for the uploads. In the conversation the
  files of a message are chips under the bubble that open the file viewer.
- **File viewer** (`view.html`): a sticky top bar with agent and path, and for Markdown and HTML
  a two-button group **Preview | Code** (Eye, Code2; the pressed one `brand-soft` and bold,
  `aria-pressed`) and, for HTML, a ghost **Open page**. Code is a table of numbered lines,
  highlighted with the chat's highlight.js classes, the `:line` row on `warning-soft`. Markdown
  previews with the chat's Markdown in document mode (real `h1` to `h6`, the first two
  underlined) in a 48 rem column; HTML fills the rest of the window in a sandboxed iframe on
  white.
- **Session rail and switcher**: beside the Conversation and the Terminal on a phone (from 640 px
  the side navigation holds the sessions), a 44 px rail (agent
  number in its chart colour, one dot per session: `warning` pulsing when waiting, `brand` when
  working, `line-strong` when idle) that opens to 260 px on hover (300 ms) or **»**, and can be
  pinned. Open, it shows titles, current steps, "waiting", terminal links and team actions.
  Keyboard switching on every page (matched by `e.code`, so any layout): Alt+` recent list,
  Alt+K search overlay, Alt+↑/↓ previous and next; the recent order is per browser.
- **Back from the Conversation**: its route carries the page it was opened from
  (`#/chat/<agent>/<session>?from=<page>`), and the back arrow returns there: the Agents page,
  an inbox item, the Sessions list with its filters, the Usage page. Switching to another
  conversation (rail, switcher, terminal) keeps the first one's `from`; the Terminal's Back
  returns to the Conversation with it. Without `from` (an old link) the arrow opens the session's
  details on the Sessions page.
- **Terminal** (`#/terminal/<agent>?pane=%N&back=…`): an agent's tmux inside the page, beside
  the navigation, which lists each agent's tmux under **Sessions**. The terminal itself is
  `/terminal.html` in a same-origin frame (`components/terminalframe.jsx`): xterm.js on `nav-bg`,
  the session's title in the header, a key bar on touch, links clickable (http and https only;
  an OSC 8 link confirms its target first), tmux copies to the clipboard with a "Copied" badge
  when they follow a key, click or touch within 2 seconds (otherwise **Show the agent's text**),
  every paste stripped of control characters and confirmed when it has several lines
  (`lib/termpaste.js`), the session rail below 640 px; each view is
  its own grouped tmux session. The frame reports the tmux window it shows and the address follows
  without reconnecting; a new address from the navigation goes to the frame as a message.
- **Settings**: the `.env` keys in groups (Speech to text and Docker for agents have their own),
  each with the field its values call for, as the host worker describes it (`tui/envinput.go`):
  a Switch (radix-ui) for on/off keys, a native drop-down for a fixed set of values (with a short
  label, and a value outside the set kept and named), a number field with its range, a URL field,
  else text; secrets a write-only password field. A key missing from `.env` shows its default.
  A key the web UI may not change (`locked` from `/api/env`) shows its value as text with
  "Decides what the host mounts or runs: change it in stackctl on the host", and is never sent.
- **Side panel width**: `clamp(560px, 40vw, 960px)` above 900 px, full screen below. Dragging its left edge (or the arrow keys on it) resizes it, as it does the pane beside a conversation (`min(46vw, 780px)` from 1024 px); each width is remembered in the browser, keeps 360 px for the pane and the page, and a double-click restores the default (`components/resize.jsx`).
- **Feedback**: a danger toast once the broker has not answered for 10 s (a single failed
  request, such as a phone waking up, retries at once and says nothing), toasts bottom right (left
  of an open side panel; each has a close button, the broker notice too) for done actions, errors inline at the action, a polite live region for new requests.
- **Sign-in**: the inbox token (`BROKER_TOKEN`) once, typed or from stackctl's sign-in link or QR
  code (the token sits in the URL fragment, which browsers do not send); the browser then holds a
  signed, HttpOnly, SameSite=Strict session cookie for 30 days, valid until the token changes.
- **Security**: strict Content-Security-Policy (only same-origin scripts, styles and fonts;
  images also from `data:` and `blob:`). The
  one library that injects styles, BoopFace, is allowed exactly its inline styles by SHA-256 hash
  (with `'unsafe-hashes'` for its attribute style); a test renders a real face and checks each
  hash, so an update that changes them fails the build. `/terminal.html` keeps
  `'unsafe-inline'` styles for xterm.js, and only the web UI's own origin may frame it.
  Code blocks use the GitHub highlighting palette, one set per theme (`index.css`). Mermaid diagrams (`mermaid` code blocks in Markdown, `components/mermaid.jsx`) show as an `<img>`
  of their SVG from a `data:` URL, where the SVG's own `<style>` applies. Every text from an agent rendered as text,
  cookie-authenticated changes must be same-origin JSON. Dependencies are pinned to releases at least two weeks old.
- **Review gate**: screenshots in light and dark at 1440, 1100, 900 and 390 wide.
