package main

import "testing"

func TestAgentFrom(t *testing.T) {
	tests := []struct {
		name  string
		names []string
		want  string
	}{
		{"compose name", []string{"marathon-claude-2-1.marathon_docker-net."}, "claude-2"},
		{"bare name", []string{"claude-12."}, "claude-12"},
		{"local agent", []string{"marathon-claude-local-1-1.x."}, ""},
		{"not an agent", []string{"marathon-dind-1.x."}, ""},
		{"nil", nil, ""},
		{"first name that yields an agent", []string{"marathon-dind-1.x.", "marathon-claude-3-1.x."}, "claude-3"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := agentFrom(tt.names); got != tt.want {
				t.Errorf("agentFrom(%v) = %q, want %q", tt.names, got, tt.want)
			}
		})
	}
}

func TestApprovalsAreByAgentAndFullID(t *testing.T) {
	id := "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	a := newApprovals()
	a.add("claude-1", id)
	if !a.has("claude-1", id) {
		t.Error("the approved container is not approved")
	}
	for _, c := range [][2]string{{"claude-2", id}, {"claude-1", id[:12]}, {"claude-1", "web"}, {"", id}} {
		if a.has(c[0], c[1]) {
			t.Errorf("has(%q, %q) = true, want false", c[0], c[1])
		}
	}
	a.remove(id)
	if a.has("claude-1", id) {
		t.Error("a removed container is still approved")
	}
}
