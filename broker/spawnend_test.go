package main

import (
	"testing"
	"time"
)

func TestSessionTask(t *testing.T) {
	for _, c := range []struct {
		s    SessionActivity
		want string
	}{
		{SessionActivity{Task: "k_00000000000000aa", Cwd: "/x"}, "k_00000000000000aa"},
		{SessionActivity{Cwd: "/home/d/src/r/research-platform.worktrees/k_fb19acdd6bebc030"}, "k_fb19acdd6bebc030"},
		{SessionActivity{Cwd: "/home/d/src/r/app.worktrees/k_fb19acdd6bebc030/sub"}, "k_fb19acdd6bebc030"},
		{SessionActivity{Cwd: "/home/d/src/r/k_fb19acdd6bebc030"}, ""},
		{SessionActivity{Cwd: "/home/d/src/r/app"}, ""},
	} {
		if got := sessionTask(c.s); got != c.want {
			t.Errorf("%+v: %q, want %q", c.s, got, c.want)
		}
	}
}

func TestFinishedSpawnsEnd(t *testing.T) {
	now := time.Unix(100000, 0)
	idle := func(sid, task string, idleFor time.Duration) SessionActivity {
		return SessionActivity{SessionID: sid, Pane: "%1", Proc: "1:2", Status: "idle", Task: task, Since: now.Add(-idleFor).Unix()}
	}
	busy := idle("s-busy", "k_done", time.Hour)
	busy.Status = "busy"
	shell := idle("s-shell", "k_done", time.Hour)
	shell.Shells = 1
	acts := []*Activity{
		{Agent: "claude-1", Features: []string{"end"}, Sessions: []SessionActivity{
			idle("s-done", "k_done", 20*time.Minute),
			idle("s-failed", "k_failed", 20*time.Minute),
			idle("s-young", "k_done", 5*time.Minute), // the leader may still ask a follow-up
			idle("s-open", "k_open", time.Hour),      // task not finished
			idle("s-mine", "", time.Hour),            // not a spawned session
			busy, shell,
		}},
		{Agent: "claude-2", Sessions: []SessionActivity{idle("s-old-relay", "k_done", time.Hour)}}, // relay cannot end
	}
	finished := map[string]time.Duration{"k_done": spawnEndIdle, "k_failed": spawnEndIdle}
	var e spawnEnder
	got := e.finishedSpawns(acts, finished, now)
	if len(got) != 2 || got[0].Session != "s-done" || got[1].Session != "s-failed" {
		t.Fatalf("got %+v", got)
	}
	if d := got[0]; d.Kind != "end" || d.Agent != "claude-1" || d.Pane != "%1" || d.Proc != "1:2" || d.Task != "k_done" {
		t.Errorf("delivery %+v", d)
	}
	// Not asked again while the relay works on it; asked again after spawnEndRetry,
	// when the young one has sat idle long enough too.
	if again := e.finishedSpawns(acts, finished, now.Add(time.Minute)); len(again) != 0 {
		t.Errorf("asked again at once: %+v", again)
	}
	again := e.finishedSpawns(acts, finished, now.Add(spawnEndRetry+time.Second))
	if len(again) != 3 || again[2].Session != "s-young" {
		t.Errorf("after the retry time: %+v", again)
	}
}

// TestMovedSpawnEndsSoon: a session whose task moved to another agent ends
// after spawnMovedIdle, not spawnEndIdle.
func TestMovedSpawnEndsSoon(t *testing.T) {
	now := time.Unix(100000, 0)
	s := func(sid string, idleFor time.Duration) SessionActivity {
		return SessionActivity{SessionID: sid, Pane: "%1", Status: "idle", Task: "k_moved", Since: now.Add(-idleFor).Unix()}
	}
	acts := []*Activity{{Agent: "claude-1", Features: []string{"end"}, Sessions: []SessionActivity{s("s-pushing", time.Minute)}}}
	finished := map[string]time.Duration{"k_moved": spawnMovedIdle}
	var e spawnEnder
	if got := e.finishedSpawns(acts, finished, now); len(got) != 0 {
		t.Fatalf("ended while it may still push: %+v", got)
	}
	acts[0].Sessions = []SessionActivity{s("s-handed-over", 3*time.Minute)}
	if got := e.finishedSpawns(acts, finished, now); len(got) != 1 || got[0].Session != "s-handed-over" {
		t.Fatalf("got %+v", got)
	}
}
