package main

import "testing"

// The local-model agents (claude-local-N) are agents like claude-N: their
// containers, terminals and sessions show in the stack.
func TestLocalAgentNames(t *testing.T) {
	for name, want := range map[string]bool{"claude-3": true, "claude-local-1": true, "claude-local-x": false, "session-broker": false, "claude-": false} {
		if got := agentRe.MatchString(name); got != want {
			t.Errorf("agentRe(%q) = %v", name, got)
		}
		if got := termAgentRe.MatchString(name); got != want {
			t.Errorf("termAgentRe(%q) = %v", name, got)
		}
	}
}
