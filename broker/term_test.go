package main

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
)

// TestTermLoginMode: a terminal can open in login mode (the host worker runs
// claude auth login instead of attaching tmux); no other mode, and not
// together with a pane.
func TestTermLoginMode(t *testing.T) {
	h := newHarness(t)
	h.b.host.mu.Lock()
	h.b.host.polledAt = time.Now()
	h.b.host.mu.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	ws := "ws" + strings.TrimPrefix(h.ui.URL, "http") + "/api/term?agent=claude-2&cols=80&rows=24"
	hdr := http.Header{"Authorization": {"Bearer ui"}}

	for _, bad := range []string{"&mode=shell", "&mode=login&pane=%253"} {
		_, resp, err := websocket.Dial(ctx, ws+bad, &websocket.DialOptions{HTTPHeader: hdr})
		if err == nil || resp == nil || resp.StatusCode != http.StatusBadRequest {
			t.Fatalf("%s: %v %v", bad, err, resp)
		}
	}

	go func() {
		c, _, err := websocket.Dial(ctx, ws+"&mode=login", &websocket.DialOptions{HTTPHeader: hdr})
		if err == nil {
			<-ctx.Done()
			c.CloseNow()
		}
	}()
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, h.ui.URL+"/host/term-next?wait=3", nil)
	req.Header.Set("Authorization", "Bearer ui")
	resp, err := http.DefaultClient.Do(req)
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("term-next: %v %v", err, resp)
	}
	defer resp.Body.Close()
	var got map[string]any
	_ = json.NewDecoder(resp.Body).Decode(&got)
	if got["agent"] != "claude-2" || got["mode"] != "login" || got["pane"] != nil {
		t.Fatalf("request for the worker: %v", got)
	}
}

// TestTermRefusesLocalAgents: a local-model agent has no terminal in the web
// UI, only its conversation.
func TestTermRefusesLocalAgents(t *testing.T) {
	h, _ := llmHarness(t, "qwen")
	h.b.host.mu.Lock()
	h.b.host.polledAt = time.Now()
	h.b.host.mu.Unlock()
	req, _ := http.NewRequest(http.MethodGet, h.ui.URL+"/api/term?agent=claude-local-1&pane=%253", nil)
	req.Header.Set("Authorization", "Bearer ui")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var body map[string]string
	_ = json.NewDecoder(resp.Body).Decode(&body)
	if resp.StatusCode != http.StatusConflict || !strings.Contains(body["error"], "conversation") {
		t.Fatalf("local agent terminal: %d %v", resp.StatusCode, body)
	}
}
