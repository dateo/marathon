package main

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"
	"time"
)

// After a broker or agent restart an idle session with a "Still open:" list
// gets its inbox item back from the transcript; answered or dismissed
// messages, and turns followed by a prompt, do not come back.
func TestRestoreIdleAfterRestart(t *testing.T) {
	h := newHarness(t)
	h.b.store.mu.Lock()
	h.b.store.relaySeen["claude-1"] = time.Now()
	h.b.store.mu.Unlock()
	msg := "Done.\n\nStill open:\n1. Shall I commit this, or do you want to build first?\n2. Keep both targets?"
	since := int64(1795798133)
	report := func() {
		s := map[string]any{"sessionId": "e01ea21f", "status": "idle", "pane": "%1", "proc": "254:16934046", "cwd": "/w",
			"since": since, "text": "Done."}
		h.post(context.Background(), h.hook.URL, "/relay/activity", "hook", map[string]any{"agent": "claude-1", "sessions": []any{s}}, nil)
	}
	// The relay answers the transcript request with these entries.
	answer := func(entries ...map[string]any) {
		req, _ := http.NewRequest(http.MethodGet, h.hook.URL+"/relay/next?agent=claude-1", nil)
		req.Header.Set("Authorization", "Bearer hook")
		resp, err := http.DefaultClient.Do(req)
		if err != nil || resp.StatusCode != 200 {
			t.Fatalf("relay next: %v %v", err, resp)
		}
		var d Delivery
		_ = json.NewDecoder(resp.Body).Decode(&d)
		resp.Body.Close()
		if d.Kind != "transcript" || d.Session != "e01ea21f" {
			t.Fatalf("delivery %+v", d)
		}
		data, _ := json.Marshal(map[string]any{"entries": entries})
		h.post(context.Background(), h.hook.URL, "/relay/done", "hook", map[string]any{"id": d.ID, "ok": true, "data": json.RawMessage(data)}, nil)
	}
	report()
	answer(map[string]any{"kind": "user", "text": "build the targets"}, map[string]any{"kind": "tool"}, map[string]any{"kind": "text", "text": msg})
	it := h.waitItems(t, 1)[0]
	if it.Kind != "idle" || len(it.OpenItems) != 2 || it.Pane != "%1" || it.Proc != "254:16934046" || it.OpenPoints[0].Kind != "choice" {
		t.Fatalf("restored item %+v", it)
	}
	// The same state is not fetched again while the item exists, nor after a dismissal.
	h.post(context.Background(), h.ui.URL, "/api/action", "ui", action(it.ID, "dismiss", nil), nil)
	h.waitItems(t, 0)
	since++ // the transcript changed (another check), but the message is the dismissed one
	report()
	answer(map[string]any{"kind": "text", "text": msg})
	time.Sleep(50 * time.Millisecond)
	h.waitItems(t, 0)

	// A turn that was followed by a prompt is not waiting for anything.
	since++
	report()
	answer(map[string]any{"kind": "text", "text": "Other.\n\nStill open:\n- pick a port"}, map[string]any{"kind": "user", "text": "8080"})
	time.Sleep(50 * time.Millisecond)
	h.waitItems(t, 0)

	// Without open points a finished turn is just idle: no item.
	since++
	report()
	answer(map[string]any{"kind": "text", "text": "All done, nothing open."})
	time.Sleep(50 * time.Millisecond)
	h.waitItems(t, 0)
}
