# Web UI audit against the dateo Design System

State of `broker/webui` on `main` at `b515002`, checked on 2026-12-18 against the dateo Design System (local copy of `dateo/dateo-design-system`: Interface rules, Taste, UX laws, Mobile, Component architecture, Vocabulary, Review gate and the component cards). This is the audit only: no UI code was changed.

The design system's own audit of 2026-12-08 (`audit/change-requests.md`, CR-marathon-01 … -26) is the starting point. Every web item from it was checked again against the current code; the ones still open are listed below with their CR number, and new findings have none.

## How it was checked

- `npm ci` installed `@dateo/tokens` 0.1.2 without problems. The dev server ran with `npm run dev -- --host 0.0.0.0 --port 3002` and was opened with the Playwright MCP browser at 1440 × 900 and 390 × 844, light and dark.
- There is no broker in this environment (Vite proxies `/api` to `127.0.0.1:8791`). Playwright answered `/api/session`, `/api/me`, `/api/activity`, `/api/inbox` and `/api/new-session` with fixtures (three agents, three sessions, a permission request, a question and a finished turn). Every other endpoint answered `503`, so those pages show their **error state**, not their data.
- Contrast was measured in the browser (WCAG ratio of each text node against its ground). Desktop targets were measured in the browser. Coarse-pointer sizes were read from the code: the Playwright MCP browser cannot emulate `pointer: coarse`.
- Screenshots were removed from the repository to keep it small. They stay at commit `1f3b053`: [`docs/ui-audit/`](https://github.com/dateo/marathon/tree/1f3b05302387d5aee636787c08cc6cfb4d9598aa/broker/webui/docs/ui-audit). Names: `<page>-desktop.png`, `<page>-phone.png`, `-dark` for the dark theme; each theme's before/after shots are in its PR.

**Not seen with real data** (error state only): Sessions, Usage, Containers, MCP servers, Teams, Artifacts, Channels, Settings, Sign-in settings, the conversation's transcript and live pane, and the terminal (no WebSocket). Findings on those pages come from the code.

## Severity

- **P1**: hurts a daily task (inbox, request, conversation, agents) on the phone or for keyboard and screen-reader users. Review gate groups 1 and 2; they block.
- **P2**: a departure users notice or that makes later fixes harder (tokens, states, motion, navigation).
- **P3**: consistency and polish.

| Severity | Findings |
| --- | --- |
| P1 | 8 |
| P2 | 12 |
| P3 | 10 |
| **All** | **30** |

## Findings, ranked by user impact

### P1

#### F01. The request panel's answer buttons sit on the iPhone home indicator (CR-marathon-01)
- **Where**: request panel (inbox `#/inbox/r/<id>`), New session panel; `src/components/panel.jsx:54`
- **Rule**: Mobile §4.5 (`env(safe-area-inset-bottom)` on every fixed footer); Review gate › Mobile "Safe areas respected".
- **Seen**: `ui-audit/inbox-request-phone.png`, `ui-audit/new-session-phone.png`. The footer is `py-3` only; the panel is fixed to `bottom-0`. Allow, Deny and Start are the phone's most-used buttons.
- **Fix**: `pb-safe` on the footer (and on the body when there is no footer) below 900px.
- **Status**: Fixed in #129 (theme 2): the panel footer is `pb-safe`, a panel without a footer pads its body; the inset falls away while the keyboard is open.

#### F02. Escape closes the request panel and loses a typed answer; the More sheet is not a history entry (CR-marathon-11)
- **Where**: `src/components/panel.jsx:37-41`; `src/components/tabbar.jsx:17-24`
- **Rule**: SideSheetStates (Esc leaves edit, asks before discarding); Mobile §3.3 (Back closes the topmost layer; each open layer is a history entry); Interface rules › Forms (unsaved edits warn).
- **Seen**: the window-level `keydown` listener calls `onClose` for every Escape, also from a filled `<textarea>`. The More sheet opens with `showModal()` and no `pushState`, so the phone's Back leaves the page instead of closing the sheet.
- **Fix**: ignore Escape from a field with content (or ask "Discard your answer?"); push a history entry when the More sheet opens and close it on `popstate`.
- **Status**: Fixed in #133 (theme 5): Escape from a field with text keeps the panel; every open layer (dialog, command palette, popover sheet, More sheet, lightbox, diagram, live pane) is a history entry that Back closes (`src/lib/history.js`); closing a panel goes back instead of pushing its page again. Back with a typed answer still closes without asking; since #134 (theme 6) Back, Close or Escape with an unsent answer asks "Discard your answer?" (Keep editing, Discard) and Keep editing restores the history entry.

#### F03. Tabs have `role="tab"` but no arrow-key navigation
- **Where**: New session form `src/components/a2ui.jsx:92-94`; Teams `src/pages/Teams.jsx:97,168`; live pane `src/components/livepane.jsx:443-445`
- **Rule**: Tabs card (WAI-ARIA tabs: arrows move, one tab stop); Review gate › Familiar interactions; Interface rules › Accessibility.
- **Seen**: `ui-audit/new-session-desktop.png`. None of the three tablists handles ArrowLeft/ArrowRight/Home/End, and every tab is its own tab stop. Three tab looks and two segmented controls (`src/pages/Usage.jsx:61-70`, `src/pages/Sessions.jsx:165-178`, `src/pages/Viewer.jsx:124-127`) are drawn by hand (CR-marathon-17).
- **Fix**: add shadcn `Tabs` (Radix) themed per the Tabs card and a `SegmentedControl` (`ToggleGroup`), and use them in all five places.
- **Status**: Fixed in #131 (theme 3): `ui/tabs.jsx` (one tab stop, arrows, Home/End) in the New session form, Teams and the live pane; `SegmentedControl` (`ui/toggle-group.jsx`) for Usage, Sessions and the Viewer.

#### F04. The Alt+K session finder and the team picker are not dialogs
- **Where**: `src/components/switcher.jsx:185` (team picker), `src/components/switcher.jsx:203-234` (`SearchOverlay`)
- **Rule**: CommandPalette card; Interface rules › Focus (visible 2px ring, never `outline: none` without replacement) and › Stacking (`layer-overlay`, `scrim`).
- **Seen**: plain `div`s with `fixed inset-0 z-50 bg-black/30`: no `role="dialog"`, no `aria-modal`, no focus trap (Tab leaves the overlay into the page behind), no listbox semantics for the results (`aria-activedescendant`), and the search field uses `outline-none` with only a 1px border colour change as focus.
- **Fix**: shadcn `CommandDialog` (cmdk in a Radix Dialog) themed per CommandPalette, full screen on phones (Mobile §5).
- **Status**: Fixed in #131 (theme 3): the Alt+K finder is a `CommandDialog` (modal, focus kept inside, combobox with `aria-activedescendant`, full screen on phones). Left: the hold-Alt recent list stays a non-modal listbox, since a dialog would take the keys from the terminal.

#### F05. Sidebar text fails contrast in the light theme
- **Where**: `src/components/sidenav.jsx:112,125,127`; session rows in `src/components/switcher.jsx` (step line, "waiting")
- **Rule**: Review gate › Visual "text 4.5:1".
- **Seen**: measured on `#/agents` and `#/inbox/r/r1` (`ui-audit/agents-desktop.png`): "Running sessions", "tmux", the session's step and "1 waiting" are `text-faint` (3.28:1) and `text-warning` (3.23:1) on `nav-bg`. The navigation is dark in both themes, but these classes take the light theme's ink. Dark theme passes.
- **Fix**: on `nav-bg` use only the `nav-*` tokens (`nav-fg`, `nav-fg-active`) and a warning ink that holds 4.5:1 on `nav-bg`; add a contrast check to the Playwright walk.
- **Status**: Fixed in #128 (theme 1): only `nav-*` inks on `nav-bg`; the waiting counts are pills that hold 4.5:1.

#### F06. The phone's session rail is 24px dots and a 16 × 20px "»" that opens on hover (CR-marathon-05)
- **Where**: conversation and terminal on phones; `src/components/switcher.jsx:54-60,88`
- **Rule**: Mobile §4.1 (`target-touch` 44px), §4.2 (nothing only on hover).
- **Seen**: `ui-audit/chat-phone.png`, `ui-audit/terminal-phone.png`. It is the only session switcher inside a conversation.
- **Fix**: 44px rail buttons with a coarse pointer, or a "Sessions" button in the conversation header that opens the list as a bottom sheet.
- **Status**: Fixed in #129 (theme 2): the rail opens on hover for a mouse only and on tap for a finger; every rail control is `target-touch` with a coarse pointer.

#### F07. Errors appear as toasts that vanish; toasts are not held on hover or focus (CR-marathon-06)
- **Where**: `src/components/common.jsx:84-126`; error toasts in `src/components/stop.jsx:23`, `src/pages/Artifacts.jsx:54,107`; the broker outage as a toast in `src/App.jsx:183-187`
- **Rule**: Interface rules › Motion and feedback ("Errors are never toasts and never vanish on a timer"; toast held while hovered or focused; one at a time); Toast and Feedback cards; Mobile §5 (above the bottom navigation, never over the composer).
- **Seen**: passing toasts close after 5 or 10 s whatever the pointer does; up to four stack; the close button is 24px (`size-6`) also on touch; on phones the stack sits at a fixed `72px` above the bottom, over the composer and the panel footer where there is no tab bar.
- **Fix**: shadcn `Sonner` (or the existing Toaster) with hold on hover and focus, one visible at a time, 44px close on coarse pointers, offset from the dock; errors inline next to their action, the broker outage as a Banner.
- **Status**: Fixed in #132 (theme 4): Toast spec (one at a time, 5 s, held on hover and focus, polite host, 44px Dismiss, dock above the composer and panel footer); errors inline or as a banner. Running host jobs stay live notices until there is an activity centre.

#### F08. After New session a phone lands in the xterm terminal (CR-marathon-09)
- **Where**: `src/App.jsx:297-303`
- **Rule**: Mobile §1 (phone task flow: conversations, not the terminal); UX laws › Peak-End.
- **Fix**: with a coarse pointer open the conversation (`openChatWhenReady`) as for local agents; keep the terminal on desktops.
- **Status**: Fixed in #133 (theme 5): on a phone (below 640px or a coarse pointer) New session opens the conversation; desktops open the terminal in place of the panel.

### P2

#### F09. The Tailwind theme maps colours only; layout, motion and stacking tokens are unused
- **Where**: `src/index.css:9-51`, and every user of the raw values
- **Rule**: Review gate › System "Only tokens: no raw colours, radii, shadows, font sizes or durations"; Interface rules › Stacking (`layer-*` only, never a raw z-index); Component architecture › Checks in every product (token lint).
- **Seen**: `@dateo/tokens` 0.1.2 ships `--layer-*`, `--duration-*`, `--target-touch`, `--row-h-touch`, `--bottomnav-h`, `--sidebar-w`, `--marker-w`, `--scrim`, `--control-border`, `--focus` and `--font-size-input-touch`, but `@theme inline` maps none of them, and no file uses them (0 matches). Instead:
  - 17 raw z-indexes: `App.jsx:249,251`, `common.jsx:121`, `panel.jsx:44`, `tabbar.jsx:37`, `sidenav.jsx:70`, `switcher.jsx:57,185,214`, `Chat.jsx` (z-30, z-40), `Terminal.jsx` (z-30), `termclip.jsx` (z-40), `resize.jsx` (z-10), `charts.jsx` (z-10), `Viewer.jsx` (z-10), `ui/table.jsx:14` (`z-[1]`).
  - 8 × `duration-150` instead of `duration-in`/`duration-out`/`duration-panel` (`ui/button.jsx:9`, `ui/table.jsx:22`, `sidenav.jsx:70`, `switcher.jsx:57`, `a2ui.jsx`, `charts.jsx`, `Usage.jsx` × 2), and `--ease-ui` written out in `index.css:51`.
  - Scrims written by hand: `bg-black/30` (`switcher.jsx:185,214`), `color-mix(... nav-bg 45%/60%)` (`ui/dialog.jsx:21`, `tabbar.jsx:48`), `bg-white` for the QR code (`Settings.jsx:89`, the guide has `qr-ground`), `border-white/10` on the navigation (11 places).
  - 30 arbitrary font sizes `text-[Npx]` (most in `markdown.jsx` 7, `Settings.jsx` 6, `Login.jsx` 4); the type utilities in `index.css:54-61` repeat sizes the tokens have as `--font-size-*`.
  - Side navigation 240px wide with a 2px inset marker (`sidenav.jsx:70,91`, `index.css:143`) instead of `sidebar-w` (248) and `marker-w` (CR-marathon-14).
- **Fix**: map these tokens in `@theme inline` (`--z-*`/utilities for layers, `--duration-*`, `--spacing-target-touch` …), then replace the raw values; add a lint (grep in `npm test`) that fails on `z-\d`, `z-\[`, `duration-\d`, `text-\[\d+px\]`, `bg-black`, `bg-white`.
- **Status**: Fixed in #128 (theme 1): layer, duration, size, scrim, focus and type tokens in `@theme inline`; raw values replaced; `src/tokens.lint.test.js` rejects raw z-index, durations, easing, px font sizes, black/white and hex.

#### F10. Coarse-pointer targets at 40px or less (CR-marathon-08)
- **Where**: 9 × `pointer-coarse:min-h-10` (`Chat.jsx:136,168`, `Viewer.jsx:127`, `Usage.jsx:66`, `code.jsx:103` Copy, `Sessions.jsx:165,171,174,178`); Switch 20px high (`ui/choice.jsx:35`); toast close 24px (`common.jsx:107`); the terminal page's key row at 36px (`Terminal.jsx:308`)
- **Rule**: Mobile §4.1 (`target-touch` 44px, `space-2` apart); Review gate › Mobile.
- **Fix**: `pointer-coarse:min-h-11` (or the mapped `target-touch`) everywhere; the Switch gets a 44px hit area through its label row; the lint from F09 rejects `min-h-10` after `pointer-coarse:`. The terminal key row is in `Terminal.jsx` (React, not xterm); ask before changing it.
- **Status**: Fixed in #129 (theme 2) and #130: `pointer-coarse:min-h-target-touch` everywhere, `touch-hit` for the Switch and the toast close, 44px terminal keys; the lint rejects raw coarse-pointer sizes.

#### F11. Desktop targets under 24px in the side navigation
- **Where**: `src/components/sidenav.jsx:109` (agent tmux links, 20px high), `src/components/switcher.jsx:85-95` (session rows, 17px high)
- **Rule**: Interface rules › Touch, pointer and layout (`target-min` 24px, WCAG 2.2); UX laws › Fitts.
- **Seen**: measured at 1440px on every page (`ui-audit/agents-desktop.png`, left column).
- **Fix**: rows at least `control-h-sm` (28px).
- **Status**: Fixed in #129 (theme 2): session rows, agent buttons and terminal links in the side navigation are at least `control-h-sm` (28px).

#### F12. Information only in `title` tooltips: 194 `title=` attributes (CR-marathon-15, was 166)
- **Where**: e.g. absolute times `src/pages/Inbox.jsx:26,45,84`, the full session title `Inbox.jsx:83`, the agent id `src/components/common.jsx:14`, session rows `switcher.jsx:88`, disabled-button reasons `src/pages/Panels.jsx:31,33`
- **Rule**: Mobile §4.2 and Review gate › Mobile ("no `title`-only text"); Tooltip card (never the only place). Icon-only buttons need a real Tooltip, not `title`.
- **Fix**: shadcn `Tooltip` for icon buttons (with `aria-label` kept), tap-to-reveal `Popover` for truncated values on touch, the reason for a disabled button as text next to it.
- **Status**: Fixed in #134 (theme 6): disabled reasons are text next to their control with `aria-describedby` (Send, Add photos or files, Dictate, Stop, the request panel's links, Containers, Sessions, MCP, Sign-in, agent count, Artifacts); side navigation and session list use `Tip` and labelled dots; Usage has an Exact figures switch; the live view wraps long values. Left: titles that repeat text shown elsewhere (request times and session titles in the panel, the agent id on the Agents page), and title-only values in tables, chat file chips, message times and a few badges (tables in theme 7). Since #135 the tables' hover titles only repeat values shown elsewhere (the session's panel, the conversation).

#### F13. The More sheet and the tab bar differ from Mobile §3.2
- **Where**: `src/components/tabbar.jsx:27-83`
- **Rule**: Mobile §3.2 (More is the full sidebar on `nav-bg`, the complete map incl. the bottom-nav items, rows `row-h-touch`, a Back entry; badge on `danger` with `brand-ink`, active item with a `marker-w` `brand` bar); Interface rules › Typography (sentence case).
- **Seen**: `ui-audit/more-sheet-phone.png`: the sheet is `bg-surface` in a two-column grid without icons; Agents, Inbox and Sessions are missing from it; "RUNNING SESSIONS" is uppercase; Sign out is a red row at the end. The Inbox badge is `bg-warning text-surface text-[11px]`; the active tab has no top marker.
- **Fix**: one sheet built from `NAV_PAGES` (same groups, order and icons as `sidenav.jsx`) on `nav-bg`, as a shadcn `Sheet` (side bottom) or `Drawer`; badge and marker per the spec.
- **Status**: Fixed in #133 (theme 5): the More sheet is the side navigation's full map on `nav-bg` (icons, same order, tmux per agent, running sessions, Sign out last, `row-h-touch`); attention counts on `danger` with `brand-ink` (99+) in the tab bar, sheet and sidebar; brand marker on the active tab's top edge. Groups are not collapsible yet.

#### F14. The phone's top bar carries no page title and puts Sign out on the main tasks
- **Where**: `src/App.jsx:251-270`; conversation header `src/pages/Chat.jsx` (header above `BrowserBar`)
- **Rule**: Mobile §3.1 (symbol, page title, at most two actions, then ⋯; Back on child pages); UX laws › Fitts ("destructive actions far from the primary one").
- **Seen**: `ui-audit/chat-phone.png`, `ui-audit/inbox-request-phone.png`, `ui-audit/terminal-phone.png`: on the conversation, the request panel and the terminal a 52px bar shows only the symbol and a Sign out icon; the conversation adds its own header below it, so two bars take 120px and the title is cut to "Fix the logi…".
- **Fix**: on child pages the top bar becomes Back + title + up to two actions; Sign out only under More.
- **Status**: Fixed in #133 (theme 5): the phone top bar has the page title and Find a session, Sign out is only under More; the conversation and the terminal keep one bar of their own, and the side panel is a full-screen child page with Back. Top safe area added.

#### F15. Loading, empty and error states are mixed and drawn three ways
- **Where**: `src/pages/Sessions.jsx:136,144`, `src/pages/Containers.jsx:119,135`, `src/pages/MCP.jsx:237,249`, `src/pages/Usage.jsx:183,198`, `src/pages/Chat.jsx` (loaded/error/busy lines in the log), `src/components/a2ui.jsx:58` with `src/pages/Panels.jsx:74`
- **Rule**: LoadingStates, RegionState and EmptyState cards; Review gate › Content ("Every empty state, error and loading state from the catalogue, with a next action"); Component architecture › State (all states through the shared components).
- **Seen**: `ui-audit/sessions-desktop.png`, `ui-audit/containers-desktop.png`: the header still says "Asking the host…" under a red error line. `ui-audit/usage-phone.png`: the same error is a neutral EmptyState with an info icon. `ui-audit/chat-desktop.png`: an error box and "Thinking…" with a spinner at the same time. A request without an A2UI form renders no panel at all (blank screen on a phone; seen with a fixture item without `a2ui`).
- **Fix**: one `RegionState` (loading skeleton, empty with next action, error with Retry and the last update time) used by every page; the request panel falls back to its facts and session links when the form is missing.
- **Status**: Fixed in #132 (theme 4): `RegionState` on Sessions, Containers, MCP, Usage, Inbox and the conversation; the broker outage is one `Banner`; a request without a form shows its facts. Teams, Channels, Settings and Sign-in keep their text placeholders for now.

#### F16. Reduced motion stops spinners; endless motion elsewhere (CR-marathon-22)
- **Where**: `src/index.css:80-82`; `src/pages/Agents.jsx:85` (`animate-bounce` on the waiting badge), `animate-pulse` dots in `switcher.jsx:17`, `teamboard.jsx:21`, `livepane.jsx:86,257`, `Chat.jsx:499`, `chatmedia.jsx:124`, `dictate.jsx:71`; skeletons `Usage.jsx:487-489`
- **Rule**: Interface rules › Motion and feedback (spinner and Trace shimmer fall back to a static icon plus label; skeleton shimmer 1.4s `bg-subtle`→`bg-sunken`); Interface rules › Animation ("No auto-playing motion over five seconds without pause"); Taste › Motion.
- **Seen**: `ui-audit/agents-desktop.png` (the hand badge bounces for as long as the agent waits).
- **Fix**: drop the global kill switch for the reduced-motion table (static busy icon plus label); the waiting badge and live dots static; the skeleton uses the shimmer from LoadingStates.
- **Status**: Fixed in #132 (theme 4): reduced-motion table in `index.css` instead of the kill switch; no bouncing badge or pulsing live dots; `.skel` shimmer.

#### F17. Implementation words in the interface
- **Where**: "Tmux pane %5" in the request facts `src/pages/Panels.jsx:83`; "Goes to tmux %4 as if typed there." `src/pages/Chat.jsx:322`; "relay" in `src/pages/MCP.jsx:218,252` and `src/pages/Artifacts.jsx:72`; "Not delivered" `src/pages/Panels.jsx:45`, `src/pages/Inbox.jsx:54,81`; "its tmux pane closed" `src/pages/Sessions.jsx:285`
- **Rule**: Vocabulary; the marathon product entry ("never hooks, panes, deliveries or relays in the interface").
- **Seen**: `ui-audit/inbox-request-phone.png`, `ui-audit/chat-phone.png`.
- **Fix**: "Terminal window 5" (or drop the row), "Goes to the session's terminal as if typed there", "the agent image is too old", "Not sent".
- **Status**: Fixed in #134 (theme 6): Terminal instead of tmux and panes, the agent image instead of the relay, Not sent, received; the pane row is gone from the request facts. The terminal's key legend still names tmux keys (^b), as expert help.

#### F18. Stop is a separate default button on the running line (CR-marathon-21)
- **Where**: `src/pages/Chat.jsx:524`, `src/components/stop.jsx:27`
- **Rule**: ConversationThread card (Send becomes Stop, `danger-outline`, while the agent works).
- **Fix**: swap Send for Stop in the composer while busy; the running line keeps only the step.
- **Status**: Fixed in #132 (theme 4): Stop is danger-outline and takes Send's place in the composer while the box is empty.

#### F19. The new-request toast names the agent's id and uses other words than the inbox (CR-marathon-10)
- **Where**: `src/App.jsx:163`
- **Rule**: Content (same word everywhere); Mobile §6.
- **Fix**: the agent's given name (`useAgentLook`) and the KindBadge word ("Decision", "Question", "2 open points").
- **Status**: Fixed in #132 (theme 4): "Decision from Kim: …".

#### F20. Hand-built Dialog: centred on phones, actions not stacked
- **Where**: `src/components/ui/dialog.jsx:21-29`, also `src/components/agentlook.jsx:38`
- **Rule**: Dialog card; Mobile §5 (bottom-aligned, `space-4` margins, actions stacked full width, primary at the bottom).
- **Fix**: shadcn `Dialog`/`AlertDialog` themed per the card (keep the native-dialog CSP reason in mind: Radix injects no `<style>` tags), with the phone layout.

### P3
- **Status**: Fixed in #131 (theme 3): shadcn's Dialog parts and `ConfirmDialog` as the AlertDialog on the native `<dialog>` (CSP), bottom-aligned on phones with stacked full-width actions.

#### F21. Inbox, request panel, terminal and viewer have no `h1` (CR-marathon-18)
- **Where**: `src/pages/Inbox.jsx:16-19` (its title "Waiting requests" is an `h3` via `CardTitle`), `src/pages/Terminal.jsx`, `src/pages/Viewer.jsx`
- **Rule**: Interface rules › Accessibility (one `h1` per page, headings in order).
- **Seen**: `ui-audit/inbox-phone.png`.
- **Fix**: `h1` "Inbox" (visible from 640px, `sr-only` on phones), the card title as `h2`.
- **Status**: Fixed in #134 (theme 6): one `h1` per page (Inbox, terminal, file viewer added), card titles `h2`, no heading in the side navigation before the `h1`, More sheet `h2` with `h3` sections; `src/headings.test.jsx` checks every page.

#### F22. `theme-color` is `bg-page` while the phone's top bar is `nav-bg` (CR-marathon-19)
- **Where**: `index.html:6`, `src/App.jsx:83-86`
- **Rule**: Interface rules › Theming; Mobile §6.
- **Seen**: `ui-audit/inbox-phone.png` (light status bar over the dark top bar on a real phone).
- **Fix**: two `theme-color` metas; `nav-bg` below 640px.
- **Status**: Fixed in #133 (theme 5): two `theme-color` metas, `nav-bg` below 640px and `bg-page` wider, repainted per theme from the tokens.

#### F23. No left and right safe areas in landscape (CR-marathon-20)
- **Where**: `src/App.jsx:251`, `src/components/tabbar.jsx:37`, the composer in `src/pages/Chat.jsx`
- **Rule**: Mobile §4.5.
- **Fix**: `max(…, env(safe-area-inset-left/right))` padding on the top bar, tab bar and composer.
- **Status**: Fixed in #129 (theme 2): `px-safe-*`, `pl-safe-*`, `pr-safe-*` on the top bar, tab bar, composer, side panel and side navigation.

#### F24. The agent cards overflow their card at 320px (CR-marathon-23)
- **Where**: `src/pages/Agents.jsx:241` (`minmax(280px,1fr)`)
- **Rule**: Mobile §2 (nothing overflows from 320px); Taste › Equal edges.
- **Seen**: `ui-audit/agents-320.png`: the inner cards run into the outer card's right edge.
- **Fix**: `minmax(min(100%,280px),1fr)`.
- **Status**: Fixed in #129 (theme 2): `minmax(min(100%,280px),1fr)`.

#### F25. Four hand-rolled phone card lists and tables without sorting semantics (CR-marathon-16)
- **Where**: `src/pages/Inbox.jsx:38`, `src/pages/Sessions.jsx:192`, `src/pages/Containers.jsx:165`, `src/pages/MCP.jsx:299` (MCP switches at 768px, the rest at 640px); sort links without `aria-sort` `src/pages/Sessions.jsx:177`; clickable rows `src/components/ui/table.jsx:22`
- **Rule**: DataTable card (card mode from column metadata, one breakpoint); Interface rules › Accessibility (`aria-sort`).
- **Seen**: `ui-audit/inbox-phone.png`, `ui-audit/inbox-desktop.png`.
- **Fix**: a `DataTable` with a card variant below a 560px container, used by the four pages.
- **Status**: Fixed in #135 (theme 7): one `DataTable` (`ui/table.jsx`) with sortable headers and `aria-sort`, RegionState for loading and error, an empty slot, and per-column card metadata; below a 560px container the same rows become cards (`index.css`, `.dt`). Every table in Sessions, Inbox, Containers, MCP and Usage uses it; the four phone lists and MCP's 768px switch are gone. Not built: toolbar, bulk bar, row menu, keyboard row navigation and paging (marathon's tables have no selection or bulk actions).

#### F26. The agent swatch is written by hand five times (CR-marathon-24)
- **Where**: `src/components/common.jsx:16`, `src/components/tabbar.jsx:87`, `src/components/switcher.jsx:85`, `src/components/charts.jsx`, `src/pages/Sessions.jsx`
- **Rule**: ObjectPill; Taste › One system.
- **Fix**: one `AgentSwatch`, used by `AgentChip` and the lists.
- **Status**: Fixed in #135 (theme 7): `AgentSwatch` (`ui/agent-swatch.jsx`) in AgentChip, the More sheet, the session rail, the Sessions agent filter, the chart legend and the agent icon picker; the lint rejects an inline `var(--chart-N)` background.

#### F27. Focus rings in four colours
- **Where**: `outline-brand` (`sidenav.jsx:73`, `App.jsx:252`, `Chat.jsx:325`, `ui/choice.jsx:35`), `outline-brand/30` with offset 0 (`Login.jsx:132`), `outline-surface` (`common.jsx:107`); the base rule uses `--focus` (`index.css:69`)
- **Rule**: Interface rules › Focus (`focus` token, 2px, 2px offset).
- **Fix**: one `focus-visible` utility on `--focus`; remove the overrides.
- **Status**: Fixed in #128 (theme 1): one `:focus-visible` rule on `--focus` (2px, 2px offset); the overrides are gone and the lint rejects `outline-brand`/`outline-surface`.

#### F28. Settings and the conversation use a centred column; other pages are full width
- **Where**: `src/pages/Settings.jsx`, `src/pages/Chat.jsx`
- **Rule**: Taste › Equal edges (left and right content edges match on every page).
- **Seen**: `ui-audit/settings-desktop.png` against `ui-audit/containers-desktop.png`.
- **Fix**: decide per page type (form pages may keep a max width) and record it in the AppShell card; otherwise align to the page edges.
- **Status**: Fixed in #135 (theme 7). Decision per page type: list pages use the content width (`content-max`, 1600px); form pages (Settings, Sign-in) and the conversation keep a 960px column that starts at the page's left content edge, so the left edges match on every page. Recorded here; the AppShell card in the design system is not changed by this repository.

#### F29. The inbox always shows "Updated" with seconds, also when nothing is stale
- **Where**: `src/pages/Inbox.jsx:26` ("Updated 9:16:09 AM")
- **Rule**: Interface rules › Feedback timing ("Updating · last 10:42:07" only while refreshing); Cognitive load.
- **Fix**: show "Updated" only while stale or refreshing; otherwise drop it.
- **Status**: Fixed in #132 (theme 4): the time shows only while the list is stale.

#### F30. No web app manifest or Web Push (CR-marathon-02)
- **Where**: `index.html:4-13`; `broker/push.go`
- **Rule**: Mobile §6.
- **Note**: needs the broker (service worker route, Web Push keys) and so the Go code; left out of the UI themes below unless you want it as its own change.
- **Status**: Fixed in its own change (branch `f30-web-push`): `public/manifest.webmanifest` (name, short_name, start_url and scope `/`, standalone, `theme_color` nav-bg and `background_color` bg-page from the tokens, the kit's 192, 512 and maskable 512 icons) linked from `index.html` and served as `application/manifest+json`; `public/sw.js` shows the notification and opens `#/inbox/r/<id>` (no fetch handler, nothing cached); Web Push in `broker/webpush.go` with the VAPID key `BROKER_WEBPUSH_PRIVATE_KEY` that `make up` writes, on the iOS app's events; Settings › Notifications on this device, for everyone signed in.

## What already follows the guide

- Tokens come from `@dateo/tokens` 0.1.2 (`scripts/dateo-tokens.mjs`); no colour literals in the UI except the syntax palette (`index.css:99-121`, deliberate) and brand icons.
- Viewport with `viewport-fit=cover` and `interactive-widget=resizes-content`, no zoom lock; 16px inputs on coarse pointers (`index.css:74-77`); `100dvh` for full-height layers; bottom navigation with More; skip link; `color-scheme` per theme; dark theme passes the contrast check on the measured pages; no horizontal page scroll at 320, 390 and 1440px.
- Login: labelled token field with `autocomplete="current-password"`, `spellcheck=false`, curly quotes and `…` in copy.

## Proposed PR themes, in order

1. **Tokens in the theme and contrast** (F09, F05, F27): map the layer, duration, target, scrim, focus and font-size tokens into `@theme inline`, replace the raw values, fix the sidebar inks, add the token lint to `npm test`. No visible change except the contrast fix; everything after builds on it.
2. **Phone safe areas and targets** (F01, F06, F10, F11, F23, F24): the P1 phone fixes that need no new primitives.
3. **Primitives through shadcn** (F03, F04, F20, F12 for icon buttons): `Tabs`, `ToggleGroup` as SegmentedControl, `CommandDialog`, `Dialog`/`AlertDialog`, `Tooltip`, `Popover`, themed with the dateo tokens and merged by hand into `components/ui`.
4. **Feedback and states** (F07, F15, F16, F18, F19, F29): Toast/Sonner with hold and placement, Banner for the broker outage, one RegionState, motion per the reduced-motion table, Stop in the composer.
5. **Phone navigation and flows** (F02, F08, F13, F14, F22): Escape and Back, More sheet as the full map, top bar with title and Back, New session opens the conversation on phones, `theme-color`.
6. **Content and headings** (F17, F21, F12 for the remaining `title` text): vocabulary, `h1` per page, information out of tooltips.
7. **One table and one swatch** (F25, F26, F28): DataTable with a card variant and `AgentSwatch`; the largest change, last.

F30 (manifest and Web Push) needed the broker's Go code and came as its own change after these themes.

## Setup notes

- `components.json` is added for this layout (Tailwind v4, `tsx: false`, CSS in `src/index.css`, `@/` aliases, ui in `src/components/ui`, lucide). shadcn also needs the `@/*` path in a `jsconfig.json` to resolve the aliases ("Couldn't find tsconfig.json" without it), so that is added too. `npx shadcn@latest info` reads both and lists the six existing primitives. The shadcn MCP server was not available in this session; `npx shadcn@latest` from `broker/webui` does the same operations.
