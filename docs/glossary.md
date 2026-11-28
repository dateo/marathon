---
type: Reference
title: "Glossary"
description: "The terms used across the stack's documentation and interfaces, from agent and session to open point, relay and host worker."
tags: [glossary, reference]
status: stable
timestamp: "2026-11-27T18:00:00Z"
generated: {by: claude-code/opus-5-5, at: "2026-11-27T18:00:00Z"}
---

# Glossary

| Term | Meaning |
|---|---|
| **A2UI** | A JSON format for agent-made user interfaces ([a2ui.org](https://a2ui.org)). The broker describes every inbox item as an A2UI v1.0 surface; the web UI renders it and sends actions back. |
| **Agent** | One Claude Code container, `claude-1` … `claude-5`, with its own login and tmux. |
| **Background** | A finished turn while Bash commands started with `run_in_background` still run; Claude continues by itself. |
| **Delivery** | Work the broker hands an agent's relay: `reply`, `start`, `transcript` or `interrupt`. |
| **Features** | What an agent's relay announces it can do beyond replies (for example `interrupt`), so the broker never sends an older relay something it does not understand. |
| **Finished turn** | Inbox item of kind `idle`: Claude ended a turn and waits for the next prompt. |
| **Gateway key** | `MCP_GATEWAY_KEY`: the token between agents and the broker's hook listener, the MCP bridges and MegaLinter. |
| **Hook** | A Claude Code hook; `stack-inbox-hook` sends permission requests, questions, finished turns and session events to the broker. |
| **Host worker** | stackctl on the host (`stackctl serve` or the open TUI) that runs Docker operations and terminals for the web UI. |
| **Inbox** | The list of everything the sessions wait for, shared by stackctl and the web UI. |
| **Interrupted** | A resumed session whose background commands were stopped when its previous Claude process ended. |
| **Open point** | One entry of the `Still open:` list at the end of a turn; shown as Yes/No, a choice, a text field or a comment. |
| **Pane** | A tmux pane (`%3`); replies are typed into the pane the session runs in. |
| **Relay** | `stack-inbox-relay` in each agent: carries out deliveries and reports activity and usage. |
| **Run** | A piece of long work an agent reports with `notify_start`, `notify_progress` and `notify_end`. |
| **Session** | One Claude Code conversation, identified by a UUID, with a transcript in the agent's `~/.claude`. |
| **session-broker** | The service that holds the inbox, the stack MCP server and the web UI. |
| **Stack MCP list** | `config/mcp-servers.json`: the MCP servers every agent gets, applied by the relays; edited on the MCP page or in stackctl's tab 7. |
| **stack MCP server** | The broker's MCP server, registered in every agent as `stack`: `ask_user`, `await_answer`, `cancel_question`, `notify_*`. |
| **stackctl** | The Go terminal UI and host worker in `tui/`, built to `bin/stackctl`. |
| **Startup question** | A question on Claude Code's own screen before a session starts (trust this folder, a project's `.mcp.json` servers), shown in the inbox as a `dialog` item. |
| **Stop** | Esc into a working session's pane from the web UI: Claude ends the turn. |
| **Surface** | One A2UI user interface, here one per inbox item. |
| **Turn** | One round of Claude working on a prompt, ending with the `Stop` hook. |
