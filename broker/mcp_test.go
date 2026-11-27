package main

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type headerRT struct {
	hdr  map[string]string
	base http.RoundTripper
}

func (h headerRT) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	for k, v := range h.hdr {
		r.Header.Set(k, v)
	}
	return h.base.RoundTrip(r)
}

// mcpClient connects to the broker's /mcp as an agent would (bootstrap.mjs).
func mcpClient(t *testing.T, h *harness, token, agent string) *mcp.ClientSession {
	t.Helper()
	hc := &http.Client{Transport: headerRT{map[string]string{"Authorization": "Bearer " + token, "X-Agent": agent}, http.DefaultTransport}}
	c := mcp.NewClient(&mcp.Implementation{Name: "test-agent", Version: "1"}, nil)
	cs, err := c.Connect(context.Background(), &mcp.StreamableClientTransport{Endpoint: h.hook.URL + "/mcp", HTTPClient: hc, MaxRetries: -1}, nil)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	t.Cleanup(func() { cs.Close() })
	return cs
}

func call(t *testing.T, cs *mcp.ClientSession, name string, args map[string]any) (map[string]any, bool) {
	t.Helper()
	res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{Name: name, Arguments: args})
	if err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	out := map[string]any{}
	if res.StructuredContent != nil {
		raw, _ := json.Marshal(res.StructuredContent)
		_ = json.Unmarshal(raw, &out)
	}
	if res.IsError && len(res.Content) > 0 {
		if tc, ok := res.Content[0].(*mcp.TextContent); ok {
			out["error"] = tc.Text
		}
	}
	return out, res.IsError
}

func TestMCPAskAndAnswer(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()

	// The gateway token is required, the UI token is not enough.
	bad := mcp.NewClient(&mcp.Implementation{Name: "x"}, nil)
	hc := &http.Client{Transport: headerRT{map[string]string{"Authorization": "Bearer ui", "X-Agent": "claude-1"}, http.DefaultTransport}}
	if _, err := bad.Connect(ctx, &mcp.StreamableClientTransport{Endpoint: h.hook.URL + "/mcp", HTTPClient: hc, MaxRetries: -1}, nil); err == nil {
		t.Fatal("connected with the UI token")
	}

	cs := mcpClient(t, h, "hook", "claude-1")
	tools, err := cs.ListTools(ctx, nil)
	if err != nil || len(tools.Tools) != 6 {
		t.Fatalf("tools: %v %d", err, len(tools.Tools))
	}

	// confirm: pending at once, answered from the inbox, then collected.
	out, isErr := call(t, cs, "ask_user", map[string]any{"prompt": "Deploy to staging now?", "kind": "confirm", "wait_seconds": 0})
	if isErr || out["status"] != "pending" {
		t.Fatalf("ask: %v", out)
	}
	qid := out["question_id"].(string)
	items := h.waitItems(t, 1)
	if items[0].Kind != "ask" || items[0].AskKind != "confirm" || items[0].Agent != "claude-1" {
		t.Fatalf("inbox item %+v", items[0])
	}
	raw, _ := json.Marshal(items[0].A2UI)
	if !strings.Contains(string(raw), `"value":true`) {
		t.Fatalf("confirm surface has no Yes: %s", raw)
	}
	// Another agent cannot await it.
	other := mcpClient(t, h, "hook", "claude-2")
	if _, isErr := call(t, other, "await_answer", map[string]any{"question_id": qid, "wait_seconds": 0}); !isErr {
		t.Fatal("claude-2 awaited claude-1's question")
	}
	if resp, _ := h.post(ctx, h.ui.URL, "/api/action", "ui", action(qid, "answer", map[string]any{"value": true}), nil); resp.StatusCode != http.StatusOK {
		t.Fatalf("answer: %d", resp.StatusCode)
	}
	h.waitItems(t, 0)
	out, _ = call(t, cs, "await_answer", map[string]any{"question_id": qid, "wait_seconds": 0})
	if out["status"] != "answered" || out["answer"] != true || out["via"] != "stackctl" {
		t.Fatalf("await: %v", out)
	}

	// choice: a wrong option is refused; ask_user returns the answer if it comes within wait_seconds.
	done := make(chan map[string]any)
	go func() {
		o, _ := call(t, cs, "ask_user", map[string]any{"prompt": "Which database?", "kind": "choice", "wait_seconds": 10,
			"options": []map[string]any{{"id": "pg", "label": "PostgreSQL"}, {"label": "SQLite"}}})
		done <- o
	}()
	q := h.waitItems(t, 1)[0]
	if resp, _ := h.post(ctx, h.ui.URL, "/api/action", "ui", action(q.ID, "answer", map[string]any{"value": []any{"mysql"}}), nil); resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("wrong option accepted: %d", resp.StatusCode)
	}
	h.post(ctx, h.ui.URL, "/api/action", "ui", action(q.ID, "answer", map[string]any{"value": []any{"SQLite"}}), nil)
	if o := <-done; o["status"] != "answered" || o["answer"] != "SQLite" {
		t.Fatalf("choice: %v", o)
	}

	// form: text from the fields becomes typed values; required fields are enforced.
	out, _ = call(t, cs, "ask_user", map[string]any{"prompt": "Release details", "kind": "form", "wait_seconds": 0,
		"schema": map[string]any{"type": "object", "required": []string{"version"}, "properties": map[string]any{
			"version":  map[string]any{"type": "string", "title": "Version"},
			"replicas": map[string]any{"type": "integer"},
			"canary":   map[string]any{"type": "boolean"}}}})
	fid := out["question_id"].(string)
	h.waitItems(t, 1)
	if resp, _ := h.post(ctx, h.ui.URL, "/api/action", "ui", action(fid, "answer", map[string]any{"value": map[string]any{"replicas": "3"}}), nil); resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("missing required field accepted: %d", resp.StatusCode)
	}
	h.post(ctx, h.ui.URL, "/api/action", "ui", action(fid, "answer", map[string]any{"value": map[string]any{"version": " 4.2 ", "replicas": "3", "canary": []any{"true"}}}), nil)
	out, _ = call(t, cs, "await_answer", map[string]any{"question_id": fid, "wait_seconds": 0})
	ans, _ := out["answer"].(map[string]any)
	if ans["version"] != "4.2" || ans["replicas"] != float64(3) || ans["canary"] != true {
		t.Fatalf("form answer %v", out)
	}

	// Timeout with a default answers with the default; cancel withdraws.
	out, _ = call(t, cs, "ask_user", map[string]any{"prompt": "Proceed?", "kind": "confirm", "default": false, "timeout_seconds": 1, "wait_seconds": 3})
	if out["status"] != "answered" || out["answer"] != false || out["defaulted"] != true {
		t.Fatalf("default: %v", out)
	}
	out, _ = call(t, cs, "ask_user", map[string]any{"prompt": "Name?", "wait_seconds": 0})
	out, _ = call(t, cs, "cancel_question", map[string]any{"question_id": out["question_id"]})
	if out["status"] != "cancelled" {
		t.Fatalf("cancel: %v", out)
	}
	h.waitItems(t, 0)
	if _, isErr := call(t, cs, "ask_user", map[string]any{"prompt": "x", "kind": "choice", "options": []map[string]any{{"label": "only"}}}); !isErr {
		t.Fatal("a choice with one option was accepted")
	}
}

func TestMCPRuns(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	cs := mcpClient(t, h, "hook", "claude-1")
	out, _ := call(t, cs, "notify_start", map[string]any{"title": "Migrate the asset tables"})
	rid := out["run_id"].(string)
	call(t, cs, "notify_progress", map[string]any{"run_id": rid, "message": "3 of 7 tables", "step": "3/7", "percent": 43})
	h.post(ctx, h.hook.URL, "/relay/activity", "hook", map[string]any{"agent": "claude-1", "sessions": []any{}}, nil)

	var act struct {
		Agents []struct {
			Agent string
			Runs  []Run
		}
	}
	getJSON(t, h.ui.URL+"/api/activity", "ui", &act)
	if len(act.Agents) != 1 || len(act.Agents[0].Runs) != 1 || act.Agents[0].Runs[0].Step != "3/7" || act.Agents[0].Runs[0].Status != "active" {
		t.Fatalf("runs %+v", act)
	}
	if _, isErr := call(t, cs, "notify_end", map[string]any{"run_id": rid, "status": "done"}); !isErr {
		t.Fatal("bad status accepted")
	}
	out, _ = call(t, cs, "notify_end", map[string]any{"run_id": rid, "status": "success", "summary": "All 7 tables migrated."})
	if out["status"] != "success" || out["percent"] != float64(100) {
		t.Fatalf("end %v", out)
	}
	// Runs belong to their agent.
	other := mcpClient(t, h, "hook", "claude-2")
	if _, isErr := call(t, other, "notify_progress", map[string]any{"run_id": rid, "message": "x"}); !isErr {
		t.Fatal("claude-2 updated claude-1's run")
	}
	// A run whose MCP session ends is abandoned.
	out, _ = call(t, cs, "notify_start", map[string]any{"title": "Long job"})
	cs.Close()
	for i := 0; i < 50; i++ {
		for _, r := range h.b.RunsOf("claude-1") {
			if r.Title == "Long job" && r.Status == "abandoned" {
				return
			}
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("run not abandoned: %+v", h.b.RunsOf("claude-1"))
}
