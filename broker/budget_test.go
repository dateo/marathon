package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"
)

// TestTaskBudget (#108's done-when on the broker's side): usage reports add
// up per task and go to phei once per change; at 80 % nothing is stopped,
// at 100 % phei says stop and the task's running session is interrupted.
// That phei warns the leader at 80 % is phei's test (TestBudgetWarnsStopsAndRaises).
func TestTaskBudget(t *testing.T) {
	h := newHarness(t)
	const task, sid = "k_00000000000000aa", "0b9c1f6e-1111-4222-8333-444455556666"
	var mu sync.Mutex
	var reported []int64
	var signs []taskSigns // what phei heard about the task without a budget
	fake := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/teams":
			writeJSON(w, http.StatusOK, []any{map[string]any{"team": map[string]any{"id": "t_0123456789abcdef", "name": "shop"},
				"tasks": []any{
					map[string]any{"id": task, "title": "Port the API", "status": "assigned", "budget": 10000},
					map[string]any{"id": "k_00000000000000bb", "title": "No budget", "status": "assigned"},
				}}})
		case "/api/teams/tasks/" + task + "/usage":
			var in struct{ Used int64 }
			_ = json.NewDecoder(r.Body).Decode(&in)
			mu.Lock()
			reported = append(reported, in.Used)
			mu.Unlock()
			writeJSON(w, http.StatusOK, map[string]any{"stop": in.Used >= 10000})
		case "/api/teams/tasks/k_00000000000000bb/usage":
			var in taskSigns
			_ = json.NewDecoder(r.Body).Decode(&in)
			mu.Lock()
			signs = append(signs, in)
			mu.Unlock()
			writeJSON(w, http.StatusOK, map[string]any{"stop": false})
		default:
			t.Errorf("unexpected phei call %s %s", r.Method, r.URL.Path)
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(fake.Close)
	h.b.phei = newPheiSource(fake.URL, "phei-admin")

	ctx := context.Background()
	h.b.store.mu.Lock()
	h.b.store.relaySeen["claude-1"] = time.Now()
	h.b.store.mu.Unlock()
	h.post(ctx, h.hook.URL, "/relay/activity", "hook", map[string]any{"agent": "claude-1", "features": []string{"interrupt"},
		"sessions": []map[string]any{{"sessionId": sid, "pid": 42, "pane": "%7", "proc": "42:999", "status": "busy"}}}, nil)

	hour := time.Now().Unix() / 3600 * 3600
	usage := func(out, cacheRead int64) {
		t.Helper()
		report := map[string]any{"agent": "claude-1",
			"rows": [][]any{
				{hour - 3600, "claude-opus-5-5", sid, 1000, 0, 0, 0, 0, 1},
				{hour, "claude-opus-5-5", sid, 0, out, 0, 0, cacheRead, 1},
				{hour, "claude-opus-5-5", "other", 0, 50000, 0, 0, 0, 1},
			},
			"sessions": map[string]any{sid: map[string]string{"cwd": "/w/app", "task": task},
				"other":  map[string]any{"cwd": "/w/app", "task": "k_00000000000000bb", "compactions": 2, "failing": map[string]any{"command": "go test ./...", "count": 3}},
				"other2": map[string]any{"cwd": "/w/app", "task": "k_00000000000000bb", "compactions": 1, "failing": map[string]any{"command": "make", "count": 1}}}}
		if resp, _ := h.post(ctx, h.hook.URL, "/relay/usage", "hook", report, nil); resp.StatusCode != http.StatusNoContent {
			t.Fatalf("report: %d", resp.StatusCode)
		}
	}
	last := func(want int64) {
		t.Helper()
		deadline := time.Now().Add(5 * time.Second)
		for time.Now().Before(deadline) {
			mu.Lock()
			n := len(reported)
			got := int64(-1)
			if n > 0 {
				got = reported[n-1]
			}
			mu.Unlock()
			if got == want {
				return
			}
			time.Sleep(20 * time.Millisecond)
		}
		t.Fatalf("phei heard %v, want %d last", reported, want)
	}
	queued := func() int {
		h.b.store.mu.Lock()
		defer h.b.store.mu.Unlock()
		return len(h.b.store.queue["claude-1"])
	}

	// 1000 input + 7000 output + 3000 cache reads at a tenth: 8300, 83 %.
	usage(7000, 3000)
	last(8300)
	// A task without a budget is reported too, for phei's circuit breakers:
	// its sessions' compactions summed, the most often failed command of any.
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		mu.Lock()
		n := len(signs)
		mu.Unlock()
		if n > 0 {
			break
		}
	}
	mu.Lock()
	if len(signs) != 1 || signs[0].Used != 50000 || signs[0].Compactions != 3 || signs[0].Failing == nil ||
		*signs[0].Failing != (failing{Command: "go test ./...", Count: 3}) {
		t.Fatalf("breaker signs %+v", signs)
	}
	mu.Unlock()
	if queued() != 0 {
		t.Fatal("interrupted at 83 %")
	}
	usage(7000, 3000) // nothing new: phei is not asked again
	time.Sleep(200 * time.Millisecond)
	mu.Lock()
	if len(reported) != 1 {
		t.Fatalf("phei heard %v", reported)
	}
	mu.Unlock()

	h.b.taskInfo.mu.Lock()
	h.b.taskInfo.tasks = nil
	h.b.taskInfo.mu.Unlock()
	seen := fakeRelay(t, h, "claude-1", func(map[string]any) map[string]any { return map[string]any{"ok": true} })
	usage(9000, 0) // 10000: the budget
	last(10000)
	select {
	case d := <-seen:
		if d["kind"] != "interrupt" || d["pane"] != "%7" || d["proc"] != "42:999" {
			t.Fatalf("delivery %v", d)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the session was not interrupted at 100 %")
	}
}
