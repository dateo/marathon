package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestCheckCommand(t *testing.T) {
	for in, want := range map[string]string{
		"`go test ./internal/store/...` passes":       "go test ./internal/store/...",
		"make test passes":                            "",
		"`npm test` and `npm run build` both succeed": "npm test",
		"": "",
	} {
		if got := checkCommand(in); got != want {
			t.Errorf("%q: %q, want %q", in, got, want)
		}
	}
}

func TestScanChecks(t *testing.T) {
	now := time.Date(2026, 12, 28, 9, 0, 0, 0, time.UTC)
	task := func(id, status, doneWhen, commit string, age time.Duration) pheiDoneTask {
		t := pheiDoneTask{ID: id, Status: status, SpawnAgent: "claude-2", Root: "/repos/shop", FinishedAt: now.Add(-age)}
		t.Spec = &struct {
			DoneWhen string `json:"doneWhen"`
		}{doneWhen}
		if commit != "" {
			t.Report = &struct {
				Commit string `json:"commit"`
			}{commit}
		}
		return t
	}
	checked := task("k_checked", "done", "`true`", "abc1234", time.Hour)
	checked.Check = &struct {
		State string `json:"state"`
	}{"pass"}
	free := pheiDoneTask{ID: "k_text", Status: "done", Instructions: "Fix it.\nDone when: `go vet ./...` is clean", SpawnAgent: "claude-3",
		Root: "/repos/shop", Updated: now.Add(-time.Minute), Report: &struct {
			Commit string `json:"commit"`
		}{"def5678"}}
	tasks := []pheiDoneTask{
		task("k_ok", "done", "`go test ./...` passes", "abc1234", time.Hour),
		task("k_open", "assigned", "`go test ./...`", "abc1234", time.Hour),
		task("k_old", "done", "`go test ./...`", "abc1234", 48*time.Hour),
		task("k_words", "done", "the page loads", "abc1234", time.Hour),
		task("k_nocommit", "done", "`go test ./...`", "", time.Hour),
		checked, free,
	}
	c := newCheckStore()
	direct := c.scanChecks(tasks, now)
	if len(c.pending) != 2 || c.pending[0].Task != "k_ok" || c.pending[0].Command != "go test ./..." || c.pending[0].Commit != "abc1234" ||
		c.pending[0].Agent != "claude-2" || c.pending[1].Task != "k_text" || c.pending[1].Command != "go vet ./..." {
		t.Fatalf("queued: %+v", c.pending)
	}
	if len(direct) != 2 || direct["k_words"]["state"] != "not_runnable" || direct["k_nocommit"]["state"] != "error" {
		t.Fatalf("recorded at once: %v", direct)
	}
	if again := c.scanChecks(tasks, now); len(again) != 0 || len(c.pending) != 2 {
		t.Fatalf("a task was taken twice: %v %d", again, len(c.pending))
	}
}

func TestHostCheckRoundTrip(t *testing.T) {
	var mu sync.Mutex
	got := map[string]map[string]any{}
	fake := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/check") {
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			mu.Lock()
			got[strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/api/teams/tasks/"), "/check")] = body
			mu.Unlock()
			writeJSON(w, http.StatusOK, map[string]any{})
		}
	}))
	defer fake.Close()
	b := &Broker{phei: newPheiSource(fake.URL, "phei-admin"), checks: newCheckStore()}
	b.checks.scanChecks([]pheiDoneTask{{ID: "k_1", Status: "done", Instructions: "Done when: `make test`", SpawnAgent: "claude-1",
		Root: "/repos/x", FinishedAt: time.Now(), Report: &struct {
			Commit string `json:"commit"`
		}{"abc1234"}}}, time.Now())

	mux := http.NewServeMux()
	mux.HandleFunc("GET /host/check-next", b.handleHostCheckNext)
	mux.HandleFunc("POST /host/check", b.handleHostCheck)
	do := func(method, path, body string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, httptest.NewRequestWithContext(context.Background(), method, path, strings.NewReader(body)))
		return rec
	}

	rec := do(http.MethodGet, "/host/check-next?wait=0", "")
	var req checkRequest
	if err := json.Unmarshal(rec.Body.Bytes(), &req); err != nil || req.Task != "k_1" || req.Command != "make test" || req.Timeout != 600 {
		t.Fatalf("next: %d %s", rec.Code, rec.Body)
	}
	if rec := do(http.MethodGet, "/host/check-next?wait=0", ""); rec.Code != http.StatusNoContent {
		t.Fatalf("handed out twice: %d", rec.Code)
	}
	if rec := do(http.MethodPost, "/host/check?id="+req.ID, `{"state":"maybe"}`); rec.Code != http.StatusBadRequest {
		t.Fatalf("bad state: %d", rec.Code)
	}
	if rec := do(http.MethodPost, "/host/check?id="+req.ID, `{"state":"fail","exit":2,"tail":"FAIL x"}`); rec.Code != http.StatusNoContent {
		t.Fatalf("result: %d %s", rec.Code, rec.Body)
	}
	mu.Lock()
	res := got["k_1"]
	mu.Unlock()
	if res["state"] != "fail" || res["exit"] != float64(2) || res["command"] != "make test" || res["commit"] != "abc1234" || res["tail"] != "FAIL x" || res["ran"] == nil {
		t.Fatalf("phei got %v", res)
	}
	if rec := do(http.MethodPost, "/host/check?id="+req.ID, `{"state":"pass"}`); rec.Code != http.StatusNotFound {
		t.Fatalf("a result twice: %d", rec.Code)
	}
}
