package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"
)

// Continue for an assigned team task (the board's button): the session that
// took it goes on. The relay's start with the session's id does both cases:
// a running session gets the text as a prompt, a gone one is resumed in its
// own folder with its team (and the task, for a spawned one: phei hands it
// back to the resumed session) and gets the text as its first prompt.

// continueView is what Continue reads of phei's GET /api/teams.
type continueView struct {
	Team struct {
		ID      string `json:"id"`
		Members []struct {
			SessionID string `json:"sessionId"`
			Agent     string `json:"agent"`
		} `json:"members"`
	} `json:"team"`
	Tasks []struct {
		ID         string `json:"id"`
		Title      string `json:"title"`
		Status     string `json:"status"`
		Assignee   string `json:"assignee"`
		SpawnAgent string `json:"spawnAgent"`
	} `json:"tasks"`
}

func continueText(id, title string) string {
	return fmt.Sprintf("Continue task %s (%s): pick up where you left off. When it is done, report it with team_task "+
		"(action done or failed, task %s) and a report.", id, title, id)
}

// sessionAgent is the agent whose Claude session uuid is, from the host's
// session list; "" when no agent has it.
func (b *Broker) sessionAgent(uuid string) string {
	b.host.mu.Lock()
	raw := b.host.sessions
	b.host.mu.Unlock()
	var rep struct {
		Sessions []struct{ Agent, ID string }
	}
	if len(raw) == 0 || json.Unmarshal(raw, &rep) != nil {
		return ""
	}
	for _, s := range rep.Sessions {
		if s.ID == uuid {
			return s.Agent
		}
	}
	return ""
}

// handleTaskContinue: POST /api/teams/tasks/{id}/continue (admins).
func (b *Broker) handleTaskContinue(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if !taskIDRe.MatchString(id) {
		fail(w, http.StatusBadRequest, "not a task id")
		return
	}
	if !b.phei.on() {
		fail(w, http.StatusServiceUnavailable, "phei is not configured for the broker (PHEI_URL, PHEI_TOKEN)")
		return
	}
	var views []continueView
	if err := b.phei.do(r.Context(), http.MethodGet, "/api/teams", nil, nil, &views); err != nil {
		fail(w, http.StatusBadGateway, pheiErr(err))
		return
	}
	for _, v := range views {
		for _, k := range v.Tasks {
			if k.ID != id {
				continue
			}
			if k.Status != "assigned" {
				fail(w, http.StatusConflict, "only an assigned task can continue; this one is "+k.Status)
				return
			}
			uuid := strings.TrimPrefix(k.Assignee, "cc-")
			if !strings.HasPrefix(k.Assignee, "cc-") || !sessionIDRe.MatchString(uuid) {
				fail(w, http.StatusConflict, "the task is with "+k.Assignee+", which is no Claude Code session the stack can resume")
				return
			}
			agent := ""
			for _, m := range v.Team.Members {
				if m.SessionID == k.Assignee {
					agent = m.Agent
				}
			}
			if agent == "" {
				agent = k.SpawnAgent
			}
			if agent == "" {
				agent = b.sessionAgent(uuid)
			}
			if !agentRe.MatchString(agent) {
				fail(w, http.StatusConflict, "no agent of the stack has the session "+uuid)
				return
			}
			d := &Delivery{Kind: "start", Agent: agent, Session: uuid, Team: v.Team.ID, Text: continueText(k.ID, k.Title)}
			if k.SpawnAgent != "" {
				d.Task = k.ID // phei gives a spawned task back to its resumed session
			}
			if res, ok := b.relayCall(w, r, d, 40*time.Second); ok {
				writeJSON(w, http.StatusOK, map[string]any{"ok": true, "agent": agent, "pane": res.Pane})
			}
			return
		}
	}
	fail(w, http.StatusNotFound, "no task "+id)
}
