package main

import (
	"bytes"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/creack/pty"
)

// TestViewScript runs the web terminal's script against a real, isolated tmux
// server: the view is its own grouped session (switching it leaves "code"
// alone), and tmux reports its active pane as the terminal title.
func TestViewScript(t *testing.T) {
	if _, err := exec.LookPath("tmux"); err != nil {
		t.Skip("tmux not installed")
	}
	dir := t.TempDir()
	env := append(os.Environ(), "TMUX_TMPDIR="+dir, "TMUX=", "TERM=xterm-256color")
	tmux := func(args ...string) string {
		t.Helper()
		cmd := exec.Command("tmux", args...)
		cmd.Env = env
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("tmux %v: %v %s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	t.Cleanup(func() { c := exec.Command("tmux", "kill-server"); c.Env = env; _ = c.Run() })
	tmux("new-session", "-d", "-s", "code", "-n", "one", "sleep 600")
	second := tmux("new-window", "-d", "-t", "code", "-n", "two", "-P", "-F", "#{pane_id}", "sleep 600")
	before := tmux("display-message", "-p", "-t", "code", "#{window_name}")

	cmd := exec.Command("bash", "-c", viewScript, "view", "t42", second)
	cmd.Env = env
	f, err := pty.StartWithSize(cmd, &pty.Winsize{Rows: 24, Cols: 80})
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	done := make(chan struct{})
	go func() {
		buf := make([]byte, 4096)
		for {
			n, err := f.Read(buf)
			out.Write(buf[:n])
			if err != nil {
				close(done)
				return
			}
		}
	}()

	deadline := time.Now().Add(5 * time.Second)
	for !strings.Contains(out.String(), "stack-pane:"+second) && time.Now().Before(deadline) {
		time.Sleep(50 * time.Millisecond)
	}
	if !strings.Contains(out.String(), "stack-pane:"+second) {
		t.Fatalf("no title with the active pane; output %q", out.String())
	}
	if got := tmux("display-message", "-p", "-t", "view-t42", "#{session_group}|#{pane_id}"); got != "code|"+second {
		t.Fatalf("view session: %q", got)
	}
	if got := tmux("display-message", "-p", "-t", "code", "#{window_name}"); got != before {
		t.Fatalf("code moved from %q to %q", before, got)
	}

	f.Close()
	_ = cmd.Process.Kill()
	<-done
	deadline = time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		c := exec.Command("tmux", "has-session", "-t", "view-t42")
		c.Env = env
		if c.Run() != nil {
			return // gone with its last client
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatal("view session outlived its client")
}

// TestViewScriptLeavesNothingBehind: when the view cannot attach (no
// terminal) or its pane is gone, no view-* session is left in the agent.
func TestViewScriptLeavesNothingBehind(t *testing.T) {
	if _, err := exec.LookPath("tmux"); err != nil {
		t.Skip("tmux not installed")
	}
	env := append(os.Environ(), "TMUX_TMPDIR="+t.TempDir(), "TMUX=", "TERM=xterm-256color")
	run := func(args ...string) (string, error) {
		cmd := exec.Command(args[0], args[1:]...)
		cmd.Env = env
		out, err := cmd.CombinedOutput()
		return string(out), err
	}
	t.Cleanup(func() { _, _ = run("tmux", "kill-server") })
	if out, err := run("tmux", "new-session", "-d", "-s", "code", "sleep 600"); err != nil {
		t.Fatal(err, out)
	}
	// No terminal: attach fails.
	if _, err := run("bash", "-c", viewScript, "view", "notty"); err == nil {
		t.Fatal("attach without a terminal succeeded")
	}
	// A pane that is gone: refused before anything is created.
	if out, err := run("bash", "-c", viewScript, "view", "gone", "%999"); err == nil || !strings.Contains(out, "pane %999 is gone") {
		t.Fatalf("gone pane: %v %q", err, out)
	}
	out, _ := run("tmux", "list-sessions", "-F", "#{session_name}")
	if strings.Contains(out, "view-") {
		t.Fatalf("left behind: %q", out)
	}
}
