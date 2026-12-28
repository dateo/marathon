package main

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// gitRepo makes a repository with two commits of ok.txt and returns it with
// both commits.
func gitRepo(t *testing.T) (dir, first, second string) {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("needs git")
	}
	dir = t.TempDir()
	run := func(args ...string) string {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", dir, "-c", "user.email=t@example.invalid", "-c", "user.name=t"}, args...)...)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	run("init", "-q")
	_ = os.WriteFile(filepath.Join(dir, "ok.txt"), []byte("yes\n"), 0o644)
	run("add", ".")
	run("commit", "-qm", "good")
	first = run("rev-parse", "HEAD")
	_ = os.WriteFile(filepath.Join(dir, "ok.txt"), []byte("no\n"), 0o644)
	run("commit", "-qam", "broken")
	second = run("rev-parse", "HEAD")
	return dir, first, second
}

// fakeDocker puts a docker on PATH that answers what runCheck asks: the
// agent's container, its mounts (/repos is hostRepos), and run, which runs
// the command in the mounted work directory with sh.
func fakeDocker(t *testing.T, hostRepos string) {
	t.Helper()
	bin := t.TempDir()
	script := `#!/bin/sh
case "$1 $2" in
"compose ps") echo cid1; exit 0;;
"inspect --format") echo '[{"Type":"bind","Source":"` + hostRepos + `","Destination":"/repos"}]'; exit 0;;
esac
if [ "$1" = run ]; then
  work=""; while [ $# -gt 0 ]; do
    case "$1" in
      -v) work="${2%%:*}"; shift 2;;
      -c) shift; cd "$work" && exec sh -c "$1";;
      *) shift;;
    esac
  done
fi
exit 0
`
	if err := os.WriteFile(filepath.Join(bin, "docker"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
}

func TestRunCheck(t *testing.T) {
	repo, good, broken := gitRepo(t)
	fakeDocker(t, filepath.Dir(repo))
	w := &hostWorker{root: t.TempDir(), logf: t.Logf}
	ctx := context.Background()
	req := checkReq{ID: "c1", Task: "k_1", Agent: "claude-1", Root: "/repos/" + filepath.Base(repo), Command: "grep -q yes ok.txt && echo fine", Timeout: 60}

	req.Commit = good
	if out := w.runCheck(ctx, req); out.State != "pass" || out.Exit != 0 || out.Tail != "fine" {
		t.Fatalf("good commit: %+v", out)
	}
	req.Commit = broken
	req.Command = "grep yes ok.txt || { echo 'FAIL ok.txt'; exit 3; }"
	if out := w.runCheck(ctx, req); out.State != "fail" || out.Exit != 3 || !strings.Contains(out.Tail, "FAIL ok.txt") {
		t.Fatalf("broken commit: %+v", out)
	}
	req.Commit = "deadbeefdeadbeef"
	if out := w.runCheck(ctx, req); out.State != "error" || !strings.Contains(out.Error, "checking out") {
		t.Fatalf("unknown commit: %+v", out)
	}
	req.Commit, req.Root = good, "/elsewhere/repo"
	if out := w.runCheck(ctx, req); out.State != "error" || !strings.Contains(out.Error, "not under a bind mount") {
		t.Fatalf("outside the mounts: %+v", out)
	}
	for _, bad := range []checkReq{{Agent: "postgres", Root: "/repos/x", Commit: good, Command: "true"},
		{Agent: "claude-1", Root: "/repos/../etc", Commit: good, Command: "true"},
		{Agent: "claude-1", Root: "/repos/x", Commit: "HEAD; rm -rf /", Command: "true"}} {
		if out := w.runCheck(ctx, bad); out.State != "error" || out.Error != "the check request is not valid" {
			t.Fatalf("%+v: %+v", bad, out)
		}
	}

	// The agent's repository is only read: no worktree, no new ref.
	out, _ := exec.Command("git", "-C", repo, "worktree", "list").Output()
	refs, _ := exec.Command("git", "-C", repo, "for-each-ref").Output()
	if strings.Count(string(out), "\n") != 1 || strings.Count(string(refs), "\n") != 1 {
		t.Fatalf("the repository changed: %s %s", out, refs)
	}
}

func TestCheckDockerArgs(t *testing.T) {
	a := checkDockerArgs("stack-check-c1", "img:1", "/tmp/w", "go test ./...", 1000, 1000)
	for _, want := range [][]string{{"--user", "1000:1000"}, {"-v", "/tmp/w:/work"}, {"--cap-drop", "ALL"}, {"--entrypoint", "sh"}} {
		i := slices.Index(a, want[0])
		if i < 0 || a[i+1] != want[1] {
			t.Fatalf("%v missing in %v", want, a)
		}
	}
	if a[len(a)-3] != "img:1" || a[len(a)-2] != "-c" || a[len(a)-1] != "go test ./..." || slices.Contains(a, "--env-file") {
		t.Fatalf("args: %v", a)
	}
}

func TestTailBuffer(t *testing.T) {
	var b tailBuffer
	b.Write([]byte(strings.Repeat("a", checkOutputMax)))
	b.Write([]byte("\nend\n"))
	if len(b.b) != checkOutputMax || !strings.HasSuffix(b.tail(), "end") || len(b.tail()) > checkTailMax {
		t.Fatalf("kept %d, tail %d", len(b.b), len(b.tail()))
	}
}
