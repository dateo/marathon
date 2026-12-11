package main

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"
)

// TestIdleSuggestion: the relay reports the next prompt Claude Code suggests
// after a turn; the finished turn's item offers it as a button that sends it,
// and drops it once the input box shows none (the person typed, or a new turn).
func TestIdleSuggestion(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	stop := map[string]any{"hook_event_name": "Stop", "session_id": "s9", "cwd": "/w", "last_assistant_message": "Did it."}
	h.post(ctx, h.hook.URL, "/hook", "hook", stop, hdr)
	id := h.waitItems(t, 1)[0].ID
	report := func(status, suggestion string) {
		h.post(ctx, h.hook.URL, "/relay/activity", "hook", map[string]any{"agent": "claude-1", "sessions": []map[string]any{
			{"sessionId": "s9", "status": status, "pane": "%3", "suggestion": suggestion}}}, nil)
	}
	shown := func(want string) Item {
		t.Helper()
		for deadline := time.Now().Add(2 * time.Second); ; time.Sleep(10 * time.Millisecond) {
			items, _, _ := h.b.store.Snapshot()
			for _, it := range items {
				if it.ID == id && it.Suggestion == want {
					return it
				}
			}
			if time.Now().After(deadline) {
				t.Fatalf("suggestion %q not shown: %+v", want, items)
			}
		}
	}

	report("idle", "also restart the other deployments")
	it := shown("also restart the other deployments")
	raw, _ := json.Marshal(it.A2UI)
	if !strings.Contains(string(raw), `Send: \"also restart the other deployments\"`) || !strings.Contains(string(raw), `"Send to the agent"`) {
		t.Fatalf("surface lacks the suggestion button: %s", raw)
	}

	h.b.store.mu.Lock()
	h.b.store.relaySeen["claude-1"] = time.Now()
	h.b.store.mu.Unlock()
	if resp, _ := h.post(ctx, h.ui.URL, "/api/action", "ui",
		action(id, "reply", map[string]any{"open": []any{}, "choice": []any{}, "prompt": it.Suggestion}), nil); resp.StatusCode != 202 {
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
	if d.Text != "also restart the other deployments" {
		t.Fatalf("delivery %+v", d)
	}
	h.post(ctx, h.hook.URL, "/relay/done", "hook", map[string]any{"id": d.ID, "ok": true}, nil)
	h.waitItems(t, 0)

	// Typed over: the input box shows no suggestion, and the button goes.
	h.post(ctx, h.hook.URL, "/hook", "hook", stop, hdr)
	id = h.waitItems(t, 1)[0].ID
	report("idle", "continue")
	shown("continue")
	report("idle", "")
	if raw, _ := json.Marshal(shown("").A2UI); strings.Contains(string(raw), "Send: ") {
		t.Fatalf("stale suggestion button: %s", raw)
	}
}
