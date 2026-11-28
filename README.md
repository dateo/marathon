# marathon

One to five Claude Code agents in Docker, each with its own login and tmux, working on the same
repositories with shared MCP services (GitLab, GitHub, Sentry, SonarQube, Playwright, Chrome DevTools)
and MegaLinter. A session inbox collects everything the agents wait for, so you can answer
permission prompts, questions and open points from your terminal or your phone.

![Agents page: what every Claude session is doing](docs/images/agents.png)

## What you get

- **Agents in containers.** `claude-1` … `claude-5`, each with its own Claude account, history
  and plugins, all on the same repositories (`SHARED_REPOS_DIR`) and shared read-only skills.
- **A session inbox.** Permission prompts, `AskUserQuestion` questions, finished turns with their
  `Still open:` points, interrupted tasks and `ask_user` questions from all agents in one list.
  Yes/no and either/or points become buttons. The terminal keeps working; the first answer wins.
- **A web UI for the phone.** Agents, Sessions, Inbox, conversations with Markdown tables, tmux in
  the browser, Usage with plan limits and an API-price estimate, Containers. Served by the
  broker on loopback or a VPN interface, behind an access list and a token.
- **One MCP list for all agents.** `config/mcp-servers.json` (starting from the shipped default) holds the MCP servers every agent
  gets. The MCP page and stackctl show each server's status in every agent and add, edit, switch
  off or delete servers for all agents at once.
- **stackctl.** A terminal UI for containers, accounts, sessions, the inbox, MCP servers, `.env`
  and the first setup; on the host it also runs the Docker operations the web UI asks for.
- **Startup questions too.** When Claude Code asks before a session starts, for example whether
  to trust a folder, the question shows in the inbox; the trust question is answered Yes after
  30 seconds, because each agent is isolated in its own container.
- **Robust to restarts.** Finished turns are restored from the transcripts, interrupted
  background work can be continued with one tap, and agents keep their MCP session when the
  broker is redeployed.

| Answer open points | Read the conversation | Answer in the conversation |
|---|---|---|
| ![Inbox on a phone](docs/images/phone-inbox.png) | ![Conversation with a table](docs/images/phone-chat.png) | ![Open points in the conversation](docs/images/phone-chat-answer.png) |

## Quick start

You need Linux with Docker Engine and Compose v2, and the Go SDK on the host.

```bash
make tui            # builds stackctl; its Setup tab writes .env, builds, starts, logs in
```

or without stackctl:

```bash
./scripts/setup.sh  # creates .env (mode 0600) with random keys and your host paths
$EDITOR .env        # agent count, repository folder, MCP backend tokens
make build          # build the images
make up             # start the selected agents and services
make agent-1        # attach to agent 1's tmux, then /login in Claude
make check          # status, MCP registrations, account labels, skills
```

Every agent logs in by itself; never put `ANTHROPIC_API_KEY` or `CLAUDE_CODE_OAUTH_TOKEN` into
`.env`. The full walkthrough, including the host paths the containers mount, is in
[Set up the stack](docs/how-to/get-started.md).

## Everyday commands

| Command | Does |
|---|---|
| `make tui` | Build and start stackctl |
| `make up` | Start or reconcile the selected agents (`COMPOSE_PROFILES=instances-N`) |
| `make agent-N` | Attach to agent N's tmux (`Ctrl-b d` detaches) |
| `make ps`, `make logs`, `make check` | Status, logs, smoke check |
| `make build` | Rebuild the images (recreating agents ends their tmux sessions) |
| `make down` | Stop everything, keep the logins (never use `docker compose down -v`) |
| `make serve-install` | Install the host worker as a systemd user service |
| `make web` | Build the web UI into `broker/web` |
| `make test` | Broker, stackctl and web UI tests |

## Web UI on your phone

Pick a VPN interface for the broker and allow your phone's address in stackctl (Setup,
"Web inbox access"), then press `W` and scan the QR code. Details:
[Use the web UI from your phone](docs/how-to/use-the-web-ui-from-your-phone.md).

| Inbox | Sessions |
|---|---|
| ![Inbox with open points as buttons](docs/images/inbox.png) | ![Sessions with tokens and state](docs/images/sessions.png) |
| **Usage** | **Containers** |
| ![Usage with plan limits and cost](docs/images/usage.png) | ![Containers with update status](docs/images/containers.png) |
| **MCP servers** | |
| ![MCP servers with their status per agent](docs/images/mcp.png) | |

## Documentation

The [docs](docs/index.md) folder is an [OKF](https://github.com/GoogleCloudPlatform/knowledge-catalog/blob/main/okf/SPEC.md)
bundle with Mermaid diagrams.

- **How-to guides**: [set up](docs/how-to/get-started.md),
  [stackctl](docs/how-to/use-stackctl.md),
  [web UI from your phone](docs/how-to/use-the-web-ui-from-your-phone.md),
  [answer the inbox](docs/how-to/answer-the-inbox.md),
  [MCP servers](docs/how-to/manage-mcp-servers.md),
  [agents and accounts](docs/how-to/manage-agents-and-accounts.md),
  [update](docs/how-to/update-and-rebuild.md),
  [host worker](docs/how-to/run-the-host-worker.md),
  [shared skills](docs/how-to/share-skills.md),
  [MegaLinter](docs/how-to/run-megalinter.md),
  [troubleshooting](docs/how-to/troubleshoot.md).
- **Architecture**: [overview](docs/architecture/overview.md),
  [session inbox](docs/architecture/session-inbox.md),
  [agent relay](docs/architecture/agent-relay.md),
  [host worker](docs/architecture/host-worker.md),
  [stack MCP server](docs/architecture/stack-mcp-server.md),
  [state and restarts](docs/architecture/state-and-restarts.md),
  [security](docs/architecture/security.md).
- **Developers**: [developer guide](docs/developer/developer-guide.md),
  [repository layout](docs/developer/repository-layout.md),
  [conventions](docs/developer/conventions.md),
  [broker API](docs/developer/broker-api.md),
  [test broker](docs/developer/test-broker.md),
  [new inbox kinds](docs/developer/add-an-inbox-kind.md),
  [UI design](docs/developer/ui-design.md).

## Security in short

Only the broker's web listener is published, on loopback by default. Anyone who can reach it and
holds `BROKER_TOKEN` can approve commands and open a shell in your agents, so keep it on
loopback or a VPN and list the allowed clients in `BROKER_ALLOW`. No container gets the Docker
socket; `.env` is mode 0600 and ignored by Git. See [Security model](docs/architecture/security.md).

## Contributing

```bash
make hooks   # commit hooks: no tooling attribution in commit messages or added lines
make test    # session-broker, stackctl and web UI tests
```

CI runs the same tests and checks the commit messages of every pull request. The
[developer guide](docs/developer/developer-guide.md) explains the parts, how a change reaches a
running stack, and how to try it against a test broker.

phei, which the agents use to report work and ask questions, lives in its own repository:
[github.com/dateo/phei](https://github.com/dateo/phei). It is optional: set `PHEI_SRC` in `.env`
to build it; without it, marathon builds and runs with a placeholder.

## License

marathon is free software under the [GNU Affero General Public License v3.0](LICENSE)
(AGPL-3.0-only). If you run a modified version as a network service, its users are entitled to
its source code.

marathon is an independent project and is not affiliated with or endorsed by Anthropic.
Claude and Claude Code are trademarks of Anthropic.
