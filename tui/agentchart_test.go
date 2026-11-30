package main

import "testing"

// claude-N is chart-N; the local-model agents follow the five as chart-6 …
// chart-8, as in the web UI, so claude-local-1 never looks like claude-1.
func TestAgentChart(t *testing.T) {
	for agent, want := range map[string]int{
		"claude-1": 1, "claude-5": 5, "claude-local-1": 6, "claude-local-2": 7, "claude-local-3": 8, "claude-local-4": 6, "claude": 8,
	} {
		if got := agentChart(agent); got != tChart[want-1] {
			t.Errorf("%s: got %v, want chart-%d %v", agent, got, want, tChart[want-1])
		}
	}
}
