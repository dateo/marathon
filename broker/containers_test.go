package main

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"
	"time"
)

func getJSON(t *testing.T, url, token string, out any) int {
	t.Helper()
	req, _ := http.NewRequest(http.MethodGet, url, nil)
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if out != nil && resp.StatusCode == http.StatusOK {
		_ = json.NewDecoder(resp.Body).Decode(out)
	}
	return resp.StatusCode
}

func TestContainersViaHostWorker(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	report := map[string]any{"host": "dev", "services": []map[string]any{{"name": "claude-1", "agent": true}, {"name": "gitlab-mcp"}}}

	// Worker endpoints take the UI token as Bearer only; not the hook token, not without one.
	if resp, _ := h.post(ctx, h.ui.URL, "/host/report", "hook", report, nil); resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("hook token accepted: %d", resp.StatusCode)
	}
	if resp, _ := h.post(ctx, h.ui.URL, "/host/report", "ui", report, nil); resp.StatusCode != http.StatusNoContent {
		t.Fatalf("report: %d", resp.StatusCode)
	}

	// Without a polling worker nothing can run.
	if resp, out := h.post(ctx, h.ui.URL, "/api/containers/action", "ui", map[string]string{"action": "restart", "service": "claude-1"}, nil); resp.StatusCode != http.StatusConflict {
		t.Fatalf("no worker: %d %v", resp.StatusCode, out)
	}
	// A worker polls (and gets nothing yet).
	if code := getJSON(t, h.ui.URL+"/host/next?wait=0&mode=serve", "ui", nil); code != http.StatusNoContent {
		t.Fatalf("empty poll: %d", code)
	}

	for _, bad := range []map[string]string{{"action": "rm -rf", "service": ""}, {"action": "restart", "service": "nope"}, {"action": "update"}} {
		if resp, _ := h.post(ctx, h.ui.URL, "/api/containers/action", "ui", bad, nil); resp.StatusCode != http.StatusBadRequest {
			t.Fatalf("%v accepted: %d", bad, resp.StatusCode)
		}
	}
	resp, out := h.post(ctx, h.ui.URL, "/api/containers/action", "ui", map[string]string{"action": "restart", "service": "claude-1"}, nil)
	if resp.StatusCode != http.StatusAccepted || out["title"] != "Restart claude-1" {
		t.Fatalf("queue: %d %v", resp.StatusCode, out)
	}
	id := out["id"].(string)
	// One operation at a time.
	if resp, _ := h.post(ctx, h.ui.URL, "/api/containers/action", "ui", map[string]string{"action": "check"}, nil); resp.StatusCode != http.StatusConflict {
		t.Fatalf("second operation: %d", resp.StatusCode)
	}

	var next hostAction
	if code := getJSON(t, h.ui.URL+"/host/next?wait=1", "ui", &next); code != http.StatusOK || next.ID != id || next.Action != "restart" || next.Service != "claude-1" {
		t.Fatalf("next: %d %+v", code, next)
	}
	h.post(ctx, h.ui.URL, "/host/job", "ui", map[string]any{"id": id, "state": "running", "labels": []string{"Restarting claude-1"}, "lines": []string{"a", "b"}}, nil)
	h.post(ctx, h.ui.URL, "/host/job", "ui", map[string]any{"id": id, "state": "done", "lines": []string{"c"}}, nil)

	var job struct {
		Job   hostJob
		Lines []string
		Total int
	}
	if code := getJSON(t, h.ui.URL+"/api/containers/job?id="+id+"&from=1", "ui", &job); code != http.StatusOK {
		t.Fatalf("job: %d", code)
	}
	if job.Job.State != "done" || job.Total != 3 || len(job.Lines) != 2 || job.Lines[0] != "b" {
		t.Fatalf("job %+v", job)
	}
	var page struct {
		Worker struct {
			Connected bool
			Mode      string
		}
		Report map[string]any
		Jobs   []map[string]any
	}
	getJSON(t, h.ui.URL+"/api/containers", "ui", &page)
	if !page.Worker.Connected || page.Worker.Mode != "serve" || page.Report["host"] != "dev" || len(page.Jobs) != 1 {
		t.Fatalf("page %+v", page)
	}

	// An operation no worker takes fails with an explanation instead of hanging.
	old := unclaimedAfter
	unclaimedAfter = 10 * time.Millisecond
	defer func() { unclaimedAfter = old }()
	_, out = h.post(ctx, h.ui.URL, "/api/containers/action", "ui", map[string]string{"action": "check"}, nil)
	time.Sleep(30 * time.Millisecond)
	getJSON(t, h.ui.URL+"/api/containers/job?id="+out["id"].(string), "ui", &job)
	if job.Job.State != "failed" || job.Job.Error == "" {
		t.Fatalf("unclaimed: %+v", job.Job)
	}
}

type hostAction struct{ ID, Action, Service, Session string }

func TestSessionOperations(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	// idle: not running; waiting: running, its turn finished; busy: running a turn.
	idle, waiting, busy := "0b9c1f6e-1111-4222-8333-444455556666", "0b9c1f6e-1111-4222-8333-444455557777", "0b9c1f6e-1111-4222-8333-444455558888"
	h.post(ctx, h.ui.URL, "/host/report", "ui", map[string]any{"services": []map[string]any{{"name": "claude-1", "agent": true}}}, nil)
	sessions := map[string]any{"sessions": []map[string]any{
		{"agent": "claude-1", "id": idle, "title": "Fix the login", "live": nil},
		{"agent": "claude-1", "id": waiting, "firstPrompt": "Deploy", "live": map[string]any{"pid": 42, "status": "idle"}},
		{"agent": "claude-1", "id": busy, "firstPrompt": "Migrate", "live": map[string]any{"pid": 43, "status": "busy"}},
	}}
	if resp, _ := h.post(ctx, h.ui.URL, "/host/sessions", "hook", sessions, nil); resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("hook token accepted: %d", resp.StatusCode)
	}
	h.post(ctx, h.ui.URL, "/host/sessions", "ui", sessions, nil)
	getJSON(t, h.ui.URL+"/host/next?wait=0", "ui", nil) // a worker is there

	var page struct {
		Report struct{ Sessions []map[string]any }
	}
	getJSON(t, h.ui.URL+"/api/sessions", "ui", &page)
	if len(page.Report.Sessions) != 3 {
		t.Fatalf("sessions page %+v", page)
	}
	cases := []struct {
		body map[string]string
		code int
	}{
		{map[string]string{"action": "session_delete", "service": "claude-1", "session": "x; rm -rf /"}, http.StatusBadRequest},
		{map[string]string{"action": "session_delete", "service": "claude-2", "session": idle}, http.StatusBadRequest},
		{map[string]string{"action": "session_delete", "service": "claude-1", "session": busy}, http.StatusConflict},
		{map[string]string{"action": "session_resume", "service": "claude-1", "session": waiting}, http.StatusConflict},
	}
	for _, c := range cases {
		if resp, out := h.post(ctx, h.ui.URL, "/api/containers/action", "ui", c.body, nil); resp.StatusCode != c.code {
			t.Fatalf("%v: %d %v", c.body, resp.StatusCode, out)
		}
	}
	resp, out := h.post(ctx, h.ui.URL, "/api/containers/action", "ui", map[string]string{"action": "session_resume", "service": "claude-1", "session": idle}, nil)
	if resp.StatusCode != http.StatusAccepted || out["title"] != "Resume “Fix the login” on claude-1" {
		t.Fatalf("resume: %d %v", resp.StatusCode, out)
	}
	var next hostAction
	getJSON(t, h.ui.URL+"/host/next?wait=1", "ui", &next)
	if next.Action != "session_resume" || next.Service != "claude-1" || next.Session != idle {
		t.Fatalf("next %+v", next)
	}
	h.post(ctx, h.ui.URL, "/host/job", "ui", map[string]any{"id": next.ID, "state": "done"}, nil)

	// A running session whose turn has finished can be deleted: the worker ends it first.
	resp, out = h.post(ctx, h.ui.URL, "/api/containers/action", "ui", map[string]string{"action": "session_delete", "service": "claude-1", "session": waiting}, nil)
	if resp.StatusCode != http.StatusAccepted || out["title"] != "Delete “Deploy” on claude-1" {
		t.Fatalf("delete waiting: %d %v", resp.StatusCode, out)
	}
}
