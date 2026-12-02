package main

import (
	"context"
	"net/http"
	"testing"
)

func dockerBody(over map[string]any) map[string]any {
	b := map[string]any{"agent": "claude-2", "action": "pull", "summary": "Pull alpine:3.20", "detail": "image alpine:3.20"}
	for k, v := range over {
		b[k] = v
	}
	return b
}

func TestDockerHookOffWithoutToken(t *testing.T) {
	h := newHarness(t)
	if resp, _ := h.post(context.Background(), h.hook.URL, "/hook/docker", "gate", dockerBody(nil), nil); resp.StatusCode != http.StatusNotFound {
		t.Fatalf("status %d", resp.StatusCode)
	}
}

func TestDockerHookRejectsBadToken(t *testing.T) {
	h := newHarness(t)
	h.b.cfg.DockerGateToken = "gate"
	// The agents' hook token must not open it.
	if resp, _ := h.post(context.Background(), h.hook.URL, "/hook/docker", "hook", dockerBody(nil), nil); resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("status %d", resp.StatusCode)
	}
}

func TestDockerHookRejectsBadAgent(t *testing.T) {
	h := newHarness(t)
	h.b.cfg.DockerGateToken = "gate"
	if resp, _ := h.post(context.Background(), h.hook.URL, "/hook/docker", "gate", dockerBody(map[string]any{"agent": "../x"}), nil); resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("status %d", resp.StatusCode)
	}
}

func TestDockerHookAllowAndDeny(t *testing.T) {
	h := newHarness(t)
	h.b.cfg.DockerGateToken = "gate"
	for _, tc := range []struct{ name, behavior string }{{"allow", "allow"}, {"deny", "deny"}} {
		done := make(chan map[string]any)
		go func() {
			_, out := h.post(context.Background(), h.hook.URL, "/hook/docker", "gate", dockerBody(nil), nil)
			done <- out
		}()
		it := h.waitItems(t, 1)[0]
		if it.Kind != "permission" || it.Tool != "Docker" || it.Agent != "claude-2" || it.Summary != "Pull alpine:3.20" || len(it.Suggestions) != 0 {
			t.Fatalf("item %+v", it)
		}
		if resp, _ := h.post(context.Background(), h.ui.URL, "/api/action", "ui", action(it.ID, tc.name, map[string]any{"reason": "no"}), nil); resp.StatusCode != 200 {
			t.Fatalf("action status %d", resp.StatusCode)
		}
		dec := (<-done)["hookSpecificOutput"].(map[string]any)["decision"].(map[string]any)
		if dec["behavior"] != tc.behavior {
			t.Fatalf("%s: decision %v", tc.name, dec)
		}
		if tc.name == "deny" && dec["message"] != "no" {
			t.Fatalf("deny message: %v", dec)
		}
		h.waitItems(t, 0)
	}
}

func TestDockerHookCallerGoneRemovesItem(t *testing.T) {
	h := newHarness(t)
	h.b.cfg.DockerGateToken = "gate"
	ctx, cancel := context.WithCancel(context.Background())
	go h.post(ctx, h.hook.URL, "/hook/docker", "gate", dockerBody(nil), nil)
	h.waitItems(t, 1)
	cancel()
	h.waitItems(t, 0)
}
