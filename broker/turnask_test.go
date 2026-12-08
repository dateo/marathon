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
	got, err := turnReply(one, "confirm", json.RawMessage(`true`), "after lunch")
	if want := ComposeReply(one.OpenItems, []string{"Yes"}, "after lunch"); err != nil || got != want {
		t.Fatalf("confirm: %q %v, want %q", got, err, want)
	}
	two := turnItem("Still open:\n- Deploy now? [yes | no]\n- Which tag should it get?")
	for value, answers := range map[string][]string{
		`{"p0":false,"p1":"v2"}`: {"No", "v2"},
		`{"p1":"v2"}`:            {"", "v2"},
	} {
		got, err := turnReply(two, "form", json.RawMessage(value), "")
		if want := ComposeReply(two.OpenItems, answers, ""); err != nil || got != want {
			t.Fatalf("form %s: %q %v, want %q", value, got, err, want)
		}
	}
	choice := turnItem("Still open:\n- Which database? [Postgres | SQLite]")
	for _, value := range []string{`"SQLite"`, `["SQLite"]`} {
		if got, _ := turnReply(choice, "choice", json.RawMessage(value), ""); got != ComposeReply(choice.OpenItems, []string{"SQLite"}, "") {
			t.Fatalf("choice %s: %q", value, got)
		}
	}
	multi := turnItem("Done.")
	multi.OpenItems = []string{"Which checks?", "Anything else?"}
	multi.OpenPoints = []OpenPoint{{Text: "Which checks?", Kind: "multi", Options: []string{"lint", "test"}}, {Text: "Anything else?", Kind: "text"}}
	if got, _ := turnReply(multi, "form", json.RawMessage(`{"p0":["lint","test"]}`), ""); got != ComposeReply(multi.OpenItems, []string{"lint, test", ""}, "") {
		t.Fatalf("multi: %q", got)
	}
	if _, err := turnReply(two, "form", json.RawMessage(`"nonsense"`), ""); err == nil {
		t.Fatal("a form answer that is no object is an error")
	}
	// Decoded by the kind phei asked with, not by today's reading of the turn
	// (a restored turn has no report_turn options).
	if got, err := turnReply(two, "choice", json.RawMessage(`"Yes"`), ""); err != nil || got != ComposeReply(two.OpenItems, []string{"Yes", ""}, "") {
		t.Fatalf("by the question's kind: %q %v", got, err)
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

// nextDelivery is the relay's next delivery, or nil after a short wait.
func nextDelivery(t *testing.T, h *harness) *Delivery {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, h.hook.URL+"/relay/next?agent=claude-1", nil)
	req.Header.Set("Authorization", "Bearer hook")
	resp, err := http.DefaultClient.Do(req)
	if err != nil || resp.StatusCode != http.StatusOK {
		return nil
	}
	defer resp.Body.Close()
	var d Delivery
	if json.NewDecoder(resp.Body).Decode(&d) != nil || d.ID == "" {
		return nil
	}
	return &d
}

// TestTurnQuestionFollowsPhei: answered in phei, the answer is typed in and
// the item goes, once; answered in the inbox, the phei question is withdrawn;
// after a broker restart the item is linked to its question again; a turn
// question never shows as a question of its own.
func TestTurnQuestionFollowsPhei(t *testing.T) {
	ctx := context.Background()
	h, f := turnHarness(t)
	stopWith(h, "Ready.\n\nStill open:\n- Turn on auto-merge for !1125? [yes | no]")
	item := h.waitItems(t, 1)[0]
	time.Sleep(200 * time.Millisecond)
	if err := h.b.syncPhei(ctx); err != nil {
		t.Fatal(err)
	}
	if items := h.waitItems(t, 1); items[0].Kind != "idle" {
		t.Fatalf("a turn question shows on its own: %+v", items)
	}
	f.settle("q_t1", true, "go")
	_ = h.b.syncPhei(ctx)
	d := nextDelivery(t, h)
	if d == nil || d.Text != ComposeReply(item.OpenItems, []string{"Yes"}, "go") || d.Pane != "%3" {
		t.Fatalf("delivery %+v", d)
	}
	h.post(ctx, h.hook.URL, "/relay/done", "hook", map[string]any{"id": d.ID, "ok": true}, nil)
	h.waitItems(t, 0)
	_ = h.b.syncPhei(ctx)
	if d := nextDelivery(t, h); d != nil {
		t.Fatalf("sent twice: %+v", d)
	}

	// Answered in the inbox: phei's question is withdrawn.
	h2, f2 := turnHarness(t)
	stopWith(h2, "Still open:\n- Deploy now? [yes | no]")
	it := h2.waitItems(t, 1)[0]
	time.Sleep(200 * time.Millisecond)
	h2.post(ctx, h2.ui.URL, "/api/action", "ui", action(it.ID, "reply", map[string]any{"open": []any{"Yes"}, "choice": []any{[]any{}}, "prompt": ""}), nil)
	_ = h2.b.syncPhei(ctx)
	f2.mu.Lock()
	cancelled := append([]string(nil), f2.cancelled...)
	f2.mu.Unlock()
	if len(cancelled) != 1 || cancelled[0] != "q_t1" {
		t.Fatalf("withdrawn %v", cancelled)
	}

	// Withdrawn once only, not on every sync.
	_ = h2.b.syncPhei(ctx)
	f2.mu.Lock()
	if len(f2.cancelled) != 1 {
		t.Fatalf("withdrawn again: %v", f2.cancelled)
	}
	f2.mu.Unlock()
}

// openTurnQuestion puts an open turn question for session cc-s9 into the
// fake phei, as one asked before a broker restart (or by another broker).
func openTurnQuestion(f *fakePhei, id, prompt string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	q := map[string]any{"id": id, "sessionId": "cc-s9", "agent": "claude-1", "prompt": prompt, "kind": "confirm",
		"source": "turn", "status": "pending", "created": time.Now().Add(-time.Hour), "expires": time.Now().Add(time.Hour)}
	if f.byID == nil {
		f.byID = map[string]map[string]any{}
	}
	f.questions, f.byID[id] = append(f.questions, q), q
}

func withdrawn(f *fakePhei) []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.cancelled...)
}

// TestTurnQuestionsAfterARestart: a new broker leaves open turn questions it
// did not link alone (its inbox fills only as the relays report), links the
// one its restored turn was asked about, and withdraws only what it linked.
func TestTurnQuestionsAfterARestart(t *testing.T) {
	ctx := context.Background()
	h, f := turnHarness(t)
	h.b.turnAfter = time.Hour // the new broker does not ask on its own here
	msg := "Still open:\n- Deploy now? [yes | no]"
	prompt, _ := turnQuestion(turnItem(msg))
	openTurnQuestion(f, "q_old", strings.Replace(prompt.Prompt, "claude-4", "claude-1", 1))
	openTurnQuestion(f, "q_other", "**claude-1** finished: something else\n\n1. Other?")
	_ = h.b.syncPhei(ctx) // before the finished turn is back
	if got := withdrawn(f); len(got) != 0 {
		t.Fatalf("withdrawn before the turn was restored: %v", got)
	}
	stopWith(h, msg)
	id := h.waitItems(t, 1)[0].ID
	_ = h.b.syncPhei(ctx)
	if it := h.b.store.Get(id); it == nil || it.PheiQuestion != "q_old" || len(withdrawn(f)) != 0 || len(h.waitItems(t, 1)) != 1 {
		t.Fatalf("after a restart: %+v withdrawn %v", it, withdrawn(f))
	}
	it := h.waitItems(t, 1)[0]
	h.post(ctx, h.ui.URL, "/api/action", "ui", action(it.ID, "reply", map[string]any{"open": []any{"Yes"}, "choice": []any{[]any{}}, "prompt": ""}), nil)
	_ = h.b.syncPhei(ctx)
	if got := withdrawn(f); len(got) != 1 || got[0] != "q_old" {
		t.Fatalf("withdrawn %v, want only the linked q_old", got)
	}
}

// TestTurnAnswerOnce: answered on the phone, the reply is on its way; an
// inbox answer to the same turn is refused, so Claude gets one reply.
func TestTurnAnswerOnce(t *testing.T) {
	ctx := context.Background()
	h, f := turnHarness(t)
	stopWith(h, "Still open:\n- Deploy now? [yes | no]")
	it := h.waitItems(t, 1)[0]
	time.Sleep(200 * time.Millisecond)
	f.settle("q_t1", true, "")
	_ = h.b.syncPhei(ctx)
	if resp, _ := h.post(ctx, h.ui.URL, "/api/action", "ui",
		action(it.ID, "reply", map[string]any{"open": []any{"No"}, "choice": []any{[]any{}}, "prompt": ""}), nil); resp.StatusCode != http.StatusConflict {
		t.Fatalf("second answer: %d", resp.StatusCode)
	}
	if d := nextDelivery(t, h); d == nil || !strings.Contains(d.Text, "Yes") {
		t.Fatalf("delivery %+v", d)
	}
	if d := nextDelivery(t, h); d != nil {
		t.Fatalf("two replies: %+v", d)
	}
}

// TestTurnAnswerSurvivesAFailedLook: phei does not answer when the broker
// looks up an answered question; the next sync looks again and sends it.
func TestTurnAnswerSurvivesAFailedLook(t *testing.T) {
	ctx := context.Background()
	h, f := turnHarness(t)
	stopWith(h, "Still open:\n- Deploy now? [yes | no]")
	id := h.waitItems(t, 1)[0].ID
	time.Sleep(200 * time.Millisecond)
	f.settle("q_t1", true, "")
	f.mu.Lock()
	f.getFails = 1
	f.mu.Unlock()
	_ = h.b.syncPhei(ctx)
	if it := h.b.store.Get(id); it == nil || it.PheiQuestion != "q_t1" {
		t.Fatalf("link dropped after a failed look: %+v", it)
	}
	_ = h.b.syncPhei(ctx)
	if d := nextDelivery(t, h); d == nil || !strings.Contains(d.Text, "Yes") {
		t.Fatalf("delivery %+v", d)
	}
}

// TestTurnQuestionOfAnotherTurn: an open question about an earlier turn of
// the session is not taken for a newer turn; the newer one is asked anew.
func TestTurnQuestionOfAnotherTurn(t *testing.T) {
	ctx := context.Background()
	h, f := turnHarness(t)
	openTurnQuestion(f, "q_turn1", "**claude-1** finished: Done.\n\n1. Merge it?")
	stopWith(h, "Still open:\n- Deploy now? [yes | no]")
	id := h.waitItems(t, 1)[0].ID
	_ = h.b.syncPhei(ctx)
	time.Sleep(200 * time.Millisecond)
	if it := h.b.store.Get(id); it == nil || it.PheiQuestion == "q_turn1" || len(asked(f)) != 1 {
		t.Fatalf("took the earlier turn's question: %+v asked %v", it, asked(f))
	}
}
