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
