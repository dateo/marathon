---
type: Reference
title: "session-broker HTTP API"
description: "Every endpoint of the session-broker's two listeners: hook and relay endpoints for the agents, the web and stackctl API, and the host worker endpoints, with authentication and purpose."
tags: [developer, api, session-broker, reference]
status: stable
generated: {by: claude-code/opus-5-5, at: "2026-12-21T09:45:00Z"}
sources:
  - {id: main, resource: ../../broker/main.go, title: "The listeners and every registered route"}
  - {id: hookauth, resource: ../../broker/hookauth.go, title: "Per-agent hook tokens and the agent taken from the token"}
  - {id: sessionowner, resource: ../../broker/sessionowner.go, title: "Each session belongs to the agent that named it first"}
  - {id: relay, resource: ../../agents/inbox-relay.py, title: "The relay's polls and report intervals"}
  - {id: docker, resource: ../../broker/docker.go, title: "POST /hook/docker for docker-gate"}
  - {id: spawn, resource: ../../broker/spawn.go, title: "POST /hook/spawn and its checks"}
  - {id: llm, resource: ../../broker/llm.go, title: "The local-model gateway and its settings"}
  - {id: live, resource: ../../broker/live.go, title: "The browser MCP proxy and the live views"}
  - {id: web, resource: ../../broker/web.go, title: "Sign-in, the cookie and the browser checks"}
  - {id: webpush, resource: ../../broker/webpush.go, title: "Web Push: subscriptions, encryption, VAPID"}
  - {id: admin, resource: ../../broker/admin.go, title: "Who is an admin"}
  - {id: a2ui, resource: ../../broker/a2ui.go, title: "The New session form, its team choice and the ask surface"}
  - {id: activity, resource: ../../broker/activity.go, title: "The relays' activity reports"}
  - {id: phei, resource: ../../broker/phei.go, title: "The proxy to phei's API"}
  - {id: chat, resource: ../../broker/chat.go, title: "The conversation endpoints and renaming"}
  - {id: transcribe, resource: ../../broker/transcribe.go, title: "/api/transcribe"}
  - {id: oidc, resource: ../../broker/oidc.go, title: "The OIDC sign-in flow and its settings"}
  - {id: usage, resource: ../../broker/usage.go, title: "Usage and plan limits"}
  - {id: containers, resource: ../../broker/containers.go, title: "Container operations through the host worker"}
  - {id: term, resource: ../../broker/term.go, title: "Terminals through the host worker"}
  - {id: files, resource: ../../broker/files.go, title: "The file viewer and its signed HTML grant"}
  - {id: artifacts, resource: ../../broker/artifacts.go, title: "The artifact library and its endpoints"}
  - {id: ports, resource: ../../broker/ports.go, title: "The agents' forwarded ports"}
  - {id: portlink, resource: ../../broker/portlink.go, title: "The spare slots and /port-link"}
  - {id: push, resource: ../../broker/push.go, title: "Push notifications through APNs"}
  - {id: pushanswer, resource: ../../broker/pushanswer.go, title: "Quick answers in a push"}
  - {id: hostworker, resource: ../../tui/hostworker.go, title: "The host worker's report intervals"}
  - {id: oidcapp, resource: ../../broker/oidcapp.go, title: "The iOS app's SSO sign-in"}
---

# session-broker HTTP API

The broker has two listeners. The hook listener (`BROKER_HOOK_ADDR`, default `:8790`) serves the
agents on `mcp-net` and the local-model agents and phei on `local-net`. The UI listener (`BROKER_UI_ADDR`, default `:8791`) serves the web UI,
stackctl and the host worker, and is the one published on the host.[^main] With `AGENT_PORTS`, the
broker also listens on one host port per forwarded agent port and passes the traffic on to the
agent, see [Open what an agent shows me](../how-to/open-agent-links-and-ports.md).[^ports]

# Which endpoints serve the agents?

All need the calling agent's own `Authorization: Bearer <BROKER_HOOK_TOKEN>`
(`<agent>.<hex HMAC-SHA256(BROKER_HOOK_SECRET, "marathon-hook:<agent>")>`, written by
`scripts/agents-config.py`), except
`/hook/spawn` (phei's `PHEI_SPAWN_TOKEN`), `/hook/docker` (docker-gate's `DOCKER_GATE_TOKEN`) and `/llm/…` (each local agent's own
`LLM_TOKEN_LOCAL_<n>`, as Bearer or `X-Api-Key`). The agent is the one the token names: an
`X-Agent` header, `?agent=` or an `agent` field in a report that names another agent gets a 403,
and `/relay/done` settles only the agent's own deliveries. Fenced-in local agents get a 403 on
`/browser/*/mcp` and `GET /relay/artifacts…`.[^hookauth]

A session belongs to the agent that names it first (a hook's `session_id`, a session in an
activity report, an `Mcp-Session-Id` on `/mcp`). A hook naming another agent's session gets a 403
and changes nothing; an activity report leaves out sessions of other agents; a request on `/mcp`
with another agent's `Mcp-Session-Id` gets a 403. The inbox's session operations (release a
waiting prompt, drop a finished turn, settle an interrupted task, the turn report) touch only the
calling agent's items in any case. The broker keeps the owners in memory: after a restart the
relays claim their sessions again with their next report.[^sessionowner]

| Method and path | Caller | Does |
|---|---|---|
| `POST /hook` | `stack-inbox-hook` | A Claude Code hook payload. Headers `X-Agent` (optional, must match the token), `X-Tmux-Pane`, `X-Claude-Proc` (`pid:starttime`), `X-Background-Shells`. Blocking events wait for the decision. |
| `GET /relay/next?alive=` | relay | Long poll (25 s) for the next delivery; `alive` lists the agent's running Claude processes.[^relay] |
| `POST /relay/done` | relay | Result of a delivery: `{id, ok, error, pane, data}`, at most 64 MiB. Another agent's delivery id changes nothing. |
| `POST /relay/activity` | relay | Activity report, every 4 s.[^activity] |
| `POST /relay/usage` | relay | Usage report, every minute. |
| `POST /relay/mcp` | relay | MCP status report: every server with status, detail and source. |
| `POST /relay/artifacts` | relay | `{agent, account, events}`: the claude-artifacts tool calls the relay found in the transcripts since its last report, each `{id, tool, session, ts, input, result, error, files}` (`files`: `publish_files`' files as base64). Calls already seen (by id) are skipped; at most 64 MiB. 204.[^artifacts] |
| `GET /relay/artifacts?q=`, `GET /relay/artifacts/{slug}?path=&offset=&limit=` | `stack-turn-mcp` | The artifact library for the agents' `list_library_artifacts` and `read_library_artifact`: the artifacts `{artifacts: [{slug, title, url, account, agent, updated, version, local_version, stale, outdated, files}]}`, or lines of one file `{slug, title, url, account, path, version, stale, total_lines, offset, next_offset, text}` (default 400 lines, at most 5,000; `binary` and `bytes` instead of text for other files). |
| `GET /relay/briefs?root=`, `POST /relay/briefs` | `stack-turn-mcp` | Repository briefs for the agents' `read_repo_brief` and `write_repo_brief` (not for fenced-in local agents): a repository's briefs, newest first, `{root, briefs: [{commit, agent, written, text}]}`, or a new one `{root, commit, text}` (the full commit id, at most 64 KiB of text), kept for the 5 newest commits per repository. |
| `/mcp` | Claude Code | The stack MCP server (streamable HTTP); the agent comes from the token. |
| `POST /hook/docker` | docker-gate | A Docker request of an agent: `{agent, action, summary, detail}`. Puts a `permission` item with tool `Docker` in the inbox and blocks until it is answered, like `/hook`; the gate closes the request after `DOCKER_GATE_WAIT`, which removes the item. 404 without `DOCKER_GATE_TOKEN`. See [Let the agents use Docker](../how-to/let-agents-use-docker.md).[^docker] |
| `POST /hook/spawn` | phei | A team leader's spawned session: `{agent, team, task, prompt, root}`. Checks the IDs and the folder, that the team lists the agent (asking phei) and that the agent's relay announces `spawn`, then starts the session in a new worktree and waits up to 40 s; answers `{ok, agent, pane}`. 503 without `PHEI_SPAWN_TOKEN`, 409 for an older relay. See [teams](../how-to/work-in-teams.md).[^spawn] |
| `POST /llm/v1/messages`, `POST /llm/v1/messages/count_tokens` | local agents | The local model gateway: the request goes to `VLLM_URL` with `VLLM_API_KEY`, the chosen model and system-role messages moved into `system`; streamed answers are passed on event by event. 503 without vLLM settings, 502 when vLLM does not answer. Any other `/llm/` path is 404.[^llm] |
| `/browser/{playwright,chrome-devtools}/mcp` | Claude Code | The browser MCP servers through the broker: passed on unchanged to `PLAYWRIGHT_MCP_URL` (default `http://playwright-mcp:8931`) or `CHROME_DEVTOOLS_MCP_URL` (default `http://chrome-devtools-mcp:8000`), streamed. The broker notes the MCP session (`Mcp-Session-Id`), the Claude process (`X-Phei-Proc`, `agent:pid`) and whether a browser is open (`browser_close` and `close_page` close it), for the live view. `X-Phei-*` headers are not passed on, nor `Authorization` to Playwright.[^live] |
| `GET /healthz` | Docker | Health check. |

# Which endpoints serve the web UI and stackctl?

Each needs the access list to allow the client, then `Authorization: Bearer <BROKER_TOKEN>`,
the sign-in cookie, or the cookie's value as `Authorization: Bearer <session value>` (the iOS
app, after its [SSO sign-in](#how-does-the-ios-app-sign-in)). The session value is checked like
the cookie: signature and expiry, and an OIDC one only while OIDC is on. Writing requests with
the cookie need `Content-Type: application/json` and a same-origin `Origin`; with either Bearer
they do not, since browsers never send an `Authorization` header by themselves.[^web]

Some endpoints are for **admins** only (marked below; 403 otherwise): whoever holds
`BROKER_TOKEN` (as Bearer, or signed in with it), and OIDC users in `BROKER_OIDC_ADMIN_EMAILS`
(verified), `BROKER_OIDC_ADMIN_GROUPS` or `BROKER_OIDC_ADMIN_ROLES`. That is decided at sign-in
and signed into the session (`<expiry>.<user>.admin.<mac>`); a session from the iOS app's SSO
sign-in is never an admin's (`broker/admin.go`).[^admin]

| Method and path | Does |
|---|---|
| `POST /api/login`, `POST /api/logout` | Exchange the token for the sign-in cookie, or end it. |
| `GET /api/me` | `{user, admin}`: who is signed in (`""` for the token) and whether they are an admin. |
| `GET /api/phone` | Admins: the phone sign-in code as stackctl shows it: `{address, loopback, allow, link, qr}`, `link` being `<address>#token=<BROKER_TOKEN>` and `qr` an SVG of it. The address is the host worker's (`BROKER_BIND`, or the first VPN or LAN address for all interfaces), else the one the page was opened on. `{oidcOnly: true}` with `BROKER_OIDC_ONLY`. |
| `GET /api/env` | Admins: `.env` as the host worker last reported it: `{env: {path, error, rows: [{key, value, secret, set, missing, problem, description, group, default, input}]}, hostWorker, workerOutdated}`. A secret's value is never reported, only `set`. `input` is the field the Settings page draws (`tui/envinput.go`): `{type: "switch"\|"choice", choices: [{value, label}]}`, `{type: "number", min, max}` or `{type: "url"}`; none means text. |
| `POST /api/env/save` | Admins: `{set: {KEY: value}}`. Only reported keys the web UI may change (`webEditable` in `broker/envadmin.go`; `GET /api/env` marks the others `locked`, and saving one answers 422 "… change it in stackctl on the host"), no line breaks or `$`, at most 4,096 characters; an empty secret keeps it, unchanged values are dropped (422 "Nothing changed" if nothing is left). The host worker checks the values as stackctl's Env tab does and writes `.env` (job `env_save`; the broker hands the values over once and keeps none). Containers pick the change up with `apply`. |
| `GET /api/node` | Public: which stack this is (shown on the sign-in page): `node`, `address`, `client`, and the sign-in methods `sso`, `ssoApp` (the iOS app's SSO sign-in is available) and `tokenSignIn`. |
| `GET /api/session` | 204 if signed in. |
| `GET /api/inbox?since=&wait=` | Items and a version; with `since` equal to the current version, waits up to `wait` seconds (at most 60) for a change. Each item has `sessionTitle`: its session's title or first prompt (first line, at most 120 characters) from the relay while it runs, else from the host's session list; empty when neither knows the session. |
| `POST /api/action` | An A2UI v1.0 action message `{version, action: {name, surfaceId, sourceComponentId, context}}`; `name` is qualified by the item kind, for example `idle.reply`. `ask.answer` (an `ask_user` question or one from phei) takes `context: {value, comment}`: `comment` is optional text, trimmed, at most 2,000 characters (400 above), and goes to the asking agent with the answer; for phei's questions it is sent to phei as `comment` beside `value` when not empty.[^a2ui][^phei] |
| `GET /api/new-session?agent=[&team=][&teamFrom=][&layout=tabs]` | The A2UI surface for starting a session on `agent` (default: the agent with the most plan usage left before its reset, by its tightest limit window; agents without a usage report from the last 15 minutes come last, and with none the first agent): the agent's standing teams when phei has some (`team` chooses one of them, as the Teams page's **Start session** does; with `teamFrom`, the agent the form came from, a team this agent is not in is dropped with a note), a folder (`folderPick`: recent session folders, then the repositories the relay reports; or a path typed in its search, which `typedValues` marks: `@metadata.extensions.marathon` `{allowCustom, placeholder}`; `folder`, the typed field of earlier forms, still wins), an earlier session of that agent to continue (`claude --resume`), the first prompt, and, when the agent's relay has `start-options`, more folders (`addDirs`, picked or typed in its search; `addDirsText`, one per line, from earlier forms: absolute, without `..`, at most 20; `claude --add-dir`) and, for an agent that is no local-model agent, `model`, `permissionMode` and `effort` (`""` keeps the agent's setting). Agents show by their given name with the id. `layout=tabs` (the web UI) puts new and continue in `Tabs`, each with its own button whose context carries `mode` (`new` ignores `resume`, `resume` needs one, at most 30 sessions and 60 folders); without it the form is flat for renderers without Tabs (10 of each). Its action goes to `/api/action` with surface `new-session` and answers `{ok, agent, pane, team}`; a start with a team needs a relay with `team`, one with options a relay with `start-options` (409 otherwise), and values outside the form's choices are refused (400).[^a2ui] |
| `GET /api/events` | Live updates as Server-Sent Events: `activity` (data: the agent whose sessions changed; only when its report differs), `host` (the host's report or an operation changed), `sessions` (a new session list from the host), `artifacts` (the artifact library changed). The web UI fetches on an event and still polls, more slowly, as a fallback. A `: ping` comment every 20 s. |
| `GET /api/activity` | Every agent's sessions with the inbox state merged in (status, `waitingFor`, `step`), runs, identity, relay `features`, the sessions a restart stopped (`restarted`), `local` plus the local `model` for local-model agents, and `look` (`name`, `icon`, `from`: `set` on the Agents page, `env` from `AGENT_N_LABEL`, or empty). |
| `PUT /api/agents/look` | Admins. `{agent, name, icon}`: the agent's name in the web UI (up to 40 characters) and icon (`""`, `claude`, `anthropic`, `nvidia`, `amd`, `ai`), kept in `agent-looks.json`; an empty name goes back to `AGENT_N_LABEL` or the id. |
| `GET /api/teamflows`, `PUT /api/teamflows/{team}` | How each team's sessions start: `{team: {pstack, goal}}`; a PUT (admins) sets `{pstack, goal}` for one team (both false removes it). New session with the team and `/hook/spawn` turn the first prompt into `/pstack:poteto-mode …` or a `/goal` (`broker/teamflow.go`). |
| `POST /api/restarted/resume`, `POST /api/restarted/dismiss` | `{agent, session}`: resume a session a container restart stopped (in its folder, with its team and task; an interrupted task then continues by itself), or take it off the list. 404 if the session is no longer listed. |
| `POST /api/session/rename` | `{agent, session, name}`: renames the session through the relay; an empty name goes back to Claude Code's title. 409 for a relay without `rename`.[^chat] |
| `GET /api/phei/conversation` | The agents' messages through phei, the last day as phei keeps it: `{messages, sessions}`. `messages` oldest first (at most 300), each `{id, kind, text, fromSession, fromAgent, toSession, toAgent, taskId, created, delivered}`; no `fromSession` is the user's own. `sessions` are the open phei sessions `{id, agent}`. 503 without phei settings, 502 if phei does not answer.[^phei] |
| `POST /api/phei/conversation` | `{session, text}`: the user's message to a phei session, sent to phei as kind `prompt`. 204; 400 without session or text. |
| `GET /api/phei/channels` | phei's running channels and its question mode `{channels, questionMode}`. 503 without phei settings. |
| `GET`, `POST /api/phei/teams`; `PATCH`, `DELETE /api/phei/teams/{team}`; `POST /api/phei/teams/{team}/members`; `DELETE /api/phei/teams/{team}/members/{session}`; `POST /api/phei/teams/{team}/leader` (`{session_id, pin}`) | `GET` for everyone signed in; the others (they change teams) for admins. Passed to phei's `/api/teams…` with the broker's phei token, phei's status and body unchanged. phei's path is built from the route, with `{team}` checked as `t_<16 hex>` and `{session}` as one plain segment: an escaped slash or dot segment (`%2F`, `%2e%2e`) gets a 400 and does not reach phei. phei's 401 becomes 502 "phei: it does not accept the broker's token; …". |
| `GET /api/llm` | The local models: `{configured, servers: [{id, name, type, url, hasKey, fromEnv, models: [{id, maxModelLen}], error}], default, agents: [{agent, choice, server, model, stale, error}]}`; `default` and each agent have `choice` (null: none, the agent follows the default) and the route in use. Keys are never returned; a server that does not answer is reported in its `error`. `stats`: per local agent the medians of its last 50 requests since the broker started, `[{agent, requests, failed, firstMs, totalMs, input, cachedShare (-1: not reported), outputPerSec, promptPerSec, last, since}]`. |
| `GET /api/llm/models` | The default route's server: `{configured, models, model, stale, error}` (from before servers). |
| `PUT /api/llm/model` | `{agent?, server?, model}`: the model for one local agent, or the default (no agent); `{agent}` alone: the agent follows the default again. The model must be one the server lists; no server: the first one. Kept in `BROKER_STATE_DIR/llm.json`. 204, 400 for an unlisted model or an agent that is not local, 503 without any server. |
| `PUT /api/llm/server` | Admins. `{id?, name, type, url, key?, keepKey?}`: adds a server (no id; the id is made from the name) or changes one; `type` is `vllm`, `ollama` or `openai`; an empty `key` with `keepKey` keeps the saved key. `{id}`. The server from `.env` (`vllm`) is refused. |
| `DELETE /api/llm/server?id=…` | Admins. Removes a server added in the web UI; choices of it are dropped. 204. |
| `GET /api/chat?agent=&session=&cursor=` | A session's conversation from a byte position, read through the relay. |
| `GET /api/live/browser?agent=&session=[&info=1]` | The session's open browser now, as a PNG taken on its own MCP session (cached 1.5 s); 204 when it has none. With `info=1`: `{live, backend, since}`. |
| `GET /api/transcribe` | `{on, web, app}`: `web` (and `on`, for older clients) whether the web UI's microphone is on (`WHISPER_URL`, from `SPEECH_TO_TEXT`); `app` whether the iPhone app shows its microphone (`SPEECH_TO_TEXT_APP`, default on; the app dictates on the phone). |
| `POST /api/transcribe` `{audio, language}` | Speech to text: `audio` is a base64 16 kHz WAV (at most 8 MB, about 4 minutes), `language` `auto` (default) or a code such as `de`. Passed to whisper's `/inference` on `speech-net`, two at a time; answers `{text}` without whisper's `[BLANK_AUDIO]` markers. 404 `{off: true}` when it is off. Nothing is kept or logged.[^transcribe] |
| `GET /api/live/docker/containers[?agent=]`, `/api/live/docker/logs?id=&lines=` | `docker-gate`'s live view (port 2380, `DOCKER_GATE_LIVE_URL`, default `http://docker-gate:2380`), with `DOCKER_GATE_TOKEN`: the containers the gate created `{containers: [{id, name, image, state, status, agent, created, ports}]}`, running first; a container's log end `{text, running, agent}` (at most 2,000 lines, terminal escapes removed). 404 `{off: true}` when Docker for the agents is off. |
| `GET /api/live/join?vm=&layout=`, `/api/live/join?agent=&session=` | WebSocket (subprotocol `binary`), VNC (RFB 3.8, no VNC password: the sign-in is the web UI's) to a VM or the session's browser, through bmc-console's bridge. Pictures from `qemu-mcp` or the browser's own screenshots (every 0.4–0.5 s while joined); keys and pointer to `qemu-mcp`'s `/live/input` (keys in the VM's `layout`: `en-US`, default, or `de-DE`) or as Playwright code, Chrome DevTools `press_key` and `evaluate_script` on the session's own MCP session. 400 for a bad name or layout, 409 when the session has no open browser. |
| `GET /api/live/join/layouts` | `{layouts: [{id, name}], default}`: the keyboard layouts a VM can be typed in. |
| `POST /api/live/join/paste` | `{vm, layout, text}` or `{agent, session, text}`: types `text` (at most 4096 characters) on the VM's keyboard in the layout, or into the browser's focused element (Playwright `insertText`, Chrome DevTools `type_text`). `{typed, skipped}`: `skipped` are the characters the layout has no key for. |
| `GET /api/live/join/copy?agent=&session=` | `{text}`: the text selected in the session's browser (or in its focused text field). |
| `GET /api/live/vm/vms`, `/api/live/vm/screen?name=`, `/api/live/vm/console?name=&bytes=` | `qemu-mcp`'s live view, with the gateway key: the VMs `{vms: [{name, running, started}]}`, a VM's screen as PNG, its serial console's end `{text, end, running}` (at most 64 KiB). |
| `GET /api/chat/image?agent=&session=&ref=` | One picture of a conversation (a tool's screenshot, a pasted picture), read through the relay; `ref` is the picture's reference from `/api/chat` (`images[].ref`). png, jpeg, gif or webp only, sent with `nosniff` and a sandbox CSP; 400 for a bad reference, 502 when the relay sends no picture (an agent image from before pictures). |
| `POST /api/chat/send` | `{agent, session, text}`: typed into the running session, or resumes an ended one. |
| `POST /api/chat/upload` | `{agent, session, name, data}`: a file for a message, `data` base64 (at most 20 MB, 413 above). The relay saves it under `~/chat-uploads/<session>/` in the agent (delivery `upload`) and the broker answers `{path, name, bytes}`; the web UI then puts an `Attached: <path>` line into the message. 409 when the relay does not announce `uploads`.[^chat] |
| `POST /api/chat/interrupt` | `{agent, session}`: Esc into the session's pane (Stop). |
| `GET /api/mcp` | The stack MCP list (from the host worker), every agent's MCP report, and agents whose relay cannot report yet. |
| `POST /api/mcp/save` | `{servers, hash}`: a new stack MCP list, written by the host worker (job `mcp_save`); refused if the list changed since `hash`. |
| `GET /api/oidc/settings` | Admins: the OIDC settings the broker runs with (`hasSecret` instead of the secret), whether OIDC is on, a suggested redirect URL and whether a host worker is connected. |
| `POST /api/oidc/discover` | Admins: `{source}`: issuer, Well-Known URL or the discovery document itself; returns the checked issuer, endpoints and warnings. Saves nothing. |
| `POST /api/oidc/save` | Admins: the settings (`issuer`, `clientId`, `clientSecret` (empty keeps it), `redirectUrl`, `allowRoles`, `allowGroups`, `allowEmails`, `adminRoles`, `adminGroups`, `adminEmails`, `only`, `sessionHours`) or `{disable: true}`; checked, then written by the host worker (job `oidc_save`), which recreates the broker.[^oidc] |
| `GET /api/oidc/login`, `GET /api/oidc/callback` | Public: the OIDC sign-in flow (browser navigation). `?app=<challenge>` on the login starts [the iOS app's flow](#how-does-the-ios-app-sign-in). |
| `POST /api/oidc/app-session` | Public, only with OIDC on (else 404): `{code, verifier}` from the iOS app's sign-in; returns `{session, expires, user}`. |
| `POST /api/mcp/check` | Asks every agent's relay (or `{agent}`) to check its MCP servers now. |
| `POST /api/mcp/remove` | `{agent, name}`: removes a server the agent added itself. |
| `GET /api/usage?tz=` | Token usage per day, hour, agent, model and session, plan limits and the API-price estimate.[^usage] |
| `GET /api/usage/weekly` | The weekly token summary as phei would send it now: `{from, to, text}` for last week (Monday to Monday, UTC), with `error` when phei's task figures are missing. |
| `GET /api/sessions` | Every agent's sessions, as reported by the host worker: per session its folder, branch, title, prompts, tokens (`usage`, `models`), context, `skills` (how often each skill was loaded) and `live` while it runs. |
| `GET /api/containers` | Container status from the host worker. |
| `POST /api/containers/action` | Queue an operation: `check`, `update`, `restart`, `logs`, `update_all`, `apply`, `session_resume`, `session_delete` (`session_resume` needs an ended session; `session_delete` takes an ended one or a running one that is not working on a turn, which the host worker ends first; 409 otherwise) (`mcp_save`, `oidc_save` and `env_save` go through `/api/mcp/save`, `/api/oidc/save` and `/api/env/save`). |
| `GET /api/containers/job` | Output and result of the current or last operation.[^containers] |
| `GET /api/term?agent=&pane=&cols=&rows=&mode=` | WebSocket: the agent's tmux through the host worker; `mode=login` (without a pane) runs `claude auth login` in the agent instead.[^term] |
| `GET /api/file?agent=&path=` | A file of an agent for the file viewer, read by the host worker (absolute, clean path; at most 5 MB, 413 above; 503 without a host worker). Plain text and common images keep their type, anything else is sent as text or `application/octet-stream`, with `nosniff`. For an HTML file or a PDF, `X-Stack-File-Grant` names its signed `/files/…` link (only with `BROKER_TOKEN`). A folder answers its listing as JSON (`{host, entries: [{name, dir, size}], more}`, `host` set for a bind mount) with `X-Stack-File-Kind: dir`. |
| `POST /api/file/open` | `{agent, path}`: the host worker opens a folder under one of the agent's bind mounts in the host's file manager. 204, 502 with the opener's error (no desktop session), 503 for a worker without `file_open`.[^files] |
| `GET /files/{token}/{path...}` | Public; the signed token (one agent, one folder, one hour) is the credential. An HTML file and the files below its folder, sent with a sandbox CSP and no cookie; only the web UI may frame it (`frame-ancestors 'self'`, `X-Frame-Options: SAMEORIGIN`).[^files] |
| `GET /api/artifacts` | The artifact library `{artifacts, agents}`: each artifact with `slug, title, url, version` (latest heard of), `contentVersion` (of the copy), `agent, account, updated, files: [{path, bytes}], stale`; `agents` are the agents that are no local-model agents, `{agent, account, name, ready}`, `ready` when their relay announces `artifacts`.[^artifacts] |
| `GET /api/artifacts/{slug}` | One artifact with its last 30 events (`history`: `{at, agent, account, session, action, version}`) and `view`, the signed link of its copy (one hour). 404 if the library does not have it. |
| `DELETE /api/artifacts/{slug}` | Admins: forget the local copy; the artifact on claude.ai stays. 204. |
| `POST /api/artifacts/import` | `{agent}`: starts a session in the agent that lists its account's artifacts and reads each once, so they come into the library. 400 for a local-model agent, 409 when its relay does not announce `artifacts`; answers `{ok, agent, pane}`. |
| `GET /artifact-view/{token}/{path...}` | Public; the signed token (one artifact, one hour) is the credential. A file of the copy with the file viewer's sandbox CSP, `frame-ancestors 'self'` and no cookie. |
| `GET /api/ports` | The forwarded ports by agent: `{agents: {<agent>: [{port, host}]}}`; empty when `AGENT_PORTS=0`.[^ports] |
| `GET /port-link?agent=&url=` | 302 from an agent's local URL to the host port that reaches it: its forwarded port, or a spare slot lent to that port; 400 for a URL not of the agent's machine, 409 without a spare slot.[^portlink] |
| `POST /api/push/register`, `/unregister`, `GET /api/push/status`, `POST /api/push/test` | Push notifications for the iOS app, see below. |
| `GET /api/webpush`, `POST /api/webpush/subscribe`, `/unsubscribe`, `/test`; admins: `GET /api/webpush/subscriptions`, `DELETE /api/webpush/subscriptions/{id}` | Web Push for browsers, see [Which endpoints serve Web Push?](#which-endpoints-serve-web-push) |
| `GET /` | The web UI's files. An unknown `/api/…` path answers 404 in JSON. |

A native client such as the iOS app sends `Authorization: Bearer <BROKER_TOKEN>` and needs no
`Origin` or cookie: a valid Bearer token skips the browser checks (JSON and same-origin), which
only guard cookie sessions. The access list (`BROKER_ALLOW`) applies to it like to a browser.

# Which endpoints serve the iOS app?

They need the same access as the rest of `/api` (Bearer `BROKER_TOKEN` or the sign-in cookie).
They work with push off; then devices are stored but nothing is sent. Setup:
[Get push notifications on your iPhone](../how-to/get-push-notifications-on-iphone.md).

| Method and path | Body | Answer |
|---|---|---|
| `POST /api/push/register` | `{"token": "<hex device token>", "environment": "development" \| "production", "device": "<device name>", "topic": "<bundle ID>"}` | 204. Stores the device, or replaces the entry with the same token.[^push] `token` is hex, 32 to 200 bytes (case-insensitive); `environment` is required; `topic` may be empty (then `BROKER_APNS_TOPIC` is used). 400 with `{"error"}` otherwise. |
| `POST /api/push/unregister` | `{"token": "…"}` | 204, also for an unknown token. |
| `GET /api/push/status` | | `{"enabled": bool, "devices": [{"device", "environment", "registered" (RFC 3339), "lastError", "tokenSuffix"}]}`. `enabled`: the APNs key is configured and loaded. Tokens are never returned in full, only their last 8 hex characters. When credentials are set but unusable, `"error"` says why. |
| `POST /api/push/test` | `{"token": "…"}` or empty (all devices) | `{"results": [{"tokenSuffix", "ok", "status", "reason"}]}`: APNs' HTTP status and reason per device, sent now. 409 when push is off, 404 for an unknown token. |

A push goes out in the background when a new item enters the inbox, not when an item changes
or goes away. Its payload:

```json
{"aps": {"alert": {"title": "claude-2 · Permission", "body": "Run the migration"},
         "sound": "default", "thread-id": "claude-2", "category": "MARATHON_PERMISSION"},
 "itemId": "4f1c…", "kind": "permission", "agent": "claude-2", "sessionId": "7a1b…"}
```

A question the person can answer with a few buttons gets a category with fixed buttons
(`MARATHON_YESNO`, `MARATHON_PICK2` … `4`, `MARATHON_IDLE_YESNO`, `MARATHON_IDLE_PICK2` … `3`)
and a `quick` list: per button, in order, the action `{"name", "context"}` the app sends to
`POST /api/action` (`broker/pushanswer.go`).[^pushanswer] For a numbered category the body is the question,
then one line per option:

```json
{"aps": {"alert": {"title": "claude-2 · Turn finished", "body": "Which targets to keep?\n1  Both\n2  Web only\n3  API only"},
         "sound": "default", "thread-id": "claude-2", "category": "MARATHON_IDLE_PICK3"},
 "itemId": "…", "kind": "idle", "agent": "claude-2", "sessionId": "…",
 "quick": [{"name": "idle.reply", "context": {"open": [""], "choice": [["Both"]], "prompt": ""}}, …]}
```

Quick answers are sent for a finished turn in tmux with exactly one open point that has two or
three options, Claude's question with one single-choice question, an `ask_user` confirm or
choice and a startup question (two to four options each). A payload with them over 3,800 bytes
is sent without them.

Headers: `apns-push-type: alert`, `apns-priority: 10`, `apns-topic` (the device's topic, else
`BROKER_APNS_TOPIC`), `apns-collapse-id` (the item ID, at most 64 bytes), `apns-expiration`
(one hour). APNs' 410 `Unregistered` and 400 `BadDeviceToken` or `DeviceTokenNotForTopic`
remove the device; other errors are kept as its `lastError`.

# Which endpoints serve Web Push?

The web UI's **Notifications on this device** (Settings) uses them; same access as the rest of
`/api`, the list and Remove for admins only (see [Which endpoints serve the web UI and stackctl?](#which-endpoints-serve-the-web-ui-and-stackctl)).
The broker sends a browser the same items as the iOS app (a new inbox item still open
after 5 seconds), encrypted with RFC 8291 (`aes128gcm`) and signed with VAPID (RFC 8292) using
`BROKER_WEBPUSH_PRIVATE_KEY`.[^webpush]

A subscription belongs to the user who made it (the OIDC user, or the inbox token): only they or
an admin may renew, test or end it (403 otherwise). It is signed for that user and the sign-in
settings of the time; it ends when the inbox token, the OIDC client or the allow and admin lists
change (as the sessions do), when its user signed in through OIDC and OIDC is off, when it was
made with the token and `BROKER_OIDC_ONLY` is set, or after 30 days without a renewal (the web
UI renews it at every start). The broker cannot ask the provider whether one user is still in
its groups and roles without a session: that takes effect when the allow lists change or after
those 30 days.

Web pushes go out beside the APNs pushes, never before them: 8 at a time, each request (connect,
TLS, answer) within 5 seconds. Redirects are not followed and count as failures. A subscription
is dropped on 404 or 410, after 5 failures in a row, or once it has been failing for more than
3 days.

| Method and path | Body | Answer |
|---|---|---|
| `GET /api/webpush` | | `{"enabled": bool, "publicKey": "<VAPID public key, base64url>", "subscriptions": n}`; with `"error"` when off. |
| `POST /api/webpush/subscribe` | `PushSubscription.toJSON()` plus `"device"`: `{"endpoint", "keys": {"p256dh", "auth"}, "device"}`; the service worker adds `"oldEndpoint"` when the browser replaced the subscription (that one ends, its device name stays) | 204; stores or renews it. 400 for an endpoint that is not https, not a browser push service (Google, Mozilla, Apple, Microsoft) or not on port 443, or bad keys; 403 when another user's; 409 when Web Push is off, the user has 10 subscriptions or 200 browsers are subscribed. |
| `POST /api/webpush/unsubscribe` | `{"endpoint"}` | 204, also for an unknown one; 403 when another user's. |
| `POST /api/webpush/test` | `{"endpoint"}` | `{"device", "ok", "status", "reason"}`: the push service's answer. 404 when that browser is not subscribed (or its subscription ended), 403 when another user's. |
| `GET /api/webpush/subscriptions` (admins) | | `{"subscriptions": [{"id", "user", "device", "created", "lastOK", "lastError", "failures", "failingSince"}]}`; never the endpoint or the keys. `user` is empty for the inbox token. |
| `DELETE /api/webpush/subscriptions/{id}` (admins) | | 204; 404 for an unknown id. |

The encrypted message the service worker (`webui/public/sw.js`) gets:

```json
{"title": "claude-2 · Permission", "body": "Run the migration", "item": "4f1c…", "kind": "permission"}
```

A push service's 404 or 410 removes the subscription; other errors are kept as its last error.

# Which endpoints serve the host worker?

Bearer `BROKER_TOKEN` only; a cookie or a session value as Bearer is not accepted.

| Method and path | Does |
|---|---|
| `POST /host/report` | Container status, every 20 s.[^hostworker] |
| `GET /host/next` | Long poll for the next operation. |
| `POST /host/job` | Output and result of an operation. |
| `POST /host/sessions` | Session list, every 30 s. |
| `GET /host/term-next` | Long poll for the next terminal to open. |
| `GET /host/term?id=` | WebSocket: the worker's end of a terminal. |
| `GET /host/file-next?wait=` | Long poll (at most 30 s, 204 when nothing came) for the next file to read. |
| `POST /host/file?id=` | The file's bytes, with `X-File-Status`: `ok`, `dir` (a JSON listing), `missing`, `too-large` or `error`. A request with `mode: "open"` is answered `ok` or `error`. |

# How does the iOS app sign in?

With SSO, after RFC 8252 (OAuth 2.0 for native apps), in `broker/oidcapp.go`.[^oidcapp] The app never
gets the cookie; it gets the same signed session value and sends it as Bearer.

1. The app makes a random `verifier` and opens
   `GET /api/oidc/login?app=<challenge>` in an `ASWebAuthenticationSession`, where `challenge`
   is base64url without padding of SHA-256(`verifier`): exactly 43 characters of
   `A-Z a-z 0-9 - _`, anything else is answered with 400. The broker keeps the challenge in the
   signed flow cookie and runs the usual flow with the provider (its own PKCE towards the
   provider, unchanged).
2. `GET /api/oidc/callback` sets no cookie for such a flow. It redirects (303) to the app
   redirect, `com.dateo.marathon://oidc` unless `BROKER_OIDC_APP_REDIRECT` says otherwise:
   - success: `<app redirect>?code=<one-time code>`; the code (32 random bytes, base64url) is
     kept in memory for 2 minutes, at most 1000 at a time;
   - failure: `<app redirect>?error=<code>`, with the codes the sign-in page knows: `denied`,
     `state`, `provider`, `exchange`, `token`, `forbidden`. When the flow cookie is missing or
     expired, the broker cannot know the sign-in came from the app and sends the sheet to the
     web sign-in page (`/?signin_error=state`); the app gets no callback and sees the user
     close the sheet.
3. `POST /api/oidc/app-session` with `{"code": "…", "verifier": "…"}`. The code is used up by
   any attempt. When it is known, younger than 2 minutes and base64url(SHA-256(verifier))
   equals its challenge, the answer is 200
   `{"session": "<session value>", "expires": "<RFC 3339>", "user": "<who>"}`, valid for
   `BROKER_OIDC_SESSION_HOURS`; otherwise 400 `{"error": "…"}`.
4. The app sends `Authorization: Bearer <session value>` to the `/api/*` endpoints above;
   `GET /api/session` answers 204 while it is valid. Signing in again is the only renewal;
   like the cookie, the value cannot be revoked one by one (changing an allow list,
   `BROKER_TOKEN`, the issuer or the client ID ends every OIDC session).

The flow works with `BROKER_OIDC_ONLY=true`.

# How do I call the API from a shell?

```bash
# inbox of a broker on 127.0.0.1:8791 (stackctl's way: Bearer token)
curl -s -H "Authorization: Bearer $BROKER_TOKEN" http://127.0.0.1:8791/api/inbox | jq '.items[].summary'
```

Use a test broker and test tokens for experiments, see [Run a test broker](test-broker.md).

[^main]: `broker/main.go`: the listeners and every route (`hookMux`, `uiMux`).
[^hookauth]: `broker/hookauth.go`: the per-agent hook tokens and the agent taken from the token.
[^sessionowner]: `broker/sessionowner.go`: the owner of each Claude Code and MCP session, and the activity reports cut to the agent's own sessions.
[^relay]: `agents/inbox-relay.py`: the relay's long poll, activity every 4 s and usage every minute.
[^docker]: `broker/docker.go`: `POST /hook/docker`, 404 without `DOCKER_GATE_TOKEN`.
[^spawn]: `broker/spawn.go`: `POST /hook/spawn`, its checks and answers.
[^llm]: `broker/llm.go`: the local-model gateway and its settings.
[^live]: `broker/live.go`: `/browser/{name}/mcp`, `/api/live/browser`, `/api/live/vm/…` and `/api/live/docker/…`; `broker/join.go`: `/api/live/join…`.
[^web]: `broker/web.go`: the access list, the cookie, Bearer sessions and the JSON and same-origin checks.
[^admin]: `broker/admin.go`: who is an admin, and the session's admin mark.
[^a2ui]: `broker/a2ui.go`: the New session form and its `team` choice, and the `ask` surface with its comment field.
[^activity]: `broker/activity.go`: the relays' activity reports and `/api/activity`.
[^phei]: `broker/phei.go`: the proxy to phei's teams, channels and conversation, and its errors; `answerPhei` sends an answer and its comment to phei.
[^chat]: `broker/chat.go`: the conversation endpoints and renaming.
[^transcribe]: `broker/transcribe.go`: `/api/transcribe`.
[^oidc]: `broker/oidc.go`: the OIDC sign-in flow and its settings.
[^usage]: `broker/usage.go`: usage and plan limits.
[^containers]: `broker/containers.go`: container operations through the host worker.
[^term]: `broker/term.go`: terminals, and the login mode.
[^artifacts]: `broker/artifacts.go`: the library, its endpoints, the import session and the signed `/artifact-view/` link.
[^files]: `broker/files.go`: `/api/file`, the signed `/files/…` grant, and `/host/file-next` and `/host/file`.
[^ports]: `broker/ports.go`: the listener per forwarded port and `/api/ports`.
[^portlink]: `broker/portlink.go`: the spare slots and `/port-link`.
[^push]: `broker/push.go`: push devices, the payload and the APNs headers.
[^webpush]: `broker/webpush.go`: Web Push subscriptions, encryption, VAPID and the allowed push services.
[^pushanswer]: `broker/pushanswer.go`: the quick-answer categories and actions.
[^hostworker]: `tui/hostworker.go`: the host worker reports containers every 20 s and sessions every 30 s.
[^oidcapp]: `broker/oidcapp.go`: the iOS app's SSO sign-in and `/api/oidc/app-session`.
