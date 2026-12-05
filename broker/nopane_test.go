package main

import (
	"bytes"
	"encoding/json"
	"log"
	"os"
	"strings"
	"testing"
)

// TestItemWithoutPaneIsLogged: a turn or an interrupted session without a tmux
// pane can only be dismissed, so the broker logs where it came from; the
// local-model agents, which never have a pane, are not logged.
func TestItemWithoutPaneIsLogged(t *testing.T) {
	var buf bytes.Buffer
	log.SetOutput(&buf)
	defer log.SetOutput(os.Stderr)
	s := NewStore()
	s.isLocal = func(agent string) bool { return agent == "claude-local-1" }
	s.Add(&entry{Item: Item{ID: "1", Kind: "idle", Agent: "claude-2", SessionID: "0123456789abcdef", Cwd: "/src/x"}})
	s.Add(&entry{Item: Item{ID: "2", Kind: "idle", Agent: "claude-2", SessionID: "s2", Pane: "%3"}})
	s.Add(&entry{Item: Item{ID: "3", Kind: "idle", Agent: "claude-local-1", SessionID: "s3"}})
	s.Add(&entry{Item: Item{ID: "4", Kind: "permission", Agent: "claude-2", SessionID: "s4"}})
	got := buf.String()
	if !strings.Contains(got, "claude-2: idle item without a tmux pane (session 0123456789abcdef in /src/x)") {
		t.Fatalf("log %q", got)
	}
	if strings.Count(got, "without a tmux pane") != 1 {
		t.Fatalf("logged more than the one item: %q", got)
	}
	a := Surface(&Item{ID: "1", Kind: "idle", Agent: "claude-2", SessionID: "0123456789abcdef"})
	js, _ := json.Marshal(a)
	if !strings.Contains(string(js), "session 01234567") {
		t.Fatalf("the flyout does not name the session: %s", js)
	}
}
