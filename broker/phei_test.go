package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

// fakePhei is phei's API as far as the broker uses it: the inbox and answers.
type fakePhei struct {
	mu        sync.Mutex
	questions []map[string]any
	answers   []map[string]any // body plus "via" (X-Phei-Client) and "id"
	srv       *httptest.Server
}

func newFakePhei(t *testing.T) *fakePhei {
	f := &fakePhei{}
	mux := http.NewServeMux()
	auth := func(h http.HandlerFunc) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			if r.Header.Get("Authorization") != "Bearer phei-tok" {
				http.Error(w, `{"error":"unknown token"}`, http.StatusUnauthorized)
				return
			}
			h(w, r)
		}
	}
	mux.HandleFunc("GET /api/inbox", auth(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		writeJSON(w, http.StatusOK, map[string]any{"questions": f.questions, "runs": []any{}})
	}))
	mux.HandleFunc("POST /api/questions/{id}/answer", auth(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		raw, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(raw, &body)
		body["via"], body["id"] = r.Header.Get("X-Phei-Client"), r.PathValue("id")
		f.mu.Lock()
		f.answers = append(f.answers, body)
		f.mu.Unlock()
		writeJSON(w, http.StatusOK, map[string]any{"id": r.PathValue("id"), "status": "answered"})
	}))
	mux.HandleFunc("GET /api/drivers", auth(func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, []map[string]any{
			{"name": "inbox", "capabilities": map[string]any{"buttons": true}},
			{"name": "matrix", "capabilities": map[string]any{"threads": true}},
		})
	}))
	mux.HandleFunc("GET /api/me", auth(func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{"id": "dev", "question_mode": "mirror"})
	}))
	f.srv = httptest.NewServer(mux)
	t.Cleanup(f.srv.Close)
	return f
}

func (f *fakePhei) set(qs ...map[string]any) {
	f.mu.Lock()
	f.questions = qs
	f.mu.Unlock()
}

func pheiQ(id, kind, prompt string, extra map[string]any) map[string]any {
	q := map[string]any{"id": id, "sessionId": "cc-1", "agent": "claude-2", "prompt": prompt, "kind": kind,
		"urgency": "normal", "status": "pending", "created": time.Now(), "expires": time.Now().Add(time.Hour)}
	for k, v := range extra {
		q[k] = v
	}
	return q
}

// TestPheiQuestionsInInbox: phei's open questions show in the inbox as ask
// items of the agent that asked; an answer there goes to phei, with who
// answered; a question phei settled elsewhere leaves the inbox.
func TestPheiQuestionsInInbox(t *testing.T) {
	h := newHarness(t)
	f := newFakePhei(t)
	h.b.phei = newPheiSource(f.srv.URL, "phei-tok")
	f.set(
		pheiQ("q_1", "confirm", "Claude Code wants to run `git push` (in shop). Allow it?\nmore", nil),
		pheiQ("q_2", "form", "Where to?\nWho comes?", map[string]any{"schema": map[string]any{
			"type": "object", "required": []string{"q1"}, "properties": map[string]any{
				"q1":   map[string]any{"title": "Where to?", "type": "string", "enum": []string{"Rome", "Oslo"}},
				"q2_1": map[string]any{"title": "Who comes? Ann", "type": "boolean"},
			}}}),
	)
	ctx := context.Background()
	if err := h.b.syncPhei(ctx); err != nil {
		t.Fatal(err)
	}
	items := h.waitItems(t, 2)
	byID := map[string]Item{}
	for _, it := range items {
		byID[it.ID] = it
	}
	confirm, form := byID["phei-q_1"], byID["phei-q_2"]
	if confirm.Kind != "ask" || confirm.Source != "phei" || confirm.Agent != "claude-2" || confirm.AskKind != "confirm" ||
		confirm.Summary != "Claude Code wants to run `git push` (in shop). Allow it?" || confirm.Urgency != "normal" || confirm.Deadline == nil ||
		confirm.SessionID != "1" { // phei's cc-<id>: Claude's session, for the conversation link
		t.Fatalf("confirm item: %+v", confirm)
	}
	if form.AskKind != "form" || len(form.Fields) != 2 {
		t.Fatalf("form item: %+v", form)
	}

	// Answered in the web inbox (stackctl's token): phei gets the value and who.
	resp, out := h.post(ctx, h.ui.URL, "/api/action", "ui", action("phei-q_1", "answer", map[string]any{"value": "true"}), nil)
	if resp == nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("answer: %v %v", resp, out)
	}
	// A form sends strings; the fields give them their types.
	resp, out = h.post(ctx, h.ui.URL, "/api/action", "ui", action("phei-q_2", "answer",
		map[string]any{"value": map[string]any{"q1": "Oslo", "q2_1": "true"}}), nil)
	if resp == nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("form answer: %v %v", resp, out)
	}
	f.mu.Lock()
	got := f.answers
	f.mu.Unlock()
	if len(got) != 2 || got[0]["id"] != "q_1" || got[0]["value"] != true || got[0]["via"] != "stackctl" {
		t.Fatalf("answers: %v", got)
	}
	if v, _ := got[1]["value"].(map[string]any); v["q1"] != "Oslo" || v["q2_1"] != true {
		t.Fatalf("form value: %v", got[1])
	}
	h.waitItems(t, 0)

	// phei settled a question elsewhere (its own channels, the terminal).
	f.set(pheiQ("q_3", "text", "Name?", nil))
	_ = h.b.syncPhei(ctx)
	h.waitItems(t, 1)
	f.set()
	_ = h.b.syncPhei(ctx)
	h.waitItems(t, 0)
}

// TestPheiOff: without phei configured the broker works as before.
func TestPheiOff(t *testing.T) {
	h := newHarness(t)
	if err := h.b.syncPhei(context.Background()); err != nil {
		t.Fatal(err)
	}
	if items := h.inbox(t); len(items) != 0 {
		t.Fatalf("items: %v", items)
	}
	if !strings.Contains(newPheiSource("", "x").String(), "off") {
		t.Fatal("an empty URL should turn phei off")
	}
}

// TestPheiChannels: the Channels page reads the channels phei runs and the
// question mode through the broker; phei off and phei away say so.
func TestPheiChannels(t *testing.T) {
	h := newHarness(t)
	get := func() (int, map[string]any) {
		req, _ := http.NewRequest(http.MethodGet, h.ui.URL+"/api/phei/channels", nil)
		req.Header.Set("Authorization", "Bearer ui")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		var out map[string]any
		_ = json.NewDecoder(resp.Body).Decode(&out)
		return resp.StatusCode, out
	}
	if code, out := get(); code != http.StatusServiceUnavailable || !strings.Contains(fmt.Sprint(out["error"]), "PHEI_URL") {
		t.Fatalf("phei off: %d %v", code, out)
	}
	f := newFakePhei(t)
	h.b.phei = newPheiSource(f.srv.URL, "phei-tok")
	code, out := get()
	chans, _ := out["channels"].([]any)
	var names []string
	for _, c := range chans {
		names = append(names, c.(map[string]any)["name"].(string))
	}
	if code != http.StatusOK || strings.Join(names, ",") != "inbox,matrix" || out["questionMode"] != "mirror" {
		t.Fatalf("channels: %d %v", code, out)
	}
	f.srv.Close()
	if code, out := get(); code != http.StatusBadGateway || !strings.HasPrefix(fmt.Sprint(out["error"]), "phei:") {
		t.Fatalf("phei away: %d %v", code, out)
	}
}
