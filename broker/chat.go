package main

import (
	"encoding/json"
	"log"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// Chat: a session's conversation in the web UI, read from its transcript by the
// agent's relay (from a byte position on, so a live chat fetches only what was
// appended), and messages into it: pasted into the session's tmux pane while it
// runs, or resuming it (claude --resume) when it has ended.

// relayCall hands one delivery to an agent's relay and waits for its answer.
func (b *Broker) relayCall(w http.ResponseWriter, r *http.Request, d *Delivery, wait time.Duration) (DeliveryResult, bool) {
	if !b.store.RelayConnected(d.Agent) {
		fail(w, http.StatusConflict, "The inbox relay in "+d.Agent+" is not running, so its sessions cannot be read or written from here. "+
			"Rebuild the agent image once (Containers, Update).")
		return DeliveryResult{}, false
	}
	d.ID, d.result = newID(), make(chan DeliveryResult, 1)
	b.store.Enqueue(d)
	select {
	case res := <-d.result:
		if !res.OK {
			fail(w, http.StatusBadGateway, capitalizeFirst(res.Error)+".")
			return res, false
		}
		return res, true
	case <-time.After(wait):
		fail(w, http.StatusGatewayTimeout, "The relay in "+d.Agent+" did not answer in time. Try again.")
	case <-r.Context().Done():
	}
	return DeliveryResult{}, false
}

func (b *Broker) handleChat(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	agent, sid := q.Get("agent"), q.Get("session")
	if !agentRe.MatchString(agent) || !sessionIDRe.MatchString(sid) {
		fail(w, http.StatusBadRequest, "agent and session are required")
		return
	}
	cursor, _ := strconv.ParseInt(q.Get("cursor"), 10, 64)
	res, ok := b.relayCall(w, r, &Delivery{Kind: "transcript", Agent: agent, Session: sid, Cursor: max(cursor, 0)}, 20*time.Second)
	if !ok {
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write(res.Data)
}

// liveSession finds a running session in the agents' activity reports.
func (b *Broker) liveSession(agent, sid string) (SessionActivity, bool) {
	b.activity.mu.Lock()
	defer b.activity.mu.Unlock()
	if act := b.activity.agents[agent]; act != nil && time.Since(act.Updated) < time.Minute {
		for _, s := range act.Sessions {
			if s.SessionID == sid {
				return s, true
			}
		}
	}
	return SessionActivity{}, false
}

// handleChatInterrupt stops what a session is doing, as Esc in its terminal
// does: Claude ends the turn and waits for the next prompt.
func (b *Broker) handleChatInterrupt(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Agent   string `json:"agent"`
		Session string `json:"session"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<10)).Decode(&req); err != nil ||
		!agentRe.MatchString(req.Agent) || !sessionIDRe.MatchString(req.Session) {
		fail(w, http.StatusBadRequest, "agent and session are required")
		return
	}
	s, live := b.liveSession(req.Agent, req.Session)
	switch {
	case !live:
		fail(w, http.StatusConflict, "This session is not running, so there is nothing to stop.")
		return
	case s.Pane == "":
		fail(w, http.StatusConflict, "This session runs outside tmux, so it cannot be stopped from here. Press Esc in its terminal.")
		return
	case !b.relayHas(req.Agent, "interrupt"):
		// An older relay would take the delivery for a reply and press Enter.
		fail(w, http.StatusConflict, "The relay in "+req.Agent+" cannot stop sessions yet. Rebuild the agent image once (Containers, Update), or press Esc in the terminal.")
		return
	}
	if _, ok := b.relayCall(w, r, &Delivery{Kind: "interrupt", Agent: req.Agent, Pane: s.Pane, Proc: s.Proc}, 15*time.Second); ok {
		log.Printf("%s: session %s interrupted from the web", req.Agent, req.Session)
		writeJSON(w, http.StatusOK, map[string]any{"ok": true})
	}
}

// handleSessionRename names a session, as /rename in its terminal does: the
// relay writes the name into its transcript. An empty name goes back to
// Claude Code's own title. Ended sessions can be renamed too.
func (b *Broker) handleSessionRename(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Agent   string `json:"agent"`
		Session string `json:"session"`
		Name    string `json:"name"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<10)).Decode(&req); err != nil ||
		!agentRe.MatchString(req.Agent) || !sessionIDRe.MatchString(req.Session) {
		fail(w, http.StatusBadRequest, "agent and session are required")
		return
	}
	if !b.relayHas(req.Agent, "rename") {
		fail(w, http.StatusConflict, "The relay in "+req.Agent+" cannot rename sessions yet. Rebuild the agent image once (Containers, Update).")
		return
	}
	if _, ok := b.relayCall(w, r, &Delivery{Kind: "rename", Agent: req.Agent, Session: req.Session, Text: strings.TrimSpace(req.Name)}, 15*time.Second); ok {
		log.Printf("%s: session %s renamed from the web", req.Agent, req.Session)
		writeJSON(w, http.StatusOK, map[string]any{"ok": true})
	}
}

// relayHas reports whether agent's relay announced a feature.
// relayReported tells whether agent's relay has reported its activity yet.
func (b *Broker) relayReported(agent string) bool {
	b.activity.mu.Lock()
	defer b.activity.mu.Unlock()
	return b.activity.agents[agent] != nil
}

func (b *Broker) relayHas(agent, feature string) bool {
	b.activity.mu.Lock()
	defer b.activity.mu.Unlock()
	if act := b.activity.agents[agent]; act != nil {
		return contains(act.Features, feature)
	}
	return false
}

func (b *Broker) handleChatSend(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Agent   string `json:"agent"`
		Session string `json:"session"`
		Text    string `json:"text"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 256<<10)).Decode(&req); err != nil ||
		!agentRe.MatchString(req.Agent) || !sessionIDRe.MatchString(req.Session) {
		fail(w, http.StatusBadRequest, "agent, session and text are required")
		return
	}
	text := strings.TrimSpace(req.Text)
	if text == "" {
		fail(w, http.StatusBadRequest, "Write a message first.")
		return
	}
	if s, live := b.liveSession(req.Agent, req.Session); live {
		if s.Pane == "" {
			fail(w, http.StatusConflict, "This session runs outside tmux, so messages cannot be sent to it from here. Write in its terminal.")
			return
		}
		if _, ok := b.relayCall(w, r, &Delivery{Kind: "reply", Agent: req.Agent, Pane: s.Pane, Proc: s.Proc, Text: text}, 30*time.Second); ok {
			b.store.RemoveSession(req.Session, "idle") // the turn it waited for has an answer now
			writeJSON(w, http.StatusOK, map[string]any{"ok": true, "how": "sent", "pane": s.Pane})
		}
		return
	}
	// Not running: continue the conversation with this message.
	if res, ok := b.relayCall(w, r, &Delivery{Kind: "start", Agent: req.Agent, Session: req.Session, Text: text}, 40*time.Second); ok {
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "how": "resumed", "pane": res.Pane})
	}
}
