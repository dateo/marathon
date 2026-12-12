package main

import (
	"context"
	"encoding/json"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"
)

// Activity is what the relay in one agent reports every few seconds: who is
// logged in there and what each running Claude session is doing.
type Activity struct {
	Agent    string            `json:"agent"`
	Identity map[string]string `json:"identity"`
	Features []string          `json:"features,omitempty"` // what this relay can do beyond replies, e.g. "interrupt"
	Sessions []SessionActivity `json:"sessions"`
	// Restarted are the sessions a container restart stopped (the relay's
	// stack-live.json); the web UI offers to resume them.
	Restarted []RestartedSession `json:"restarted,omitempty"`
	// Repos are the git repositories in the agent, sent after each new scan;
	// a report without them keeps the last list.
	Repos   []string  `json:"repos,omitempty"`
	Updated time.Time `json:"updated"`
}

// RestartedSession is a session a container restart stopped.
type RestartedSession struct {
	SessionID string `json:"sessionId"`
	Cwd       string `json:"cwd"`
	Window    string `json:"window"`
	Team      string `json:"team"`
	Task      string `json:"task,omitempty"`
	Title     string `json:"title"`
}

type SessionActivity struct {
	SessionID string `json:"sessionId"`
	Pid       int    `json:"pid"`
	Pane      string `json:"pane"`
	Proc      string `json:"proc,omitempty"` // "pid:starttime": the relay pastes only into this process's pane
	Window    string `json:"window"`
	Cwd       string `json:"cwd"`
	Task      string `json:"task,omitempty"` // the team task of a spawned session ($PHEI_TASK)
	Title     string `json:"title"`
	Prompt    string `json:"prompt"`
	Status    string `json:"status"` // busy | idle | waiting (a question or dialog on its screen)
	// WaitingFor is Claude Code's reason while waiting ("input needed", "dialog open", …).
	WaitingFor string `json:"waitingFor,omitempty"`
	// Step is what the session does now: its to-do item in progress or latest progress report.
	Step    string `json:"step,omitempty"`
	Since   int64  `json:"since"`
	Started int64  `json:"started"`
	Tool    *struct {
		Name   string `json:"name"`
		Detail string `json:"detail"`
		Title  string `json:"title,omitempty"` // the step in words ("Opened …", "Ran …"), from relays that know it
		At     string `json:"at,omitempty"`    // when the step started (the transcript's timestamp)
	} `json:"tool"`
	Text    string `json:"text"`
	Model   string `json:"model"`
	Context int64  `json:"context"`
	New     bool   `json:"new"`
	Shells  int    `json:"shells"` // Bash commands running in the background
	// When the youngest of them started (epoch seconds, 0 if unknown).
	ShellsSince int64 `json:"shellsSince,omitempty"`
	// Background commands stopped because the session's previous process ended,
	// not yet taken up by Claude (interrupted.go).
	Interrupted []StoppedTask `json:"interrupted,omitempty"`
	// A selection list on the screen of a session without a transcript (dialog.go).
	Dialog *StartDialog `json:"dialog,omitempty"`
	// The next prompt Claude Code suggests after a turn (suggestion.go).
	Suggestion string `json:"suggestion,omitempty"`
	// Filled by the broker from the inbox:
	Waiting     string `json:"waiting,omitempty"` // kind of the open request (permission, question, idle)
	WaitingItem string `json:"waitingItem,omitempty"`
	WaitingOpen int    `json:"waitingOpen,omitempty"` // open points of a finished turn (idle with "Still open:")
}

type activityStore struct {
	mu     sync.Mutex
	agents map[string]*Activity
	last   map[string]string // each agent's sessions as last reported, to tell a change
}

// put stores an agent's report and says whether its sessions changed.
func (a *activityStore) put(act *Activity) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.agents == nil {
		a.agents, a.last = map[string]*Activity{}, map[string]string{}
	}
	act.Updated = time.Now()
	if prev := a.agents[act.Agent]; act.Repos == nil && prev != nil {
		act.Repos = prev.Repos
	}
	a.agents[act.Agent] = act
	raw, _ := json.Marshal(act.Sessions)
	changed := a.last[act.Agent] != string(raw)
	a.last[act.Agent] = string(raw)
	return changed
}

func (b *Broker) handleRelayActivity(w http.ResponseWriter, r *http.Request) {
	var act Activity
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<20)).Decode(&act); err != nil {
		fail(w, http.StatusBadRequest, "bad activity report")
		return
	}
	var ok bool
	if act.Agent, ok = claimedAgent(w, r, act.Agent); !ok {
		return
	}
	b.ownSessions(act.Agent, &act)
	if b.activity.put(&act) {
		b.events.publish("activity", act.Agent)
	}
	b.store.SyncInterrupted(act.Agent, act.Sessions)
	b.store.SyncDialogs(act.Agent, act.Sessions)
	b.restoreIdle(&act)
	b.store.SyncSuggestions(act.Agent, act.Sessions)
	w.WriteHeader(http.StatusNoContent)
}

// handleActivity returns every agent's sessions, newest report first, with the
// inbox requests they wait on. Reports older than a minute count as stale.
func (b *Broker) handleActivity(w http.ResponseWriter, r *http.Request) {
	items, _, _ := b.store.Snapshot()
	waiting, byProc := map[string]Item{}, map[string]Item{}
	for _, it := range items {
		if prev, ok := waiting[it.SessionID]; !ok || prev.Kind == "idle" {
			waiting[it.SessionID] = it
		}
		if it.SessionID == "" && it.Proc != "" {
			byProc[it.Proc] = it // a session without an ID yet (startup question)
		}
	}
	// The local agents' models (each may have its own), looked up briefly: a
	// dead model server must not hold up activity.
	var locals []string
	b.activity.mu.Lock()
	for name := range b.activity.agents {
		if b.llm.IsLocal(name) {
			locals = append(locals, name)
		}
	}
	b.activity.mu.Unlock()
	localModel := map[string]string{}
	if len(locals) > 0 && b.llm.configured() {
		ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
		for _, a := range locals {
			_, localModel[a], _, _ = b.llm.Route(ctx, a)
		}
		cancel()
	}
	b.activity.mu.Lock()
	out := make([]map[string]any, 0, len(b.activity.agents))
	for _, act := range b.activity.agents {
		sessions := make([]SessionActivity, len(act.Sessions))
		copy(sessions, act.Sessions)
		for i := range sessions {
			if it, ok := waiting[sessions[i].SessionID]; ok && sessions[i].SessionID != "" {
				sessions[i].Waiting, sessions[i].WaitingItem, sessions[i].WaitingOpen = it.Kind, it.ID, len(it.OpenItems)
			} else if it, ok := byProc[sessions[i].Proc]; ok && sessions[i].Proc != "" {
				sessions[i].Waiting, sessions[i].WaitingItem = it.Kind, it.ID
			}
		}
		// By age, the oldest first: a session keeps its place however active it is.
		sort.SliceStable(sessions, func(i, j int) bool {
			if sessions[i].Started != sessions[j].Started {
				return sessions[i].Started < sessions[j].Started
			}
			return sessions[i].SessionID < sessions[j].SessionID
		})
		row := map[string]any{"agent": act.Agent, "identity": act.Identity, "sessions": sessions, "features": act.Features, "restarted": act.Restarted,
			"updated": act.Updated, "connected": time.Since(act.Updated) < time.Minute, "runs": b.RunsOf(act.Agent), "local": b.llm.IsLocal(act.Agent),
			"look": b.lookOf(act.Agent, act.Identity)}
		if row["local"] == true {
			row["model"] = localModel[act.Agent]
		}
		out = append(out, row)
	}
	b.activity.mu.Unlock()
	sort.Slice(out, func(i, j int) bool { return out[i]["agent"].(string) < out[j]["agent"].(string) })
	writeJSON(w, http.StatusOK, map[string]any{"agents": out, "now": time.Now()})
}

// restartedOf is agent's session sid as its relay last reported it stopped.
func (b *Broker) restartedOf(agent, sid string) (RestartedSession, bool) {
	b.activity.mu.Lock()
	defer b.activity.mu.Unlock()
	if act := b.activity.agents[agent]; act != nil {
		for _, r := range act.Restarted {
			if r.SessionID == sid {
				return r, true
			}
		}
	}
	return RestartedSession{}, false
}

// handleRestarted resumes (start with the session and its team) or forgets
// (dismiss_restarted) a session a restart stopped: {agent, session}.
func (b *Broker) handleRestarted(w http.ResponseWriter, r *http.Request) {
	var in struct{ Agent, Session string }
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&in); err != nil || !agentRe.MatchString(in.Agent) || !sessionIDRe.MatchString(in.Session) {
		fail(w, http.StatusBadRequest, "agent and session are required")
		return
	}
	rs, ok := b.restartedOf(in.Agent, in.Session)
	if !ok {
		fail(w, http.StatusNotFound, "this session is no longer listed as stopped by a restart")
		return
	}
	d := &Delivery{Kind: "start", Agent: in.Agent, Session: rs.SessionID, Team: rs.Team, Task: rs.Task}
	if strings.HasSuffix(r.URL.Path, "/dismiss") {
		d = &Delivery{Kind: "dismiss_restarted", Agent: in.Agent, Session: rs.SessionID}
	}
	if d.Kind == "start" {
		b.store.AutoContinue(rs.SessionID) // an interrupted task goes on without a click
	}
	if res, ok := b.relayCall(w, r, d, 40*time.Second); ok {
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "pane": res.Pane})
	}
}
