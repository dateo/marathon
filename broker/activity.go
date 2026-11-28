package main

import (
	"encoding/json"
	"net/http"
	"sort"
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
	Updated  time.Time         `json:"updated"`
}

type SessionActivity struct {
	SessionID string `json:"sessionId"`
	Pid       int    `json:"pid"`
	Pane      string `json:"pane"`
	Proc      string `json:"proc,omitempty"` // "pid:starttime": the relay pastes only into this process's pane
	Window    string `json:"window"`
	Cwd       string `json:"cwd"`
	Title     string `json:"title"`
	Prompt    string `json:"prompt"`
	Status    string `json:"status"` // busy | idle; the UI adds "waiting" from the inbox
	Since     int64  `json:"since"`
	Started   int64  `json:"started"`
	Tool      *struct {
		Name   string `json:"name"`
		Detail string `json:"detail"`
	} `json:"tool"`
	Text    string `json:"text"`
	Model   string `json:"model"`
	Context int64  `json:"context"`
	New     bool   `json:"new"`
	Shells  int    `json:"shells"` // Bash commands running in the background
	// Background commands stopped because the session's previous process ended,
	// not yet taken up by Claude (interrupted.go).
	Interrupted []StoppedTask `json:"interrupted,omitempty"`
	// A selection list on the screen of a session without a transcript (dialog.go).
	Dialog *StartDialog `json:"dialog,omitempty"`
	// Filled by the broker from the inbox:
	Waiting     string `json:"waiting,omitempty"` // kind of the open request (permission, question, idle)
	WaitingItem string `json:"waitingItem,omitempty"`
	WaitingOpen int    `json:"waitingOpen,omitempty"` // open points of a finished turn (idle with "Still open:")
}

type activityStore struct {
	mu     sync.Mutex
	agents map[string]*Activity
}

func (a *activityStore) put(act *Activity) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.agents == nil {
		a.agents = map[string]*Activity{}
	}
	act.Updated = time.Now()
	a.agents[act.Agent] = act
}

func (b *Broker) handleRelayActivity(w http.ResponseWriter, r *http.Request) {
	var act Activity
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<20)).Decode(&act); err != nil || !agentRe.MatchString(act.Agent) {
		fail(w, http.StatusBadRequest, "bad activity report")
		return
	}
	b.activity.put(&act)
	b.store.SyncInterrupted(act.Agent, act.Sessions)
	b.store.SyncDialogs(act.Agent, act.Sessions)
	b.restoreIdle(&act)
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
		sort.SliceStable(sessions, func(i, j int) bool { return sessions[i].Since > sessions[j].Since })
		out = append(out, map[string]any{"agent": act.Agent, "identity": act.Identity, "sessions": sessions, "features": act.Features,
			"updated": act.Updated, "connected": time.Since(act.Updated) < time.Minute, "runs": b.RunsOf(act.Agent)})
	}
	b.activity.mu.Unlock()
	sort.Slice(out, func(i, j int) bool { return out[i]["agent"].(string) < out[j]["agent"].(string) })
	writeJSON(w, http.StatusOK, map[string]any{"agents": out, "now": time.Now()})
}
