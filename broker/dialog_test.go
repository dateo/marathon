package main

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestStartupDialog(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	go h.b.dialogDefaults()
	h.b.store.mu.Lock()
	h.b.store.relaySeen["claude-1"] = time.Now()
	h.b.store.mu.Unlock()
	trust := map[string]any{"text": "Accessing workspace:\n\n/home/dev/src/demo\n\nQuick safety check: …", "kind": "trust", "selected": 0,
		"options": []string{"No, exit", "Yes, I trust this folder"}}
	report := func(d any) {
		s := map[string]any{"sessionId": "", "pid": 42, "pane": "%7", "proc": "42:999", "status": "idle", "new": true, "cwd": "/home/dev/src/demo"}
		if d != nil {
			s["dialog"] = d
		}
		h.post(ctx, h.hook.URL, "/relay/activity", "hook", map[string]any{"agent": "claude-1", "features": []string{"dialog"}, "sessions": []any{s}}, nil)
	}
	report(trust)
	report(trust) // the same question again: one item
	it := h.waitItems(t, 1)[0]
	if it.Kind != "dialog" || it.DefaultChoice != "Yes, I trust this folder" || it.Deadline == nil || it.Summary != "Trust this folder? /home/dev/src/demo" {
		t.Fatalf("item %+v", it)
	}
	raw, _ := json.Marshal(it.A2UI)
	if !strings.Contains(string(raw), "Yes, I trust this folder") || !strings.Contains(string(raw), "within 30 seconds") {
		t.Fatalf("surface %s", raw)
	}

	// Nobody answers: after the deadline the inbox picks the default.
	past := time.Now().Add(-time.Second)
	h.b.store.Update(it.ID, func(x *Item) { x.Deadline = &past })
	// (The fake relay reports no live processes, which prunes items: answer first.)
	for i := 0; i < 50 && func() bool { x, _ := h.b.store.Item(it.ID); return x.Status != "sending" }(); i++ {
		time.Sleep(50 * time.Millisecond)
	}
	seen := fakeRelay(t, h, "claude-1", func(map[string]any) map[string]any { return map[string]any{"ok": true} })
	if d := <-seen; d["kind"] != "select" || d["text"] != "Yes, I trust this folder" || d["pane"] != "%7" || d["proc"] != "42:999" {
		t.Fatalf("delivery %v", d)
	}
	h.waitItems(t, 0)
	report(trust) // a late report of the answered question does not bring it back
	time.Sleep(50 * time.Millisecond)
	h.waitItems(t, 0)

	// Another question, answered by hand; an invalid choice is refused.
	mcp := map[string]any{"text": "New MCP server found in .mcp.json: docs", "kind": "other", "options": []string{"Use this MCP server", "Continue without"}}
	report(mcp)
	it = h.waitItems(t, 1)[0]
	if it.DefaultChoice != "" || it.Deadline != nil {
		t.Fatalf("non-trust question with a default: %+v", it)
	}
	if resp, _ := h.post(ctx, h.ui.URL, "/api/action", "ui", action(it.ID, "choose", map[string]any{"choice": "Nope"}), nil); resp.StatusCode != http.StatusConflict {
		t.Fatalf("invalid choice: %d", resp.StatusCode)
	}
	if resp, _ := h.post(ctx, h.ui.URL, "/api/action", "ui", action(it.ID, "choose", map[string]any{"choice": "Continue without"}), nil); resp.StatusCode != http.StatusAccepted {
		t.Fatalf("choose: %d", resp.StatusCode)
	}
	seen = fakeRelay(t, h, "claude-1", func(map[string]any) map[string]any { return map[string]any{"ok": true} })
	if d := <-seen; d["text"] != "Continue without" {
		t.Fatalf("delivery %v", d)
	}
	h.waitItems(t, 0)

	// The question disappears from the screen (answered in tmux): the item goes.
	other := map[string]any{"text": "Pick a theme", "kind": "other", "options": []string{"Dark", "Light"}}
	report(other)
	h.waitItems(t, 1)
	report(nil)
	h.waitItems(t, 0)
}
