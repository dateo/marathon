# Leader spawning: design

Date: 2026-11-28. Status: draft for approval (builder check answered).

## Intent

A team leader orchestrates: it starts sessions on the team's other agents (and so on other
Claude accounts: each agent has its own login), gives each a task, and gets the results back.
The user takes part where they want to. Per team, spawning is either **asked first** (default)
or **free**, with a limit of concurrent spawned sessions.

## Goals

1. A leader-only phei tool `team_spawn(agent, title, instructions)` that starts an interactive
   session on one of the team's agents, working on a phei task made from title + instructions.
2. Per standing team: `spawn.mode` = `ask` (default) or `free`, and `spawn.max` (default 3)
   concurrent spawned sessions that are still running.
3. `ask`: the user gets a question (inbox, phei channels) and the spawn happens only on yes.
4. The spawned session is a normal interactive session in the agent's tmux (terminal, chat,
   inbox, rail): visible, its permission prompts reach the user as usual.
5. The leader gets the outcome as phei already delivers task results (`from_agents`, kind
   `result`), and is told when the user declines or the start fails.

## Non-goals

- Headless spawns (phei workers already cover that).
- Spawning across users, or onto agents not in the team.
- The local-model agents' restrictions (separate design; a restricted agent may be a spawn
  target, its result then goes through that design's guard).

## Anti-goals

- A spawn that runs without the user's knowledge in an `ask` team.
- An unbounded fan-out (limit per team).
- The leader starting sessions on agents the user did not put in the team.

## Facts this rests on

- phei (`6f0d4fd`): standing teams (`Agents`, `LeaderAgent`), tasks (`Delegate`, `Take`,
  `Complete`, results to the delegator as `from_agents` kind `result`), hooks that link a
  session started with `$PHEI_TASK` to the task (its turn is the task's run, a usage limit
  hands the task back), questions to the user (`Ask`, confirm), admin tokens.
- Stack: the broker starts sessions through the relay (`start` delivery: `cwd`, `text` as
  first prompt, `session` to resume, `team` → `tmux -e PHEI_TEAM`), relays announce features
  (`team`), the broker reaches phei with its admin token; phei does not know the broker.

## Approaches considered

| | How | Chosen |
|---|---|---|
| **1** | **phei owns the tool and the rules; phei calls the stack's spawner (the broker) to start the session** | **yes** (proposed) |
| 2 | The broker offers the tool through its own MCP server | no: team rules in two places; agents use phei's MCP server |
| 3 | phei workers per agent pick up spawn tasks | no: workers are headless; the user wants visible interactive sessions |

Spawn policy (user, 2026-11-28): **C** – per team ask first or free, default ask, with a limit.

## Design

### phei (upstream)

- `Team.Spawn{Mode "ask"|"free", Max int}`; defaults `ask`, 3; set through `PATCH
  /api/teams/{team}` `{spawn: {mode, max}}` (admin).
- Config: `spawner: {url, token_env}` (the stack: `http://session-broker:8790/hook/spawn`,
  the existing `MCP_GATEWAY_KEY` hook token). Without a spawner, `team_spawn` answers
  "this phei cannot start sessions".
- MCP tool `team_spawn {agent, title, instructions}`:
  - only the team's current leader session; `agent` must be in `Agents` (no `worker:`);
  - running spawned sessions of the team < `Max`, else refused with the count;
  - creates a task (`To` empty, `SpawnAgent` = agent, status `spawning`), returns its id
    at once (non-blocking);
  - `ask`: a confirm question to the user ("<leader> wants to start a session on <agent>
    for team <name>: <title>. Allow?", urgency normal, not held for a leader); yes → spawn;
    no or timeout (24 h) → task `failed` with "the user declined", result to the leader;
  - spawn: POST to the spawner `{agent, team, task, prompt}`; prompt = the instructions plus
    one line asking the session to report with `team_task complete <task>`; a spawner error
    → task `failed` with the error, result to the leader.
- The session joins with `$PHEI_TEAM` (team id) and `$PHEI_TASK` (task id); on joining, the
  task is assigned to it (`Take`) and counts toward `Max` while the session runs.
- Ending: the task ends when the session completes it (`team_task complete`) or ends
  (failed: "the session ended without a result"). The session itself stays an ordinary
  session; the user or the leader stops it as any other.

### Stack

- Broker: `POST /hook/spawn` on the hook listener (internal, `MCP_GATEWAY_KEY`): checks the
  agent's relay is connected and has `team`, sends a `start` delivery with `team`, `task` and
  the prompt as first message; answers the pane or the error. `PHEI_TASK` travels like
  `PHEI_TEAM` (`Delivery.Task`, relay `tmux -e PHEI_TASK=…`, task id format checked).
- `scripts/phei-config.py`: writes `spawner:` with the broker's hook URL and `token_env:
  MCP_GATEWAY_KEY`; compose gives phei `MCP_GATEWAY_KEY`.
- Web UI: the Teams page edits `spawn.mode` (ask/free) and `spawn.max`; team sessions
  started by the leader carry a "spawned" mark with the task title (Teams page, rail).
  Approval questions are phei questions and already show in the inbox.

## Decisions after the builder check (2026-11-28)

Decided with the user:

1. **Own git worktree.** The spawned session works in a new git worktree of the leader's
   repository on its own branch, so no two agents edit the same files; the leader merges.
   phei passes the leader session's git root (it knows it from the hooks' local info) in the
   spawn request; the relay runs `git -C <root> worktree add <root>.worktrees/<task id> -b
   spawn/<team name>/<task id>` (the shared repos mount makes the path exist in every agent)
   and starts the session there. A leader without a git root: refused ("start the leader in
   a repository"). Worktrees are left in place for the leader to merge and remove.

Decided by Claude (check while reading):

2. **A token of its own for spawning.** Every agent holds `MCP_GATEWAY_KEY`, so a spawn
   endpoint behind it would let any agent bypass ask-first, the limit and the team check.
   `PHEI_SPAWN_TOKEN` (generated by `phei-config.py` into `.env`) is given only to phei
   (`spawner.token_env`) and the broker; `/hook/spawn` accepts only it.
3. **The limit counts** approvals still pending **and** spawned tasks not yet completed or
   failed. A place is freed when the task ends, even if its session stays open.
4. **The leader's own agent** may be a spawn target (parallel work on the same account);
   sessions started with `$PHEI_TASK` never take the lead through leader-agent pinning.
5. **Task lifecycle:** a usage limit fails the task to the leader with the reason (not back
   to the team or to workers); `/clear` keeps the task (the new session with the same
   `$PHEI_TASK` takes it over); resume after a restart re-attaches it (the relay's
   stopped-by-restart entry keeps the task id and the worktree folder, and Resume passes
   `PHEI_TASK` again); any other end of the session fails the task ("the session ended
   without a result"). A `$PHEI_TASK` session is **not** headless: it joins its team and its
   permission prompts reach the user as usual (`headless` stays for `$PHEI_WORKER`).
6. **Only the user approves.** The approval question belongs to the user, not to the
   leader's session: it is never held for a leader, `team_question answer` and
   `AnswerAsAgent` cannot answer it. If the leader's session ends meanwhile, the approval
   stays valid; the result goes to whoever leads the team when it arrives.

## Testing

- phei: leader-only; agent must be in the team; limit; ask → question, yes spawns (fake
  spawner records the call), no/timeout fails the task with the reason to the leader; free
  spawns at once; spawner error fails the task; `$PHEI_TASK` join assigns the task; session
  end without result fails it; PATCH spawn settings admin-only.
- Stack: `/hook/spawn` auth, old relay refused, delivery carries team/task/prompt; relay
  `-e PHEI_TASK` with id check; phei-config writes the spawner; Teams page spawn settings.
- Live: team of claude-1 (leader) and claude-2; leader spawns on claude-2 in `ask` mode;
  answer in the inbox; the session appears in claude-2's tmux, works, reports; the leader
  gets the result.

## Left to the builder

Wording of the approval question and the prompt line, how the rail marks spawned sessions,
the default `Max` if 3 feels wrong in use.
