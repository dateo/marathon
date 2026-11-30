# How-to guides

Tasks for running and using the stack, start to finish.

* [How do I set up the stack?](get-started.md) - First setup from a fresh checkout: prerequisites, the .env file, building and starting the agents, and logging each agent in to Claude.
* [How do I work with stackctl?](use-stackctl.md) - The stackctl terminal UI tab by tab: containers, accounts, sessions, the inbox, the .env editor and the setup wizard, with their keys and the embedded tmux terminal.
* [How do I use the web UI from my phone?](use-the-web-ui-from-your-phone.md) - Publish the web UI on a VPN interface, allow your phone's address, sign in with the QR code, and find your way around the Agents, Sessions, Inbox, Usage and Containers pages.
* [How do I get push notifications on my iPhone?](get-push-notifications-on-iphone.md) - Let the session-broker push every new inbox item to the marathon iOS app through Apple's APNs: the APNs key, key ID, team ID and bundle ID, the BROKER_APNS_* settings, mounting the .p8 key, testing and troubleshooting.
* [How do I sign in to the web UI with OIDC?](sign-in-with-oidc.md) - Let people sign in to the web UI through an OpenID Connect provider such as Keycloak instead of sharing BROKER_TOKEN: the BROKER_OIDC_* settings, who may sign in (e-mail addresses, groups, roles), switching the token sign-in off, and trying it against a local Keycloak.
* [How do I set up Keycloak for marathon?](set-up-keycloak-for-marathon.md) - Click-by-click setup of a Keycloak client for the web UI's OIDC sign-in: realm, confidential client with PKCE, redirect and logout URLs, the client role inbox-user, the mappers that put roles and groups into the ID token, assigning the role to users or groups, the matching .env, and checking the ID token.
* [How do I answer what the agents wait for?](answer-the-inbox.md) - Answer permission prompts, questions, finished turns with open points, interrupted sessions and ask_user questions from the web UI or stackctl, and stop a working session.
* [How do I manage the MCP servers of the agents?](manage-mcp-servers.md) - See every MCP server of the stack with its status in each agent, and add, edit, switch off or delete servers for all agents at once from stackctl or the web UI.
* [How do I manage agents and their accounts?](manage-agents-and-accounts.md) - Change how many agents run, log each agent in to its own Claude account, see which account an agent uses, and attach to an agent's tmux.
* [How do I update the stack?](update-and-rebuild.md) - Update Claude Code, the agent image, the broker and the MCP services, know which updates end running Claude sessions, and pick up changes to .env and compose.yaml.
* [How do I run the host worker?](run-the-host-worker.md) - Keep the web UI's Containers page, session operations and browser terminal working without stackctl open, by running stackctl serve as a systemd user service.
* [How do I share skills between agents?](share-skills.md) - Give every agent the same read-only Claude skills from a host folder, while each agent keeps its own private skills.
* [How do I lint the shared repositories with MegaLinter?](run-megalinter.md) - Run a MegaLinter scan of the shared repositories from any agent with the megalint command, and where the report ends up.
* [Troubleshoot the stack](troubleshoot.md) - Symptom, cause and fix for the problems seen most: the web UI not reachable, replies not delivered, sessions shown in the wrong state, MCP tools failing, and where to find the logs.
