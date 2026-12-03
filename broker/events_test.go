package main

import (
	"bufio"
	"context"
	"net/http"
	"strings"
	"testing"
	"time"
)

// The web UI's live updates: a changed activity report is an event, the same
// report again is not.
func TestEvents(t *testing.T) {
	h := newHarness(t)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, h.ui.URL+"/api/events", nil)
	req.Header.Set("Authorization", "Bearer ui")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if ct := resp.Header.Get("Content-Type"); ct != "text/event-stream" {
		t.Fatalf("content type %q", ct)
	}
	lines := make(chan string, 64)
	go func() {
		sc := bufio.NewScanner(resp.Body)
		for sc.Scan() {
			lines <- sc.Text()
		}
		close(lines)
	}()
	next := func() string { // the next event's "name data"
		var name string
		for {
			select {
			case l, ok := <-lines:
				if !ok {
					t.Fatal("stream ended")
				}
				if v, ok := strings.CutPrefix(l, "event: "); ok {
					name = v
				} else if v, ok := strings.CutPrefix(l, "data: "); ok {
					return name + " " + v
				}
			case <-ctx.Done():
				t.Fatal("no event")
			}
		}
	}
	if e := next(); e != "hello {}" {
		t.Fatalf("first: %q", e)
	}
	report := map[string]any{"agent": "claude-3", "sessions": []map[string]any{{"sessionId": "s1", "status": "busy"}}}
	h.post(ctx, h.hook.URL, "/relay/activity", "hook", report, nil)
	if e := next(); e != `activity "claude-3"` {
		t.Fatalf("after a change: %q", e)
	}
	h.post(ctx, h.hook.URL, "/relay/activity", "hook", report, nil) // unchanged: no event
	h.b.events.publish("sessions", "")
	if e := next(); e != `sessions ""` {
		t.Fatalf("an unchanged report made an event: %q", e)
	}
}
