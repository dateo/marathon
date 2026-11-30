package main

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"
)

// A session resumed after its process ended (container restart) with a
// background command stopped: the relay reports it, the inbox offers to continue
// the task, and the session's next prompt or a dismissal settles it for good.
func TestInterruptedSession(t *testing.T) {
	h := newHarness(t)
	report := func(stopped ...map[string]any) {
		s := map[string]any{"sessionId": "s1", "status": "idle", "pane": "%2", "proc": "401:16934258", "cwd": "/w",
			"text": "Still working: the rollout runs.", "interrupted": stopped}
		h.post(context.Background(), h.hook.URL, "/relay/activity", "hook", map[string]any{"agent": "claude-1", "sessions": []any{s}}, nil)
	}
	task := map[string]any{"task": "b3", "description": "Wait for the rollout", "output": "/tmp/b3.output"}
	report(task)
	report(task) // the same set again: still one item
	it := h.waitItems(t, 1)[0]
	if it.Kind != "interrupted" || it.Pane != "%2" || it.Summary != "Interrupted: Wait for the rollout" {
		t.Fatalf("item %+v", it)
	}
	raw, _ := json.Marshal(it.A2UI)
	if !strings.Contains(string(raw), "Continue the task") || !strings.Contains(string(raw), "does not continue by itself") {
		t.Fatalf("surface %s", raw)
	}
	// Claude took the notification up (the relay no longer reports it): gone.
	report()
	h.waitItems(t, 0)

	// Continue types the instruction into the session.
	report(task)
	it = h.waitItems(t, 1)[0]
	h.b.store.mu.Lock()
	h.b.store.relaySeen["claude-1"] = time.Now()
	h.b.store.mu.Unlock()
	if resp, _ := h.post(context.Background(), h.ui.URL, "/api/action", "ui",
		action(it.ID, "continue", map[string]any{"prompt": "Then deploy."}), nil); resp.StatusCode != 202 {
		t.Fatalf("continue status %d", resp.StatusCode)
	}
	report(task) // a report from before Claude saw the prompt keeps the item in "sending"
	if items := h.waitItems(t, 1); items[0].Status != "sending" {
		t.Fatalf("status %q", items[0].Status)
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
	want := "The previous Claude Code session ended while a background command was still running, so it was stopped and its result never came back:\n" +
		"- Wait for the rollout (output so far: /tmp/b3.output)\n" +
		"Check the output for partial results, re-run what is still needed (in the background again if it takes long), and continue with the last task.\n\nThen deploy."
	if d.Pane != "%2" || d.Proc != "401:16934258" || d.Text != want {
		t.Fatalf("delivery %+v", d)
	}
	h.post(context.Background(), h.hook.URL, "/relay/done", "hook", map[string]any{"id": d.ID, "ok": true}, nil)
	h.waitItems(t, 0)
	report(task) // a late report of the same set does not bring it back
	time.Sleep(50 * time.Millisecond)
	h.waitItems(t, 0)

	// Dismissed sets stay away; a new stopped command shows again.
	other := map[string]any{"task": "b9"}
	report(other)
	it = h.waitItems(t, 1)[0]
	h.post(context.Background(), h.ui.URL, "/api/action", "ui", action(it.ID, "dismiss", nil), nil)
	h.waitItems(t, 0)
	report(other)
	time.Sleep(50 * time.Millisecond)
	h.waitItems(t, 0)

	// A prompt typed in the terminal settles it as well.
	report(map[string]any{"task": "c1"})
	h.waitItems(t, 1)
	h.post(context.Background(), h.hook.URL, "/hook", "hook", map[string]any{"hook_event_name": "UserPromptSubmit", "session_id": "s1"}, hdr)
	h.waitItems(t, 0)
	report(map[string]any{"task": "c1"}) // a report from before the relay saw the prompt
	time.Sleep(50 * time.Millisecond)
	h.waitItems(t, 0)
}

// A session resumed with Resume after a restart continues its interrupted
// task by itself: no click on "Continue the task". Others still wait.
func TestResumedSessionContinuesByItself(t *testing.T) {
	h := newHarness(t)
	const sid = "ed05b45e-cc31-43cc-969b-72055bac7d71"
	h.post(context.Background(), h.hook.URL, "/relay/activity", "hook", map[string]any{"agent": "claude-1", "sessions": []any{},
		"features":  []string{"restarted"},
		"restarted": []map[string]any{{"sessionId": sid, "cwd": "/w", "window": "claude", "title": "Rollout"}}}, nil)
	h.b.store.mu.Lock()
	h.b.store.relaySeen["claude-1"] = time.Now()
	h.b.store.mu.Unlock()
	next := func() Delivery {
		req, _ := http.NewRequest(http.MethodGet, h.hook.URL+"/relay/next?agent=claude-1", nil)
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
	done := make(chan struct{})
	go func() {
		h.post(context.Background(), h.ui.URL, "/api/restarted/resume", "ui", map[string]any{"agent": "claude-1", "session": sid}, nil)
		close(done)
	}()
	d := next()
	h.post(context.Background(), h.hook.URL, "/relay/done", "hook", map[string]any{"id": d.ID, "ok": true, "pane": "%5"}, nil)
	<-done

	task := map[string]any{"task": "b3", "description": "Wait for the rollout", "output": "/tmp/b3.output"}
	report := func(id string) {
		s := map[string]any{"sessionId": id, "status": "idle", "pane": "%5", "proc": "401:1", "cwd": "/w", "interrupted": []any{task}}
		h.post(context.Background(), h.hook.URL, "/relay/activity", "hook", map[string]any{"agent": "claude-1", "sessions": []any{s}}, nil)
	}
	report(sid)
	if items := h.waitItems(t, 1); items[0].Status != "sending" {
		t.Fatalf("not continued by itself: %+v", items[0])
	}
	if d := next(); d.Kind != "reply" || d.Pane != "%5" || !strings.Contains(d.Text, "Wait for the rollout") {
		t.Fatalf("delivery %+v", d)
	}

	// A session nobody resumed with Resume keeps waiting for the click.
	report("11111111-cc31-43cc-969b-72055bac7d71")
	for _, it := range h.waitItems(t, 1) {
		if it.SessionID != sid && it.Status != "pending" {
			t.Fatalf("continued without a Resume: %+v", it)
		}
	}
}
