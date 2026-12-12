package main

import (
	"encoding/json"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"time"
)

// Leader spawning: phei's team_spawn has the broker start an interactive
// session on one of a team's agents, through that agent's relay, in a new git
// worktree of the leader's repository, with $PHEI_TEAM and $PHEI_TASK. Only
// phei holds PHEI_SPAWN_TOKEN: the agents' hook token would let any agent
// start sessions past phei's approval and limit.

var taskIDRe = regexp.MustCompile(`^k_[0-9a-f]{16}$`)

// safePathRe: a folder tmux won't read as a format (#(...) runs a command).
var safePathRe = regexp.MustCompile(`^/[A-Za-z0-9._@+/-]+$`)

// spawnBranch is spawn/<team name>/<task>, with the team name made a valid
// git ref part (no leading '.', no '..', no '.lock' or '.' at the end).
func spawnBranch(team, task string) string {
	name := strings.ReplaceAll(team, "..", "_")
	if strings.HasPrefix(name, ".") {
		name = "_" + name[1:]
	}
	if strings.HasSuffix(name, ".lock") {
		name = strings.TrimSuffix(name, ".lock") + "_lock"
	}
	if strings.HasSuffix(name, ".") {
		name = name[:len(name)-1] + "_"
	}
	return "spawn/" + name + "/" + task
}

func (b *Broker) handleSpawn(w http.ResponseWriter, r *http.Request) {
	if b.cfg.SpawnToken == "" {
		fail(w, http.StatusServiceUnavailable, "spawning is off: set PHEI_SPAWN_TOKEN for phei and the broker (scripts/phei-config.py)")
		return
	}
	if !bearer(r, b.cfg.SpawnToken) {
		fail(w, http.StatusUnauthorized, "bad token")
		return
	}
	var in struct{ Agent, Team, Task, Prompt, Root, Title, Tier string }
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 256<<10)).Decode(&in); err != nil {
		fail(w, http.StatusBadRequest, "send {agent, team, task, prompt, root}")
		return
	}
	if !agentRe.MatchString(in.Agent) || !teamIDRe.MatchString(in.Team) || !taskIDRe.MatchString(in.Task) ||
		!safePathRe.MatchString(in.Root) || slices.Contains(strings.Split(in.Root, "/"), "..") {
		fail(w, http.StatusBadRequest, "agent, team, task or root is invalid")
		return
	}
	opts, err := b.spawnOptions(in.Agent, in.Tier)
	if err != nil {
		fail(w, http.StatusBadRequest, err.Error())
		return
	}
	teams, err := b.pheiTeamsOf(r.Context(), in.Agent)
	if err != nil {
		fail(w, http.StatusBadGateway, pheiErr(err))
		return
	}
	i := slices.IndexFunc(teams, func(t pheiTeam) bool { return t.ID == in.Team })
	if i < 0 {
		fail(w, http.StatusBadRequest, "team "+in.Team+" does not include "+in.Agent)
		return
	}
	if msg := b.spawnHold(in.Agent, teams[i], time.Now()); msg != "" {
		fail(w, http.StatusConflict, msg)
		return
	}
	if !b.relayHas(in.Agent, "spawn") {
		msg := in.Agent + " cannot start spawned sessions yet: recreate the agent once (its relay is older)"
		if !b.relayReported(in.Agent) {
			msg = "no report from " + in.Agent + "'s relay yet: try again in a few seconds"
		}
		fail(w, http.StatusConflict, msg)
		return
	}
	d := &Delivery{Kind: "start", Agent: in.Agent, Team: in.Team, Task: in.Task, Text: flowPrompt(b.flows.get(in.Team), withBriefHint(in.Prompt, b.briefHint(in.Agent, in.Root)), true),
		Title:    strings.TrimSpace(in.Title),
		Worktree: &Worktree{Root: in.Root, Branch: spawnBranch(teams[i].Name, in.Task)},
		Options:  opts}
	if res, ok := b.relayCall(w, r, d, 40*time.Second); ok {
		out := map[string]any{"ok": true, "agent": in.Agent, "pane": res.Pane}
		if opts != nil {
			out["model"], out["effort"] = opts.Model, opts.Effort
		}
		writeJSON(w, http.StatusOK, out)
	}
}

// withBriefHint puts the line about the repository's brief before the task's
// "Done when:" line (the last line, which /goal reads), or at the end.
func withBriefHint(prompt, hint string) string {
	if hint == "" {
		return prompt
	}
	if i := strings.LastIndex(prompt, "\nDone when:"); i >= 0 {
		return prompt[:i] + "\n\n" + hint + "\n" + prompt[i:]
	}
	return prompt + "\n\n" + hint
}
