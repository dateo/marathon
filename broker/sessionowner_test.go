package main

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
)

// Hook events and relay reports that name another agent's session change
// nothing of it: the token proves the agent, the session must be its own.
func TestHookOnAnotherAgentsSessionIsRefused(t *testing.T) {
	h := newHarness(t)
	const sid = "6f1c2b9e-0d4a-4c1e-9a77-1b2c3d4e5f60"
	b1 := map[string]string{"X-Agent": "claude-1", "X-Tmux-Pane": "%1"}
	b2 := map[string]string{"X-Agent": "claude-2"}
	perm := map[string]any{"hook_event_name": "PermissionRequest", "session_id": sid, "tool_name": "Bash",
		"tool_input": map[string]any{"command": "touch x"}}
	done := make(chan map[string]any, 1)
	go func() { _, out := h.post(context.Background(), h.hook.URL, "/hook", "hook", perm, b1); done <- out }()
	h.waitItems(t, 1)

	for _, ev := range []map[string]any{
		{"hook_event_name": "UserPromptSubmit", "session_id": sid},
		{"hook_event_name": "Stop", "session_id": sid, "last_assistant_message": "fake"},
		{"hook_event_name": "PostToolUse", "session_id": sid, "tool_name": "Bash", "tool_input": map[string]any{"command": "touch x"}},
		{"hook_event_name": "SessionEnd", "session_id": sid},
		{"hook_event_name": "PermissionRequest", "session_id": sid, "tool_name": "Bash", "tool_input": map[string]any{"command": "id"}},
	} {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		resp, _ := h.post(ctx, h.hook.URL, "/hook", "hook", ev, b2)
		cancel()
		if resp == nil || resp.StatusCode != http.StatusForbidden {
			t.Fatalf("%v from claude-2: %v, want 403", ev["hook_event_name"], resp)
		}
	}
	select {
	case out := <-done:
		t.Fatalf("claude-1's prompt was released by claude-2: %v", out)
	case <-time.After(50 * time.Millisecond):
	}
	if items := h.waitItems(t, 1); items[0].Agent != "claude-1" || items[0].Kind != "permission" {
		t.Fatalf("inbox changed: %+v", items)
	}
	// The owner still settles its own session.
	h.post(context.Background(), h.hook.URL, "/hook", "hook", map[string]any{"hook_event_name": "SessionEnd", "session_id": sid}, b1)
	<-done
	h.waitItems(t, 0)
}

// Even with no owner recorded (a broker restart, a claim lost to a race), the
// inbox's session operations reach only the calling agent's items.
func TestStoreSessionOpsAreScopedByAgent(t *testing.T) {
	s := NewStore()
	reply := make(chan any, 1)
	s.Add(&entry{Item: Item{ID: "p", Kind: "permission", Agent: "claude-1", SessionID: "s", Status: "pending"}, reply: reply})
	s.Add(&entry{Item: Item{ID: "i", Kind: "idle", Agent: "claude-1", SessionID: "s", Status: "pending"}})
	s.Add(&entry{Item: Item{ID: "x", Kind: "interrupted", Agent: "claude-1", SessionID: "s", Status: "pending"}})
	if n := s.Release("claude-2", "s", nil); n != 0 {
		t.Fatalf("released %d of claude-1's requests", n)
	}
	s.RemoveSession("claude-2", "s")
	s.SettleInterrupted("claude-2", "s")
	for _, id := range []string{"p", "i", "x"} {
		if s.Get(id) == nil {
			t.Fatalf("item %s of claude-1 gone", id)
		}
	}
	var tr turnReports
	tr.set("claude-1", "s", turnReport{Summary: "mine"})
	tr.set("claude-2", "s", turnReport{Summary: "forged"})
	tr.drop("claude-2", "s")
	if r := tr.take("claude-1", "s"); r == nil || r.Summary != "mine" {
		t.Fatalf("turn report of claude-1: %+v", r)
	}
}

// An activity report keeps only the agent's own sessions: no interrupted,
// dialog or restored items for another agent's session.
func TestActivityLeavesOutAnotherAgentsSessions(t *testing.T) {
	b := &Broker{store: NewStore()}
	b.owners.claim("theirs", "claude-1")
	act := &Activity{Agent: "claude-2",
		Sessions:  []SessionActivity{{SessionID: "theirs"}, {SessionID: "mine"}, {SessionID: ""}},
		Restarted: []RestartedSession{{SessionID: "theirs"}, {SessionID: "mine2"}}}
	b.ownSessions("claude-2", act)
	if len(act.Sessions) != 2 || act.Sessions[0].SessionID != "mine" || len(act.Restarted) != 1 || act.Restarted[0].SessionID != "mine2" {
		t.Fatalf("kept %+v / %+v", act.Sessions, act.Restarted)
	}
	if b.owners.claim("mine", "claude-1") {
		t.Fatal("claude-2's reported session not claimed for it")
	}
}

// An MCP session id named by another agent is refused: ending it would
// abandon the owner's runs.
func TestMCPSessionOfAnotherAgentIsRefused(t *testing.T) {
	_, hook := hookRig(t)
	call := func(method, agent, session, body string) *http.Response {
		req, _ := http.NewRequest(method, hook.URL+"/mcp", strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+tok(agent))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Accept", "application/json, text/event-stream")
		if session != "" {
			req.Header.Set(mcpSessionHeader, session)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = io.Copy(io.Discard, resp.Body)
		resp.Body.Close()
		return resp
	}
	resp := call("POST", "claude-1", "", `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"t","version":"1"}}}`)
	id := resp.Header.Get(mcpSessionHeader)
	if id == "" {
		t.Fatalf("no MCP session: %d", resp.StatusCode)
	}
	if resp := call("POST", "claude-1", id, `{"jsonrpc":"2.0","method":"notifications/initialized"}`); resp.StatusCode >= 300 {
		t.Fatalf("owner: %d", resp.StatusCode)
	}
	if resp := call("DELETE", "claude-2", id, ""); resp.StatusCode != http.StatusForbidden {
		t.Fatalf("claude-2 ending claude-1's MCP session: %d, want 403", resp.StatusCode)
	}
	if resp := call("POST", "claude-1", id, `{"jsonrpc":"2.0","id":2,"method":"tools/list"}`); resp.StatusCode != http.StatusOK {
		t.Fatalf("owner after the refused DELETE: %d", resp.StatusCode)
	}
}
