package main

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"
	"time"
)

func TestMCPAdmin(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	get := func() map[string]any {
		req, _ := http.NewRequest(http.MethodGet, h.ui.URL+"/api/mcp", nil)
		req.Header.Set("Authorization", "Bearer ui")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		var out map[string]any
		_ = json.NewDecoder(resp.Body).Decode(&out)
		return out
	}

	// Relays report their servers; one agent's relay is older (no "mcp" feature).
	h.post(ctx, h.hook.URL, "/relay/activity", "hook", map[string]any{"agent": "claude-1", "features": []string{"interrupt", "mcp"}, "sessions": []any{}}, nil)
	h.post(ctx, h.hook.URL, "/relay/activity", "hook", map[string]any{"agent": "claude-2", "features": []string{"interrupt"}, "sessions": []any{}}, nil)
	h.post(ctx, h.hook.URL, "/relay/mcp", "hook", map[string]any{"agent": "claude-1", "checkedAt": 1, "managed": true,
		"servers": []map[string]any{{"name": "gitlab", "status": "connected", "source": "stack"}, {"name": "mine", "status": "failed", "source": "agent"}}}, nil)
	// A local-model agent never sees the stack list: the broker marks it local.
	h.b.llm = newLLMGateway("", "", "", []string{"LLM_TOKEN_LOCAL_1=local-token"})
	h.post(ctx, h.hook.URL, "/relay/mcp", "hook", map[string]any{"agent": "claude-local-1", "checkedAt": 1, "managed": false,
		"servers": []map[string]any{{"name": "phei", "status": "connected", "source": "agent"}}}, nil)
	out := get()
	agents, _ := out["agents"].([]any)
	if len(agents) != 2 || agents[0].(map[string]any)["agent"] != "claude-1" || agents[1].(map[string]any)["agent"] != "claude-local-1" {
		t.Fatalf("agents %v", out["agents"])
	}
	if agents[0].(map[string]any)["local"] != false || agents[1].(map[string]any)["local"] != true {
		t.Fatalf("local flags %v", out["agents"])
	}
	if older, _ := out["olderRelays"].([]any); len(older) != 1 || older[0] != "claude-2" {
		t.Fatalf("olderRelays %v", out["olderRelays"])
	}

	// Saving needs a host worker and a valid list; the worker gets the list as job data.
	list := map[string]any{"hash": "abc", "servers": []map[string]any{
		{"name": "gitlab", "enabled": true, "config": map[string]any{"type": "http", "url": "http://gitlab-mcp:8000/mcp"}}}}
	if resp, _ := h.post(ctx, h.ui.URL, "/api/mcp/save", "ui", list, nil); resp.StatusCode != http.StatusConflict {
		t.Fatalf("save without worker: %d", resp.StatusCode)
	}
	h.b.host.mu.Lock()
	h.b.host.polledAt = time.Now()
	h.b.host.mu.Unlock()
	bad := map[string]any{"servers": []map[string]any{{"name": "a b", "config": map[string]any{"type": "http", "url": "http://x"}}}}
	if resp, _ := h.post(ctx, h.ui.URL, "/api/mcp/save", "ui", bad, nil); resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("bad name: %d", resp.StatusCode)
	}
	if resp, _ := h.post(ctx, h.ui.URL, "/api/mcp/save", "ui", list, nil); resp.StatusCode != http.StatusAccepted {
		t.Fatalf("save: %d", resp.StatusCode)
	}
	req, _ := http.NewRequest(http.MethodGet, h.ui.URL+"/host/next", nil)
	req.Header.Set("Authorization", "Bearer ui")
	resp, err := http.DefaultClient.Do(req)
	if err != nil || resp.StatusCode != 200 {
		t.Fatalf("host next: %v %v", err, resp)
	}
	var job struct {
		Action string          `json:"action"`
		Data   json.RawMessage `json:"data"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&job)
	resp.Body.Close()
	var data struct {
		Hash    string `json:"hash"`
		Servers []struct{ Name string }
	}
	_ = json.Unmarshal(job.Data, &data)
	if job.Action != "mcp_save" || data.Hash != "abc" || len(data.Servers) != 1 || data.Servers[0].Name != "gitlab" {
		t.Fatalf("job %s %s", job.Action, job.Data)
	}

	// Check now goes only to relays that can do it.
	h.b.store.mu.Lock()
	h.b.store.relaySeen["claude-1"], h.b.store.relaySeen["claude-2"] = time.Now(), time.Now()
	h.b.store.mu.Unlock()
	_, asked := h.post(ctx, h.ui.URL, "/api/mcp/check", "ui", map[string]any{}, nil)
	if a, _ := asked["asked"].([]any); len(a) != 1 || a[0] != "claude-1" {
		t.Fatalf("asked %v", asked)
	}
	// Removing an agent's own server goes through its relay; older relays are refused.
	if resp, _ := h.post(ctx, h.ui.URL, "/api/mcp/remove", "ui", map[string]any{"agent": "claude-2", "name": "mine"}, nil); resp.StatusCode != http.StatusConflict {
		t.Fatalf("remove on older relay: %d", resp.StatusCode)
	}
	seen := fakeRelay(t, h, "claude-1", func(map[string]any) map[string]any { return map[string]any{"ok": true} })
	if d := <-seen; d["kind"] != "mcp_check" { // the queued check comes first
		t.Fatalf("delivery %v", d)
	}
	seen = fakeRelay(t, h, "claude-1", func(map[string]any) map[string]any { return map[string]any{"ok": true} })
	if resp, out := h.post(ctx, h.ui.URL, "/api/mcp/remove", "ui", map[string]any{"agent": "claude-1", "name": "mine"}, nil); resp.StatusCode != 200 {
		t.Fatalf("remove: %d %v", resp.StatusCode, out)
	}
	if d := <-seen; d["kind"] != "mcp_remove" || d["text"] != "mine" {
		t.Fatalf("delivery %v", d)
	}
}
