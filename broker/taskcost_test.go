package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

// TestUsageTasks: sessions carry the phei task they worked on (reported by the
// relay, or read from a spawned session's worktree), and /api/usage adds what
// phei knows about each task; phei is asked at most once per taskInfoTTL.
func TestUsageTasks(t *testing.T) {
	h := newHarness(t)
	var calls atomic.Int32
	fake := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		writeJSON(w, http.StatusOK, []any{map[string]any{
			"team": map[string]any{"id": "t_0123456789abcdef", "name": "shop"},
			"tasks": []any{
				map[string]any{"id": "k_00000000000000aa", "title": "Fix the login", "status": "done", "attempts": 2},
				map[string]any{"id": "k_00000000000000bb", "title": "Port the API", "status": "failed", "tier": "large", "escalatedFrom": "k_00000000000000dd",
					"compare": "c_1", "created": "2026-12-12T10:00:00Z", "compactions": 2},
			},
		}})
	}))
	t.Cleanup(fake.Close)
	h.b.phei = newPheiSource(fake.URL, "phei-admin")

	hour := time.Now().Unix() / 3600 * 3600
	report := map[string]any{
		"agent": "claude-1",
		"rows": [][]any{
			{hour, "claude-opus-5-5", "s1", 1000, 1000, 0, 0, 0, 1},
			{hour, "claude-opus-5-5", "s2", 1000, 1000, 0, 0, 0, 1},
			{hour, "claude-opus-5-5", "s3", 1000, 1000, 0, 0, 0, 1},
			{hour, "claude-opus-5-5", "s4", 1000, 1000, 0, 0, 0, 1},
		},
		"sessions": map[string]any{
			"s1": map[string]string{"title": "worker", "cwd": "/w/app", "task": "k_00000000000000aa"},
			"s2": map[string]string{"title": "spawned", "cwd": "/w/app.worktrees/k_00000000000000bb/sub"},
			"s3": map[string]string{"title": "gone", "cwd": "/w/app", "task": "k_00000000000000cc"},
			"s4": map[string]string{"title": "no task", "cwd": "/w/app", "task": "../etc"},
		},
	}
	if resp, _ := h.post(context.Background(), h.hook.URL, "/relay/usage", "hook", report, nil); resp.StatusCode != http.StatusNoContent {
		t.Fatalf("report: %d", resp.StatusCode)
	}
	get := func() (out struct {
		Sessions []struct{ ID, Task string }
		Tasks    map[string]taskInfo
		TasksErr string `json:"tasksError"`
	}) {
		req, _ := http.NewRequest(http.MethodGet, h.ui.URL+"/api/usage", nil)
		req.Header.Set("Authorization", "Bearer ui")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
			t.Fatal(err)
		}
		return out
	}
	out := get()
	task := map[string]string{}
	for _, s := range out.Sessions {
		task[s.ID] = s.Task
	}
	want := map[string]string{"s1": "k_00000000000000aa", "s2": "k_00000000000000bb", "s3": "k_00000000000000cc", "s4": ""}
	for id, w := range want {
		if task[id] != w {
			t.Errorf("session %s task %q, want %q", id, task[id], w)
		}
	}
	if a := out.Tasks["k_00000000000000aa"]; a.Title != "Fix the login" || a.Team != "shop" || a.Status != "done" || a.Attempts != 2 {
		t.Errorf("task aa %+v", a)
	}
	if b := out.Tasks["k_00000000000000bb"]; b.Status != "failed" || b.Tier != "large" || b.EscalatedFrom != "k_00000000000000dd" ||
		b.Compare != "c_1" || b.Compactions != 2 || !b.Created.Equal(time.Date(2026, 12, 12, 10, 0, 0, 0, time.UTC)) {
		t.Errorf("task bb %+v", b)
	}
	if c := out.Tasks["k_00000000000000cc"]; c.Status != "unknown" || len(out.Tasks) != 3 || out.TasksErr != "" {
		t.Errorf("tasks %+v, error %q", out.Tasks, out.TasksErr)
	}
	get()
	if n := calls.Load(); n != 1 {
		t.Errorf("phei asked %d times, want 1 (cached)", n)
	}

	// Without phei the sessions keep their tasks and the error says why.
	h.b.phei = nil
	h.b.taskInfo = taskInfoCache{}
	if out := get(); out.Tasks["k_00000000000000aa"].Status != "unknown" || out.TasksErr != "phei is not configured" {
		t.Errorf("without phei: %+v %q", out.Tasks, out.TasksErr)
	}
}
