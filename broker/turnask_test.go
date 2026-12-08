package main

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"
)

func turnItem(msg string) Item {
	return idleItem(Item{ID: "i1", Kind: "idle", Agent: "claude-4", SessionID: "s9", Pane: "%2", Status: "pending"}, msg, 0, nil)
}

// TestTurnQuestionKinds: one yes/no point is a confirm, one point with
// options a choice, anything else a form with a field per point.
func TestTurnQuestionKinds(t *testing.T) {
	q, ok := turnQuestion(turnItem("Ready.\n\nStill open:\n- Turn on auto-merge for !1125? [yes | no]"))
	if !ok || q.Kind != "confirm" || q.Source != "turn" || q.TimeoutSeconds != 86400 {
		t.Fatalf("yes/no: %v %+v", ok, q)
	}
	if !strings.HasPrefix(q.Prompt, "**claude-4** finished: ") || !strings.Contains(q.Prompt, "\n\n1. Turn on auto-merge for !1125?") {
		t.Fatalf("prompt %q", q.Prompt)
	}
	q, _ = turnQuestion(turnItem("Still open:\n- Which database? [Postgres | SQLite]"))
	if q.Kind != "choice" || len(q.Options) != 2 || q.Options[0]["id"] != "Postgres" || q.Options[1]["label"] != "SQLite" {
		t.Fatalf("choice: %+v", q)
	}
	q, _ = turnQuestion(turnItem("Still open:\n- Deploy now? [yes | no]\n- Which tag should it get?"))
	props, _ := q.Schema["properties"].(map[string]any)
	if q.Kind != "form" || props["p0"].(map[string]any)["type"] != "boolean" || props["p1"].(map[string]any)["type"] != "string" {
		t.Fatalf("form: %+v", q)
	}
	it := turnItem("Done.")
	it.OpenItems = []string{"Which checks?"}
	it.OpenPoints = []OpenPoint{{Text: "Which checks?", Kind: "multi", Options: []string{"lint", "test"}}}
	q, _ = turnQuestion(it)
	props, _ = q.Schema["properties"].(map[string]any)
	if p0 := props["p0"].(map[string]any); q.Kind != "form" || p0["type"] != "array" {
		t.Fatalf("multi: %+v", q)
	}
	if _, ok := turnQuestion(turnItem("All done.")); ok {
		t.Fatal("a turn without open points asks nothing")
	}
}

// TestTurnReply: phei's answer becomes the reply the inbox would send.
func TestTurnReply(t *testing.T) {
	one := turnItem("Still open:\n- Turn on auto-merge for !1125? [yes | no]")
	got, err := turnReply(one, json.RawMessage(`true`), "after lunch")
	if want := ComposeReply(one.OpenItems, []string{"Yes"}, "after lunch"); err != nil || got != want {
		t.Fatalf("confirm: %q %v, want %q", got, err, want)
	}
	two := turnItem("Still open:\n- Deploy now? [yes | no]\n- Which tag should it get?")
	for value, answers := range map[string][]string{
		`{"p0":false,"p1":"v2"}`: {"No", "v2"},
		`{"p1":"v2"}`:            {"", "v2"},
	} {
		got, err := turnReply(two, json.RawMessage(value), "")
		if want := ComposeReply(two.OpenItems, answers, ""); err != nil || got != want {
			t.Fatalf("form %s: %q %v, want %q", value, got, err, want)
		}
	}
	choice := turnItem("Still open:\n- Which database? [Postgres | SQLite]")
	for _, value := range []string{`"SQLite"`, `["SQLite"]`} {
		if got, _ := turnReply(choice, json.RawMessage(value), ""); got != ComposeReply(choice.OpenItems, []string{"SQLite"}, "") {
			t.Fatalf("choice %s: %q", value, got)
		}
	}
	multi := turnItem("Done.")
	multi.OpenItems = []string{"Which checks?", "Anything else?"}
	multi.OpenPoints = []OpenPoint{{Text: "Which checks?", Kind: "multi", Options: []string{"lint", "test"}}, {Text: "Anything else?", Kind: "text"}}
	if got, _ := turnReply(multi, json.RawMessage(`{"p0":["lint","test"]}`), ""); got != ComposeReply(multi.OpenItems, []string{"lint, test", ""}, "") {
		t.Fatalf("multi: %q", got)
	}
	if _, err := turnReply(two, json.RawMessage(`"nonsense"`), ""); err == nil {
		t.Fatal("a form answer that is no object is an error")
	}
}

// turnHarness: a broker with a fake phei that asks about finished turns
// after a short wait.
func turnHarness(t *testing.T) (*harness, *fakePhei) {
	h := newHarness(t)
	f := newFakePhei(t)
	h.b.phei = newPheiSource(f.srv.URL, "phei-tok")
	h.b.turnAfter = 50 * time.Millisecond
	h.b.store.onAdd = h.b.turnAdded
	h.b.store.mu.Lock()
	h.b.store.relaySeen["claude-1"] = time.Now()
	h.b.store.mu.Unlock()
	return h, f
}

func stopWith(h *harness, msg string) {
	h.post(context.Background(), h.hook.URL, "/hook", "hook", map[string]any{"hook_event_name": "Stop", "session_id": "s9", "cwd": "/w",
		"last_assistant_message": msg}, hdr)
}

func asked(f *fakePhei) []map[string]any {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]map[string]any(nil), f.asked...)
}

// TestTurnAsksPhei: 15 s (here 50 ms) after a finished turn with open points
// the broker asks phei for the session, unless the turn was answered by then,
// has no open points, or phei refuses (then once only).
func TestTurnAsksPhei(t *testing.T) {
	h, f := turnHarness(t)
	stopWith(h, "Ready.\n\nStill open:\n- Turn on auto-merge for !1125? [yes | no]")
	id := h.waitItems(t, 1)[0].ID
	time.Sleep(200 * time.Millisecond)
	got := asked(f)
	if len(got) != 1 || got[0]["kind"] != "confirm" || got[0]["source"] != "turn" || got[0]["session"] != "cc-s9" {
		t.Fatalf("asked %v", got)
	}
	if it := h.b.store.Get(id); it == nil || it.PheiQuestion != "q_t1" {
		t.Fatalf("item %+v", it)
	}

	// Answered in the inbox at once: phei is not asked.
	h2, f2 := turnHarness(t)
	stopWith(h2, "Still open:\n- Deploy now? [yes | no]")
	it := h2.waitItems(t, 1)[0]
	if resp, _ := h2.post(context.Background(), h2.ui.URL, "/api/action", "ui",
		action(it.ID, "reply", map[string]any{"open": []any{"Yes"}, "choice": []any{[]any{}}, "prompt": ""}), nil); resp.StatusCode != 202 {
		t.Fatalf("reply %d", resp.StatusCode)
	}
	time.Sleep(200 * time.Millisecond)
	if got := asked(f2); len(got) != 0 {
		t.Fatalf("asked after an inbox answer: %v", got)
	}

	// No open points: nothing to ask.
	h3, f3 := turnHarness(t)
	stopWith(h3, "All done.")
	h3.waitItems(t, 1)
	time.Sleep(200 * time.Millisecond)
	if got := asked(f3); len(got) != 0 {
		t.Fatalf("asked without open points: %v", got)
	}

	// phei refuses: the item stays as it is, and it is not asked again.
	h4, f4 := turnHarness(t)
	f4.askStatus = http.StatusNotFound
	stopWith(h4, "Still open:\n- Deploy now? [yes | no]")
	id = h4.waitItems(t, 1)[0].ID
	time.Sleep(300 * time.Millisecond)
	f4.mu.Lock()
	f4.askStatus = 0
	f4.mu.Unlock()
	time.Sleep(200 * time.Millisecond)
	if it := h4.b.store.Get(id); it == nil || it.PheiQuestion != "" || len(asked(f4)) != 0 {
		t.Fatalf("after a refusal: %+v %v", it, asked(f4))
	}
}
