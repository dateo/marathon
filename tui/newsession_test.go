package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// The first prompt reaches claude as one argument, after "--", exactly as typed,
// even when it starts with "-" (once read as an unknown option) or is long.
func TestNewSessionScriptPassesPromptSafely(t *testing.T) {
	bin := t.TempDir()
	out := filepath.Join(t.TempDir(), "args")
	// tmux: run the window's command (with a shell instead of exec bash -l);
	// claude: record its arguments.
	fakeTmux := `#!/bin/bash
[ "$1" = has-session ] && exit 1
[ "$1" = new-session ] || [ "$1" = new-window ] || exit 0
for last; do :; done
bash -c "${last/exec bash -l/true}"
echo "code:0.0 %0"
`
	fakeClaude := `#!/bin/bash
for a in "$@"; do printf '%s\0' "$a"; done > "` + out + `"
`
	for name, body := range map[string]string{"tmux": fakeTmux, "claude": fakeClaude} {
		if err := os.WriteFile(filepath.Join(bin, name), []byte(body), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	prompt := "---  Brief: it's \"quoted\", $HOME and `ticks`; a; b\nsecond line " + strings.Repeat("x", 20000)
	cmd := exec.Command("bash", "-c", newSessionScript, "newsession", t.TempDir(), prompt)
	cmd.Env = append(os.Environ(), "PATH="+bin+":"+os.Getenv("PATH"))
	if b, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("script: %v\n%s", err, b)
	}
	raw, err := os.ReadFile(out)
	if err != nil {
		t.Fatalf("claude did not run: %v", err)
	}
	args := strings.Split(strings.TrimSuffix(string(raw), "\x00"), "\x00")
	if len(args) != 2 || args[0] != "--" || args[1] != prompt {
		t.Fatalf("claude got %d args: %q…", len(args), args[0])
	}
	if left, _ := filepath.Glob("/tmp/stack-prompt-*"); len(left) > 0 {
		t.Fatalf("prompt files left behind: %v", left)
	}
}
