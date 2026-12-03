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

func TestApprovalsMatchIDPrefixAndName(t *testing.T) {
	id := "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	a := newApprovals()
	a.add(id, "web")
	for _, ref := range []string{id, id[:12], "web", "/web"} {
		if !a.has(ref) {
			t.Errorf("has(%q) = false, want true", ref)
		}
	}
	for _, ref := range []string{id[:11], "other", ""} {
		if a.has(ref) {
			t.Errorf("has(%q) = true, want false", ref)
		}
	}
}

func TestApprovalsFollowRenameAndRemove(t *testing.T) {
	id := "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	a := newApprovals()
	a.add(id, "/web")
	if !a.hasID(id) || a.hasID(id[:12]) {
		t.Error("hasID must match the full ID only")
	}

	a.rename("web", "api")
	if a.has("web") {
		t.Error("the old name is still approved after a rename")
	}
	if !a.has("api") || !a.has(id) {
		t.Error("the renamed container lost its approval")
	}

	a.rename(id[:12], "/db")
	if a.has("api") || !a.has("db") {
		t.Error("a rename by short ID did not move the name")
	}

	a.remove("db")
	for _, ref := range []string{"db", id, id[:12]} {
		if a.has(ref) {
			t.Errorf("has(%q) after remove = true", ref)
		}
	}

	a.add(id, "web")
	a.remove(id)
	if a.has("web") {
		t.Error("removing by ID kept the name")
	}
}
