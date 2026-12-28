package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestOpenItems(t *testing.T) {
	cases := map[string][]string{
		"Done.\n\nStill open:\n- choose a database\n- confirm the deploy window": {"choose a database", "confirm the deploy window"},
		"**Still open:**\n1. Pick a name\n2) **Review** the API\n\nThanks":       {"Pick a name", "**Review** the API"},
		"## Noch offen\n* Datenbank wählen\n":                                    {"Datenbank wählen"},
		"Still open: decide on retries":                                          {"decide on retries"},
		"Still open: none":                                                       nil,
		"Still open:\n- None.":                                                   nil,
		"Still open:\n- old point\n\nmore\n\nStill open:\n- Nothing":             nil,
		"Noch offen:\n- keine":                                                   nil,
		"Nothing is still open here.":                                            nil,
		"Still open:\n- old\n\nlater text\n\nOpen questions:\n- newest wins":     {"newest wins"},
	}
	for in, want := range cases {
		if got := OpenItems(in); !reflect.DeepEqual(got, want) {
			t.Errorf("OpenItems(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestComposeReply(t *testing.T) {
	got := ComposeReply([]string{"db", "window"}, []string{"Postgres", ""}, "Go ahead")
	want := "Go ahead\n\nAnswers to the open points:\n1. db\n   Postgres"
	if got != want {
		t.Fatalf("got %q", got)
	}
	if ComposeReply([]string{"db"}, []string{" "}, "") != "" {
		t.Fatal("empty reply expected")
	}
}

type harness struct {
	b        *Broker
	hook, ui *httptest.Server
}

func newHarness(t *testing.T) *harness {
	b := &Broker{cfg: Config{HookSecret: testHookSecret, UIToken: "ui", QuestionWait: 5 * time.Second}, store: NewStore(),
		push: newPusher(apnsConfig{}, "")}
	h := &harness{b: b, hook: httptest.NewServer(legacyHook(b, b.hookMux())), ui: httptest.NewServer(b.uiMux())}
	t.Cleanup(func() { h.hook.Close(); h.ui.Close() })
	return h
}

func (h *harness) post(ctx context.Context, base, path, token string, body any, hdr map[string]string) (*http.Response, map[string]any) {
	raw, _ := json.Marshal(body)
	req, _ := http.NewRequestWithContext(ctx, http.MethodPost, base+path, bytes.NewReader(raw))
	req.Header.Set("Authorization", "Bearer "+token)
	for k, v := range hdr {
		req.Header.Set(k, v)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, nil
	}
	defer resp.Body.Close()
	var out map[string]any
	_ = json.NewDecoder(resp.Body).Decode(&out)
	return resp, out
}

func (h *harness) inbox(t *testing.T) []Item {
	req, _ := http.NewRequest(http.MethodGet, h.ui.URL+"/api/inbox", nil)
	req.Header.Set("Authorization", "Bearer ui")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var out struct{ Items []Item }
	_ = json.NewDecoder(resp.Body).Decode(&out)
	return out.Items
}

func (h *harness) waitItems(t *testing.T, n int) []Item {
	for i := 0; i < 100; i++ {
		if items := h.inbox(t); len(items) == n {
			return items
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("inbox never reached %d items", n)
	return nil
}

func action(id, name string, ctx map[string]any) map[string]any {
	return map[string]any{"version": "1.0", "action": map[string]any{"name": name, "surfaceId": id, "context": ctx}}
}

var hdr = map[string]string{"X-Agent": "claude-1", "X-Tmux-Pane": "%3"}

func TestPermissionAllowDenyAndCancel(t *testing.T) {
	h := newHarness(t)
	perm := map[string]any{"hook_event_name": "PermissionRequest", "session_id": "s1", "cwd": "/w", "tool_name": "Bash",
		"tool_input":             map[string]any{"command": "touch x", "description": "Create x"},
		"permission_suggestions": []any{map[string]any{"type": "addRules", "rules": []any{}}, map[string]any{"type": "setMode", "mode": "acceptEdits"}}}

	if resp, _ := h.post(context.Background(), h.hook.URL, "/hook", "wrong", perm, hdr); resp.StatusCode != 401 {
		t.Fatalf("bad hook token accepted: %d", resp.StatusCode)
	}

	for _, tc := range []struct {
		name     string
		behavior string
	}{{"allow_always", "allow"}, {"deny", "deny"}} {
		done := make(chan map[string]any)
		go func() { _, out := h.post(context.Background(), h.hook.URL, "/hook", "hook", perm, hdr); done <- out }()
		items := h.waitItems(t, 1)
		it := items[0]
		if it.Kind != "permission" || it.Summary != "Create x" || it.Detail != "touch x" || len(it.Suggestions) != 1 || len(it.A2UI) != 1 {
			t.Fatalf("unexpected item %+v", it)
		}
		if resp, _ := h.post(context.Background(), h.ui.URL, "/api/action", "ui", action(it.ID, tc.name, map[string]any{"reason": "no"}), nil); resp.StatusCode != 200 {
			t.Fatalf("action status %d", resp.StatusCode)
		}
		out := <-done
		dec := out["hookSpecificOutput"].(map[string]any)["decision"].(map[string]any)
		if dec["behavior"] != tc.behavior {
			t.Fatalf("%s: decision %v", tc.name, dec)
		}
		if tc.name == "allow_always" && len(dec["updatedPermissions"].([]any)) != 1 {
			t.Fatalf("setMode suggestion must be filtered: %v", dec)
		}
		if tc.name == "deny" && dec["message"] != "no" {
			t.Fatalf("deny message: %v", dec)
		}
		h.waitItems(t, 0)
	}

	// Answered in the terminal: Claude drops the connection, the item vanishes.
	ctx, cancel := context.WithCancel(context.Background())
	go h.post(ctx, h.hook.URL, "/hook", "hook", perm, hdr)
	h.waitItems(t, 1)
	cancel()
	h.waitItems(t, 0)
}

func TestQuestion(t *testing.T) {
	h := newHarness(t)
	q := map[string]any{"hook_event_name": "PreToolUse", "session_id": "s1", "tool_name": "AskUserQuestion",
		"tool_input": map[string]any{"questions": []any{
			map[string]any{"question": "Color?", "options": []any{map[string]any{"label": "Red"}, map[string]any{"label": "Blue", "preview": "█ blue"}}},
			map[string]any{"question": "Sizes?", "multiSelect": true, "options": []any{map[string]any{"label": "S"}, map[string]any{"label": "M"}}},
		}}}
	done := make(chan map[string]any)
	go func() { _, out := h.post(context.Background(), h.hook.URL, "/hook", "hook", q, hdr); done <- out }()
	it := h.waitItems(t, 1)[0]
	if it.Kind != "question" || len(it.Questions) != 2 || it.Deadline == nil {
		t.Fatalf("item %+v", it)
	}
	resp, out := h.post(context.Background(), h.ui.URL, "/api/action", "ui",
		action(it.ID, "answer", map[string]any{"answers": []any{[]any{"Blue"}, []any{"S", "M"}}, "other": []any{"", "XL"}}), nil)
	if resp.StatusCode != 200 {
		t.Fatalf("answer: %d %v", resp.StatusCode, out)
	}
	got := (<-done)["hookSpecificOutput"].(map[string]any)
	answers := got["updatedInput"].(map[string]any)["answers"].(map[string]any)
	if got["permissionDecision"] != "allow" || answers["Color?"] != "Blue" || answers["Sizes?"] != "S, M, XL" {
		t.Fatalf("reply %v", got)
	}
	if _, ok := got["updatedInput"].(map[string]any)["questions"]; !ok {
		t.Fatal("updatedInput must keep the original questions")
	}
	notes, _ := got["updatedInput"].(map[string]any)["annotations"].(map[string]any)
	if len(notes) != 1 || notes["Color?"].(map[string]any)["preview"] != "█ blue" {
		t.Fatalf("annotations: the chosen option's preview only, got %v", notes)
	}
}

func TestIdleReplyRelay(t *testing.T) {
	h := newHarness(t)
	stop := map[string]any{"hook_event_name": "Stop", "session_id": "s9", "cwd": "/w",
		"last_assistant_message": "Did it.\n\nStill open:\n- choose a database\n- confirm the window"}
	h.post(context.Background(), h.hook.URL, "/hook", "hook", stop, hdr)
	h.post(context.Background(), h.hook.URL, "/hook", "hook", stop, hdr) // replaces, not duplicates
	it := h.waitItems(t, 1)[0]
	if it.Kind != "idle" || len(it.OpenItems) != 2 || it.Pane != "%3" {
		t.Fatalf("idle item %+v", it)
	}
	raw, _ := json.Marshal(it.A2UI)
	if !strings.Contains(string(raw), `"open1"`) || !strings.Contains(string(raw), `"Send to the agent"`) {
		t.Fatalf("surface lacks open-point fields: %s", raw)
	}
	if resp, _ := h.post(context.Background(), h.ui.URL, "/api/action", "ui",
		action(it.ID, "reply", map[string]any{"open": []any{"Postgres", ""}, "prompt": "continue"}), nil); resp.StatusCode != 409 {
		t.Fatalf("reply without a relay must be refused, got %d", resp.StatusCode)
	}
	h.b.store.mu.Lock()
	h.b.store.relaySeen["claude-1"] = time.Now()
	h.b.store.mu.Unlock()
	if resp, _ := h.post(context.Background(), h.ui.URL, "/api/action", "ui",
		action(it.ID, "reply", map[string]any{"open": []any{"Postgres", ""}, "prompt": "continue"}), nil); resp.StatusCode != 202 {
		t.Fatalf("reply status %d", resp.StatusCode)
	}
	req, _ := http.NewRequest(http.MethodGet, h.hook.URL+"/relay/next?agent=claude-1", nil)
	req.Header.Set("Authorization", "Bearer hook")
	resp, err := http.DefaultClient.Do(req)
	if err != nil || resp.StatusCode != 200 {
		t.Fatalf("relay next: %v %v", err, resp)
	}
	var d Delivery
	_ = json.NewDecoder(resp.Body).Decode(&d)
	resp.Body.Close()
	if d.Pane != "%3" || d.Text != "continue\n\nAnswers to the open points:\n1. choose a database\n   Postgres" {
		t.Fatalf("delivery %+v", d)
	}
	h.post(context.Background(), h.hook.URL, "/relay/done", "hook", map[string]any{"id": d.ID, "ok": true}, nil)
	h.waitItems(t, 0)

	// A prompt typed in the terminal clears the idle item as well.
	h.post(context.Background(), h.hook.URL, "/hook", "hook", stop, hdr)
	h.waitItems(t, 1)
	h.post(context.Background(), h.hook.URL, "/hook", "hook", map[string]any{"hook_event_name": "UserPromptSubmit", "session_id": "s9"}, hdr)
	h.waitItems(t, 0)
}

func TestReleaseOnPostToolUseAndStop(t *testing.T) {
	h := newHarness(t)
	perm := map[string]any{"hook_event_name": "PermissionRequest", "session_id": "s1", "tool_name": "Bash",
		"tool_input": map[string]any{"command": "touch x"}}
	done := make(chan map[string]any, 2)
	go func() { _, out := h.post(context.Background(), h.hook.URL, "/hook", "hook", perm, hdr); done <- out }()
	h.waitItems(t, 1)
	// A different call must not release it.
	other := map[string]any{"hook_event_name": "PostToolUse", "session_id": "s1", "tool_name": "Bash", "tool_input": map[string]any{"command": "ls"}}
	h.post(context.Background(), h.hook.URL, "/hook", "hook", other, hdr)
	h.waitItems(t, 1)
	same := map[string]any{"hook_event_name": "PostToolUse", "session_id": "s1", "tool_name": "Bash", "tool_input": map[string]any{"command": "touch x"}}
	h.post(context.Background(), h.hook.URL, "/hook", "hook", same, hdr)
	if out := <-done; len(out) != 0 {
		t.Fatalf("released hook must get an empty reply, got %v", out)
	}
	h.waitItems(t, 0)

	// Stop releases whatever is still waiting and leaves one idle item.
	go func() { _, out := h.post(context.Background(), h.hook.URL, "/hook", "hook", perm, hdr); done <- out }()
	h.waitItems(t, 1)
	h.post(context.Background(), h.hook.URL, "/hook", "hook", map[string]any{"hook_event_name": "Stop", "session_id": "s1", "last_assistant_message": "ok"}, hdr)
	<-done
	if items := h.waitItems(t, 1); items[0].Kind != "idle" {
		t.Fatalf("expected only the idle item, got %+v", items)
	}
}

func TestPruneIdleByProcess(t *testing.T) {
	h := newHarness(t)
	h2 := map[string]string{"X-Agent": "claude-1", "X-Tmux-Pane": "%0", "X-Claude-Proc": "42:1000"}
	h.post(context.Background(), h.hook.URL, "/hook", "hook", map[string]any{"hook_event_name": "Stop", "session_id": "s1", "last_assistant_message": "hi"}, h2)
	it := h.waitItems(t, 1)[0]
	if it.Proc != "42:1000" {
		t.Fatalf("proc not recorded: %+v", it)
	}
	poll := func(alive string) {
		req, _ := http.NewRequest(http.MethodGet, h.hook.URL+"/relay/next?agent=claude-1&alive="+alive, nil)
		req.Header.Set("Authorization", "Bearer hook")
		ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
		defer cancel()
		if resp, err := http.DefaultClient.Do(req.WithContext(ctx)); err == nil {
			resp.Body.Close()
		}
	}
	poll("42:1000,7:1") // still alive
	h.waitItems(t, 1)
	poll("42:999") // same pid, different start time: a new process
	h.waitItems(t, 0)
}

func TestWebSignInAndCSRF(t *testing.T) {
	h := newHarness(t)
	ui := h.ui.URL
	post := func(path, origin, ctype string, body string, cookie *http.Cookie) *http.Response {
		req, _ := http.NewRequest(http.MethodPost, ui+path, strings.NewReader(body))
		if ctype != "" {
			req.Header.Set("Content-Type", ctype)
		}
		if origin != "" {
			req.Header.Set("Origin", origin)
		}
		if cookie != nil {
			req.AddCookie(cookie)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		return resp
	}
	if r := post("/api/login", ui, "application/json", `{"token":"nope"}`, nil); r.StatusCode != 401 {
		t.Fatalf("wrong token: %d", r.StatusCode)
	}
	if r := post("/api/login", "https://evil.example", "application/json", `{"token":"ui"}`, nil); r.StatusCode != 403 {
		t.Fatalf("cross-site login: %d", r.StatusCode)
	}
	r := post("/api/login", ui, "application/json", `{"token":"ui"}`, nil)
	if r.StatusCode != 204 || len(r.Cookies()) != 1 || !r.Cookies()[0].HttpOnly || r.Cookies()[0].SameSite != http.SameSiteStrictMode {
		t.Fatalf("login: %d %+v", r.StatusCode, r.Cookies())
	}
	cookie := r.Cookies()[0]

	get := func(path string, c *http.Cookie) *http.Response {
		req, _ := http.NewRequest(http.MethodGet, ui+path, nil)
		if c != nil {
			req.AddCookie(c)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		return resp
	}
	if get("/api/inbox", nil).StatusCode != 401 || get("/api/inbox", cookie).StatusCode != 200 {
		t.Fatal("cookie auth for the inbox")
	}
	forged := *cookie
	forged.Value = strings.Replace(cookie.Value, ".", "0.", 1)
	if get("/api/session", &forged).StatusCode != 401 {
		t.Fatal("tampered cookie accepted")
	}
	// Cookie-authenticated changes must be same-origin JSON.
	act := `{"version":"1.0","action":{"name":"allow","surfaceId":"x"}}`
	if r := post("/api/action", "https://evil.example", "application/json", act, cookie); r.StatusCode != 403 {
		t.Fatalf("cross-site action: %d", r.StatusCode)
	}
	if r := post("/api/action", ui, "text/plain", act, cookie); r.StatusCode != 403 {
		t.Fatalf("non-JSON action: %d", r.StatusCode)
	}
	if r := post("/api/action", ui, "application/json", act, cookie); r.StatusCode != 410 {
		t.Fatalf("same-origin action should reach the handler (410 for unknown item), got %d", r.StatusCode)
	}

	page := get("/", nil)
	if page.StatusCode != 200 || !strings.Contains(page.Header.Get("Content-Security-Policy"), "script-src 'self'") {
		t.Fatalf("index: %d %q", page.StatusCode, page.Header.Get("Content-Security-Policy"))
	}
	assets, _ := fs.Glob(webFiles, "web/assets/*")
	if len(assets) == 0 {
		t.Fatal("no built assets: run make web")
	}
	for _, p := range append([]string{"/vendor/dateo/tokens.css", "/vendor/dateo/fonts/ibm-plex-sans-latin-wght-normal.woff2"},
		strings.TrimPrefix(assets[0], "web")) {
		if r := get(p, nil); r.StatusCode != 200 {
			t.Fatalf("%s: %d", p, r.StatusCode)
		}
	}
}

func TestStripOpenBlock(t *testing.T) {
	in := "Done.\n\n```\nok\n```\n\nStill open:\n- a\n- b\n\nThanks."
	if got := StripOpenBlock(in); got != "Done.\n\n```\nok\n```\n\n\nThanks." && got != "Done.\n\n```\nok\n```\n\nThanks." {
		t.Fatalf("got %q", got)
	}
	if got := StripOpenBlock("No list here."); got != "No list here." {
		t.Fatalf("got %q", got)
	}
}

func TestStartSessionViaRelay(t *testing.T) {
	h := newHarness(t)
	start := action(newSessionSurface, "start_session", map[string]any{"agent": []any{"claude-2"}, "folder": "/w/most", "prompt": "Review MR 12"})
	if resp, _ := h.post(context.Background(), h.ui.URL, "/api/action", "ui", start, nil); resp.StatusCode != 409 {
		t.Fatalf("without a relay: %d", resp.StatusCode)
	}
	h.b.store.mu.Lock()
	h.b.store.relaySeen["claude-2"] = time.Now()
	h.b.store.mu.Unlock()

	// The surface offers the connected agent.
	req, _ := http.NewRequest(http.MethodGet, h.ui.URL+"/api/new-session", nil)
	req.Header.Set("Authorization", "Bearer ui")
	resp, _ := http.DefaultClient.Do(req)
	var surf struct{ Agents []string }
	_ = json.NewDecoder(resp.Body).Decode(&surf)
	resp.Body.Close()
	if len(surf.Agents) != 1 || surf.Agents[0] != "claude-2" {
		t.Fatalf("agents %v", surf.Agents)
	}

	done := make(chan map[string]any)
	go func() { _, out := h.post(context.Background(), h.ui.URL, "/api/action", "ui", start, nil); done <- out }()
	req, _ = http.NewRequest(http.MethodGet, h.hook.URL+"/relay/next?agent=claude-2", nil)
	req.Header.Set("Authorization", "Bearer hook")
	resp, err := http.DefaultClient.Do(req)
	if err != nil || resp.StatusCode != 200 {
		t.Fatalf("relay next: %v %v", err, resp)
	}
	var d Delivery
	_ = json.NewDecoder(resp.Body).Decode(&d)
	resp.Body.Close()
	if d.Kind != "start" || d.Cwd != "/w/most" || d.Text != "Review MR 12" {
		t.Fatalf("delivery %+v", d)
	}
	h.post(context.Background(), h.hook.URL, "/relay/done", "hook", map[string]any{"id": d.ID, "ok": true, "pane": "%5"}, nil)
	if out := <-done; out["pane"] != "%5" || out["ok"] != true {
		t.Fatalf("start result %v", out)
	}
}

func TestActivityMergesInbox(t *testing.T) {
	h := newHarness(t)
	h.post(context.Background(), h.hook.URL, "/relay/activity", "hook", map[string]any{"agent": "claude-1",
		"identity": map[string]any{"email": "a@b.c"},
		"sessions": []any{map[string]any{"sessionId": "s1", "status": "busy", "title": "Fix it", "since": 2},
			map[string]any{"sessionId": "s2", "status": "idle", "since": 1}}}, nil)
	perm := map[string]any{"hook_event_name": "PermissionRequest", "session_id": "s1", "tool_name": "Bash", "tool_input": map[string]any{"command": "x"}}
	go h.post(context.Background(), h.hook.URL, "/hook", "hook", perm, hdr)
	h.waitItems(t, 1)
	req, _ := http.NewRequest(http.MethodGet, h.ui.URL+"/api/activity", nil)
	req.Header.Set("Authorization", "Bearer ui")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var out struct {
		Agents []struct {
			Agent     string
			Connected bool
			Sessions  []SessionActivity
		}
	}
	_ = json.NewDecoder(resp.Body).Decode(&out)
	if len(out.Agents) != 1 || !out.Agents[0].Connected || len(out.Agents[0].Sessions) != 2 {
		t.Fatalf("activity %+v", out)
	}
	s := out.Agents[0].Sessions[0]
	if s.SessionID != "s1" || s.Waiting != "permission" || s.WaitingItem == "" {
		t.Fatalf("waiting not merged: %+v", s)
	}
	// The turn ends: the waiting hook is released, so the test server can close.
	h.post(context.Background(), h.hook.URL, "/hook", "hook", map[string]any{"hook_event_name": "Stop", "session_id": "s1"}, hdr)
}

// Sessions keep their place in the activity: the oldest first, whatever was
// active last (the Agents page, the rail and the switcher list them in this order).
func TestActivityOrdersByAge(t *testing.T) {
	h := newHarness(t)
	h.post(context.Background(), h.hook.URL, "/relay/activity", "hook", map[string]any{"agent": "claude-1",
		"sessions": []any{map[string]any{"sessionId": "new", "started": 300, "since": 999},
			map[string]any{"sessionId": "old", "started": 100, "since": 1},
			map[string]any{"sessionId": "mid-b", "started": 200, "since": 50},
			map[string]any{"sessionId": "mid-a", "started": 200, "since": 40}}}, nil)
	req, _ := http.NewRequest(http.MethodGet, h.ui.URL+"/api/activity", nil)
	req.Header.Set("Authorization", "Bearer ui")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var out struct {
		Agents []struct{ Sessions []SessionActivity }
	}
	_ = json.NewDecoder(resp.Body).Decode(&out)
	var got []string
	for _, s := range out.Agents[0].Sessions {
		got = append(got, s.SessionID)
	}
	if strings.Join(got, " ") != "old mid-a mid-b new" {
		t.Fatalf("order %v", got)
	}
}

// A session a team leader spawned for a task answers to the leader: its
// finished turns and open points stay out of the user's inbox.
func TestStopOfASpawnedSessionStaysOutOfTheInbox(t *testing.T) {
	h := newHarness(t)
	spawned := map[string]string{"X-Agent": "claude-1", "X-Tmux-Pane": "%3", "X-Phei-Task": "k_0123456789abcdef"}
	h.post(context.Background(), h.hook.URL, "/hook", "hook",
		map[string]any{"hook_event_name": "Stop", "session_id": "s6", "last_assistant_message": "Done.\n\nStill open:\n- Merge now? [yes | no]"}, spawned)
	h.post(context.Background(), h.hook.URL, "/hook", "hook",
		map[string]any{"hook_event_name": "Stop", "session_id": "s7", "last_assistant_message": "Done."}, hdr)
	if items := h.waitItems(t, 1); items[0].SessionID != "s7" {
		t.Fatalf("items %+v", items)
	}
}

// A turn that ends with background shells still running is not "done": the item
// says so, and it goes away once the session uses a tool again.
func TestStopWithBackgroundShells(t *testing.T) {
	h := newHarness(t)
	bg := map[string]string{"X-Agent": "claude-1", "X-Tmux-Pane": "%3", "X-Background-Shells": "2"}
	h.post(context.Background(), h.hook.URL, "/hook", "hook",
		map[string]any{"hook_event_name": "Stop", "session_id": "s5", "last_assistant_message": "Tests run in the background."}, bg)
	it := h.waitItems(t, 1)[0]
	if it.Kind != "idle" || it.Background != 2 {
		t.Fatalf("item %+v", it)
	}
	raw, _ := json.Marshal(it.A2UI)
	if !strings.Contains(string(raw), "2 shells are still running in the background") {
		t.Fatalf("surface does not say the session continues: %s", raw)
	}
	// Another session's tool use leaves it alone; this session's removes it.
	h.post(context.Background(), h.hook.URL, "/hook", "hook",
		map[string]any{"hook_event_name": "PostToolUse", "session_id": "other", "tool_name": "Bash", "tool_input": map[string]any{}}, hdr)
	h.waitItems(t, 1)
	h.post(context.Background(), h.hook.URL, "/hook", "hook",
		map[string]any{"hook_event_name": "PostToolUse", "session_id": "s5", "tool_name": "Bash", "tool_input": map[string]any{"command": "make test"}}, hdr)
	h.waitItems(t, 0)

	// Without the header (or with 0) it is an ordinary idle item.
	h.post(context.Background(), h.hook.URL, "/hook", "hook",
		map[string]any{"hook_event_name": "Stop", "session_id": "s6", "last_assistant_message": "Done."}, hdr)
	if it := h.waitItems(t, 1)[0]; it.Background != 0 {
		t.Fatalf("background %d", it.Background)
	}
}

// TestResumeFromNewSession: New session also offers the connected agents'
// earlier sessions (from the host worker's report), newest first; picking one
// resumes it on its own agent, in its own folder.
func TestResumeFromNewSession(t *testing.T) {
	h := newHarness(t)
	h.b.store.mu.Lock()
	h.b.store.relaySeen["claude-2"] = time.Now()
	h.b.store.relaySeen["claude-3"] = time.Now()
	h.b.store.mu.Unlock()
	const old, older = "ed05b45e-cc31-43cc-969b-72055bac7d71", "0a1b2c3d-cc31-43cc-969b-72055bac7d71"
	now := time.Now().Unix()
	report, _ := json.Marshal(map[string]any{"sessions": []map[string]any{
		{"agent": "claude-3", "id": older, "title": "", "firstPrompt": "Fix the login", "cwd": "/w/shop", "lastActivity": now - 86400},
		{"agent": "claude-3", "id": old, "title": "Design spec freeze", "cwd": "/w/plugin", "lastActivity": now - 7200},
		{"agent": "claude-2", "id": "11111111-cc31-43cc-969b-72055bac7d71", "title": "running", "live": map[string]any{"pid": 7}},
		{"agent": "claude-2", "id": "", "title": "no id yet"},
		{"agent": "claude-1", "id": "22222222-cc31-43cc-969b-72055bac7d71", "title": "agent without relay"},
		{"agent": "claude-2", "id": "33333333-cc31-43cc-969b-72055bac7d71", "title": "claude-2's own", "lastActivity": now - 60},
	}})
	h.b.host.mu.Lock()
	h.b.host.sessions = report
	h.b.host.mu.Unlock()

	// Only the sessions of the agent the form starts on (here claude-3).
	req, _ := http.NewRequest(http.MethodGet, h.ui.URL+"/api/new-session?agent=claude-3", nil)
	req.Header.Set("Authorization", "Bearer ui")
	resp, _ := http.DefaultClient.Do(req)
	var surf struct {
		A2UI []struct {
			CreateSurface struct {
				Components []map[string]any `json:"components"`
			} `json:"createSurface"`
		} `json:"a2ui"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&surf)
	resp.Body.Close()
	var picker map[string]any
	for _, c := range surf.A2UI[0].CreateSurface.Components {
		if c["id"] == "resume" {
			picker = c
		}
	}
	opts, _ := picker["options"].([]any)
	var values, labels []string
	for _, o := range opts {
		m := o.(map[string]any)
		values, labels = append(values, m["value"].(string)), append(labels, m["label"].(string))
	}
	if strings.Join(values, ",") != ",claude-3/"+old+",claude-3/"+older ||
		!strings.Contains(labels[1], "Design spec freeze") || !strings.Contains(labels[1], "plugin") ||
		!strings.Contains(labels[2], "Fix the login") {
		t.Fatalf("resume options %v %v", values, labels)
	}

	// Without an agent, the form preselects the first agent and lists its sessions only.
	req, _ = http.NewRequest(http.MethodGet, h.ui.URL+"/api/new-session", nil)
	req.Header.Set("Authorization", "Bearer ui")
	resp, _ = http.DefaultClient.Do(req)
	var first struct {
		A2UI []struct {
			CreateSurface struct {
				Components []map[string]any `json:"components"`
				DataModel  map[string]any   `json:"dataModel"`
			} `json:"createSurface"`
		} `json:"a2ui"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&first)
	resp.Body.Close()
	var firstValues []string
	for _, c := range first.A2UI[0].CreateSurface.Components {
		if c["id"] == "resume" {
			for _, o := range c["options"].([]any) {
				firstValues = append(firstValues, o.(map[string]any)["value"].(string))
			}
		}
	}
	if fmt.Sprint(first.A2UI[0].CreateSurface.DataModel["agent"]) != "[claude-2]" ||
		strings.Join(firstValues, ",") != ",claude-2/33333333-cc31-43cc-969b-72055bac7d71" {
		t.Fatalf("first agent: %v %v", first.A2UI[0].CreateSurface.DataModel["agent"], firstValues)
	}

	start := action(newSessionSurface, "start_session", map[string]any{
		"agent": []any{"claude-2"}, "folder": "/ignored", "prompt": "Go on", "resume": []any{"claude-3/" + old}})
	done := make(chan map[string]any)
	go func() { _, out := h.post(context.Background(), h.ui.URL, "/api/action", "ui", start, nil); done <- out }()
	req, _ = http.NewRequest(http.MethodGet, h.hook.URL+"/relay/next?agent=claude-3", nil)
	req.Header.Set("Authorization", "Bearer hook")
	resp, err := http.DefaultClient.Do(req)
	if err != nil || resp.StatusCode != 200 {
		t.Fatalf("relay next: %v %v", err, resp)
	}
	var d Delivery
	_ = json.NewDecoder(resp.Body).Decode(&d)
	resp.Body.Close()
	if d.Kind != "start" || d.Agent != "claude-3" || d.Session != old || d.Cwd != "" || d.Text != "Go on" {
		t.Fatalf("delivery %+v", d)
	}
	h.post(context.Background(), h.hook.URL, "/relay/done", "hook", map[string]any{"id": d.ID, "ok": true, "pane": "%7"}, nil)
	if out := <-done; out["agent"] != "claude-3" || out["ok"] != true {
		t.Fatalf("start result %v", out)
	}

	bad := action(newSessionSurface, "start_session", map[string]any{"agent": []any{"claude-2"}, "resume": []any{"claude-3/not-a-session"}})
	if resp, _ := h.post(context.Background(), h.ui.URL, "/api/action", "ui", bad, nil); resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("bad resume: %d", resp.StatusCode)
	}
}

// TestNewSessionTeams: New session offers the teams of the chosen agent and
// starts a team session through the relay; a team the agent is not in, or a
// relay that cannot start team sessions, is refused.
func TestNewSessionTeams(t *testing.T) {
	h := newHarness(t)
	const shop, docs = "t_0123456789abcdef", "t_fedcba9876543210"
	fake := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, []map[string]any{
			{"team": map[string]any{"id": shop, "name": "shop", "agents": []string{"claude-2", "claude-3"}}},
			{"team": map[string]any{"id": docs, "name": "docs", "agents": []string{"claude-3"}}},
			{"team": map[string]any{"id": "t_1111111111111111", "name": "adhoc"}}, // formed by agents: not offered
		})
	}))
	t.Cleanup(fake.Close)
	h.b.phei = newPheiSource(fake.URL, "phei-admin")
	relay := func(features ...string) {
		h.post(context.Background(), h.hook.URL, "/relay/activity", "hook", map[string]any{"agent": "claude-2", "sessions": []any{}, "features": features}, map[string]string{"X-Agent": "claude-2"})
	}
	relay("interrupt")
	h.b.store.mu.Lock()
	h.b.store.relaySeen["claude-2"] = time.Now() // its relay polls the broker
	h.b.store.mu.Unlock()

	req, _ := http.NewRequest(http.MethodGet, h.ui.URL+"/api/new-session?agent=claude-2", nil)
	req.Header.Set("Authorization", "Bearer ui")
	resp, _ := http.DefaultClient.Do(req)
	var surf struct {
		A2UI []struct {
			CreateSurface struct {
				Components []map[string]any `json:"components"`
			} `json:"createSurface"`
		} `json:"a2ui"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&surf)
	resp.Body.Close()
	var values []string
	for _, c := range surf.A2UI[0].CreateSurface.Components {
		if c["id"] == "team" {
			for _, o := range c["options"].([]any) {
				values = append(values, o.(map[string]any)["value"].(string))
			}
		}
	}
	if strings.Join(values, ",") != ","+shop {
		t.Fatalf("team options for claude-2: %v", values)
	}
	// From the Teams page the form comes with the team chosen; a team the
	// agent is not in is not chosen.
	chosenTeam := func(team string) any {
		req, _ := http.NewRequest(http.MethodGet, h.ui.URL+"/api/new-session?agent=claude-2&team="+team, nil)
		req.Header.Set("Authorization", "Bearer ui")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		var s struct {
			A2UI []struct {
				CreateSurface struct {
					DataModel map[string]any `json:"dataModel"`
				} `json:"createSurface"`
			} `json:"a2ui"`
		}
		_ = json.NewDecoder(resp.Body).Decode(&s)
		return s.A2UI[0].CreateSurface.DataModel["team"]
	}
	if got := fmt.Sprint(chosenTeam(shop)); got != "["+shop+"]" {
		t.Fatalf("team chosen from the Teams page: %v", got)
	}
	if got := fmt.Sprint(chosenTeam(docs)); got != "[]" {
		t.Fatalf("a team claude-2 is not in was chosen: %v", got)
	}

	start := func(team string) (*http.Response, map[string]any) {
		return h.post(context.Background(), h.ui.URL, "/api/action", "ui",
			action(newSessionSurface, "start_session", map[string]any{"agent": []any{"claude-2"}, "team": []any{team}}), nil)
	}
	if resp, out := start(shop); resp.StatusCode != http.StatusConflict || !strings.Contains(fmt.Sprint(out["error"]), "recreate") {
		t.Fatalf("old relay: %d %v", resp.StatusCode, out)
	}
	// No report from the agent's relay yet (e.g. just after a broker restart):
	// not the advice to recreate it.
	h.b.activity.mu.Lock()
	saved := h.b.activity.agents
	h.b.activity.agents = nil
	h.b.activity.mu.Unlock()
	if resp, out := start(shop); resp.StatusCode != http.StatusConflict || strings.Contains(fmt.Sprint(out["error"]), "recreate") || !strings.Contains(fmt.Sprint(out["error"]), "no report") {
		t.Fatalf("no relay report yet: %d %v", resp.StatusCode, out)
	}
	h.b.activity.mu.Lock()
	h.b.activity.agents = saved
	h.b.activity.mu.Unlock()
	relay("interrupt", "team")
	if resp, _ := start(docs); resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("a team claude-2 is not in: %d", resp.StatusCode)
	}
	done := make(chan map[string]any)
	go func() { _, out := start(shop); done <- out }()
	req, _ = http.NewRequest(http.MethodGet, h.hook.URL+"/relay/next?agent=claude-2", nil)
	req.Header.Set("Authorization", "Bearer hook")
	resp, err := http.DefaultClient.Do(req)
	if err != nil || resp.StatusCode != 200 {
		t.Fatalf("relay next: %v %v", err, resp)
	}
	var d Delivery
	_ = json.NewDecoder(resp.Body).Decode(&d)
	resp.Body.Close()
	if d.Kind != "start" || d.Team != shop {
		t.Fatalf("delivery %+v", d)
	}
	h.post(context.Background(), h.hook.URL, "/relay/done", "hook", map[string]any{"id": d.ID, "ok": true, "pane": "%9"}, nil)
	if out := <-done; out["team"] != shop || out["pane"] != "%9" {
		t.Fatalf("started: %v", out)
	}

	// phei away at Start: say so, not "the team does not include the agent".
	fake.Close()
	if resp, out := start(shop); resp.StatusCode != http.StatusBadGateway || !strings.HasPrefix(fmt.Sprint(out["error"]), "phei:") {
		t.Fatalf("phei away at start: %d %v", resp.StatusCode, out)
	}
}

// TestRestartedSessions: sessions a container restart stopped reach the web
// UI; Resume starts the session again (with its team), × forgets it.
func TestRestartedSessions(t *testing.T) {
	h := newHarness(t)
	const sid = "ed05b45e-cc31-43cc-969b-72055bac7d71"
	h.post(context.Background(), h.hook.URL, "/relay/activity", "hook", map[string]any{"agent": "claude-2", "sessions": []any{},
		"features":  []string{"restarted"},
		"restarted": []map[string]any{{"sessionId": sid, "cwd": "/w/shop", "window": "claude", "team": "t_0123456789abcdef", "title": "Port the API"}}}, nil)
	h.b.store.mu.Lock()
	h.b.store.relaySeen["claude-2"] = time.Now()
	h.b.store.mu.Unlock()

	req, _ := http.NewRequest(http.MethodGet, h.ui.URL+"/api/activity", nil)
	req.Header.Set("Authorization", "Bearer ui")
	resp, _ := http.DefaultClient.Do(req)
	var act struct {
		Agents []struct {
			Agent     string
			Restarted []RestartedSession
		}
	}
	_ = json.NewDecoder(resp.Body).Decode(&act)
	resp.Body.Close()
	if len(act.Agents) != 1 || len(act.Agents[0].Restarted) != 1 || act.Agents[0].Restarted[0].Title != "Port the API" {
		t.Fatalf("activity: %+v", act)
	}

	next := func() Delivery {
		req, _ := http.NewRequest(http.MethodGet, h.hook.URL+"/relay/next?agent=claude-2", nil)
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
	for _, c := range []struct{ path, kind string }{{"/api/restarted/resume", "start"}, {"/api/restarted/dismiss", "dismiss_restarted"}} {
		done := make(chan *http.Response)
		go func() {
			resp, _ := h.post(context.Background(), h.ui.URL, c.path, "ui", map[string]any{"agent": "claude-2", "session": sid}, nil)
			done <- resp
		}()
		d := next()
		if d.Kind != c.kind || d.Session != sid || (c.kind == "start" && d.Team != "t_0123456789abcdef") {
			t.Fatalf("%s: delivery %+v", c.path, d)
		}
		h.post(context.Background(), h.hook.URL, "/relay/done", "hook", map[string]any{"id": d.ID, "ok": true, "pane": "%3"}, nil)
		if resp := <-done; resp == nil || resp.StatusCode != http.StatusOK {
			t.Fatalf("%s: %v", c.path, resp)
		}
	}
	if resp, _ := h.post(context.Background(), h.ui.URL, "/api/restarted/resume", "ui", map[string]any{"agent": "claude-2", "session": "11111111-cc31-43cc-969b-72055bac7d71"}, nil); resp.StatusCode != http.StatusNotFound {
		t.Fatalf("unknown session: %d", resp.StatusCode)
	}
}

// TestNewSessionFormChoices: the tab layout, folder suggestions from the
// agent's sessions and repositories, claude's options, and how a start reads
// the tab it came from.
func TestNewSessionFormChoices(t *testing.T) {
	h := newHarness(t)
	const old = "44444444-cc31-43cc-969b-72055bac7d71"
	now := time.Now().Unix()
	report, _ := json.Marshal(map[string]any{"sessions": []map[string]any{
		{"agent": "claude-2", "id": old, "title": "Old work", "cwd": "/w/shop", "lastActivity": now - 600},
		{"agent": "claude-2", "id": "55555555-cc31-43cc-969b-72055bac7d71", "cwd": "/w/live", "lastActivity": now - 60, "live": map[string]any{"status": "busy"}},
		// a spawned session in its task's worktree: no folder to start in
		{"agent": "claude-2", "id": "66666666-cc31-43cc-969b-72055bac7d71", "cwd": "/w/shop.worktrees/k_0123456789abcdef", "lastActivity": now - 30, "live": map[string]any{"status": "busy"}},
	}})
	h.b.host.mu.Lock()
	h.b.host.sessions = report
	h.b.host.mu.Unlock()
	relay := func(body map[string]any) {
		body["agent"], body["sessions"] = "claude-2", []any{}
		h.post(context.Background(), h.hook.URL, "/relay/activity", "hook", body, map[string]string{"X-Agent": "claude-2"})
	}
	relay(map[string]any{"features": []string{"team"}, "repos": []string{"/w/shop", "/w/docs"}})
	relay(map[string]any{"features": []string{"team"}}) // without repos: the last list stays
	h.b.store.mu.Lock()
	h.b.store.relaySeen["claude-2"] = time.Now()
	h.b.store.mu.Unlock()

	form := func(q string) (comps map[string]map[string]any, data map[string]any) {
		_, out := uiCall(t, h, http.MethodGet, "/api/new-session?agent=claude-2"+q, nil)
		raw, _ := json.Marshal(out["a2ui"])
		var s []struct {
			CreateSurface struct {
				Components []map[string]any `json:"components"`
				DataModel  map[string]any   `json:"dataModel"`
			} `json:"createSurface"`
		}
		_ = json.Unmarshal(raw, &s)
		comps = map[string]map[string]any{}
		for _, c := range s[0].CreateSurface.Components {
			comps[c["id"].(string)] = c
		}
		return comps, s[0].CreateSurface.DataModel
	}
	values := func(c map[string]any) (out []string) {
		for _, o := range c["options"].([]any) {
			out = append(out, o.(map[string]any)["value"].(string))
		}
		return out
	}

	// Old relay: no options, and the form says why.
	c, _ := form("")
	if _, ok := c["model"]; ok || c["options_old"] == nil || c["where"] != nil {
		t.Fatalf("old relay form: model %v, note %v, tabs %v", c["model"], c["options_old"], c["where"])
	}
	// Folders: the recent ones (running session included, spawn worktrees left out), then the repositories, each once.
	if got := strings.Join(values(c["folder_pick"]), ","); got != ",/w/live,/w/shop,/w/docs" {
		t.Fatalf("folders %s", got)
	}
	// Continuing lists finished sessions only, without the agent's name.
	if got := values(c["resume"]); strings.Join(got, ",") != ",claude-2/"+old {
		t.Fatalf("resume %v", got)
	}
	if l := c["resume"]["options"].([]any)[1].(map[string]any)["label"].(string); strings.Contains(l, "claude-2") || !strings.Contains(l, "Old work") {
		t.Fatalf("resume label %q", l)
	}

	relay(map[string]any{"features": []string{"team", "start-options"}})
	h.b.looks = newAgentLooks("")                                  // in memory
	_ = h.b.looks.set("claude-2", agentLook{Name: "Shop builder"}) // its given name
	c, data := form("&layout=tabs")
	if l := c["agent"]["options"].([]any)[0].(map[string]any)["label"]; l != "Shop builder (claude-2)" {
		t.Fatalf("agent label %v", l)
	}
	// One field for more folders: picked, or typed in its search.
	if c["add_dirs"] == nil || c["add_dirs_text"] != nil || c["folder"] != nil || fmt.Sprint(values(c["add_dirs"])) != "[/w/live /w/shop /w/docs]" ||
		fmt.Sprint(c["add_dirs"]["@metadata"]) != "map[extensions:map[marathon:map[allowCustom:true placeholder:Search, or type a path and press Enter]]]" {
		t.Fatalf("more folders: %v %v %v", c["add_dirs"], c["add_dirs_text"], c["folder"])
	}
	if c["where"] == nil || c["model"] == nil || c["options_old"] != nil || c["buttons"] != nil {
		t.Fatalf("tabs form: %v", c)
	}
	if fmt.Sprint(data["resume"]) != "[claude-2/"+old+"]" {
		t.Fatalf("the newest session is chosen in its tab: %v", data["resume"])
	}

	// Starting: the delivery the relay gets.
	start := func(ctx map[string]any) (int, map[string]any, *Delivery) {
		ctx["agent"] = []any{"claude-2"}
		type res struct {
			code int
			out  map[string]any
		}
		done := make(chan res, 1)
		go func() {
			resp, out := h.post(context.Background(), h.ui.URL, "/api/action", "ui", action(newSessionSurface, "new_session.start", ctx), nil)
			done <- res{resp.StatusCode, out}
		}()
		got := make(chan *Delivery, 1)
		poll, stop := context.WithCancel(context.Background())
		defer stop() // a refused start leaves no delivery to wait for
		go func() {
			req, _ := http.NewRequestWithContext(poll, http.MethodGet, h.hook.URL+"/relay/next?agent=claude-2", nil)
			req.Header.Set("Authorization", "Bearer hook")
			resp, err := http.DefaultClient.Do(req)
			if err != nil || resp.StatusCode != 200 {
				got <- nil
				return
			}
			var d Delivery
			_ = json.NewDecoder(resp.Body).Decode(&d)
			resp.Body.Close()
			h.post(context.Background(), h.hook.URL, "/relay/done", "hook", map[string]any{"id": d.ID, "ok": true, "pane": "%3"}, nil)
			got <- &d
		}()
		r := <-done
		if r.code != http.StatusOK {
			return r.code, r.out, nil
		}
		return r.code, r.out, <-got
	}
	// The "New session" tab: the picked folder, claude's options; a session
	// chosen in the other tab is ignored.
	code, out, d := start(map[string]any{"mode": "new", "folder": "", "folderPick": []any{"/w/docs"}, "resume": []any{"claude-2/" + old},
		"prompt": "Go", "model": []any{"opus"}, "permissionMode": []any{"plan"}, "effort": []any{""}})
	if code != 200 || d == nil || d.Session != "" || d.Cwd != "/w/docs" || d.Options == nil || fmt.Sprint(*d.Options) != fmt.Sprint(StartOptions{Model: "opus", PermissionMode: "plan"}) {
		t.Fatalf("new tab: %d %v %+v", code, out, d)
	}
	// More folders: picked and typed, each once; only absolute ones.
	code, out, d = start(map[string]any{"mode": "new", "addDirs": []any{"/w/shop", "/w/docs"}, "addDirsText": " /w/docs \n\n/w/extra one\n"})
	if code != 200 || d.Options == nil || strings.Join(d.Options.AddDirs, "|") != "/w/shop|/w/docs|/w/extra one" || d.Options.Model != "" {
		t.Fatalf("more folders: %d %v %+v", code, out, d)
	}
	for _, bad := range []string{"relative/dir", "/w/../etc", "/w/a\tb"} {
		if code, out, _ = start(map[string]any{"addDirsText": bad}); code != http.StatusBadRequest {
			t.Fatalf("folder %q accepted: %d %v", bad, code, out)
		}
	}
	// A folder typed wins over the one picked; all defaults send no options.
	if code, out, d = start(map[string]any{"mode": "new", "folder": " /w/typed ", "folderPick": []any{"/w/docs"}, "model": []any{""}}); code != 200 || d.Cwd != "/w/typed" || d.Options != nil {
		t.Fatalf("typed folder: %d %v %+v", code, out, d)
	}
	// The "Continue earlier" tab.
	if code, out, d = start(map[string]any{"mode": "resume", "folderPick": []any{"/w/docs"}, "resume": []any{"claude-2/" + old}}); code != 200 || d.Session != old || d.Cwd != "" {
		t.Fatalf("resume tab: %d %v %+v", code, out, d)
	}
	if code, out, _ = start(map[string]any{"mode": "resume", "resume": []any{""}}); code != http.StatusBadRequest {
		t.Fatalf("resume without a session: %d %v", code, out)
	}
	for _, bad := range []map[string]any{{"model": []any{"gpt-9"}}, {"permissionMode": []any{"bypassPermissions"}}, {"effort": []any{"huge"}}, {"mode": "other"}} {
		if code, out, _ = start(bad); code != http.StatusBadRequest {
			t.Fatalf("%v accepted: %d %v", bad, code, out)
		}
	}
	// A relay without start-options is not sent options it would drop.
	relay(map[string]any{"features": []string{"team"}})
	if code, out, _ = start(map[string]any{"model": []any{"sonnet"}}); code != http.StatusConflict || !strings.Contains(fmt.Sprint(out["error"]), "recreate") {
		t.Fatalf("old relay with options: %d %v", code, out)
	}
}

// An API error ends the turn with StopFailure instead of Stop: the session
// waits for a prompt all the same, and the inbox says why it stopped.
func TestStopFailureEndsTheTurn(t *testing.T) {
	h := newHarness(t)
	perm := map[string]any{"hook_event_name": "PermissionRequest", "session_id": "s1", "tool_name": "Bash",
		"tool_input": map[string]any{"command": "touch x"}}
	done := make(chan map[string]any, 1)
	go func() { _, out := h.post(context.Background(), h.hook.URL, "/hook", "hook", perm, hdr); done <- out }()
	h.waitItems(t, 1)
	h.post(context.Background(), h.hook.URL, "/hook", "hook", map[string]any{"hook_event_name": "StopFailure", "session_id": "s1",
		"error": "server_error", "error_details": "Connection lost mid-response", "last_assistant_message": "Half a reply"}, hdr)
	<-done
	items := h.waitItems(t, 1)
	it := items[0]
	if it.Kind != "idle" || it.Message != "Half a reply" || it.Summary != "Turn stopped, API server error: Connection lost mid-response" {
		t.Fatalf("expected an idle item naming the error, got %+v", it)
	}
	if !strings.Contains(fmt.Sprint(Surface(&it)), "stopped: API server error: Connection lost mid-response") {
		t.Fatalf("surface does not name the error: %v", Surface(&it))
	}
}

// The token sign-in cookie is Secure behind a TLS proxy too (an https
// BROKER_PUBLIC_URL), as the OIDC cookies are; plain http without one keeps it usable.
func TestLoginCookieSecureBehindTLSProxy(t *testing.T) {
	login := func() *http.Cookie {
		h := newHarness(t)
		req, _ := http.NewRequest(http.MethodPost, h.ui.URL+"/api/login", strings.NewReader(`{"token":"ui"}`))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Origin", h.ui.URL)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != 204 || len(resp.Cookies()) != 1 {
			t.Fatalf("login: %d %+v", resp.StatusCode, resp.Cookies())
		}
		return resp.Cookies()[0]
	}
	t.Setenv("BROKER_PUBLIC_URL", "")
	if login().Secure {
		t.Fatal("Secure over plain http without a TLS proxy")
	}
	t.Setenv("BROKER_PUBLIC_URL", "https://inbox.example.org")
	if !login().Secure {
		t.Fatal("not Secure behind a TLS proxy")
	}
}

// TestFolderChoices: the folders a new session of an agent could start in,
// for the board's task form; a bad agent name is refused.
func TestFolderChoices(t *testing.T) {
	h := newHarness(t)
	h.post(context.Background(), h.hook.URL, "/relay/activity", "hook",
		map[string]any{"agent": "claude-2", "sessions": []any{}, "repos": []string{"/w/shop", "/w/docs"}}, map[string]string{"X-Agent": "claude-2"})
	get := func(agent string) (int, []map[string]any) {
		req, _ := http.NewRequest(http.MethodGet, h.ui.URL+"/api/new-session/folders?agent="+agent, nil)
		req.Header.Set("Authorization", "Bearer ui")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		var out []map[string]any
		_ = json.NewDecoder(resp.Body).Decode(&out)
		return resp.StatusCode, out
	}
	code, got := get("claude-2")
	if code != http.StatusOK || len(got) != 2 || got[0]["path"] != "/w/shop" || got[1]["path"] != "/w/docs" || got[0]["recent"] != false {
		t.Fatalf("folders: %d %v", code, got)
	}
	if code, got := get("claude-99"); code != http.StatusOK || len(got) != 0 {
		t.Fatalf("agent without folders: %d %v", code, got)
	}
	if code, _ := get("..%2Fx"); code != http.StatusBadRequest {
		t.Fatalf("bad agent: %d", code)
	}
}
