package main

import "testing"

// TestSortByAge: the newest session first by start time, whatever was active
// last; sessions that started together keep a fixed order.
func TestSortByAge(t *testing.T) {
	all := []Session{
		{Agent: "claude-1", ID: "old", Started: 100, LastActivity: 999},
		{Agent: "claude-2", ID: "b", Started: 200, LastActivity: 1},
		{Agent: "claude-1", ID: "new", Started: 300, LastActivity: 2},
		{Agent: "claude-2", ID: "a", Started: 200, LastActivity: 3},
	}
	sortByAge(all)
	var got string
	for _, s := range all {
		got += s.ID + " "
	}
	if got != "new a b old " {
		t.Fatalf("order %q", got)
	}
}
