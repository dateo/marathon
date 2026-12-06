package main

// How a team's sessions work: a team can start each session in pstack's
// poteto-mode, and as a goal (Claude Code's /goal: a check after every turn
// keeps it working until the condition is met). Set on the team's board and
// kept in BROKER_STATE_DIR/team-flows.json; phei keeps the teams themselves.
//
// Every session started for the team gets it in its first prompt: New session
// with the team (the board's Start session too) and a leader's team_spawn.
// The condition is the prompt's last "Done when:" line, else a default.

import (
	"encoding/json"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"unicode/utf8"
)

const (
	teamFlowsFile = "team-flows.json"
	// goalTurns bounds a goal that is never met (Claude Code has no cap of its own).
	goalTurns = 60
	// goalMax is /goal's limit for the condition; a longer task starts without a goal.
	goalMax = 4000
)

type teamFlow struct {
	Pstack bool `json:"pstack,omitempty"`
	Goal   bool `json:"goal,omitempty"`
}

type teamFlows struct {
	mu   sync.Mutex
	path string // "" keeps them in memory only
	m    map[string]teamFlow
}

func newTeamFlows(stateDir string) *teamFlows {
	f := &teamFlows{m: map[string]teamFlow{}}
	if stateDir == "" {
		return f
	}
	f.path = filepath.Join(stateDir, teamFlowsFile)
	raw, err := os.ReadFile(f.path)
	if err != nil {
		if !os.IsNotExist(err) {
			log.Printf("team flows: %v", err)
		}
		return f
	}
	if err := json.Unmarshal(raw, &f.m); err != nil {
		log.Printf("team flows: %s: %v", f.path, err)
		f.m = map[string]teamFlow{}
	}
	return f
}

func (f *teamFlows) get(team string) teamFlow {
	if f == nil {
		return teamFlow{}
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.m[team]
}

func (f *teamFlows) all() map[string]teamFlow {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make(map[string]teamFlow, len(f.m))
	for k, v := range f.m {
		out[k] = v
	}
	return out
}

func (f *teamFlows) set(team string, flow teamFlow) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if flow == (teamFlow{}) {
		delete(f.m, team)
	} else {
		f.m[team] = flow
	}
	if f.path == "" {
		return nil
	}
	raw, _ := json.MarshalIndent(f.m, "", "  ")
	tmp := f.path + ".tmp"
	if err := os.WriteFile(tmp, raw, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, f.path)
}

// doneWhenRe is a "Done when:" line, the condition a task names for its goal.
var doneWhenRe = regexp.MustCompile(`(?im)^[ \t]*done when:[ \t]*(.+?)[ \t]*$`)

// Default conditions: a spawned session reports its task to the leader; any
// other one says what it did.
const (
	// The leader may close the task before the report: then a message does.
	doneSpawned = "the task is done and checked on the real thing (its tests, the running app or the command it is about), " +
		"and the team leader has your result: reported with team_task (action done, with what you did and where: branch, files), " +
		"or with team_message when the task is already closed"
	doneStarted = "what the task asks is done and checked on the real thing (its tests, the running app or the command it is about), " +
		"and you said what you did and where"
)

// flowPrompt is the first prompt of a session started for a team with flow:
// the task unchanged, after /pstack:poteto-mode, or as a /goal whose condition
// holds the task, the last "Done when:" line (or a default) and a turn limit.
// A task too long for a goal starts without one.
func flowPrompt(flow teamFlow, prompt string, spawned bool) string {
	prompt = strings.TrimSpace(prompt)
	if prompt == "" || strings.HasPrefix(prompt, "/") || (!flow.Pstack && !flow.Goal) {
		return prompt // nothing to do, or a command the user typed
	}
	if flow.Goal {
		task, done := prompt, doneStarted
		if spawned {
			done = doneSpawned
		}
		if all := doneWhenRe.FindAllStringSubmatchIndex(prompt, -1); len(all) > 0 {
			last := all[len(all)-1]
			done = prompt[last[2]:last[3]]
			task = strings.TrimSpace(prompt[:last[0]] + prompt[last[1]:])
		}
		var g strings.Builder
		g.WriteString("/goal ")
		if flow.Pstack {
			g.WriteString("Load the pstack:poteto-mode skill first and work in it. ")
		}
		g.WriteString("Task: " + task + "\n\nDone when " + done + "; or stop after " + strconv.Itoa(goalTurns) + " turns.")
		if utf8.RuneCountInString(g.String())-len("/goal ") <= goalMax {
			return g.String()
		}
		log.Printf("team flow: a task of %d characters is too long for a goal; it starts without one", utf8.RuneCountInString(prompt))
	}
	if flow.Pstack {
		return "/pstack:poteto-mode " + prompt
	}
	return prompt
}

// handleTeamFlows: GET /api/teamflows lists every team's flow, PUT
// /api/teamflows/{team} with {"pstack", "goal"} sets one (both false removes it).
func (b *Broker) handleTeamFlows(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodGet {
		writeJSON(w, http.StatusOK, b.flows.all())
		return
	}
	team := r.PathValue("team")
	var flow teamFlow
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<10)).Decode(&flow); err != nil || !teamIDRe.MatchString(team) {
		fail(w, http.StatusBadRequest, "a team id and {pstack, goal} are required")
		return
	}
	if err := b.flows.set(team, flow); err != nil {
		log.Printf("team flows: cannot save: %v", err)
		fail(w, http.StatusInternalServerError, "could not save the team's settings")
		return
	}
	writeJSON(w, http.StatusOK, flow)
}
