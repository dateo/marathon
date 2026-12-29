package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// TestTaskContinue: Continue resumes (or prompts) the session an assigned
// task is with, on its agent; the task id goes along only for a spawned task.
func TestTaskContinue(t *testing.T) {
	h := newHarness(t)
	const team = "t_0123456789abcdef"
	const sidMember, sidSpawned, sidGone = "11111111-1111-4111-8111-111111111111", "22222222-2222-4222-8222-222222222222", "33333333-3333-4333-8333-333333333333"
	fake := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, []map[string]any{{
			"team": map[string]any{"id": team, "members": []map[string]any{{"sessionId": "cc-" + sidMember, "agent": "claude-1"}}},
			"tasks": []map[string]any{
				{"id": "k_0000000000000001", "title": "Lead it", "status": "assigned", "assignee": "cc-" + sidMember},
				{"id": "k_0000000000000002", "title": "Port", "status": "assigned", "assignee": "cc-" + sidSpawned, "spawnAgent": "claude-2"},
				{"id": "k_0000000000000003", "title": "Lost", "status": "assigned", "assignee": "cc-" + sidGone},
				{"id": "k_0000000000000004", "title": "Waits", "status": "open"},
				{"id": "k_0000000000000005", "title": "Worker", "status": "assigned", "assignee": "worker-box"},
			},
		}})
	}))
	t.Cleanup(fake.Close)
	h.b.phei = newPheiSource(fake.URL, "phei-admin")
	h.b.store.mu.Lock()
	h.b.store.relaySeen["claude-1"], h.b.store.relaySeen["claude-2"] = time.Now(), time.Now()
	h.b.store.mu.Unlock()

	next := func(agent string) Delivery {
		req, _ := http.NewRequest(http.MethodGet, h.hook.URL+"/relay/next?agent="+agent, nil)
		req.Header.Set("Authorization", "Bearer hook")
		resp, err := http.DefaultClient.Do(req)
		if err != nil || resp.StatusCode != 200 {
			t.Fatalf("relay next: %v %v", err, resp)
		}
		defer resp.Body.Close()
		var d Delivery
		_ = json.NewDecoder(resp.Body).Decode(&d)
		return d
	}
	cont := func(id, auth string) *http.Response {
		resp, _ := h.post(context.Background(), h.ui.URL, "/api/teams/tasks/"+id+"/continue", auth, map[string]any{}, nil)
		return resp
	}
	for _, c := range []struct{ id, agent, session, task string }{
		{"k_0000000000000001", "claude-1", sidMember, ""},                    // a member: its team only, so a leader keeps leading
		{"k_0000000000000002", "claude-2", sidSpawned, "k_0000000000000002"}, // spawned: phei hands the task back
	} {
		done := make(chan *http.Response)
		go func() { done <- cont(c.id, "ui") }()
		d := next(c.agent)
		if d.Kind != "start" || d.Session != c.session || d.Team != team || d.Task != c.task ||
			!strings.Contains(d.Text, "Continue task "+c.id) || !strings.Contains(d.Text, "team_task") {
			t.Fatalf("%s: delivery %+v", c.id, d)
		}
		h.post(context.Background(), h.hook.URL, "/relay/done", "hook", map[string]any{"id": d.ID, "ok": true, "pane": "%3"}, nil)
		if resp := <-done; resp == nil || resp.StatusCode != http.StatusOK {
			t.Fatalf("%s: %v", c.id, resp)
		}
	}
	for id, want := range map[string]int{
		"k_0000000000000003": http.StatusConflict,   // no agent has the session
		"k_0000000000000004": http.StatusConflict,   // not assigned
		"k_0000000000000005": http.StatusConflict,   // a phei worker
		"k_0000000000000009": http.StatusNotFound,   // no such task
		"k_x":                http.StatusBadRequest, // not a task id
	} {
		if resp := cont(id, "ui"); resp.StatusCode != want {
			t.Fatalf("%s: %d, want %d", id, resp.StatusCode, want)
		}
	}
}

// TestTaskContinueNeedsAnAdmin: a signed-in user who is no admin gets 403.
func TestTaskContinueNeedsAnAdmin(t *testing.T) {
	h := newOIDCHarness(t, nil)
	user := h.b.userSessionValue(time.Now().Add(time.Hour), "grace@example.org", false)
	req, _ := http.NewRequest(http.MethodPost, h.ui.URL+"/api/teams/tasks/k_0000000000000001/continue", strings.NewReader("{}"))
	req.Header.Set("Authorization", "Bearer "+user)
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("not an admin: %d", resp.StatusCode)
	}
}
