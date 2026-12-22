---
type: Howto
title: "How do I use the web UI from my phone?"
description: "Publish the web UI on a VPN interface, allow your phone's address, sign in with the QR code, find your way around the Agents, Sessions, Inbox, Usage, Containers, MCP, Teams, Artifacts, Channels and Sign-in pages, switch between sessions and rename them, and get notifications in the browser or the home-screen app (Web Push)."
tags: [howto, web-ui, phone, vpn, access, sessions]
aliases: [mobile, handy, wireguard, qr code, session switcher, rename]
status: stable
generated: {by: claude-code/opus-5-5, at: "2026-12-21T09:45:00Z"}
sources:
  - {id: access, resource: ../../broker/access.go, title: "Who may reach the web UI (BROKER_ALLOW)"}
  - {id: web, resource: ../../broker/web.go, title: "The web UI's sign-in, cookie and pages"}
  - {id: webpush, resource: ../../broker/webpush.go, title: "Web Push for the web UI's browsers"}
  - {id: oidc, resource: ../../broker/oidc.go, title: "Sign-in through an OpenID Connect provider"}
  - {id: webpanel, resource: ../../tui/webpanel.go, title: "stackctl's web panel with address, sign-in link and QR code"}
  - {id: wizard, resource: ../../tui/wizard.go, title: "The setup step Web inbox access that writes .env"}
  - {id: settings, resource: ../../broker/webui/src/pages/Settings.jsx, title: "The Settings page: Connect a phone and Environment"}
  - {id: envgroups, resource: ../../broker/webui/src/lib/envgroups.js, title: "The groups of .env keys on the Settings page"}
  - {id: envadmin, resource: ../../broker/envadmin.go, title: "The .env keys the web UI may change"}
  - {id: switcher, resource: ../../broker/webui/src/components/switcher.jsx, title: "The session rail"}
  - {id: switchkeys, resource: ../../broker/webui/src/lib/switchkeys.js, title: "The keyboard switcher's keys"}
  - {id: rename, resource: ../../broker/webui/src/components/rename.jsx, title: "Renaming a session in place"}
  - {id: terminal, resource: ../../broker/webui/src/pages/Terminal.jsx, title: "An agent's tmux in the browser"}
  - {id: termpaste, resource: ../../broker/webui/src/lib/termpaste.js, title: "What a paste may carry, and when an agent may set the clipboard"}
  - {id: terminalframe, resource: ../../broker/webui/src/components/terminalframe.jsx, title: "The terminal inside the web UI, beside the navigation"}
  - {id: sidenav, resource: ../../broker/webui/src/components/sidenav.jsx, title: "The navigation with each agent's tmux under Sessions"}
  - {id: sessionstate, resource: ../../broker/webui/src/lib/sessionstate.js, title: "A session's state, the same on every page"}
  - {id: markdown, resource: ../../broker/webui/src/components/markdown.jsx, title: "Markdown in the conversation and the inbox"}
  - {id: mermaid, resource: ../../broker/webui/src/components/mermaid.jsx, title: "Mermaid diagrams in Markdown"}
  - {id: sessions-scan, resource: ../../tui/sessions.py, title: "The host's session list, with the skills each session loaded"}
  - {id: chatmedia, resource: ../../broker/webui/src/components/chatmedia.jsx, title: "Pictures and the browser bar in a conversation"}
  - {id: livepane, resource: ../../broker/webui/src/components/livepane.jsx, title: "The live view: Browser, VM, Docker and Session tabs"}
  - {id: sessionmedia, resource: ../../broker/webui/src/lib/sessionmedia.js, title: "A session's pictures, files, pages, VMs, skills and MCP servers"}
  - {id: workitems, resource: ../../broker/webui/src/lib/workitems.js, title: "The issues, work items, merge and pull requests a session worked on"}
  - {id: live, resource: ../../broker/live.go, title: "The live view's endpoints in the broker"}
  - {id: join, resource: ../../broker/join.go, title: "Joining a browser or a VM: VNC over a WebSocket, paste and copy"}
  - {id: gate-live, resource: ../../docker-gate/live.go, title: "The containers and logs the Docker tab shows"}
  - {id: panel, resource: ../../broker/webui/src/components/panel.jsx, title: "Flyouts and how they push the page aside"}
  - {id: panels, resource: ../../broker/webui/src/pages/Panels.jsx, title: "The inbox flyout and the New session flyout"}
  - {id: a2ui, resource: ../../broker/a2ui.go, title: "The New session form"}
  - {id: start-options, resource: ../../broker/main.go, title: "Checking a new session's options and extra folders"}
  - {id: teamboard, resource: ../../broker/webui/src/components/teamboard.jsx, title: "A team's board on the Teams page"}
  - {id: dictate, resource: ../../broker/webui/src/components/dictate.jsx, title: "The microphone beside the chat box"}
  - {id: uploads, resource: ../../broker/webui/src/lib/uploads.js, title: "Photos and files in a chat message"}
  - {id: save-upload, resource: ../../agents/inbox-relay.py, title: "save_upload: where the relay saves a message's files"}
---

# How do I use the web UI from my phone?

Publish the broker on an interface your phone can reach (best a VPN such as WireGuard), add
the phone's address to the access list, then scan the QR code from stackctl (`W`) or from the web
UI's **Settings** page to sign in.[^webpanel]

# Before you start

- The stack runs, and stackctl is built (`make tui-build`).
- Your phone reaches the Docker host over a network you trust, for example WireGuard on `wg0`.
- For Containers, Sessions operations, the terminal and logging an agent in from the web UI, a
  host worker must run, see [Run the host worker](run-the-host-worker.md).

# Steps

1. In stackctl, open **Setup**, step **Configuration**, "Web inbox access" (or the **Inbox**
   tab, `b`). Pick the interface, for example `wg0` with `10.8.0.2`. This sets `BROKER_BIND`.[^wizard]
2. In the same step, enter the addresses allowed to connect besides this machine, for example
   `10.8.0.11` for the phone, or a network like `10.8.0.0/24`. This sets `BROKER_ALLOW`.
3. stackctl restarts the broker with the new settings.
4. Press `W` in stackctl. It shows the address (`http://10.8.0.2:8791/`), a sign-in link
   (`c` copies it, `o` opens it here) and a QR code. Scan the QR code with the phone.
   Already signed in on a computer as an admin? Open **Settings** › **Connect a phone** in the web
   UI instead: it shows the same address and, after **Show the QR code**, the same code;
   **Copy sign-in link** copies the link.[^settings]
5. The link carries the token once (`#token=…`); the page exchanges it for a sign-in cookie that
   lasts 30 days, and removes the token from the address bar.[^web]

# Can I sign in without the token?

Yes, when the stack is set up for OIDC: the sign-in page then shows **Sign in with SSO**, and the
phone signs in through your provider (Keycloak, ...) with its own password and second factor
instead of the shared `BROKER_TOKEN`. Only the roles, groups and e-mail addresses you allow get in, and
the session lasts 12 hours by default.[^oidc] With `BROKER_OIDC_ONLY=true` the QR code and sign-in
link no longer sign in; open the address and choose **Sign in with SSO**. The redirect URL must
use the address the phone opens, for example `http://10.8.0.2:8791/api/oidc/callback`, and the
phone must reach the provider too. See [Sign in with OIDC](sign-in-with-oidc.md).

# How do I check it worked?

The phone shows the **Agents** page with every agent and its sessions. If it shows "This device may
not use the stack inbox" instead, the phone's address is not in `BROKER_ALLOW`.[^access]

# What is on the pages?

| Agents | Inbox | Conversation |
|---|---|---|
| ![Agents page on a phone](../images/phone-agents.png) | ![Open points as buttons](../images/phone-inbox.png) | ![Conversation with a table](../images/phone-chat.png) |

| Page | Shows | Does |
|---|---|---|
| **Agents** | Every session as a face in the agent's colour that works, waits for you, idles or sleeps, with the current tool, its current step (the to-do item in progress or its latest progress report), runs from `notify_*` and the account per agent. A session with a question or dialog on its screen says "Waits for you in the terminal". Each agent shows by its name and icon (see [Manage agents](manage-agents-and-accounts.md)) and its login as **Anthropic · e-mail**. An agent without a Claude login shows **Not logged in**; a local agent shows **Local agent · <model>** (several local agents can share one model server) and has no tmux: its sessions open as conversations. Sessions a container restart stopped are listed under **Stopped by restart** | Answer or continue a waiting session, **Stop** a working one, open the conversation or tmux, start a new session, **Log in** an agent, set an agent's name and icon (pencil, admins), **Resume** (or **Resume all**) sessions stopped by a restart |
| **Sessions** | All sessions, running and ended, with their [state](#what-do-the-session-states-mean), tokens, context, search and filters; a session's side panel shows "Now:" and its current step while it runs, and the skills it loaded (with the Skill tool or a typed `/command`), most used first[^sessions-scan] | Resume, delete, rename, open the conversation; a waiting session links to its request. Delete also works for a running session whose turn has finished: it ends the session first. The details show the share of its input read from the prompt cache. How often Claude Code compacted a session's context shows under its context; from two compactions on, the details suggest handing the rest on as new tasks or continuing in a fresh session. Delete also removes the session's scratchpad and background-command output in `/tmp`; a scratchpad that holds a git checkout with unsaved work stays. The page says at once what it does ("Ending … then deleting it…") and drops the row when done |
| **Inbox** | The same requests as stackctl's Inbox tab, each with its session's name (the title, or its first prompt) in the **Session** column, under the request on narrower screens and in the flyout's facts; a request opens in a flyout beside the list | Answer, see [Answer the inbox](answer-the-inbox.md); the flyout's footer always has **Open chat** and **tmux** for the request's session (switched off, with the reason, when they cannot work) |
| **Conversation** | Your messages, the agent's answers (Markdown with headings, tables, code highlighted in its language with a Copy button, and Mermaid diagrams drawn as pictures with their source a click away[^mermaid]; headings, lists and links as in the file viewer[^markdown]), its steps in words (a step's command and output as copyable code), the screenshots of its steps (Playwright, Chrome DevTools, a QEMU VM) and pictures you pasted, small under the steps without opening them, waiting requests, and the session's current step under its title. The [session rail](#how-do-i-switch-between-sessions) sits at the left edge | Tap a picture to see it large and download it.[^chatmedia] While the session uses a browser (Playwright or Chrome DevTools), a bar under the title says **Playwright at work** or **open**, with the current step, the page and its latest screenshot; it goes away when the browser is closed or after ten idle minutes. The panel button opens the [live view and the session tree](#how-do-i-watch-the-browser-vms-and-containers-beside-the-conversation) beside the conversation. Write into the session, add photos and files with the paperclip, by dropping or pasting them ([Send a photo or a file](#how-do-i-send-a-photo-or-a-file)), or dictate it with the microphone beside the box[^dictate] ([Dictate a message](dictate-in-the-chat.md); it needs `SPEECH_TO_TEXT=on` and an HTTPS address): your message shows at once, marked **Queued** while the agent works, until the agent reads it (a message it reads within the running turn says "Read while the agent worked") (on a phone Enter adds a line and Ctrl+Enter or the button sends; on a computer Enter sends); resumes an ended session with your message; rename the session with the pencil next to its title |
| **Terminal** | The agent's tmux inside the web UI, beside the navigation, which lists each agent's tmux under **Sessions**.[^terminalframe] A key bar for Esc, Tab, Ctrl, arrows and the tmux prefix, and **Paste** and **Copy**: Paste opens a box to paste into (long-press, Paste) and sends it as one paste, Copy shows the screen's text to select or copy whole. Every paste (the key, the box, Ctrl+V) loses its control characters, and a paste of several lines asks **Paste N lines?** with the text first;[^termpaste] on a phone also the session rail. **Details** opens the current session's pane on the right (Browser, VM, Docker, Session), as beside a conversation. In the terminal each session is a tmux window: ^b n and p or ^b ) and ( go to the next or previous one, ^b w or s list this view's windows only, ^b $ does not rename the view, and the session menu (right-click on the status bar's left end) dims Next, Previous, Rename and New Session: each browser tab has its own view of the agent's tmux. Links in the output open in a new tab; a link the program marked as a hyperlink (OSC 8) first shows its real target and opens only after **Open**. What you copy in tmux, and what Claude Code copies, lands in your phone's or computer's clipboard when it follows your key, click or touch in the terminal within 2 seconds; text an agent sends to the clipboard without one is not copied: the header says "The agent wanted to set the clipboard" and **Show the agent's text** opens it in the Copy sheet, to copy if you expect it[^termpaste] | Detach ends only the view. **New session** opens the new session's window here; **Log in** opens `claude auth login` here[^terminal] |
| **Usage** | Tokens per day, hour, agent, model and session, plan limits per account, and an API-price estimate. **Team tasks** sums the sessions that worked on each team task and shows what a done task costs, with and without the failed ones, and how many finished tasks were done. **A/B comparisons** set a task the leader ran once per model tier side by side: outcome, cost, tokens, cache share, duration, retries. **Accounts** and **Sessions** show the share of the input read from the prompt cache; a session far below its agent's usual share is marked **low**: something changed the start of its prompt while it ran | |
| **Containers** | State, image freshness, config sync and Claude Code version per service; the **Local models** card lists the models the local model server offers | Check, update, restart, logs, update all, apply configuration; choose the local agents' model |
| **MCP** | The stack's MCP servers with their status in each agent, how many tools each HTTP server offers and about how many tokens their definitions take in every request, and a note that changes reach new sessions and leave running sessions' prompt cache alone (tool search loads definitions on demand), and servers agents added themselves | Add, edit, switch off, delete for all agents; check now; remove an agent's own server |
| **Teams** | phei's teams, one tab each: standing teams you made from agents and teams the agents formed themselves. Each team's board shows its sessions as a tree (leader, spawned sessions under it, members) with what each does now, its open tasks, who talks to whom and its conversation | Make, edit and delete standing teams, see [Work in teams](work-in-teams.md)[^teamboard] |
| **Artifacts** | The claude.ai artifacts of every account in the stack, with their account and the state of marathon's copy; one opens with its copy in a sandboxed frame, its files and history | Filter, open on claude.ai, add an account's older artifacts once, remove a copy (admins); see [See the artifacts of the other accounts](share-artifacts-between-accounts.md) |
| **Channels** | The channels phei reaches you on (inbox, Matrix, mail, …), internal or external cloud, and what each can do | Read how to add another channel; nothing is changed from here |
| **Sign-in** | How people sign in to the web UI (admins only) | See [Sign in with OIDC](sign-in-with-oidc.md) |
| **Settings** | For everyone: **Notifications on this device**, see [Get notifications in the browser](#how-do-i-get-notifications-on-this-device). For admins also **Devices with notifications**: every browser with notifications on, its user, since when, the last delivery and the last error, each with **Remove**; and **Connect a phone**: the address, who may connect and the sign-in QR code (shown on request). **Environment (.env)**: the keys of `.env` and `.env.example` in folding groups (Agents, Local models, Web UI and access, Sign-in, Push notifications, phei, MCP servers, Host and folders, Speech to text, Docker for agents, Other) with their description and stackctl's check; a group with a wrong value opens by itself, the filter opens the groups that match. Keys the stack sets itself (`AGENT_COUNT` and `LOCAL_AGENT_COUNT`, set with + and − on Containers › Agents, the local agents' tokens, the compose settings) show under **Show N more keys** or when wrong; secrets show only whether they are set[^envgroups]. Keys that decide what the host mounts, builds or runs (host paths and folders, `COMPOSE_*`, the registry and versions, `DOCKER_FOR_AGENTS`, `IOS_DEVICE`, the local agents' access, CA certificates, phei's source) and the secrets the stack generates are shown read-only with "Decides what the host mounts or runs: change it in stackctl on the host"[^envadmin] | Turn notifications on or off for this browser, send a test; (admins) remove another device's notifications, copy the sign-in link; change values (a secret only by typing a new one), **Save** (the host worker writes `.env`), then **Apply to the containers** (as Containers › Apply) |

The pages are built for touch: inputs use 16-pixel text so the phone does not zoom, buttons are
large enough to tap, and wide tables scroll sideways instead of squeezing. On a screen 900 pixels
wide or more, a flyout (a request, New session, a session's details) sits beside the page and
pushes it aside instead of covering it; on a phone it takes the screen.[^panel] On a phone the pages
sit in a tab bar at the bottom: **Agents**, **Inbox** (with the number waiting), **Sessions**,
and **More** for the others, the running sessions (a tap opens the conversation, the terminal
icon its tmux window), the connection state and Sign out. On a wider screen the pages and the
running sessions sit in a navigation on the left, which collapses to icons; expanded, it lists
each agent's tmux under **Sessions**, and the terminal opens there beside it.[^sidenav] On the Sessions page, the **⋯**
next to a session opens its details with Resume, Delete and tmux.

The pages update as soon as something changes: the broker tells the browser (live updates) when
a session works on, the host reports, or an operation moves on, and the page fetches it at
once. An operation on the host (an update, a restart, saving `.env`) shows at the
bottom right as a notice that stays while it runs, with its step and how long it takes, and
briefly after it ended; **Details** opens its output. So do Resume and Delete on the Sessions
page, and a broker that has not answered for 10 seconds (a single failed request, such as when
a phone wakes up, is retried at once and says nothing). Notices sit at the bottom right, left of
an open flyout, never as banners over the page, and **×** closes any of them. A new request
from an agent shows as a message there with **Open**, unless you are on the inbox or that
session's conversation.

On the Sessions page, **All tokens** adds the input, cached and context columns. In a
conversation, an answer says how long the agent worked on it, the working line says what the
agent does now in words and for how long, and the speech-bubble button goes back to your previous
message.

# What do the session states mean?

The Sessions page, the conversation's title bar, the Agents page's faces and the team board's
dots show a session's state the same way. When several apply, the first in this list wins:[^sessionstate]

| State | Means | What you do |
|---|---|---|
| **Needs you** | A decision, a question or a startup dialog waits in the inbox, or a question is on the session's screen | Answer it in the inbox, or in the terminal when the inbox has nothing |
| **Interrupted** | The session ended while background commands ran; it does not continue by itself | **Continue** in the inbox |
| **N open points** | The turn finished with a "Still open:" list | Answer the points in the inbox |
| **Ended** | The session no longer runs | **Resume** it, or delete it |
| **New** | The session started and has no prompt yet | Write the first prompt |
| **Working** | A turn runs | Watch, or **Stop** it |
| **Background** | The turn finished, but background shells still run; the agent continues when they end | Nothing, or send a prompt that starts right away |
| **Idle** | The turn finished and the agent waits for your next prompt | Write the next prompt |

On the Agents page a face also falls asleep after ten idle minutes, and the team board's dot
groups the states into waiting (the first three), working, idle and ended.

# How do I watch the browser, VMs and containers beside the conversation?

The panel button at the top right of a conversation opens a pane beside it (on a phone, over
it). A green dot on the button means the session's browser works right now. The pane has four
tabs:

- **Browser**: while the session has a Playwright or Chrome DevTools browser open, its page
  live, about every 1.5 seconds, with the page's title and address. The broker takes these
  pictures on the session's own browser, so they never show up in the session's conversation.[^live] Below
  are the screenshots the session took, with back and forward; a tap shows one large. Without
  an open browser the tab shows only these screenshots.
- **VM**: the QEMU VMs that run, the ones this session started first (others are marked "other
  session"). The chosen VM's screen live, about every 2 seconds, and its serial console.
- **Join** (Browser and VM): **Join** under the live picture, or in its full screen, takes
  you into the browser or the VM over the whole window (VNC in the page, through the broker):
  your mouse and keyboard go to it, Escape included, and the picture follows about every half
  second. **Leave** ends it. **Paste** types your clipboard (or text you paste into the field
  it opens) into the browser's focused field or on the VM's keyboard; on a VM it types in the
  keyboard layout you pick in the bar (US or German, kept per VM), so `@` and `z` come out
  right whatever your own keyboard is. **Copy** (browser) puts the text selected in the page
  on your clipboard; a VM's text is in its serial console below. **Ctrl+Alt+Del** goes to the
  VM. With Chrome DevTools a click is handed to the element under the pointer and keys are
  pressed whole, so drag and hover work with Playwright and VMs only.[^join]
- **Docker**: the containers the agent created through Docker (see
  [Let the agents use Docker](let-agents-use-docker.md)), running ones first, each with its
  state, image, ports and status. The chosen one's log (its last 300 lines) below, every 2
  seconds while it runs.[^livepane] **All agents' containers** shows every agent's, each with its agent.[^gate-live]
  With Docker switched off the tab says so.
- **Session**: what the session worked with: all its pictures, the files it read, wrote and
  edited as a tree (relative to its folder, each file marked read, written or edited; a file
  opens in the file viewer in a new tab), the pages its browser visited (a public page opens in a
  new tab; the agent's own `localhost` does not), the VMs it started, the issues and merge requests it worked on, the skills
  it used (marked **by you** when you started one with `/name`) and the MCP servers it called,
  each with its tools, the number of calls and how many failed.[^sessionmedia]
- **Issues and merge requests** in the Session tab: the GitHub and GitLab issues, pull and
  merge requests, GitLab and Azure DevOps work items and Jira issues the session named or opened:
  linked in your messages (**from you**), opened in the browser or fetched, named in a command,
  or read, created, commented on, changed or merged through the GitHub and GitLab MCP servers
  (marked **created**, **commented**, **updated**, **merged**). Each one links to its page, with
  its title when the tool's answer had it; a GitLab one without its link shows as
  `project!number`. Lists and searches do not count, and neither do failed calls.[^workitems]

The pane opens on what the session did: a running VM, then Docker when it ran `docker`, then
the browser, else the session; once you pick a tab it stays. It remembers whether it was open,
and asks for pictures and logs only while the page is visible.

# How do I switch between sessions?

Use the session rail on the Conversation page (and on the Terminal page on a phone; on a wider
screen the navigation on the left lists the sessions there), or the keyboard switcher on every
page. Both list the running sessions of all agents, agent by agent, each agent's oldest session
first: a session keeps its place however active it is.

**The rail** sits at the left edge. Collapsed, it is a narrow column with each agent's number in
its colour and one dot per session: a pulsing dot waits for you, a coloured one works, a grey one
is idle. On a phone, tap **»** to open it; on a computer it also opens when the mouse rests on it.
Open, it shows each session's title, current step, whether it waits, and a link to its terminal;
**Pin** keeps it open. A session in a team shows the team with a **leave** link, other sessions
offer **Add to team…** (see [Work in teams](work-in-teams.md)).[^switcher]

**The keyboard switcher** needs a keyboard, so it is for a computer or a tablet with one:[^switchkeys]

| Keys | What happens |
|---|---|
| Alt+` | Opens the recently used sessions on the second entry; press again to move down, let go of Alt to switch |
| Shift+Alt+` | Moves back up the list |
| Alt+K | Searches the sessions by agent and title, in the rail's order; ↑ and ↓ move, Enter opens |
| Alt+↑, Alt+↓ | The previous or next session, in agent and start order |
| Esc | Closes the list or the search |

What a pick opens depends on where you are: on the Conversation page the session's
conversation, in the terminal the session's window in place, elsewhere the session's terminal (or
its conversation when it has no terminal window). The order of recently used sessions is kept per
browser.

# How do I start a session?

**New session** (on an agent's card, or from any page) opens a form, top to bottom:[^a2ui]

1. **Agent**, by the name you gave it on the Agents page (with its id): the one you came from,
   or the one with the most plan usage left. Switching it keeps what you typed and chose.
2. **Team**, when phei has standing teams for that agent. A team the next agent is not in is
   dropped, and the form says so.
3. **New session** or **Continue earlier** (tabs; the second only when the agent has earlier
   sessions). A new session runs in a **Folder**: the agent's working folder, a folder recent
   sessions worked in (marked *recent*) or one of its repositories. Its search takes a path
   too: one that is in no folder of the list becomes the folder. **Continue earlier** lists the agent's sessions that do not run, newest
   first and chosen, with a search field when there are more than five; it continues the chosen one in its own folder
   (`claude --resume`).
4. **Also give access to**: more folders the session may work in, new or continued
   (`claude --add-dir`): tick suggested ones, or type an absolute path in its search and press
   Enter (or **Add**), as many as you need. Each must exist in the agent; at most 20.[^start-options]
5. **First prompt** (optional; Ctrl+Enter starts).
6. **Model**, **Permission mode** (Ask, Accept edits, Auto, Plan) and **Effort**: **Default**
   keeps the agent's own settings. Not for a local-model agent; an agent whose relay is older
   says so until it is recreated.

The button in the footer starts the session (**Start session**) or continues the chosen one
(**Continue session**). On a phone the panel moves above the on-screen keyboard, so the button
stays reachable while you type.[^panels]

# How do I send a photo or a file?

In the conversation, tap the paperclip beside the box: a phone offers the photo library, the
camera and its files. On a computer you can also drop files anywhere on the conversation or
paste a picture into the box. Each file uploads at once and shows as a chip with a thumbnail or
its size; **×** takes it off again. Send works once every file is up, with or without text. Up to
10 files of 20 MB each per message, any type: photos, screenshots, PDFs, logs.[^uploads]

![A screenshot and a log added to a message on a phone](../images/phone-chat-files.png)

The agent's relay saves each file under `~/chat-uploads/<session>/` in the agent, with a safe
name and never over an earlier file, and the message names it on an `Attached: <path>` line.
The agent reads it from there with its Read tool, pictures included, without asking for
permission. In the conversation the files show as chips that open the file viewer.[^save-upload]

# How do I rename a session?

Tap the pencil next to the session's title, on the Conversation page or in the Sessions page's
side panel, type the name and press Enter (Esc cancels). The name is written into the session's
transcript the way Claude Code's `/rename` does, so stackctl and Claude Code show it too. Leave
the field empty to go back to Claude Code's own title. Ended sessions can be renamed as well.[^rename]

# How do I get notifications on this device?

The web UI can notify a phone or computer when something waits for you, without the iOS app:
the same news the app gets (a permission prompt, a question, a finished turn, still open 5
seconds after it came in; see [When is a notification sent?](get-push-notifications-on-iphone.md#when-is-a-notification-sent)).
A tap opens the request in the inbox.[^webpush]

1. Open the web UI over **https** (a reverse proxy in front of the broker, or on the host itself
   as `http://localhost:…`). Browsers offer notifications only in a secure context; over plain
   http on a VPN address the card says so.
2. On an **iPhone or iPad** (iOS 16.4 or later): in Safari tap **Share**, then **Add to Home
   Screen**, and open marathon from the Home Screen. Safari in a tab cannot receive notifications;
   the card says so too. On Android and computers, a browser tab is enough; **Install app** in the
   browser's menu puts marathon on the home screen as well (the web app manifest gives its name,
   icon and colours).
3. Open **Settings** › **Notifications on this device** and press **Turn on**. The browser asks for
   permission only then. **Send a test** checks the whole path; **Turn off** ends it for this
   browser.

Each browser subscribes on its own: turn it on on every device you use, at most 10 per user.
The broker keeps the subscriptions in its state folder and drops one when the browser's push
service says it is gone (404 or 410), after 5 failed sends in a row, or when it has been failing
for more than 3 days. What is sent is encrypted for that browser alone; the push service (Google,
Mozilla, Apple or Microsoft) sees only when and how much.

Notifications belong to the user who turned them on, and end with their access: **Sign out**
turns them off for this browser first; a change of the inbox token, the OIDC client or the allow
lists ends them as it ends the sessions; and so do 30 days without opening the web UI on that
device (each start renews them without asking anything). An admin sees every device in
**Settings** › **Devices with notifications** and can remove one.[^webpush]

| The card says | What to do |
|---|---|
| **Not available**, "secure connection" | Open the web UI over https |
| **Not available**, "Home Screen" | Add it to the Home Screen and open it from there (iOS 16.4 or later) |
| **Not available**, "`BROKER_WEBPUSH_PRIVATE_KEY` is not set" | Run `make up` on the host: it writes the key into `.env` and recreates the broker |
| **Blocked** | Allow notifications for the site in the browser's or the phone's settings, then reload |
| "The stack has a new notification key" | The key changed (for example `scripts/rotate-secrets.py`); press **Turn on** again |
| "turned on by another user" | Another user turned notifications on in this browser and did not sign out; sign in as them and turn them off, or ask an admin to remove them |
| "you have notifications on 10 devices already" | Turn them off on a device you no longer use, or ask an admin to remove it |

Unlike the iOS app, a web notification stays after the request was answered elsewhere: browsers
allow no silent update. A newer notification for the same request replaces the older one.

# What if it does not work?

| What you see | What it means | What to do |
|---|---|---|
| The page does not load at all | The broker listens on another interface, or a firewall blocks the port | Check `BROKER_BIND` and `BROKER_PORT`; from the phone, the address must be on its network |
| "This device may not use the stack inbox" (403) | The phone's address is not in `BROKER_ALLOW` | Add it in Setup, "Web inbox access" |
| Sign-in fails | Wrong or changed token | Scan the QR code again; a changed `BROKER_TOKEN` signs everyone out |
| **Sign in with SSO** comes back with an error | The provider refused, or your account is not allowed | The message says which; see [Sign in with OIDC](sign-in-with-oidc.md#troubleshooting) |
| Containers or Terminal say no host worker is connected | Neither stackctl nor `stackctl serve` runs | [Run the host worker](run-the-host-worker.md) |
| No **Stop** button on a working session | The agent's relay predates Stop | Rebuild the agent image once |
| No paperclip in the conversation, or "cannot take files yet" | The agent's relay predates files in messages | Rebuild the agent image once (Containers, **Update**) |
| Renaming says the relay "cannot rename sessions yet" | The agent's relay predates renaming | Rebuild the agent image once (Containers, **Update**) |
| Alt+` or Alt+K does nothing | The phone has no keyboard, or the browser or system uses the keys | Use the rail; on a computer, check for a system shortcut on Alt+` |

# Limitations

- The broker speaks plain HTTP. Keep it on loopback or a VPN; anyone with network access and the
  token can approve commands and open a shell in your agents.

[^access]: `broker/access.go`: who may reach the web UI (`BROKER_ALLOW`) and the 403 for everyone else.
[^web]: `broker/web.go`: the sign-in with the token, the 30-day cookie and the pages.
[^oidc]: `broker/oidc.go`: sign-in through an OpenID Connect provider and its 12-hour default session.
[^webpanel]: `tui/webpanel.go`: stackctl's web panel with address, sign-in link (`c`, `o`) and QR code.
[^wizard]: `tui/wizard.go`: the setup step "Web inbox access" that writes `BROKER_BIND` and `BROKER_ALLOW` to `.env`.
[^settings]: `broker/webui/src/pages/Settings.jsx`: Connect a phone (address, QR code on request, Copy sign-in link) and the Environment card with the keys the stack sets itself.
[^webpush]: `broker/webpush.go`: Web Push (VAPID key, subscriptions and who owns them, sending, dropping gone, failing and revoked subscriptions, the admins' list); `broker/webui/public/sw.js`: the service worker that shows the notification, opens the request and renews a subscription the browser replaced; `broker/webui/src/lib/webpush.js`, the Notifications and Devices cards in `Settings.jsx`, and `App.jsx` (renewal at start, turning off at sign-out).
[^envgroups]: `broker/webui/src/lib/envgroups.js`: the groups the `.env` keys fold into.
[^envadmin]: `broker/envadmin.go`: `webEditable`, the keys the web UI may change; the rest are marked `locked` and refused on save.
[^switcher]: `broker/webui/src/components/switcher.jsx`: the session rail with Pin and Add to team.
[^switchkeys]: `broker/webui/src/lib/switchkeys.js`: the keyboard switcher and its keys.
[^rename]: `broker/webui/src/components/rename.jsx`: renaming a session in place.
[^terminal]: `broker/webui/src/pages/Terminal.jsx`: an agent's tmux in the browser with its key bar.
[^termpaste]: `broker/webui/src/lib/termpaste.js`: `sanitizePaste` drops control characters (all but tab, newline, carriage return), `pasteLines` counts a paste's lines, `gestureGate` opens the clipboard for 2 seconds after a key, click or touch.
[^terminalframe]: `broker/webui/src/components/terminalframe.jsx`: `#/terminal/<agent>` frames the terminal page beside the navigation; the address follows the tmux window it shows, and switching windows keeps the connection.
[^sidenav]: `broker/webui/src/components/sidenav.jsx`: the pages, each agent's tmux under Sessions, and the running sessions.
[^sessionstate]: `broker/webui/src/lib/sessionstate.js`: the states and their order, used by the Sessions page, the conversation, the Agents page and the team board.
[^markdown]: `broker/webui/src/components/markdown.jsx`: Markdown as React elements, never as HTML, for the conversation, the inbox panels and team messages.
[^mermaid]: `broker/webui/src/components/mermaid.jsx`: a `mermaid` code block as a picture of its SVG, its source on request, and the reason when it cannot be drawn.
[^sessions-scan]: `tui/sessions.py`: `scan` counts the skills a session loaded, from its Skill tool calls and from a typed `/command` that Claude Code loaded as a skill.
[^chatmedia]: `broker/webui/src/components/chatmedia.jsx`: pictures in a conversation and the browser bar that goes away after ten idle minutes.
[^livepane]: `broker/webui/src/components/livepane.jsx`: the live view beside a conversation: the Browser, VM, Docker and Session tabs and how often they refresh.
[^sessionmedia]: `broker/webui/src/lib/sessionmedia.js`: a session's pictures, files, pages, VMs, skills and MCP servers, and the file tree.
[^workitems]: `broker/webui/src/lib/workitems.js`: the links it recognises (GitHub, GitLab, Azure DevOps, Jira), the GitHub and GitLab MCP tools and what each did, and leaving out lists, searches and failed calls.
[^live]: `broker/live.go`: `/api/live/browser`, `/api/live/vm/…` and `/api/live/docker/…`, what the live view shows.
[^join]: `broker/join.go`: the VNC bridge from bmc-console behind `/api/live/join`, paste and copy; `joinvm.go` and `joinbrowser.go` for the VM and the browser; the web UI's `joinscreen.jsx` runs noVNC.
[^gate-live]: `docker-gate/live.go`: the containers and logs the **Docker** tab shows.
[^panel]: `broker/webui/src/components/panel.jsx`: the flyouts, full screen below 900 pixels and beside the page above.
[^panels]: `broker/webui/src/pages/Panels.jsx`: the inbox flyout with Open chat and tmux in its footer, and New session, which keeps its input when the agent changes.
[^a2ui]: `broker/a2ui.go`: the New session form: agent by name, team, folders, Continue earlier, more folders, first prompt, model, permission mode and effort.
[^start-options]: `broker/main.go`: a new session's options; more folders must be absolute paths, at most 20.
[^teamboard]: `broker/webui/src/components/teamboard.jsx`: a team's board on the Teams page.
[^dictate]: `broker/webui/src/components/dictate.jsx`: the microphone beside the chat box.
[^uploads]: `broker/webui/src/lib/uploads.js`: uploading each file at once, the limits, and the `Attached:` lines.
[^save-upload]: `agents/inbox-relay.py`: `save_upload` saves a message's file under `~/chat-uploads/<session>/`; `agents/managed-settings.json` lets the agent read that folder.
