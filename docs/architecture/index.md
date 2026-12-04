# Architecture

How the stack is built: services, data flows, state and security.

* [Architecture overview](overview.md) - The services of the stack, how they connect, and which part does what: agents, the local-model agent, session-broker, phei, MCP services, MegaLinter and the stackctl host tool.
* [The session inbox](session-inbox.md) - How permission prompts, questions, finished turns, MCP questions and interrupted sessions travel from Claude Code through the session-broker to stackctl and the web UI, and how answers travel back.
* [The agent relay](agent-relay.md) - What stack-inbox-relay does inside each agent: deliveries from the broker (replies, new and spawned sessions, transcripts, Stop, rename), activity and usage reports with status and current step, the list of sessions a restart stopped, and the safety checks before it types into tmux or runs git.
* [The host worker](host-worker.md) - How the web UI's Containers, Sessions and terminal features work although the broker has no Docker access: stackctl on the host reports status, runs a fixed set of operations and bridges tmux into the browser.
* [The stack MCP server](stack-mcp-server.md) - The session-broker's MCP server for the agents: the ask_user, await_answer, cancel_question and notify_* tools, their limits, and how sessions survive a broker restart.
* [State and restarts](state-and-restarts.md) - Where the stack keeps its state, what survives a broker redeploy or an agent recreation, and how finished turns, interrupted tasks, sessions stopped by a restart and MCP sessions are recovered.
* [Security model](security.md) - Who can reach what in the stack: the two broker listeners and their tokens, the web access list, browser protections, secrets in .env, the local-model agent's boundary, and the limits of agent isolation.
