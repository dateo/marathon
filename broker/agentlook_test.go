package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestAgentLookSaveAndShow(t *testing.T) {
	dir := t.TempDir()
	b := &Broker{looks: newAgentLooks(dir)}
	put := func(body string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		b.handleAgentLook(w, httptest.NewRequest(http.MethodPut, "/api/agents/look", strings.NewReader(body)))
		return w
	}
	if w := put(`{"agent":"claude-1","name":"  Ops   Bot ","icon":"claude"}`); w.Code != http.StatusOK {
		t.Fatalf("save: %d %s", w.Code, w.Body)
	}
	if got := b.lookOf("claude-1", nil); got["name"] != "Ops Bot" || got["icon"] != "claude" || got["from"] != "set" {
		t.Fatalf("look: %v", got)
	}
	// Kept across restarts.
	if got := newAgentLooks(dir).get("claude-1"); got.Name != "Ops Bot" {
		t.Fatalf("reloaded: %+v", got)
	}
	for _, bad := range []string{`{"agent":"claude-1","icon":"openai"}`, `{"agent":"claude-1","icon":"ai "}`, `{"agent":"claude-1","name":"<b>x</b>"}`,
		`{"agent":"../x","name":"x"}`, `{"agent":"claude-1","name":"` + strings.Repeat("a", 41) + `"}`} {
		if w := put(bad); w.Code != http.StatusBadRequest {
			t.Errorf("%s: %d", bad, w.Code)
		}
	}
	// An empty look goes back to AGENT_N_LABEL, then to the id.
	put(`{"agent":"claude-1"}`)
	if got := b.lookOf("claude-1", map[string]string{"alias": "Reviewer"}); got["name"] != "Reviewer" || got["from"] != "env" {
		t.Fatalf("alias: %v", got)
	}
	if got := b.lookOf("claude-1", map[string]string{"alias": "claude-1"}); got["name"] != "" || got["from"] != "" {
		t.Fatalf("id: %v", got)
	}
	var m map[string]agentLook
	raw, _ := json.Marshal(newAgentLooks(dir).m)
	_ = json.Unmarshal(raw, &m)
	if len(m) != 0 {
		t.Fatalf("cleared look still stored: %s", raw)
	}
}
