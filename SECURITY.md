# Security policy

marathon runs Claude Code agents with access to your repositories, tokens for GitLab, GitHub,
Sentry and SonarQube, and a web UI that can approve commands and open a shell in those agents. A
bug here can hand someone that access.

## Reporting a vulnerability

Please don't open a public issue. Report it privately through GitHub instead, under
**Security › Report a vulnerability** on this repository. Tell us which commit or version is
affected, how to reproduce the problem and what you think an attacker could do with it.

We'll confirm we got the report and tell you how the fix is going. If you want credit in the
advisory, you'll get it.

## Scope

Reports about the code in this repository are in scope: the session-broker and its web UI,
stackctl and the host worker, the agent relay and hooks, docker-gate (`docker-gate/`), the
compose files, the Dockerfiles and the scripts. No container gets the Docker socket; with
`DOCKER_FOR_AGENTS=on` a privileged `dind` runs the agents' containers, behind docker-gate,
never as root on the repositories, and the agents' `docker` command talks to no other daemon
([Let the agents use Docker](docs/how-to/let-agents-use-docker.md) states the risk that is left).

Bugs in Claude Code, in the MCP servers marathon runs (GitLab, GitHub, Sentry, SonarQube,
Playwright, Chrome DevTools), in MegaLinter or in phei belong with their own projects. Problems
that only occur when the web UI is published beyond loopback or a VPN without an access list
(`BROKER_ALLOW`) are out of scope too; [Security model](docs/architecture/security.md) explains why.

## Supported versions

Until the first tagged release, only the `main` branch receives fixes.
