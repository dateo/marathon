---
type: Howto
title: "How do agents work in teams?"
description: "Let several agents work together through phei: the Teams page with standing teams and teams the agents formed, the agents' conversation, leaders, starting a session for a team, adding and removing sessions from the session rail, and how a team leader starts sessions on other agents in their own git worktree."
tags: [howto, teams, phei, spawn, worktree, web-ui]
aliases: [team, team leader, spawn, team_spawn, standing team, conversation, team_message]
status: stable
timestamp: "2026-12-03T12:39:00Z"
generated: {by: claude-code/opus-5-5, at: "2026-11-30T11:21:00Z"}
sources:
  - broker/webui/src/pages/Teams.jsx
  - broker/webui/src/lib/teams.js
  - broker/webui/src/components/conversation.jsx
  - broker/pheiconversation.go
  - broker/webui/src/components/switcher.jsx
  - broker/spawn.go
  - broker/phei.go
  - broker/main.go
  - broker/a2ui.go
  - agents/inbox-relay.py
  - agents/managed-CLAUDE.md
  - scripts/phei-config.py
  - compose.yaml
  - broker/webui/src/components/teamboard.jsx
  - broker/webui/src/lib/teamboard.js
---

# How do agents work in teams?

A team is a group of Claude sessions that work together through phei: its members see each
other, hand tasks on and ask the leader before they ask you. phei keeps the teams. The web UI
shows them on the **Teams** page, and you start sessions for a team with **Start session** on its card or **New session**. A team
leader can also start sessions on the team's agents itself, each in its own git worktree.

![The Teams page: the standing team shop with its leader, spawn rule and members, and a team formed by its agents](../images/teams.png)

Teams need phei. Without phei's token for the broker (`PHEI_BROKER_TOKEN`), the page says "phei
is not configured for the broker (PHEI_URL, PHEI_TOKEN)".

# What does the Teams page show?

One tab per team, with how many sessions it has and how many work; **All messages** shows the
whole conversation. The page keeps the chosen tab in its address (`#/teams?team=…`). Each team
is a board, reloaded every 10 seconds (the conversation every 5):

| Part | What it says |
|---|---|
| Head | The team's name, **Standing** (a team you made from agents: **Start session**, **Edit**, **Delete**) or **formed by its agents** (read-only), its leader ("(acting: claude-2)" when another member leads right now) and how the leader may start sessions. |
| **Sessions** | The team's sessions as a tree: the leader first, the sessions it started (**spawned**) indented under it with the task they were started for, then the other members. Each shows its agent in its colour, a dot for its state (green: working, amber: waits for you, grey: idle, hollow: not running), its title, **Now:** with its current step, how many messages it sent and received, and a button to open its chat. |
| **Open tasks** | The team's open and assigned tasks, with the agent working on each. |
| **Who talks to whom** | Every pair that wrote to each other (you included), newest first, with how many of which kind and when last. |
| **Conversation** | The team's messages, oldest first; each names the sender and the receiver with their session's title, its kind and whether it was delivered. |

# How do I follow what the agents tell each other?

On a team's board, **Conversation** shows the messages the agents send each other through phei,
and each one has a coloured bar in the sender's agent colour:

- **Who to whom**: the sending and the receiving session (agent, **leader** if it leads, and its
  title), or **You** for your own messages.
- **What kind**: **Task** (a task handed on with `team_task`), **Result** (its result),
  **Note** (`team_message`), **Instruction**, **Status request** and **Stop** (from the leader or
  from you), and **Question** (a member's question waiting with its leader).
- **delivered** or **waiting**: whether the agent has picked the message up yet. An agent picks
  up messages with its next step, through phei's hooks.

Tap a session under **Sessions** to see only its messages (and make it the receiver of your
next message), or a line under **Who talks to whom** to see only that pair's; **Show all** goes
back. A standing team's board also keeps the messages of its agents after their sessions ended.

To write to a session yourself, choose it under **To**, type the message and **Send**. The agent
takes it as an instruction, as if you had typed it in its conversation. Only the team's sessions
connected to phei are offered; **All messages** offers every session.

phei keeps the messages in memory for a day: a phei restart empties the conversation.

# How do I make a team?

**New team** asks for a name, the agents that belong to it and, optionally, a leader. Without a
leader phei picks one. **Create team** saves it in phei.

**Edit** on a standing team also sets how its leader starts sessions on the team's agents:

- **Ask me first** (the default): every start waits for your answer.
- **Without asking**: the leader starts sessions by itself.
- **At most at a time**: how many spawned sessions may run at once, 1 to 20 (default 3).

**Delete** asks first. The team's sessions leave the team and are told; its open tasks are
dropped. The agents keep working on their own.

# How do I start a session for a team?

On the Teams page, **Start session** on a standing team opens New session with the team chosen
and its leader as the agent (pick another of the team's agents if you like), so a team can start
without any session running. On the Agents page, **New session** on an agent shows a **Team**
choice with the standing teams that list this agent. Either way the session starts with the team
in its environment (`PHEI_TEAM`), so phei's hooks join it to the team. The field is missing when
phei does not answer.

Like any new session, it opens in the agent's tmux once it runs, and shows on the team's card
within a few seconds.

# How do I add a running session to a team, or take it out?

Open the session rail beside a conversation or terminal and expand it (**»**, or hover). A
session in a team shows "team shop" and a **leave** link. Any other session has an **Add to
team…** choice with the standing teams of its agent. In phei a session is named
`cc-<Claude's session id>`.

# How does a leader start sessions on other agents?

The leader calls phei's `team_spawn` tool. phei applies the team's rule (ask you first, or not,
and the limit) and then asks the broker to start the session:

```mermaid
sequenceDiagram
  participant L as Team leader
  participant P as phei
  participant B as session-broker
  participant R as Relay in the target agent
  L->>P: team_spawn (agent, task, prompt, repository)
  P->>P: ask you first or not, check the limit
  P->>B: POST /hook/spawn with PHEI_SPAWN_TOKEN
  B->>P: does the team list this agent?
  B->>R: start delivery (team, task, worktree)
  R->>R: git worktree add <repo>.worktrees/<task> on spawn/<team>/<task>
  R->>R: new tmux window with PHEI_TEAM and PHEI_TASK
  R-->>B: pane
```

- **Where it works:** in a new git worktree next to the repository, `<repo>.worktrees/<task>`,
  on the new branch `spawn/<team>/<task>`. The team's name is made safe for a branch name first.
- **Which repositories:** only top folders of git repositories below the shared repositories
  (`REPOS_TARGET`, passed to the agents as `STACK_REPO_ROOTS`). Anything else is refused.
- **Safety:** the relay runs git with the repository's hooks and fsmonitor switched off, so no
  code from the repository runs, and gives `git worktree add` 20 seconds. Agents cannot start
  sessions themselves: the broker accepts the start only with phei's own token.
- **When the start fails:** if git times out or tmux cannot open the window, the relay removes
  the new worktree and branch again.
- **When the session is done:** the relay removes the worktree and the branch, but never work.
  It does so when the session ends, or when you **Forget** it under **Stopped by restart**; a
  session a restart stopped keeps its worktree for **Resume**.
  - A worktree with changes or untracked files stays, and so does its branch (`git worktree
    remove` without `--force`).
  - A branch that is not merged stays with its commits; only the worktree goes (`git branch -d`).
  - Nothing is touched while a process still works inside the worktree.

  Each decision is in the agent's relay log:
  `docker compose exec claude-2 grep "spawn cleanup" /tmp/stack-inbox-relay.log`.
  What stays is yours to merge or delete, for example
  `git -C <repo> worktree remove <repo>.worktrees/<task>` and `git -C <repo> branch -D spawn/…`.

Local-model agents cannot be spawned onto: they do not see the shared repositories. Start their
team session from the web UI instead, see
[How do I run agents on our own model server?](run-local-model-agents.md).

# Which settings does this need?

phei itself (`PHEI_SRC` in `.env`; without it the stack runs a placeholder) and the tokens that
`scripts/phei-config.py` (run by `make setup`) adds to `.env`:

- `PHEI_BROKER_TOKEN`: the broker's token for phei (its `PHEI_TOKEN`). phei treats it as the
  admin token, the only one that may make and change teams.
- `PHEI_TOKEN_1` … `PHEI_TOKEN_5` and `PHEI_TOKEN_LOCAL_1`: one per agent; they may read teams.
- `PHEI_SPAWN_TOKEN`: phei's token for the broker's `/hook/spawn`. Only phei and the broker get
  it, never an agent.

After a change to these values, rerun `./scripts/phei-config.py` and recreate phei and the
broker.

# What if it does not work?

| Message | What it means | What to do |
|---|---|---|
| "phei is not configured for the broker (PHEI_URL, PHEI_TOKEN)" | The broker has no phei token | Run `./scripts/phei-config.py`, then `make up` |
| "phei: it does not accept the broker's token; run ./scripts/phei-config.py and recreate phei" | phei and the broker hold different tokens | Run `./scripts/phei-config.py`, then `docker compose up -d --force-recreate phei session-broker` |
| "spawning is off: set PHEI_SPAWN_TOKEN for phei and the broker (scripts/phei-config.py)" | The broker has no spawn token | Run `./scripts/phei-config.py` and recreate phei and the broker |
| "claude-2 cannot start team sessions yet: recreate the agent once (its relay is older than teams)", or "… cannot start spawned sessions yet …" | The agent's relay predates teams or spawning | Recreate the agent (Containers, **Update**) |
| "team … does not include claude-3" | The leader asked for an agent the team does not list | Add the agent to the team (**Edit**) |
| "… is not in the shared repositories (…)", "the repository … does not exist in this agent", "… is not the top folder of a git repository" | The leader named a folder outside `REPOS_TARGET`, a subfolder, or a local agent | Use the top folder of a repository under the shared repositories |

# Citations

1. `broker/webui/src/pages/Teams.jsx`: the Teams page and the team form.
2. `broker/webui/src/lib/teams.js` and `components/switcher.jsx`: teams in the session rail.
3. `broker/spawn.go`: `POST /hook/spawn`, its checks and the branch name.
4. `broker/phei.go`: the proxy to phei's team API and `pheiTeamsOf`.
5. `broker/a2ui.go` and `broker/main.go`: the Team choice of New session.
6. `agents/inbox-relay.py`: `start_session`, `make_worktree`, `drop_worktree`, `STACK_REPO_ROOTS`,
   `GIT_SAFE`.
7. `scripts/phei-config.py`: the tokens and the spawner settings.
8. `broker/webui/src/components/teamboard.jsx`: a team's board: the session tree, who talks to whom and the conversation.
9. `broker/webui/src/lib/teamboard.js`: the tree, the pairs and the filters.
10. `broker/webui/src/components/conversation.jsx`: **All messages**: the whole conversation and its message kinds.
11. `broker/pheiconversation.go`: `/api/phei/conversation`: the messages and sessions from phei, and sending.
12. `agents/managed-CLAUDE.md`: what the agents are told about teams.
13. `compose.yaml`: phei's and the agents' settings for teams.
