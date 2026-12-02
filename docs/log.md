# Documentation update log

## 2026-12-02

* **Update**: Push notifications can carry quick answers: for a question with a few options the broker picks a category with fixed buttons (Yes and No, or 1 to 4 with the options numbered in the body) and puts in `quick` the action each button sends. A finished turn's inbox item now shows `report_turn`'s options for its open points; before, they were parsed again from the bare question ([broker API](developer/broker-api.md)).
* **Fix**: The back arrow of a conversation always led to the Sessions page. A conversation's route now carries the page it was opened from (`?from=`), and back returns there, also after the terminal or a switch to another conversation ([UI design](developer/ui-design.md)).
* **Update**: Claude reports the end of a turn in structured form: the built-in MCP server `marathon` (`agents/turn-mcp.py`, in every agent, local-model agents too) has `report_turn(summary, open_points[])`, allowed without a prompt. The broker builds the finished turn's inbox item from it (summary, open points with their options) and parses the `Still open:` list only without a report. `agents/managed-CLAUDE.md` asks for it and says how replies read in the inbox and on a phone ([session inbox](architecture/session-inbox.md), [Answer the inbox](how-to/answer-the-inbox.md), [Manage MCP servers](how-to/manage-mcp-servers.md), [overview](architecture/overview.md), [glossary](glossary.md)).
* **Update**: A running session whose turn has finished can be deleted from the Sessions page and stackctl: the host worker ends its Claude process and closes its tmux pane first. A session working on a turn is still refused ([host worker](architecture/host-worker.md), [broker API](developer/broker-api.md), [Use the web UI from your phone](how-to/use-the-web-ui-from-your-phone.md)).

## 2026-11-30

* **Update**: New session starts on the agent with the most plan usage left before its reset when no agent is chosen, with a note why ([UI design](developer/ui-design.md), [broker API](developer/broker-api.md)).

* **Update**: Spawned team sessions clean up after themselves: when one ends or is forgotten from the Stopped by restart list, the relay removes its worktree and `spawn/…` branch, but keeps a worktree with changes and a branch that is not merged ([Work in teams](how-to/work-in-teams.md), [agent relay](architecture/agent-relay.md), [state and restarts](architecture/state-and-restarts.md)). Local-model agents have their own colour, `chart-6` … `chart-8` ([UI design](developer/ui-design.md)). The MCP page no longer asks to recreate `claude-local-1`, and `local-agents-config.py` fills in the empty `LLM_TOKEN_LOCAL_1` line ([Run local-model agents](how-to/run-local-model-agents.md), [Manage MCP servers](how-to/manage-mcp-servers.md)).

* **Creation**: [Run an agent on our own model server](how-to/run-local-model-agents.md): `claude-local-1` on your own vLLM through the broker's `/llm` gateway (`VLLM_URL`, `VLLM_API_KEY`, `LLM_TOKEN_LOCAL_1`, `LOCAL_REPOS_DIR`), choosing the model on the Containers page, what the agent can reach on `local-net`, and its errors.
* **Creation**: [Work in teams](how-to/work-in-teams.md): standing teams on the Teams page, a leader that starts sessions on the team's agents in their own git worktree (`spawn/<team>/<task>`), adding sessions to a team from the session rail, and the errors. [Choose how phei reaches you](how-to/set-up-phei-channels.md): the Channels page, adding a channel in `phei/channels.yaml` and `phei/phei.env`, and `PHEI_PUBLIC_URL`.
* **Update**: The web UI pages describe the session rail and switcher (Alt+\`, Alt+K, Alt+↑/↓), renaming a session, the current step, "Waits for you in the terminal", logging an agent in from the Agents page, clickable links and copy in the browser terminal, and the Stopped by restart list with Resume; the [glossary](glossary.md), [UI design](developer/ui-design.md), [broker API](developer/broker-api.md), [agent relay](architecture/agent-relay.md), [state and restarts](architecture/state-and-restarts.md), [security](architecture/security.md) and [overview](architecture/overview.md) cover teams, spawning, phei and the local-model agent. [Manage agents](how-to/manage-agents-and-accounts.md) mentions the GitHub CLI in the agent image.
* **Update**: All screenshots in [images/](images/) were retaken with the current web UI, plus `teams.png` and `channels.png`; `scripts/demo/` now also plays phei, the vLLM server and a local-model agent.

* **Update**: The commit-msg hook (and the CI check that runs it) rejects attribution trailers and generator notes only, like the pre-commit hook; a message may name Claude Code, which marathon's own changes need. The [developer guide](developer/developer-guide.md#how-do-i-set-up-the-commit-hooks) says so.

* **Update**: The iOS app can sign in with SSO: `GET /api/oidc/login?app=<challenge>` ends at the app's URL scheme (`BROKER_OIDC_APP_REDIRECT`, default `com.dateo.marathon://oidc`) with a one-time code, `POST /api/oidc/app-session` exchanges it with the app's PKCE verifier for a session value, and the `/api/*` endpoints accept that value as `Authorization: Bearer`; `/api/node` says `ssoApp`. Documented in [Sign in with OIDC](how-to/sign-in-with-oidc.md#sign-in-from-the-ios-app) and the [broker API](developer/broker-api.md#how-does-the-ios-app-sign-in).
* **Creation**: [Get push notifications on your iPhone](how-to/get-push-notifications-on-iphone.md): the session-broker sends an APNs push to the marathon iOS app for every new inbox item (`BROKER_APNS_KEY_FILE`, `BROKER_APNS_KEY_ID`, `BROKER_APNS_TEAM_ID`, `BROKER_APNS_TOPIC`; the `.p8` key mounted read-only through `compose.override.yaml`). Registered devices are kept in the new `broker_state` volume (`BROKER_STATE_DIR`).
* **Update**: The [broker API](developer/broker-api.md) lists `/api/push/register`, `/unregister`, `/status` and `/test` and says that a native client with the Bearer token needs no `Origin`; [State and restarts](architecture/state-and-restarts.md) lists the push devices.

* **Update**: `scripts/github-settings.sh` also turns on GitHub's "Automatically delete head branches", so merged pull request branches no longer pile up; [OpenSSF Baseline Level 1](developer/openssf-baseline.md) lists it.

* **Fix**: Saving on the Sign-in page with a host worker built before the page failed with `unknown operation "oidc_save"`. The worker now lists its operations in its report; the broker refuses to queue the save for an older one, and the page says to rebuild and restart stackctl. [Update the stack](how-to/update-and-rebuild.md) and [Troubleshooting](how-to/troubleshoot.md) say so.

* **Update**: The OIDC provider can be imported from its Well-Known URL, a saved `openid-configuration` file or pasted JSON, in the web UI (new page **Sign-in**, saved through the host worker) and in stackctl's Setup guide (step **Web inbox sign-in (OIDC)**); only the issuer is kept, client ID and secret are entered by hand. `BROKER_OIDC_ISSUER` accepts the Well-Known URL. Documented in [Sign in with OIDC](how-to/sign-in-with-oidc.md#what-does-the-import-take-from-the-provider), [Set up Keycloak](how-to/set-up-keycloak-for-marathon.md), the [security model](architecture/security.md), [stackctl](how-to/use-stackctl.md) and the [broker API](developer/broker-api.md).

* **Fix**: The sequence diagram in [Sign in with OIDC](how-to/sign-in-with-oidc.md) renders on GitHub again (a `;` in a message ended the statement); a test keeps `;` out of Mermaid blocks.

* **Fix**: `scripts/keycloak/test-broker.sh` waits for Keycloak to start (up to two minutes) instead of failing right after `up -d`; [Sign in with OIDC](how-to/sign-in-with-oidc.md) says so.

* **Creation**: [Set up Keycloak for marathon](how-to/set-up-keycloak-for-marathon.md): the Keycloak client click by click, with the client role `inbox-user`, the mappers that put roles and groups into the ID token, role assignment through groups, and checking the ID token.
* **Update**: [Sign in with OIDC](how-to/sign-in-with-oidc.md): `BROKER_OIDC_ALLOW_ROLES` lets people in by Keycloak client role (`resource_access.<client ID>.roles`) or realm role (`realm:<name>`); the local Keycloak in `scripts/keycloak/` has the role, its mappers and test users for each case.

* **Creation**: [Sign in with OIDC](how-to/sign-in-with-oidc.md): the web UI can sign people in through an OpenID Connect provider such as Keycloak (`BROKER_OIDC_*`, Authorization Code flow with PKCE, allow lists for verified e-mail addresses and groups, `BROKER_OIDC_ONLY`), with a local Keycloak in `scripts/keycloak/` to try it.
* **Update**: [Use the web UI from your phone](how-to/use-the-web-ui-from-your-phone.md) explains signing in with SSO instead of the token.
* **Update**: [Security model](architecture/security.md) describes the OIDC sign-in and its session cookie; [How do I run a test broker?](developer/test-broker.md) points to the Keycloak test broker.

## 2026-11-28

* **Fix**: AskUserQuestion and permission prompts reach the inbox again when the stack runs without phei (placeholder build or no `PHEI_TOKEN`); with phei they stay phei's. Option previews (mockups, ASCII art) show in the inbox verbatim, and the chosen one goes back to Claude as an annotation.
* **Update**: `security-insights.yml` (Security Insights 2.2) for Baseline tooling; [OpenSSF Baseline Level 1](developer/openssf-baseline.md) says what the Baseline scanner will report and adds the scanner run to the publication steps.
* **Update**: [OpenSSF Baseline Level 1](developer/openssf-baseline.md) has the steps for the day of publication; `scripts/github-settings.sh` also sets the description, homepage and topics from `.github/about.json`; `tests/requirements.txt` lists the Python test dependency; a social preview image in `images/brand/`.
* **Creation**: [OpenSSF Baseline Level 1](developer/openssf-baseline.md): how marathon meets each Level 1 control of the OSPS Baseline (2026.08.28) and the GitHub settings it depends on; `SECURITY.md`, `CONTRIBUTING.md`, a bug report form and a pull request template at the repository root.
* **Update**: The web UI build (`broker/web/`) is no longer in Git: the broker image builds it, `make test` builds it when missing; the [developer guide](developer/developer-guide.md) says so. CI scans for secrets, rejects build output and executables, and treats the base branch name as untrusted input.
* **Update**: marathon has a mark, Waypoint m, in `images/brand/` (light, dark, white, black, small cut, app icon); [UI design](developer/ui-design.md) gives its rules (colours, clear space, minimum sizes, endorsement, don'ts) and the [conventions](developer/conventions.md) point to them. The web UI shows it in the top bar, on the sign-in page and the error pages, and as its favicon.
* **Update**: `README.md` rewritten as the project's front page; the screenshots in [images/](images/) were retaken with neutral demo data from `scripts/demo/`.
* **Update**: phei is optional: without `PHEI_SRC`, or when its source cannot be reached, the stack builds a placeholder and `make build` warns instead of failing.
* **Update**: marathon is open source (AGPL-3.0): a generic compose file with `compose.override.example.yaml` for site mounts, `REPOS_TARGET`, a shipped default MCP list, phei from github.com/dateo/phei, commit hooks and CI.
* **Update**: Code blocks in the web UI are highlighted in their language (or a detected one) and have a Copy button; documented in the phone guide and the conventions.
* **Update**: Startup questions (trust this folder, …) in the inbox, with Yes after 30 seconds for the trust question; the GitHub MCP server in its own container; new sessions can be opened on the Sessions page.
* **Creation**: [Manage MCP servers](how-to/manage-mcp-servers.md): the stack MCP list, its status per agent, and changing it from the web UI and stackctl.
* **Update**: Architecture, API, stackctl, phone, security, state and troubleshooting pages describe the MCP list.
* **Update**: [Troubleshooting](how-to/troubleshoot.md) covers Playwright MCP answering 403 ("Needs authentication") and the agent bootstrap hanging in the plugin install.

## 2026-11-27

* **Creation**: Set up `docs/` as an OKF bundle with [how-to guides](how-to/), [architecture](architecture/) and a [developer guide](developer/), Mermaid diagrams and a [glossary](glossary.md).
* **Update**: Moved `design.md`, `a2ui-plan.md` and `phei-adoption.md` into [developer/](developer/) as `ui-design.md`, `a2ui-plan.md` and `phei-adoption.md`, with frontmatter.
* **Creation**: Added web UI screenshots in [images/](images/), taken with Playwright against a test broker with demo data.
* **Update**: Moved the setup, operation and architecture details out of `README.md` into the bundle, and corrected what had gone stale there: agents keep their home in `claude_N_home` and `claude_N_state` under `/home/USER_NAME`, the repositories are mounted at `~/src/repos`, and the broker's web UI is the one published port.
