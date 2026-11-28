# Agent teams in the stack: design

Date: 2026-11-28. Status: draft for approval (builder check answered).

## Intent

The user wants to group agents into teams and choose each team's leader from the stack's web
UI, so their agents can work together through phei (peers, tasks, questions to the leader).
Teams are **by agent** and outlive sessions, restarts and `/clear`. Agents are **not exclusive**:
an agent can be in several teams and can run sessions outside any team. A session belongs to a
team only when it was **started for that team** (or added explicitly).

## Goals

1. **Standing teams in phei** (upstream): a team lists agents and a chosen leader agent, and
   exists with no session running.
2. **A team API for the user** in phei: create, rename, set agents, choose the leader agent,
   delete; add a running session to a team, take it out.
3. **Team sessions**: a session started for a team (New session → Team) joins it through
   `$PHEI_TEAM`; only sessions of member agents may join.
4. **Leader by agent**: the chosen agent's team session leads (pinned). Without one, phei's usual
   election; the chosen agent takes the lead back with its next team session.
5. **Stack UI**: a Teams page (list, create, edit, delete, leader), a Team field in New session,
   and "add to team" for a running session in the session rail.

## Non-goals

- Teams of agents of different users (phei teams are per user already).
- Changing what phei team members can do (messages, tasks, questions to the leader): unchanged.
- The local-model agents' restrictions (separate design, phase 2 there).
- Automatic joining of all of an agent's sessions (decided against: option B).

## Anti-goals

- A session joining a team by accident (a quick side session of a member agent).
- Losing a team definition because its last session ended or phei restarted.
- Two owners of team state (the broker keeps none; phei is the owner).

## Facts this rests on

- phei `ae3fdf5`: `internal/teams` has `Team{ID, Name, Principal, Repo, Members, Pinned,
  Created}`, persisted through `store.PutTeam`/`DeleteTeam` (bbolt). `Manager` has `Create`,
  `Join(principal, sid, team, with, worker)` (creates the team by name if missing, first joiner
  leads), `Leave` (**deletes a team whose last member leaves**), `Lead`, `SetLeader(principal,
  team, sid, pin)` (pin until that session ends), `elect`. Members are sessions; a session is in
  at most one team.
- The Claude Code hook joins `$PHEI_TEAM` on its events (`claudecode.go:217`, via `phei hook`'s
  local info). Session agent names come from `$PHEI_AGENT` (stack: `claude-N`).
- phei's user API today: `GET /api/teams`, `POST /api/teams/{team}/leader`, worker endpoints.
  phei's own web inbox has a Teams page (`66bfdbb`); the stack does not use phei's UI.
- Stack: the broker reaches phei with its own token (`broker/phei.go`); New session is an A2UI
  form built by the broker (`NewSessionSurface`), started by the relay in the agent
  (`agents/inbox-relay.py` `start_session`, `tmux new-window … claude`); the session rail is
  `components/switcher.jsx`.

## Approaches considered

| | How | Chosen |
|---|---|---|
| **1** | **Standing teams in phei** (agents + leader agent), user API there; the broker forwards it | **yes** (user, 2026-11-28) |
| 2 | Team definitions in the broker, played into phei's session teams | no: two owners; adding a running session needs phei anyway |

Which sessions belong (user, 2026-11-28): **A**, sessions started for the team, plus explicit
adds; not B (all sessions of member agents).

## Design

### phei (upstream)

- `Team` gains `Agents []string` (the standing members, agent names) and `LeaderAgent string`
  (the user's choice), persisted like the rest. A team with `Agents` set is **standing**: it is
  not deleted when its last session leaves. Session-formed teams (agents' own `team_membership`)
  keep today's behaviour.
- **Join rule** for a standing team: a session may join (by `$PHEI_TEAM`, `team_membership
  join`, or the user's add) only if its agent is in `Agents`; otherwise the join is refused
  with a clear error (the hook logs it; the agent keeps working alone).
- **Leader**: when a session of `LeaderAgent` joins, it becomes the pinned leader
  (`SetLeader(…, pin=true)`). When that session leaves, election as today; the pin returns
  with the next session of `LeaderAgent`. Changing `LeaderAgent` re-pins at once if that agent
  has a session in the team.
- **User API** (all `authed`, per user):
  - `GET /api/teams`: every team with `agents`, `leaderAgent`, members (session, agent,
    role, state), acting leader, standing flag. (Extends today's response.)
  - `POST /api/teams` `{name, agents, leaderAgent}`: create a standing team. Name unique per
    user, `^[A-Za-z0-9._-]{1,64}$` (it travels in `$PHEI_TEAM`).
  - `PATCH /api/teams/{team}` `{name?, agents?, leaderAgent?}`. Removing an agent takes its
    sessions out of the team (they continue alone and are told).
  - `DELETE /api/teams/{team}`: members leave and are told; open tasks go back as today when a
    member leaves.
  - `POST /api/teams/{team}/members` `{session_id}`: add a running session (its agent must be in
    `agents`; a session already in another team leaves that one first).
  - `DELETE /api/teams/{team}/members/{session}`: take a session out.
  - `POST /api/teams/{team}/leader` stays (session-based pin).
- Members are told of changes the user made (joined, left, became leader) with a `from_human`
  message, as `SetLeader` does today.

### Stack

- **Broker**: forwards `/api/phei/teams…` (UI listener, signed in) to phei's `/api/teams…` with
  its token; phei's errors pass through as messages. No team state in the broker.
- **Teams page** (`#/teams`, menu "Teams"): per team its agents, the chosen and the acting
  leader, live team sessions (agent, title, role, state), open tasks count; actions: create,
  edit (name, agents as checkboxes from the stack's agents, leader agent), delete (confirm).
- **New session**: a **Team** field (none, or the teams the chosen agent belongs to). Starting
  with a team passes `team` to the relay; the relay starts Claude with `PHEI_TEAM=<name>` in its
  environment (`tmux new-window -e PHEI_TEAM=…`). Resuming a session with a team: the resumed
  session joins too.
- **Session rail**: an expanded row offers "Add to team…" (teams of its agent) and, for a team
  session, "Leave team"; the rail marks team sessions with the team name.
- **Agent image**: the relay change needs the agents recreated (as 3b already does).

## Decisions after the builder check (2026-11-28)

Decided with the user:

1. **The user's choice survives `/clear`.** `/clear` gives Claude a new session id, and the
   hook would join `$PHEI_TEAM` again. phei therefore keys the user's overrides (taken out of a
   team, or moved to another) by the **Claude process**: `phei hook` adds the Claude process's
   pid and host to its local info (the hook's parent process; it survives `/clear`), and phei
   applies a recorded override instead of `$PHEI_TEAM` for every new session of that process,
   until the process ends (SessionEnd with no further session of it).
2. **Resume follows the form.** Ended sessions **leave** their team (SessionEnd calls `Leave`;
   a standing team stays). A resumed session joins the team chosen in New session's Team field,
   or none.
3. **Only the user manages teams.** phei's config gets a per-token flag `admin` (the broker's
   token); create, PATCH, DELETE, add/remove session and set-leader require it. Agent tokens
   keep read access (`GET /api/teams`) and their MCP tools for teams they form themselves.
   The same token-flag mechanism is meant for the local-model design's `restricted` flag.

Decided by Claude (check while reading):

4. **`$PHEI_TEAM` carries the team id** (`Join` accepts ids), so a rename breaks nothing. A
   team **id** that does not exist (deleted team) is refused; a plain **name** that matches no
   team keeps today's behaviour (creates a session-formed team, as `phei team spawn` relies on).
5. **Workers** may join a standing team only when the team lists their worker name in
   `Agents` (the worker session's agent is `phei-worker <name>`; listed as `worker:<name>`).
6. **Names**: a standing team's name must be unique among the user's teams (create/rename
   refused otherwise); joins by name prefer the standing team. The stack's Teams page lists
   session-formed teams read-only; no conversion to standing.
7. The spec's open point: teams may list agents that do not run (yet); the UI offers only
   known agents.

## Testing

- phei: standing team survives its last session leaving and a phei restart; join refused for a
  non-member agent; `$PHEI_TEAM` join of a member agent's session; leader agent's session gets
  the pin, election when it leaves, pin back with its next session; API validation (name
  format, unknown agents allowed? see Open), add/remove session, delete tells members.
- Broker: forwarding with a fake phei (list, create, error passthrough, phei off).
- UI: Teams page create/edit/delete/leader flows; New session Team field lists only the chosen
  agent's teams and sends `team`; rail add/leave.
- Relay: `start_session` with a team runs tmux with `-e PHEI_TEAM=<name>`; a name outside the
  allowed characters is refused.
- Live (after the agents are recreated): create a team of claude-2 and claude-3 with claude-3 as
  leader, start a team session on each, check phei's view (members, pinned leader), restart one
  session, check the pin returns.

## Left to the builder

Exact UI layout of the Teams page and the rail menu, wording of the members' notices, how phei
marks standing teams in its own inbox.
