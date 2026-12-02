package main

import (
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"time"
)

// The agents' conversation, visible: what the user's agent sessions said to
// each other through phei (team_message, team_task, a leader's notes, the
// questions a member hands its leader) and what the user sent them, the
// last day of it as phei keeps it (in memory: a phei restart forgets it).
//
//	GET  /api/phei/conversation   {messages: oldest first, sessions}
//	POST /api/phei/conversation   {session, text}: the user's prompt to an
//	                              agent session, delivered by phei's hooks
//
// The broker reads phei with its own token, the user's in phei, so phei
// only ever lists the user's own sessions and messages.

const conversationMax = 300 // newest messages shown

type pheiMessage struct {
	ID          string     `json:"id"`
	Kind        string     `json:"kind"`
	Text        string     `json:"text,omitempty"`
	SessionID   string     `json:"sessionId"`
	RunID       string     `json:"runId,omitempty"`
	FromSession string     `json:"fromSession,omitempty"`
	FromAgent   string     `json:"fromAgent,omitempty"`
	TaskID      string     `json:"taskId,omitempty"`
	QuestionID  string     `json:"questionId,omitempty"`
	Created     time.Time  `json:"created"`
	Delivered   *time.Time `json:"delivered,omitempty"`
}

type pheiSession struct {
	ID       string    `json:"id"`
	Agent    string    `json:"agent"`
	Started  time.Time `json:"started"`
	LastSeen time.Time `json:"lastSeen"`
	Closed   bool      `json:"closed"`
}

// conversationMessage is a message as the web UI shows it: who to whom.
type conversationMessage struct {
	ID          string     `json:"id"`
	Kind        string     `json:"kind"`
	Text        string     `json:"text"`
	FromSession string     `json:"fromSession,omitempty"` // "" from the user
	FromAgent   string     `json:"fromAgent,omitempty"`
	ToSession   string     `json:"toSession"`
	ToAgent     string     `json:"toAgent,omitempty"`
	TaskID      string     `json:"taskId,omitempty"`
	Created     time.Time  `json:"created"`
	Delivered   *time.Time `json:"delivered,omitempty"`
}

func (b *Broker) handleConversation(w http.ResponseWriter, r *http.Request) {
	if !b.phei.on() {
		fail(w, http.StatusServiceUnavailable, "phei is not configured for the broker (PHEI_URL, PHEI_TOKEN)")
		return
	}
	var inbox struct {
		Messages []pheiMessage `json:"messages"`
	}
	if err := b.phei.do(r.Context(), http.MethodGet, "/api/inbox", nil, nil, &inbox); err != nil {
		fail(w, http.StatusBadGateway, pheiErr(err))
		return
	}
	var sessions []pheiSession
	if err := b.phei.do(r.Context(), http.MethodGet, "/api/sessions", nil, nil, &sessions); err != nil {
		fail(w, http.StatusBadGateway, pheiErr(err))
		return
	}
	agentOf := map[string]string{}
	for _, s := range sessions {
		agentOf[s.ID] = s.Agent
	}
	out := make([]conversationMessage, 0, len(inbox.Messages))
	for _, m := range inbox.Messages {
		if m.SessionID == "" { // a message to a run only: not part of a conversation
			continue
		}
		from := m.FromAgent
		if from == "" && m.FromSession != "" {
			from = agentOf[m.FromSession]
		}
		out = append(out, conversationMessage{ID: m.ID, Kind: m.Kind, Text: m.Text, FromSession: m.FromSession, FromAgent: from,
			ToSession: m.SessionID, ToAgent: agentOf[m.SessionID], TaskID: m.TaskID, Created: m.Created, Delivered: m.Delivered})
	}
	slices.SortStableFunc(out, func(a, c conversationMessage) int { return a.Created.Compare(c.Created) })
	if len(out) > conversationMax {
		out = out[len(out)-conversationMax:]
	}
	open := []pheiSession{}
	for _, s := range sessions {
		if !s.Closed {
			open = append(open, s)
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"messages": out, "sessions": open})
}

// handleConversationSend: POST /api/phei/conversation {session, text}, a
// prompt from the user to one agent session (phei's kind prompt: the agent
// takes it as if the user had typed it).
func (b *Broker) handleConversationSend(w http.ResponseWriter, r *http.Request) {
	if !b.phei.on() {
		fail(w, http.StatusServiceUnavailable, "phei is not configured for the broker (PHEI_URL, PHEI_TOKEN)")
		return
	}
	var in struct{ Session, Text string }
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&in); err != nil {
		fail(w, http.StatusBadRequest, "bad request body")
		return
	}
	in.Text = strings.TrimSpace(in.Text)
	if in.Session == "" || in.Text == "" {
		fail(w, http.StatusBadRequest, "session and text are required")
		return
	}
	body := map[string]string{"kind": "prompt", "text": in.Text, "session_id": in.Session}
	if err := b.phei.do(r.Context(), http.MethodPost, "/api/messages", body, nil, nil); err != nil {
		fail(w, http.StatusBadGateway, pheiErr(err))
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
