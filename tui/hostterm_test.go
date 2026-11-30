package main

import (
	"strings"
	"testing"
)

// TestTermCommand: the terminal attaches tmux (whole session or one pane), or,
// in login mode, runs claude auth login as stackctl's Setup tab does; anything
// else runs nothing.
func TestTermCommand(t *testing.T) {
	cases := []struct {
		req  termReq
		want string // "" = refused
	}{
		{termReq{ID: "t1", Agent: "claude-1"}, "compose exec claude-1 bash -c " + viewScript + " view t1"},
		{termReq{ID: "t1", Agent: "claude-1", Pane: "%3"}, "compose exec claude-1 bash -c " + viewScript + " view t1 %3"},
		{termReq{ID: "t1", Agent: "claude-2", Mode: "login"}, "compose exec claude-2 claude auth login"},
		{termReq{ID: "t1", Agent: "claude-2", Mode: "login", Pane: "%3"}, ""},
		{termReq{ID: "t1", Agent: "claude-2", Mode: "shell"}, ""},
		{termReq{ID: "t1", Agent: "evil; rm -rf /", Mode: "login"}, ""},
		{termReq{ID: "a b;x", Agent: "claude-1"}, ""}, // the view id reaches tmux: plain characters only
	}
	for _, c := range cases {
		args, ok := termCommand(c.req)
		got := strings.Join(args, " ")
		if c.want == "" {
			if ok {
				t.Errorf("%+v: ran %q", c.req, got)
			}
			continue
		}
		if !ok || got != c.want {
			t.Errorf("%+v: %q, want prefix %q", c.req, got, c.want)
		}
	}
}
