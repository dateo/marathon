package main

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// TestConversation: the agents' messages come from phei's inbox oldest
// first, with the receiving agent named from phei's sessions (closed ones
// too); a message to a run only is left out; open sessions are offered as
// recipients; the user's message goes to phei as a prompt.
func TestConversation(t *testing.T) {
	h := newHarness(t)
	t0 := time.Date(2026, 12, 2, 10, 0, 0, 0, time.UTC)
	var sent []map[string]string
	fake := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer phei-tok" {
			http.Error(w, `{"error":"unknown token"}`, http.StatusUnauthorized)
			return
		}
		switch r.Method + " " + r.URL.Path {
		case "GET /api/inbox":
			writeJSON(w, http.StatusOK, map[string]any{"questions": []any{}, "runs": []any{}, "messages": []map[string]any{ // newest first, as phei
				{"id": "m3", "kind": "prompt", "text": "go on", "sessionId": "cc-b", "created": t0.Add(3 * time.Minute)},
				{"id": "m2", "kind": "result", "text": "done: branch db", "sessionId": "cc-a", "fromSession": "cc-b", "fromAgent": "claude-2", "taskId": "k1", "created": t0.Add(2 * time.Minute)},
				{"id": "m4", "kind": "status", "sessionId": "", "runId": "r_1", "created": t0.Add(4 * time.Minute)},
				{"id": "m1", "kind": "task", "text": "Add an index", "sessionId": "cc-b", "fromSession": "cc-a", "fromAgent": "claude-3", "taskId": "k1", "created": t0, "delivered": t0.Add(time.Second)},
			}})
		case "GET /api/sessions":
			writeJSON(w, http.StatusOK, []map[string]any{
				{"id": "cc-a", "agent": "claude-3", "closed": true},
				{"id": "cc-b", "agent": "claude-2"},
			})
		case "POST /api/messages":
			var body map[string]string
			raw, _ := io.ReadAll(r.Body)
			_ = json.Unmarshal(raw, &body)
			sent = append(sent, body)
			w.WriteHeader(http.StatusAccepted)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(fake.Close)

	do := func(method, body string) (int, string) {
		req, _ := http.NewRequest(method, h.ui.URL+"/api/phei/conversation", strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer ui")
		req.Header.Set("Content-Type", "application/json")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		raw, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, string(raw)
	}
	if code, _ := do(http.MethodGet, ""); code != http.StatusServiceUnavailable {
		t.Fatalf("phei off: %d", code)
	}
	h.b.phei = newPheiSource(fake.URL, "phei-tok")

	code, raw := do(http.MethodGet, "")
	if code != http.StatusOK {
		t.Fatalf("%d %s", code, raw)
	}
	var out struct {
		Messages []conversationMessage `json:"messages"`
		Sessions []pheiSession         `json:"sessions"`
	}
	if err := json.Unmarshal([]byte(raw), &out); err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, m := range out.Messages {
		ids = append(ids, m.ID)
	}
	if strings.Join(ids, ",") != "m1,m2,m3" {
		t.Fatalf("order or filter: %v", ids)
	}
	m1, m2, m3 := out.Messages[0], out.Messages[1], out.Messages[2]
	if m1.FromAgent != "claude-3" || m1.ToAgent != "claude-2" || m1.Kind != "task" || m1.Delivered == nil {
		t.Fatalf("m1: %+v", m1)
	}
	if m2.FromAgent != "claude-2" || m2.ToAgent != "claude-3" || m2.ToSession != "cc-a" { // to a closed session: still named
		t.Fatalf("m2: %+v", m2)
	}
	if m3.FromSession != "" || m3.FromAgent != "" || m3.ToAgent != "claude-2" { // from the user
		t.Fatalf("m3: %+v", m3)
	}
	if len(out.Sessions) != 1 || out.Sessions[0].ID != "cc-b" {
		t.Fatalf("open sessions: %+v", out.Sessions)
	}

	if code, _ := do(http.MethodPost, `{"session":"cc-b","text":"  "}`); code != http.StatusBadRequest {
		t.Fatalf("empty text: %d", code)
	}
	if code, body := do(http.MethodPost, `{"session":"cc-b","text":"Use branch db, please."}`); code != http.StatusNoContent {
		t.Fatalf("send: %d %s", code, body)
	}
	if len(sent) != 1 || sent[0]["kind"] != "prompt" || sent[0]["session_id"] != "cc-b" || sent[0]["text"] != "Use branch db, please." {
		t.Fatalf("sent to phei: %+v", sent)
	}
	fake.Close()
	if code, _ := do(http.MethodGet, ""); code != http.StatusBadGateway {
		t.Fatalf("phei away: %d", code)
	}
}
