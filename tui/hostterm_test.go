package main

import (
	"os"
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

// TestTermCleanupCommand: killing the docker CLI does not end the tmux client
// in the container (docker exec outlives its client), so a closed terminal
// ends its view session explicitly. Login terminals have no view to end.
func TestTermCleanupCommand(t *testing.T) {
	cases := []struct {
		req  termReq
		want string // "" = nothing to clean up
	}{
		{termReq{ID: "t1", Agent: "claude-1"}, "compose exec -T claude-1 tmux kill-session -t =view-t1"},
		{termReq{ID: "t1", Agent: "claude-1", Pane: "%3"}, "compose exec -T claude-1 tmux kill-session -t =view-t1"},
		{termReq{ID: "t1", Agent: "claude-2", Mode: "login"}, ""},
		{termReq{ID: "a b;x", Agent: "claude-1"}, ""},
	}
	for _, c := range cases {
		got := strings.Join(termCleanupCommand(c.req), " ")
		if got != c.want {
			t.Errorf("%+v: %q, want %q", c.req, got, c.want)
		}
	}
}

// TestViewGuard: in a web terminal view the session-switching keys stay in the
// view (a client that leaves it cannot be ended when its tab closes); the
// running server gets the guard on every attach, a new one from tmux.conf.
func TestViewGuard(t *testing.T) {
	conf, err := os.ReadFile("../agents/tmux.conf")
	if err != nil {
		t.Fatal(err)
	}
	keys := map[string]bool{}
	for _, line := range strings.Split(viewGuard, "\n") {
		cmd := strings.TrimSuffix(strings.TrimPrefix(line, "tmux "), " 2>/dev/null || true")
		if !strings.Contains(string(conf), cmd+"\n") {
			t.Errorf("tmux.conf lacks %q", cmd)
		}
		if !strings.Contains(claudeKeyBinding, line) {
			t.Errorf("claudeKeyBinding lacks %q", line)
		}
		f := strings.Fields(cmd)
		if !strings.Contains(cmd, "#{m:view-*,#{session_name}}") {
			t.Errorf("%q does not check for a view", cmd)
		}
		// choose-tree expands its filter without a client: #{client_session}
		// is empty there, nothing matches and tmux lists every session.
		if strings.Contains(cmd, "client_session") {
			t.Errorf("%q filters on #{client_session}, which choose-tree cannot see", cmd)
		}
		// A choose-tree template replaces only its first %%.
		if strings.Count(cmd, "%%") > 1 && strings.Contains(cmd, "choose-tree") {
			t.Errorf("%q uses %%%% more than once in a choose-tree template", cmd)
		}
		key := f[1]
		if key == "-n" { // the root table (mouse)
			key = f[2]
		}
		keys[strings.Trim(key, "'")] = true
	}
	for _, k := range []string{"(", ")", "L", "s", "D", "w", "$", "MouseDown3StatusLeft"} {
		if !keys[k] {
			t.Errorf("%s is not guarded", k)
		}
	}
	// The session menu dims what would leave the view; its other items stay.
	for _, item := range []string{"Next", "Previous", "Rename", "New Session"} {
		if !strings.Contains(viewGuard, "'#{?#{m:view-*,#{session_name}},-,}"+item+"'") {
			t.Errorf("the session menu does not dim %s in a view", item)
		}
	}
}
