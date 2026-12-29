---
type: Howto
title: "How do agents work in teams?"
description: "Let several agents work together through phei: the Teams page with standing teams and teams the agents formed, the agents' conversation, leaders, starting a session for a team, adding and removing sessions from the session rail, and how a team leader starts sessions on other agents in their own git worktree."
tags: [howto, teams, phei, spawn, worktree, web-ui]
aliases: [team, team leader, spawn, team_spawn, standing team, conversation, team_message]
status: stable
generated: {by: claude-code/opus-5-5, at: "2026-12-11T18:30:00Z"}
sources:
  - {id: teams-page, resource: ../../broker/webui/src/pages/Teams.jsx, title: "The Teams page, its reload intervals and the team form"}
  - {id: teamboard, resource: ../../broker/webui/src/components/teamboard.jsx, title: "A team's board: the session tree, who talks to whom and the conversation"}
  - {id: teamboard-lib, resource: ../../broker/webui/src/lib/teamboard.js, title: "The tree, the pairs and the filters"}
  - {id: teamlead, resource: ../../broker/webui/src/components/teamlead.jsx, title: "New task for the team, and the tasks for the leader with what was handed out for them"}
  - {id: conversation, resource: ../../broker/webui/src/components/conversation.jsx, title: "All messages: the whole conversation and its message kinds"}
  - {id: phei-conversation, resource: ../../broker/pheiconversation.go, title: "The messages and sessions from phei, and sending"}
  - {id: teams-lib, resource: ../../broker/webui/src/lib/teams.js, title: "Teams in the session rail"}
  - {id: switcher, resource: ../../broker/webui/src/components/switcher.jsx, title: "The session rail with leave and Add to team"}
  - {id: spawn, resource: ../../broker/spawn.go, title: "POST /hook/spawn, its checks and the branch name"}
  - {id: phei, resource: ../../broker/phei.go, title: "The proxy to phei's team API and its errors"}
  - {id: new-session, resource: ../../broker/a2ui.go, title: "The Team choice of the New session form"}
  - {id: broker-main, resource: ../../broker/main.go, title: "The New session handler and the relay-too-old answers"}
  - {id: relay, resource: ../../agents/inbox-relay.py, title: "Starting a spawned session in its worktree and cleaning it up"}
  - {id: managed-settings, resource: ../../agents/managed-settings.json, title: "team_spawn allowed without auto mode's check"}
  - {id: managed-claude, resource: ../../agents/managed-CLAUDE.md, title: "What the agents are told about teams"}
  - {id: phei-config, resource: ../../scripts/phei-config.py, title: "The phei tokens in .env"}
  - {id: compose, resource: ../../compose.yaml, title: "phei's and the agents' settings for teams"}
  - {id: teamflow, resource: ../../broker/teamflow.go, title: "pstack and Goal per team: the first prompt of the team's sessions"}
  - {id: spawnend, resource: ../../broker/spawnend.go, title: "Spawned sessions end 15 minutes after their task is finished"}
  - {id: budget, resource: ../../broker/budget.go, title: "Token budgets: what a task used, and stopping its sessions"}
  - {id: spawnhold, resource: ../../broker/spawnhold.go, title: "Spawns wait while an agent's 5-hour window is nearly spent"}
  - {id: spawntier, resource: ../../broker/spawntier.go, title: "The tier table and how a tier becomes the session's --model and --effort"}
  - {id: briefs, resource: ../../broker/briefs.go, title: "Repository briefs: kept per repository and commit, and the line in a spawned session's first prompt"}
  - {id: turnmcp, resource: ../../agents/turn-mcp.py, title: "read_repo_brief and write_repo_brief in the marathon MCP server"}
  - {id: weekly, resource: ../../broker/weekly.go, title: "The weekly token summary: last week's figures, sent through phei on Mondays"}
  - {id: tuner, resource: ../../broker/tuner.go, title: "Team tuner: cheaper tiers, trials and seats from the ledger"}
  - {id: playbooks, resource: ../../broker/webui/src/components/playbooks.jsx, title: "Playbooks: the list, the editor, starting a team from one"}
  - {id: checks, resource: ../../broker/checks.go, title: "Checks run again: done tasks, the queue for the host worker and the result in phei"}
  - {id: scorecard, resource: ../../broker/teamscore.go, title: "The team scorecard: the team ledger, leader tokens and each team's figures"}
  - {id: comparisons, resource: ../../broker/webui/src/components/comparisons.jsx, title: "A/B comparisons: a comparison's tasks side by side, per variant"}
---

# How do agents work in teams?

A team is a group of agent sessions that work together through phei: its members see each
other, hand tasks on and ask the leader before they ask you. phei keeps the teams. The web UI
shows them on the **Teams** page, and you start sessions for a team with **Start session** on its card or **New session**. A team
leader can also start sessions on the team's agents itself, each in its own git worktree.

![The Teams page: the standing team shop with its leader, spawn rule and members, and a team formed by its agents](../images/teams.png)

Teams need phei. Without phei's token for the broker (`PHEI_BROKER_TOKEN`), the page says "phei
is not configured for the broker (PHEI_URL, PHEI_TOKEN)".[^phei]

# What does the Teams page show?

One tab per team, with how many sessions it has and how many work; **All messages** shows the
whole conversation. The page keeps the chosen tab in its address (`#/teams?team=…`). Each team
is a board, reloaded every 10 seconds (the conversation every 5):[^teams-page]

| Part | What it says |
|---|---|
| Head | The team's name, **Standing** (a team you made from agents: **Start session**, **Edit**, **Delete**) or **formed by its agents** (only **Delete**, and **Add agents** once a leader formed it: the team gets agents to start sessions on and becomes a standing team, its leader and members stay), its leader ("(acting: claude-2)" when another member leads right now) and how the leader may start sessions. |
| **Sessions** | The team's sessions as a tree: the leader first, the sessions it started (**spawned**) indented under it with the task they were started for, then the other members. Each shows its agent in its colour, a dot for its state (green: working, amber: waits for you, grey: idle, hollow: not running), its title, **Now:** with its current step, how many messages it sent and received, and a button to open its chat. **Make leader** on a running member that neither leads nor was spawned makes that session the leader and keeps it there (pinned), whatever its agent. |
| **Open tasks** | The team's open, waiting and assigned tasks, with the agent working on each.[^teamboard] |
| **Finished tasks** | The last eight done, failed or cancelled tasks, newest first. Open a task to see what it asked for (its spec: goal, scope, constraints, done when, inputs) and what its worker reported (summary, branch and commit, what changed, the check it ran with its output, open questions); a task from before structured handoffs shows its text. |
| **Who talks to whom** | Every pair that wrote to each other (you included), newest first, with how many of which kind and when last. |
| **Conversation** | The team's messages, oldest first; each names the sender and the receiver with their session's title, its kind and whether it was delivered. |

Agents hand work on as structured fields, not conversation: a leader gives a task a `spec`
(`goal`, `scope`, `constraints`, `done_when`, `inputs`) with `team_task delegate` or `team_spawn`,
and the worker answers with a `report` (`summary`, `branch`, `commit`, `changed`, `verified`,
`evidence`, `open_questions`). A task with a spec counts as done only with the check that was run.
The leader reads the report and never needs the worker's transcript. See phei's
[Agent teams](https://github.com/dateo/phei/blob/main/docs/agent-teams.md).

A leader can give a task a token budget (`budget` on `team_task delegate` or
`team_spawn`). After every usage report the broker adds up what the task's sessions
used, counting cache reads at a tenth as they are priced, and tells phei. At 80 % the
leader gets a note; at 100 % the broker stops the task's running session as **Stop**
does, the leader is told, and your inbox asks whether to raise the budget by half,
cancel the task or leave it to the leader. The team board marks such a task
**over budget**; the leader raises the budget with `team_task budget`.[^budget]

Circuit breakers work without a budget: the relay counts how often each session's context
was compacted and how often each command failed, and a task stops the same way when its
sessions were compacted 3 times or one command failed 4 times. Such loops rarely end with
more turns. The board marks the task **stopped** and says why; the leader splits it, cancels
it or lets it go on with `team_task resume`, and your inbox asks the same.[^budget]

A leader cannot spawn on an agent whose 5-hour plan window is 90 % used or more
(`SPAWN_WINDOW_MAX` in `.env`, `off` for never): phei's answer names the team's agents that
still have room, local-model agents included, and the leader starts the session there or
waits.[^spawnhold]

What a team's tasks cost is on the **Usage** page under **Team tasks**: each task with the
sessions that worked on it, its state, tokens and cost at API list prices, and above them the
cost per done task, what failed tasks cost and how many finished tasks were done.

# How do I follow what the agents tell each other?

On a team's board, **Conversation** shows the messages the agents send each other through phei,
and each one has a coloured bar in the sender's agent colour:

- **Who to whom**: the sending and the receiving session (agent, **leader** if it leads, and its
  title), or **You** for your own messages.
- **What kind**: **Task** (a task handed on with `team_task`), **Result** (its result),
  **Note** (`team_message`), **Instruction**, **Status request** and **Stop** (from the leader or
  from you), and **Question** (a member's question waiting with its leader).[^conversation]
- **delivered** or **waiting**: whether the agent has picked the message up yet. An agent picks
  up messages with its next step, through phei's hooks.

Tap a session under **Sessions** to see only its messages (and make it the receiver of your
next message), or a line under **Who talks to whom** to see only that pair's; **Show all** goes
back.[^teamboard-lib] A standing team's board also keeps the messages of its agents after their sessions ended.

To write to a session yourself, choose it under **To**, type the message and **Send**. The agent
takes it as an instruction, as if you had typed it in its conversation. Only the team's sessions
connected to phei are offered; **All messages** offers every session.[^phei-conversation]

phei keeps the messages in memory for a day: a phei restart empties the conversation.

# How do I make a team?

Everyone signed in sees the teams, but only an admin changes them: makes, edits and deletes a
team, adds or takes out a session, picks its leader and sets its pstack and Goal switches.
Anyone else sees "Only an admin can change teams." on the Teams page and none of these
controls; **Start session** stays.[^teams-page]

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
phei does not answer.[^new-session]

Like any new session, it opens in the agent's tmux once it runs, and shows on the team's card
within a few seconds.

# How do a team's sessions work with pstack and a goal?

Two switches under a standing team's agents (admins change them) set how its sessions start, for every session started
for the team: New session with the team, **Start session**, and a leader's `team_spawn`. They are
kept by the broker, not by phei, and apply to sessions started after the change.[^teamflow]

| Switch | The session's first prompt |
|---|---|
| **pstack** | `/pstack:poteto-mode <task>`: reproduce, find the root cause, make the smallest fix, check it on the real thing ([Share skills](share-skills.md)) |
| **Goal** | `/goal Task: <task> Done when <condition>; or stop after 60 turns.`: after every turn a check tests the condition, and the session keeps working until it is met |
| both | the goal, which first loads `pstack:poteto-mode` |

The condition is the task's last line that starts with `Done when:`, such as
`Done when: go test ./... passes and the fix is committed on the branch`. Without one it is a
default: the task is done and checked on the real thing (its tests, the running app or the
command it is about), and a session a leader started has given the leader its result: with
`team_task`, or with `team_message` when the leader already closed the task. The agents
are told to end every task they hand on with such a line.[^managed-claude]

- A prompt that starts with `/` (a command you typed) is left as it is.
- `/goal`'s condition can hold 4000 characters: a longer task starts without a goal (with pstack
  if that is on).
- A goal ends when the check finds it met or impossible, after 60 turns, or with `/goal clear` in
  the session. Each check costs a few tokens on the small model.

# How do I add a running session to a team, or take it out?

Open the session rail beside a conversation or terminal and expand it (**»**, or hover). It
offers these controls to admins only. A session in a team shows "team shop" and a **leave** link. Any other session has an **Add to
team…** choice with the standing teams of its agent and the teams a leader formed itself (a lead
session that set up its own team); a team agents formed without a leader is not offered.[^switcher] In phei a session is named
`cc-<the session's id>`.[^teams-lib]

# How do I give a team a task?

A team's tasks come first on its board, under its header: **For the leader**, **Open**, and
**Finished lately** (folded). On a standing team's board, an admin clicks **New task for the
team** in the header and fills in a title,
**What to do** and **Done when** (a check anyone can run). The task goes to the team's leader,
which splits it across the team with `team_spawn` and `team_task`.[^teamlead]

- **A leader is running:** it gets the task as a message and takes it.
- **No leader is running:** the form asks for a **Folder**, offering the leader agent's folders.
  phei starts the leader agent in a worktree of that folder, without asking, and that session
  becomes the team's leader. It does not take one of the team's spawn places. Like any spawned
  session, it ends after its task is done and it has sat idle for 15 minutes.

**For the leader** lists them, newest first. Under each are the tasks the leader handed out for
it, with how many are done.

**Start** sits beside every open task nobody took (the header counts them: "2 nobody took"). It
asks for an agent of the team and, optionally, a folder; empty means the repository of whoever
handed the task out. phei starts a session of that agent on the task without asking. A task for
the leader started this way starts the leader agent, which then leads.

**Continue** sits beside every assigned task. It resumes the Claude session that took the task, in
its own folder and team, and tells it to pick up where it left off; a session that still runs gets
that as its next prompt. A spawned task goes back to its resumed session. Only a Claude Code session
can be resumed, not a phei worker, and only on the agent that ran it. When the leader reports, you get a report:
"Team shop: Login page done", with the result. The **Write to a session** box still sends a
one-off message to a running session; phei does not track it.

# How does a leader start sessions on other agents?

The leader calls phei's `team_spawn` tool. phei applies the team's rule (ask you first, or not,
and the limit) and then asks the broker to start the session. The agents' managed settings allow
`team_spawn` without Claude Code's own check, so auto mode's classifier does not block it: the
team's rule is the check.[^managed-settings]

A spawned session answers to the leader, not to you. Its finished turns and its open points stay
out of your inbox and off your phone; it sends what needs a decision to the leader, and the leader
decides or asks you. Its permission prompts still come to you.

```mermaid
sequenceDiagram
  participant L as Team leader
  participant P as phei
  participant B as session-broker
  participant R as Relay in the target agent
  L->>P: team_spawn (agent, task, prompt, tier)
  P->>P: ask you first or not, check the limit
  P->>B: POST /hook/spawn with PHEI_SPAWN_TOKEN
  B->>P: does the team list this agent?
  B->>R: start delivery (team, task, worktree, model and effort of the tier)
  R->>R: git worktree add <repo>.worktrees/<task> on spawn/<team>/<task>
  R->>R: new tmux window with PHEI_TEAM and PHEI_TASK
  R-->>B: pane
```

- **Which models:** the leader names a tier in `team_spawn`: `small` for mechanical work
  (renames, lint and format fixes, docs, sweeps), `default`, or `large` for architecture,
  reviews and risky changes. The broker starts the session with the tier's model and effort
  from `.env`: `SPAWN_TIER_SMALL` (default `sonnet:low`), `SPAWN_TIER_DEFAULT` (default `agent`,
  the agent's own settings) and `SPAWN_TIER_LARGE` (default `opus:high`), each `model[:effort]`,
  `:effort` or `agent`. A setting that does not parse keeps its default and is logged. When a
  spawned task failed, the leader can try it again one tier up (`escalated_from`); the **Usage**
  page shows per tier how many finished tasks were done and what a done task cost, and how often
  tasks were tried again.[^spawntier]
- **Compare before you change a default:** to find out whether a cheaper tier does a kind of
  task as well, ask the leader to compare, for example "compare small and default on this task".
  It gives `team_spawn` `compare_tiers` (`["small", "default"]`) instead of a tier: the same task
  starts once per tier, each in its own worktree with the same budget and the same `Done when`
  check, titled `… [A: small]` and `… [B: default]`. Each takes a place of the team's spawn limit,
  and with **Ask first** each asks you. The **Usage** page's **A/B comparisons** card shows per
  variant the outcome, cost, tokens, the share read from the cache, duration, retries and
  compactions, and marks the variant that got the task done for the least once all are
  finished.[^comparisons]
- **Where it works:** in a new git worktree next to the repository, `<repo>.worktrees/<task>`,
  on the new branch `spawn/<team>/<task>`. The team's name is made safe for a branch name first.[^spawn]
- **Trust:** Claude Code asks whether to trust a repository before it works in a worktree of it, and a
  trusted parent folder does not count. The relay marks the repository as trusted in the agent's
  `~/.claude.json` first, as answering "Yes" would, so the spawned session starts at once. The team's
  spawn rule is the check: phei asks you first unless the team starts sessions without asking.[^relay]
- **Which repositories:** only top folders of git repositories below the shared repositories
  (`REPOS_TARGET`, passed to the agents as `STACK_REPO_ROOTS`). Anything else is refused.
- **Safety:** the relay runs git with the repository's hooks and fsmonitor switched off, so no
  code from the repository runs, and gives `git worktree add` 20 seconds. Agents cannot start
  sessions themselves: the broker accepts the start only with phei's own token.[^relay]
- **When the start fails:** if git times out or tmux cannot open the window, the relay removes
  the new worktree and branch again.
- **When the task is finished:** once its team task is done or failed and the session has sat
  idle for 15 minutes, the broker asks the relay to end it. The 15 minutes leave the leader time
  for a follow-up. Its agent process exits and its window closes; the transcript stays, so you
  can resume it from the web UI. A session that is working, runs a background command or whose
  task is still open is left alone, and so is every session no leader spawned.[^spawnend]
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

Local-model agents cannot be spawned onto: they do not see the shared repositories.[^managed-claude] Start their
team session from the web UI instead, see
[How do I run agents on our own model server?](run-local-model-agents.md).

# How do spawned sessions learn a repository quickly?

Each spawned session would otherwise explore the same repository again before its task: the
layout, how to build and test, the conventions. A **repository brief** is that knowledge written
down once. The `marathon` MCP server has two tools for it, in every agent but a fenced-in local
agent, allowed without a prompt:[^turnmcp]

- `read_repo_brief` returns the newest brief of a commit the session's HEAD contains, how many
  commits it is behind, and which files changed since. A git worktree counts as its main
  repository, so a spawned session in `<repo>.worktrees/<task>` reads the brief of `<repo>`.
- `write_repo_brief` keeps a brief (Markdown, at most 64 KiB) for the repository's current HEAD.

The broker keeps the briefs of the 5 newest commits per repository in its state folder. A spawned
session's first prompt says, before the `Done when` line, either to read the brief first (naming
the agent and commit that wrote it), or that there is none yet and it should write one once it
knows its way around.[^briefs] Any session can use the tools: ask one to "write the repository
brief" after it explored a repository.

# How do I keep an eye on what team work costs?

**Every Monday from 09:00 UTC**, phei sends you last week's token summary, compared with the week
before: the total at API prices and the share of input read from the cache, and for team tasks
how many were done and failed, the done rate, what a done task cost, what the failed ones cost,
and how many were escalated a tier up, stopped by their budget or by a circuit breaker. A task
counts in the week its sessions spent tokens in. A week without usage sends nothing, a new
install starts with the coming week, and `WEEKLY_SUMMARY=off` in `.env` switches it off. The
web UI's `GET /api/usage/weekly` shows the text as it would be sent now.[^weekly]

**Each team board has a scorecard** for the last 7 or 30 days, set against the period before:

- what a done task cost with the leader's own tokens included, and the leader's share of what
  the team spent (the leader's session counts while it led, by the hour);
- the done rate, and how long done tasks took from open to done and from taken to done;
- how long questions waited with the leader, and how they ended: answered by the leader,
  forwarded to you, reached you after the 5 minutes, or released by a restart;
- done tasks that had to be redone: a task escalated from one, or one on its branch, within 7
  days;
- tasks and cost per done task by tier, and by playbook role;
- with checks on (below), how many done tasks passed their check when it was run again.

The broker keeps what it learns from phei for 90 days in `team-history.json` in its state
directory, because phei drops finished tasks after 7 days. Task times, leader terms and held
questions need a phei that reports them; with an older one the card says so and shows costs
only. The weekly summary adds one line per team that finished work in the week.
`GET /api/teams/{team}/score?days=7` (1 to 90) returns the card's figures.[^scorecard]

**Checks run again** test a worker's "done" apart from the worker. Set `TEAM_CHECKS=on` in
`.env` and recreate the broker. Every minute the broker looks for tasks finished in the last 24
hours that have no check yet. For each one it takes the first command in backticks from the
task's `Done when:` line, or from its spec's `done_when`. The host worker (stackctl) then runs
that command:

1. It clones the agent's repository at the commit the worker reported (`git clone --shared`, so
   the repository itself is only read).
2. It runs the command in a throwaway container of the agent image (`TEAM_CHECK_IMAGE`, default
   `local/claude-tmux:latest`), with the clone as the only mount and your uid. The container
   has the network but none of the stack's secrets, at most 2 CPUs, 4 GB of memory and 512
   processes, and 10 minutes.

The result goes to phei as the task's check: passed, failed (with the exit code and the end of
the output), did not run, or no command to check. A task without a command in backticks gets
"no command to check". A task without a reported commit gets "did not run": only spawned
tasks with a `report.commit` can be checked. A failed check sends the delegator a note. The
task card shows the result. The checks run one at a time and, unlike the Containers page's
operations, never wait for one another.[^checks]

**Playbooks** describe a team by its roles, so you can start the same kind of team again. Open
**Playbooks** on the Teams page; an admin edits them, everyone else reads them. A playbook has:

- roles: each with agents, a tier (or "By the rules") and seats. The `lead` role's agent leads
  the team. One role may review the others' done tasks;
- rules: the first match on a task's kind, risk or size picks the tier for a role on "By the
  rules";
- how often a failed task is tried again one tier up, and on which tiers;
- the team's flow (pstack, goal) and how the leader starts sessions.

**Start team** makes a standing team from a playbook. Teams follow every save of their playbook:
phei updates their agents, leader and spawn limit, and the broker updates their flow. **Earlier
versions** loads one of the last 20 into the form; save it to make it the latest. phei refuses a
save over a version someone else saved in between, so load the playbook again. The leader of
such a team leaves out agent and tier in `team_spawn` and sets the spec's `kind` and `risk`;
phei picks the rest, tries failed work again and has the review role check done work.[^playbooks]

The board of such a team lists its roles with their agents, tier and how many seats spawned
tasks hold. A task card names its role. Under **How phei placed it** it shows the rule that gave
its tier, the attempts before it when it is a retry, and its review (in review, passed, rejected,
not reviewed). The scorecard adds a table by role.

**Suggestions** on a standing team's board come from the tuner, which looks every hour at the
last 30 days of all teams on the same playbook. A task *held up* when it was done, its check run
again did not fail, its review was not rejected and nobody redid it within 7 days. The tuner
suggests:

- a cheaper tier for a kind of task, when that tier held up on at least 80 % of 8 or more tasks
  and costs at least 20 % less per task that held up;
- a trial of the next cheaper tier when a kind ran 4 or more times and that tier has fewer than
  8 tasks: every 3rd task of the kind runs on it, and a failure is tried again one tier up;
- ending a trial whose tier held up on less than 80 % of its 8 tasks;
- one spawn seat more when all seats were busy for 4 hours in a week while the agents had room
  in their 5-hour windows, one fewer when a week never used two of them;
- moving a task off an agent at 75 % or more of its 5-hour window to a teammate of the same role
  under 50 %: a task that has not started first, else the one started last. Local agents keep
  their work.

An admin applies, starts or dismisses a suggestion; the playbook (or the team) changes as it
says. **Applied and dismissed** lists the last 30 days, and **Undo** puts an applied change back
while nobody changed that part since. After a decision the tuner stays quiet on the same thing
for 14 days. A suggestion only reads rules on a kind alone; rules on risk or size stay as they
are. The tuner looks again every 10 minutes, so usage pressure shows while it lasts.

**Move task** hands the task to the other agent at once, without asking again. A session that
had started on it is told to push what it has and send the leader what is done; the broker ends
it after it has sat idle for 2 minutes, and its transcript stays. A move has no Undo.

**Tuning mode**, which an admin sets on the card, is per team:

- **Off**: no suggestions for the team.
- **Suggest** (the default): an admin decides on each one.
- **Automatic**: tier, trial and seat suggestions apply by themselves once every team on the
  playbook is automatic, at most one change a day per playbook. phei tells the leaders of its
  teams what changed and why, and you get a report. A tier the tuner chose that holds up on
  less than 80 % of its next 8 tasks is undone by itself, and reported; the log shows
  "watching", "held up" or "undone". Moves still wait for an admin.

The weekly summary lists what was applied and undone, and by whom.[^tuner]

**Before you change a default** (a tier's model or effort, the MCP servers, the instructions),
compare on tasks you know. Keep a few typical tasks of a repository in a file of it, for example
`docs/reference-tasks.md`, each with a goal and a `Done when` line:

```markdown
## Fix a failing unit test
Goal: make `go test ./internal/store/...` pass after reverting commit abc1234 in a worktree.
Done when: go test ./internal/store/... passes
```

Then ask the leader to "compare small and default on the reference tasks": it spawns each with
`compare_tiers`, and the **Usage** page's **A/B comparisons** card sets the variants side by
side. Run them again when you change a default, and compare with the runs before.[^comparisons]

# Which settings does this need?

phei itself (`PHEI_SRC` in `.env`; without it the stack runs a placeholder) and the tokens that
`scripts/phei-config.py` (run by `make setup`) adds to `.env`:

- `PHEI_BROKER_TOKEN`: the broker's token for phei (its `PHEI_TOKEN`). phei treats it as the
  admin token, the only one that may make and change teams.
- `PHEI_TOKEN_<n>` and `PHEI_TOKEN_LOCAL_<n>`: one per agent (`AGENT_COUNT` and
  `LOCAL_AGENT_COUNT` of them); they may read teams.[^phei-config]
- `PHEI_SPAWN_TOKEN`: phei's token for the broker's `/hook/spawn`. Only phei and the broker get
  it, never an agent.[^compose]

After a change to these values, rerun `./scripts/phei-config.py` and recreate phei and the
broker.

# What if it does not work?

| Message | What it means | What to do |
|---|---|---|
| "phei is not configured for the broker (PHEI_URL, PHEI_TOKEN)" | The broker has no phei token | Run `./scripts/phei-config.py`, then `make up` |
| "phei: it does not accept the broker's token; run ./scripts/phei-config.py and recreate phei" | phei and the broker hold different tokens | Run `./scripts/phei-config.py`, then `docker compose up -d --force-recreate phei session-broker` |
| "spawning is off: set PHEI_SPAWN_TOKEN for phei and the broker (scripts/phei-config.py)" | The broker has no spawn token | Run `./scripts/phei-config.py` and recreate phei and the broker |
| "claude-2 cannot start team sessions yet: recreate the agent once (its relay is older than teams)", or "… cannot start spawned sessions yet …" | The agent's relay predates teams or spawning | Recreate the agent (Containers, **Update**)[^broker-main] |
| "team … does not include claude-3" | The leader asked for an agent the team does not list | Add the agent to the team (**Edit**) |
| "… is not in the shared repositories (…)", "the repository … does not exist in this agent", "… is not the top folder of a git repository" | The leader named a folder outside `REPOS_TARGET`, a subfolder, or a local agent | Use the top folder of a repository under the shared repositories |

[^teams-page]: `broker/webui/src/pages/Teams.jsx`: the Teams page, its reloads every 10 and 5 seconds, and the team form with the spawn rule (1 to 20, default 3).
[^teamboard]: `broker/webui/src/components/teamboard.jsx`: a team's board: the session tree, open tasks, who talks to whom and the conversation.
[^teamboard-lib]: `broker/webui/src/lib/teamboard.js`: the tree, the pairs and the filters.
[^conversation]: `broker/webui/src/components/conversation.jsx`: **All messages**: the whole conversation and its message kinds.
[^phei-conversation]: `broker/pheiconversation.go`: `/api/phei/conversation`: the messages and sessions from phei, and sending.
[^teams-lib]: `broker/webui/src/lib/teams.js`: teams in the session rail and phei's session names.
[^switcher]: `broker/webui/src/components/switcher.jsx`: the session rail with **leave** and **Add to team…**.
[^spawn]: `broker/spawn.go`: `POST /hook/spawn`, its checks and the branch name.
[^budget]: `broker/budget.go`: what a task used, reported to phei, and stopping its sessions at the budget.
[^spawnhold]: `broker/spawnhold.go`: the 5-hour window check and the agents with room.
[^spawntier]: `broker/spawntier.go`: the tier table and how a tier becomes the session's `--model` and `--effort`.
[^briefs]: `broker/briefs.go`: repository briefs, kept per repository and commit, and the line in a spawned session's first prompt.
[^turnmcp]: `agents/turn-mcp.py`: `read_repo_brief` and `write_repo_brief` in the `marathon` MCP server.
[^weekly]: `broker/weekly.go`: the weekly token summary, last week's figures sent through phei on Mondays.
[^tuner]: `broker/tuner.go`: the numbers and the rules for each suggestion; `broker/suggestions.go`: the store, apply and undo; `broker/spawnend.go`: ending a moved task's session; `broker/autotune.go`: tuning modes, automatic changes and their undo. phei's side: phei `docs/agent-teams.md`, "Playbooks" (trials).
[^playbooks]: `broker/webui/src/components/playbooks.jsx`: the list and the editor; `broker/phei.go`: the proxy and the flow of a playbook's teams. phei's side: phei `docs/agent-teams.md`, "Playbooks".
[^checks]: `broker/checks.go`: finding done tasks, the queue and recording the result in phei; `tui/hostcheck.go`: the clone and the container. phei's side: phei `docs/agent-teams.md`, "Checks run again".
[^scorecard]: `broker/teamscore.go`: the team ledger and the scorecard; `broker/webui/src/components/teamscore.jsx`: the card. phei's fields: phei `docs/agent-teams.md`, "History for measuring a team".
[^comparisons]: `broker/webui/src/lib/taskcost.js` and `broker/webui/src/components/comparisons.jsx`: a comparison's tasks side by side, per variant.
[^phei]: `broker/phei.go`: the proxy to phei's team API, `pheiTeamsOf` and the errors when phei is not configured.
[^teamlead]: `broker/webui/src/components/teamlead.jsx`: the form and the list; `broker/main.go`: `GET /api/new-session/folders` and the admin-only `POST /api/phei/teams/{team}/tasks` and `POST /api/phei/teams/tasks/{id}/start`; `broker/taskcontinue.go`: Continue. phei's side: phei `docs/agent-teams.md`, "Tasks for the leader".
[^new-session]: `broker/a2ui.go`: the Team choice of the New session form, shown only when there are teams.
[^broker-main]: `broker/main.go`: the New session handler and "cannot start team sessions yet".
[^relay]: `agents/inbox-relay.py`: `start_session`, `make_worktree`, `drop_worktree`, `STACK_REPO_ROOTS`, `GIT_SAFE` and the 20-second `git worktree add`.
[^managed-settings]: `agents/managed-settings.json`: `mcp__phei__team_spawn` in the allow list.
[^managed-claude]: `agents/managed-CLAUDE.md`: what the agents are told about teams, and that `team_spawn` does not work for local-model agents.
[^phei-config]: `scripts/phei-config.py`: `PHEI_TOKEN_<n>`, `PHEI_TOKEN_LOCAL_<n>`, `PHEI_BROKER_TOKEN` and `PHEI_SPAWN_TOKEN`.
[^teamflow]: `broker/teamflow.go`: the switches per team (`team-flows.json` in the broker's state folder) and the first prompt they make.
[^compose]: `compose.yaml`: phei's and the broker's `PHEI_SPAWN_TOKEN`, the broker's `PHEI_TOKEN` and the agents' `STACK_REPO_ROOTS`.
[^spawnend]: `broker/spawnend.go`: every minute, a spawned session (its `$PHEI_TASK`, or the `k_…` worktree it works in) whose task phei reports done or failed, idle for 15 minutes without background commands, gets an `end` delivery; the relay (`end_session` in `agents/inbox-relay.py`) refuses a session that is working on a turn.
