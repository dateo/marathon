---
type: Reference
title: "Glossary"
description: "The terms used across the stack's documentation and interfaces, from agent and session to open point, relay, host worker, teams and local-model agents."
tags: [glossary, reference]
status: stable
generated: {by: claude-code/opus-5-5, at: "2026-12-04T07:00:00Z"}
---

# Glossary

| Term | Meaning |
|---|---|
| **A2UI** | A JSON format for agent-made user interfaces ([a2ui.org](https://a2ui.org)). The broker describes every inbox item as an A2UI v1.0 surface; the web UI renders it and sends actions back. |
| **Agent** | One Claude Code container with its own tmux: `claude-1` … `claude-N` (`AGENT_COUNT`), each with its own Claude login, and the local-model agents `claude-local-1` … (`LOCAL_AGENT_COUNT`), which need none. |
| **Artifact library** | marathon's copy of the claude.ai artifacts every account in the stack published, edited or read, built by the broker from the relays' reports; the web UI's Artifacts page and the agents' `list_library_artifacts` and `read_library_artifact` show it. See [How do I see the artifacts of the other accounts?](how-to/share-artifacts-between-accounts.md). |
| **Background** | A finished turn while Bash commands started with `run_in_background` still run; the agent continues by itself. A question or dialog on the session's screen wins: the session then counts as waiting. |
| **Channel** | A way phei reaches you: its inbox, Matrix, Rocket.Chat, mail, Teams, Slack, … Internal channels run on your own servers, external clouds do not. Listed on the Channels page. |
| **Current step** | What a working session does now: its to-do item in progress (`TodoWrite`, `TaskCreate`/`TaskUpdate`) or its latest `notify_progress`. Shown under the session's title. |
| **Delivery** | Work the broker hands an agent's relay: `reply`, `start` (also with a team, a task and a worktree), `transcript`, `interrupt`, `select`, `rename`, `dismiss_restarted`, `mcp_check` or `mcp_remove`. |
| **Features** | What an agent's relay announces it can do beyond replies (`interrupt`, `mcp`, `dialog`, `team`, `restarted`, `spawn`, `rename`, `start-options`), so the broker never sends an older relay something it does not understand. |
| **Finished turn** | Inbox item of kind `idle`: the agent ended a turn and waits for the next prompt. |
| **Flyout** | A panel at the right edge of a web UI page (an inbox request, New session, a session's details): from 900 pixels it pushes the page aside instead of covering it; on a phone it takes the screen. |
| **Gateway key** | `MCP_GATEWAY_KEY`: the token between the Claude agents and the MCP bridges and MegaLinter. |
| **Hook token** | `BROKER_HOOK_TOKEN`: each agent's own token for the broker's hook listener, derived from `BROKER_HOOK_SECRET`; it names the agent. |
| **Hook** | A Claude Code hook; `stack-inbox-hook` sends permission requests, questions, finished turns and session events to the broker. |
| **Host worker** | stackctl on the host (`stackctl serve` or the open TUI) that runs Docker operations and terminals for the web UI. |
| **Inbox** | The list of everything the sessions wait for, shared by stackctl and the web UI. |
| **Intended use** | Personal, business and local use, with Claude accounts and your own model servers, each account under its provider's terms; not pooling accounts or getting around plan limits. See [Who is marathon for, and how may it be used?](intended-use.md). |
| **Interrupted** | A resumed session whose background commands were stopped when its previous agent process ended. After **Resume** from **Stopped by restart** the task continues by itself. |
| **Leader** | The session that leads a team: it may hand on tasks and, if the team allows, start sessions on the team's agents. A standing team names the agent that leads. |
| **`/llm` gateway** | The broker's endpoint (`/llm/v1/messages`) that passes a local agent's requests to vLLM with the vLLM key, which the agent never sees. |
| **Live view** | The pane beside a conversation: its browser live (Playwright or Chrome DevTools, through the broker), its VMs' screens and serial consoles, its agent's Docker containers and their logs, and what the session worked with. |
| **Local-model agent** | `claude-local-1`: Claude Code on your own model server (vLLM) through the broker's `/llm` gateway, on `local-net`, with only its own folder `~/src/local`. Its colour is `chart-6`, after the five agents. |
| **`local-net`** | The internal Docker network of the local agents: it reaches only the session-broker and phei, nothing outside. |
| **Mermaid diagram** | A `mermaid` code block in Markdown. The web UI draws it as a picture, with its source on request; the agents are asked to draw diagrams this way instead of as ASCII art. |
| **Open point** | One entry of the `Still open:` list at the end of a turn, or of `report_turn`'s `open_points`; shown as Yes/No, a choice, a text field or a comment. |
| **Pane** | A tmux pane (`%3`); replies are typed into the pane the session runs in. |
| **phei** | The companion service that agents reach over MCP and hooks: questions on your channels, teams and tasks. |
| **Recently used** | The order the session switcher lists sessions in (Alt+`): the current one first, kept per browser. |
| **Relay** | `stack-inbox-relay` in each agent: carries out deliveries and reports activity and usage. |
| **Run** | A piece of long work an agent reports with `notify_start`, `notify_progress` and `notify_end`. |
| **Session** | One Claude Code conversation, identified by a UUID, with a transcript in the agent's `~/.claude`. |
| **Session rail** | The column beside the web UI's Conversation (and, on a phone, the Terminal) listing the running sessions of all agents; with the keyboard switcher (Alt+`, Alt+K, Alt+↑/↓) it switches between sessions. |
| **Session state** | How the web UI shows what a session does, the same on every page: Needs you, Interrupted, N open points, Ended, New, Working, Background, Idle (see [Use the web UI](how-to/use-the-web-ui-from-your-phone.md#what-do-the-session-states-mean)). |
| **session-broker** | The service that holds the inbox, the stack MCP server and the web UI. |
| **Spawned session** | A session a team leader started for a task (`team_spawn`), in its own git worktree `<repository>.worktrees/<task>` on the branch `spawn/<team>/<task>`. |
| **Stack MCP list** | `config/mcp-servers.json`: the MCP servers the agents `claude-1` … `claude-N` get (not local agents), applied by the relays; edited on the MCP page or in stackctl's tab 7. |
| **stack MCP server** | The broker's MCP server, registered in the agents `claude-1` … `claude-N` as `stack`: `ask_user`, `await_answer`, `cancel_question`, `notify_*`. |
| **stackctl** | The Go terminal UI and host worker in `tui/`, built to `bin/stackctl`. |
| **Standing team** | A team you made on the Teams page from agents, with an optional leader and a rule for starting sessions. Teams the agents form themselves are read-only. |
| **Startup question** | A question on Claude Code's own screen before a session starts (trust this folder, a project's `.mcp.json` servers), shown in the inbox as a `dialog` item. |
| **Stop** | Esc into a working session's pane from the web UI: the agent ends the turn. |
| **Stopped by restart** | Sessions that ran when their container was recreated or restarted; the Agents page offers to **Resume** them with their team and task. |
| **Surface** | One A2UI user interface, here one per inbox item. |
| **Team** | Sessions that work together through phei: they see each other, hand tasks on and ask the leader first. |
| **Team board** | A team's tab on the Teams page: its sessions as a tree with what each does now, who talks to whom, and its conversation. |
| **Terminal view** | One browser terminal on an agent's tmux (the web UI's Terminal page, `#/terminal/<agent>`, which frames `/terminal.html` beside the navigation): a grouped tmux session `view-<id>` with its own current window, ended when the tab closes. |
| **Toast** | A notice at the bottom right of the web UI: a result, a running host operation, a new request, or the broker not answering for 10 seconds; each has a close button. |
| **Turn** | One round of the agent working on a prompt, ending with the `Stop` hook. |
| **vLLM** | The model server the local agents run on (`VLLM_URL`). |
| **Waiting (on screen)** | A session whose screen shows a question, permission prompt or dialog, as Claude Code reports it (`waitingFor` gives the reason, such as "input needed"). Shown as **Needs you**. |
