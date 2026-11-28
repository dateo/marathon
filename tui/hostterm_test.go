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
		{termReq{Agent: "claude-1"}, "compose exec claude-1 bash -c"},
		{termReq{Agent: "claude-1", Pane: "%3"}, "compose exec claude-1 bash -c"},
		{termReq{Agent: "claude-2", Mode: "login"}, "compose exec claude-2 claude auth login"},
		{termReq{Agent: "claude-2", Mode: "login", Pane: "%3"}, ""},
		{termReq{Agent: "claude-2", Mode: "shell"}, ""},
		{termReq{Agent: "evil; rm -rf /", Mode: "login"}, ""},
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
		if !ok || !strings.HasPrefix(got, c.want) {
			t.Errorf("%+v: %q, want prefix %q", c.req, got, c.want)
		}
	}
}
