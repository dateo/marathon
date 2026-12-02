package main

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
)

// fakeRelay answers one delivery for agent with fn and reports it done.
func fakeRelay(t *testing.T, h *harness, agent string, fn func(d map[string]any) map[string]any) <-chan map[string]any {
	got := make(chan map[string]any, 1)
	go func() {
		for i := 0; i < 50; i++ {
			req, _ := http.NewRequest(http.MethodGet, h.hook.URL+"/relay/next?agent="+agent+"&alive=", nil)
			req.Header.Set("Authorization", "Bearer hook")
			resp, err := http.DefaultClient.Do(req)
			if err != nil {
				return
			}
			var d map[string]any
			_ = json.NewDecoder(resp.Body).Decode(&d)
			resp.Body.Close()
			if d == nil || d["id"] == nil {
				continue
			}
			res := fn(d)
			res["id"] = d["id"]
			h.post(context.Background(), h.hook.URL, "/relay/done", "hook", res, nil)
			got <- d
			return
		}
	}()
	return got
}

func TestChat(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	sid := "0b9c1f6e-1111-4222-8333-444455556666"
	get := func(path string) (int, string) {
		req, _ := http.NewRequest(http.MethodGet, h.ui.URL+path, nil)
		req.Header.Set("Authorization", "Bearer ui")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, string(b)
	}

	// No relay: a clear 409.
	if code, _ := get("/api/chat?agent=claude-1&session=" + sid); code != http.StatusConflict {
		t.Fatalf("without relay: %d", code)
	}
	h.b.store.mu.Lock()
	h.b.store.relaySeen["claude-1"] = time.Now()
	h.b.store.mu.Unlock()

	// The relay reads the transcript from the cursor on.
	seen := fakeRelay(t, h, "claude-1", func(d map[string]any) map[string]any {
		return map[string]any{"ok": true, "data": map[string]any{"session": d["session"], "cursor": 900,
			"entries": []map[string]any{{"id": "u1", "kind": "user", "text": "Fix the login"}}}}
	})
	code, body := get("/api/chat?agent=claude-1&session=" + sid + "&cursor=120")
	if code != 200 || !strings.Contains(body, "Fix the login") {
		t.Fatalf("chat: %d %s", code, body)
	}
	if d := <-seen; d["kind"] != "transcript" || d["session"] != sid || d["cursor"] != float64(120) {
		t.Fatalf("delivery %v", d)
	}
	if code, _ := get("/api/chat?agent=claude-1&session=../x"); code != http.StatusBadRequest {
		t.Fatalf("bad session id: %d", code)
	}

	// A running session in tmux: the message is pasted into its pane, for its process only.
	// An idle session without an inbox item has its finished turn looked up first (restore.go).
	lookup := fakeRelay(t, h, "claude-1", func(map[string]any) map[string]any { return map[string]any{"ok": true} })
	h.post(ctx, h.hook.URL, "/relay/activity", "hook", map[string]any{"agent": "claude-1", "sessions": []map[string]any{
		{"sessionId": sid, "pid": 42, "pane": "%7", "proc": "42:999", "status": "idle"}}}, nil)
	if d := <-lookup; d["kind"] != "transcript" {
		t.Fatalf("lookup %v", d)
	}
	seen = fakeRelay(t, h, "claude-1", func(map[string]any) map[string]any { return map[string]any{"ok": true} })
	resp, out := h.post(ctx, h.ui.URL, "/api/chat/send", "ui", map[string]any{"agent": "claude-1", "session": sid, "text": "  go on  "}, nil)
	if resp.StatusCode != 200 || out["how"] != "sent" {
		t.Fatalf("send: %d %v", resp.StatusCode, out)
	}
	if d := <-seen; d["kind"] != "reply" || d["pane"] != "%7" || d["proc"] != "42:999" || d["text"] != "go on" {
		t.Fatalf("reply delivery %v", d)
	}

	// An ended session is resumed with the message.
	other := "0b9c1f6e-1111-4222-8333-444455557777"
	seen = fakeRelay(t, h, "claude-1", func(map[string]any) map[string]any { return map[string]any{"ok": true, "pane": "%9"} })
	resp, out = h.post(ctx, h.ui.URL, "/api/chat/send", "ui", map[string]any{"agent": "claude-1", "session": other, "text": "continue"}, nil)
	if resp.StatusCode != 200 || out["how"] != "resumed" {
		t.Fatalf("resume: %d %v", resp.StatusCode, out)
	}
	if d := <-seen; d["kind"] != "start" || d["session"] != other || d["text"] != "continue" {
		t.Fatalf("start delivery %v", d)
	}
	if resp, _ := h.post(ctx, h.ui.URL, "/api/chat/send", "ui", map[string]any{"agent": "claude-1", "session": sid, "text": " "}, nil); resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("empty message: %d", resp.StatusCode)
	}
}

// A permission request for AskUserQuestion is the question again: one item with
// options (no raw tool input), answered as a PermissionRequest decision.
func TestQuestionViaPermissionRequest(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	in := map[string]any{"questions": []map[string]any{{"question": "Which cluster?", "options": []map[string]any{{"label": "edge"}, {"label": "core"}}}}}
	done := make(chan map[string]any, 1)
	go func() {
		_, out := h.post(ctx, h.hook.URL, "/hook", "hook", map[string]any{"hook_event_name": "PermissionRequest", "session_id": "s1",
			"tool_name": "AskUserQuestion", "tool_input": in}, hdr)
		done <- out
	}()
	it := h.waitItems(t, 1)[0]
	if it.Kind != "question" || len(it.Questions) != 1 || it.Hook != "PermissionRequest" {
		t.Fatalf("item %+v", it)
	}
	h.post(ctx, h.ui.URL, "/api/action", "ui", action(it.ID, "question.answer", map[string]any{"answers": []any{[]any{"edge"}}, "other": []any{""}}), nil)
	out := <-done
	hso, _ := out["hookSpecificOutput"].(map[string]any)
	dec, _ := hso["decision"].(map[string]any)
	upd, _ := dec["updatedInput"].(map[string]any)
	ans, _ := upd["answers"].(map[string]any)
	if hso["hookEventName"] != "PermissionRequest" || dec["behavior"] != "allow" || ans["Which cluster?"] != "edge" {
		t.Fatalf("decision %v", out)
	}
}

func TestDescribeToolHasNoJSON(t *testing.T) {
	cases := map[string]map[string]any{
		"ExitPlanMode":                   {"plan": "## Plan\n- migrate\n- test"},
		"mcp__gitlab__get_merge_request": {"project": "shop/api", "mr": 412.0, "opts": map[string]any{"diff": true}},
		"Task":                           {"description": "Review the API", "prompt": "Look at handlers", "subagent_type": "Explore"},
		"SomethingNew":                   {"a": "b"},
	}
	for tool, in := range cases {
		sum, detail, format := describeTool(tool, in)
		if strings.HasPrefix(strings.TrimSpace(detail), "{") || format != "text" || sum == "" {
			t.Errorf("%s: %q %q %q", tool, sum, detail, format)
		}
	}
	if s, _, _ := describeTool("mcp__gitlab__get_merge_request", nil); s != "Use get merge request (gitlab)" {
		t.Errorf("mcp title %q", s)
	}
	if _, d, _ := describeTool("ExitPlanMode", cases["ExitPlanMode"]); !strings.Contains(d, "## Plan") {
		t.Error("the plan is not shown as text")
	}
}

// Stop sends Esc to a working session's pane, but only through a relay that
// announced it can (an older one would press Enter instead).
func TestChatInterrupt(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	sid := "0b9c1f6e-1111-4222-8333-444455556666"
	report := func(features ...string) {
		h.post(ctx, h.hook.URL, "/relay/activity", "hook", map[string]any{"agent": "claude-1", "features": features,
			"sessions": []map[string]any{{"sessionId": sid, "pid": 42, "pane": "%7", "proc": "42:999", "status": "busy"}}}, nil)
	}
	h.b.store.mu.Lock()
	h.b.store.relaySeen["claude-1"] = time.Now()
	h.b.store.mu.Unlock()
	report()
	if resp, _ := h.post(ctx, h.ui.URL, "/api/chat/interrupt", "ui", map[string]any{"agent": "claude-1", "session": sid}, nil); resp.StatusCode != http.StatusConflict {
		t.Fatalf("old relay: %d", resp.StatusCode)
	}
	report("interrupt")
	seen := fakeRelay(t, h, "claude-1", func(map[string]any) map[string]any { return map[string]any{"ok": true} })
	if resp, out := h.post(ctx, h.ui.URL, "/api/chat/interrupt", "ui", map[string]any{"agent": "claude-1", "session": sid}, nil); resp.StatusCode != 200 {
		t.Fatalf("interrupt: %d %v", resp.StatusCode, out)
	}
	if d := <-seen; d["kind"] != "interrupt" || d["pane"] != "%7" || d["proc"] != "42:999" {
		t.Fatalf("delivery %v", d)
	}
	if resp, _ := h.post(ctx, h.ui.URL, "/api/chat/interrupt", "ui", map[string]any{"agent": "claude-1", "session": "0b9c1f6e-1111-4222-8333-000000000000"}, nil); resp.StatusCode != http.StatusConflict {
		t.Fatalf("not running: %d", resp.StatusCode)
	}
}

func TestSessionRename(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	sid := "0b9c1f6e-1111-4222-8333-444455556666"
	report := func(features ...string) {
		h.post(ctx, h.hook.URL, "/relay/activity", "hook", map[string]any{"agent": "claude-1", "features": features,
			"sessions": []map[string]any{{"sessionId": sid, "pid": 42, "status": "waiting", "waitingFor": "input needed", "step": "Running tests"}}}, nil)
	}
	h.b.store.mu.Lock()
	h.b.store.relaySeen["claude-1"] = time.Now()
	h.b.store.mu.Unlock()
	rename := map[string]any{"agent": "claude-1", "session": sid, "name": "Fix login"}
	if resp, _ := h.post(ctx, h.ui.URL, "/api/session/rename", "ui", rename, nil); resp.StatusCode != http.StatusConflict {
		t.Fatalf("no relay report: %d", resp.StatusCode)
	}
	report()
	if resp, _ := h.post(ctx, h.ui.URL, "/api/session/rename", "ui", rename, nil); resp.StatusCode != http.StatusConflict {
		t.Fatalf("old relay: %d", resp.StatusCode)
	}
	if resp, _ := h.post(ctx, h.ui.URL, "/api/session/rename", "ui", map[string]any{"agent": "claude-1", "session": "nope"}, nil); resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("bad session: %d", resp.StatusCode)
	}
	report("rename")
	seen := fakeRelay(t, h, "claude-1", func(map[string]any) map[string]any { return map[string]any{"ok": true} })
	if resp, out := h.post(ctx, h.ui.URL, "/api/session/rename", "ui", rename, nil); resp.StatusCode != 200 {
		t.Fatalf("rename: %d %v", resp.StatusCode, out)
	}
	if d := <-seen; d["kind"] != "rename" || d["session"] != sid || d["text"] != "Fix login" {
		t.Fatalf("delivery %v", d)
	}
	if s, _ := h.b.liveSession("claude-1", sid); s.Status != "waiting" || s.WaitingFor != "input needed" || s.Step != "Running tests" {
		t.Fatalf("activity %+v", s)
	}
}

// TestChatImage: one image of a conversation comes from the relay by its
// reference, with its own type and no way to run as a page; anything but a
// raster image is refused.
func TestChatImage(t *testing.T) {
	h := newHarness(t)
	sid := "0b9c1f6e-1111-4222-8333-444455556666"
	get := func(path string) (*http.Response, string) {
		req, _ := http.NewRequest(http.MethodGet, h.ui.URL+path, nil)
		req.Header.Set("Authorization", "Bearer ui")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		return resp, string(b)
	}
	for _, bad := range []string{"", "&ref=../x", "&ref=1/2/3/4", "&ref=12"} {
		if resp, _ := get("/api/chat/image?agent=claude-1&session=" + sid + bad); resp.StatusCode != http.StatusBadRequest {
			t.Fatalf("%q: %d", bad, resp.StatusCode)
		}
	}
	h.b.store.mu.Lock()
	h.b.store.relaySeen["claude-1"] = time.Now()
	h.b.store.mu.Unlock()

	seen := fakeRelay(t, h, "claude-1", func(map[string]any) map[string]any {
		return map[string]any{"ok": true, "data": map[string]any{"type": "image/png", "data": "iVBORw0KGgo="}}
	})
	resp, body := get("/api/chat/image?agent=claude-1&session=" + sid + "&ref=1234/0/1")
	if resp.StatusCode != 200 || resp.Header.Get("Content-Type") != "image/png" || body != "\x89PNG\r\n\x1a\n" {
		t.Fatalf("image: %d %q %q", resp.StatusCode, resp.Header.Get("Content-Type"), body)
	}
	if !strings.Contains(resp.Header.Get("Content-Security-Policy"), "sandbox") || resp.Header.Get("X-Content-Type-Options") != "nosniff" ||
		!strings.HasPrefix(resp.Header.Get("Cache-Control"), "private") {
		t.Fatalf("headers: %v", resp.Header)
	}
	if d := <-seen; d["kind"] != "image" || d["session"] != sid || d["text"] != "1234/0/1" {
		t.Fatalf("delivery %v", d)
	}

	fakeRelay(t, h, "claude-1", func(map[string]any) map[string]any {
		return map[string]any{"ok": true, "data": map[string]any{"type": "image/svg+xml", "data": "PHN2Zz4="}}
	})
	if resp, _ := get("/api/chat/image?agent=claude-1&session=" + sid + "&ref=1/0"); resp.StatusCode != http.StatusBadGateway {
		t.Fatalf("svg: %d", resp.StatusCode)
	}
	fakeRelay(t, h, "claude-1", func(map[string]any) map[string]any { return map[string]any{"ok": false, "error": "no image there"} })
	if resp, body := get("/api/chat/image?agent=claude-1&session=" + sid + "&ref=1/0"); resp.StatusCode != http.StatusBadGateway || !strings.Contains(body, "No image there") {
		t.Fatalf("relay error: %d %s", resp.StatusCode, body)
	}
}
