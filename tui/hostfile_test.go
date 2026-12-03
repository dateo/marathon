package main

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"syscall"
	"testing"
	"testing/iotest"
)

func fileTree(t *testing.T) (repos string, binds []bindMount) {
	t.Helper()
	tmp, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	repos = filepath.Join(tmp, "repos")
	for _, d := range []string{filepath.Join(repos, "a"), filepath.Join(tmp, "outside")} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for p, c := range map[string]string{filepath.Join(repos, "a", "b.go"): "x", filepath.Join(tmp, "outside", "secret"): "s"} {
		if err := os.WriteFile(p, []byte(c), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink(filepath.Join(tmp, "outside"), filepath.Join(repos, "x")); err != nil {
		t.Fatal(err)
	}
	return repos, []bindMount{{Source: repos, Target: "/home/u/src/repos"}}
}

func TestResolveFileInMount(t *testing.T) {
	repos, binds := fileTree(t)
	source, rel, ok := resolveFile(binds, "/home/u/src/repos/a/b.go")
	if !ok || source != repos || rel != "a/b.go" {
		t.Fatalf("got %q %q %v", source, rel, ok)
	}
	if status, body, ok := readHostFile(source, rel); !ok || status != "ok" || string(body) != "x" {
		t.Fatalf("read: %q %q %v", status, body, ok)
	}
}

func TestResolveFileSymlinkOutOfMount(t *testing.T) {
	_, binds := fileTree(t)
	source, rel, ok := resolveFile(binds, "/home/u/src/repos/x/secret")
	if !ok {
		t.Fatal("path is under the mount")
	}
	if status, body, ok := readHostFile(source, rel); ok {
		t.Fatalf("read on host: %q %q", status, body)
	}
}

func TestResolveFileNotMounted(t *testing.T) {
	_, binds := fileTree(t)
	if _, _, ok := resolveFile(binds, "/tmp/out.html"); ok {
		t.Fatal("unmounted path resolved")
	}
}

func TestResolveFileLongestTarget(t *testing.T) {
	repos, binds := fileTree(t)
	inner := filepath.Join(filepath.Dir(repos), "outside")
	binds = append(binds, bindMount{Source: inner, Target: "/home/u/src/repos/x"})
	source, rel, ok := resolveFile(binds, "/home/u/src/repos/x/secret")
	if !ok || source != inner || rel != "secret" {
		t.Fatalf("longest mount not used: %q %q %v", source, rel, ok)
	}
	if _, _, ok := resolveFile(binds[:1], "/home/u/src/reposX/a/b.go"); ok {
		t.Fatal("reposX matched repos")
	}
}

func TestReadHostFileStatus(t *testing.T) {
	repos, _ := fileTree(t)
	big := bytes.Repeat([]byte("a"), maxFileBytes+1)
	if err := os.WriteFile(filepath.Join(repos, "big"), big, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := syscall.Mkfifo(filepath.Join(repos, "fifo"), 0o644); err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		rel, status string
		ok          bool
	}{
		{"a/b.go", "ok", true},
		{"a/none", "", false}, // missing: exec decides
		{"a", "error", true},  // directory
		{"big", "too-large", true},
		{"fifo", "error", true}, // must not hang
		{"x/secret", "", false}, // symlink out of the mount
	}
	for _, c := range cases {
		status, _, ok := readHostFile(repos, c.rel)
		if status != c.status || ok != c.ok {
			t.Errorf("%s: got %q %v, want %q %v", c.rel, status, ok, c.status, c.ok)
		}
	}
}

func TestFileCommand(t *testing.T) {
	got, ok := fileCommand("claude-1", "/tmp/a b")
	want := []string{"compose", "exec", "-T", "claude-1", "cat", "--", "/tmp/a b"}
	if !ok || !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v %v", got, ok)
	}
	for _, c := range [][2]string{{"x;rm", "/a"}, {"claude-1", "rel"}, {"claude-1", "/a/../b"}} {
		if _, ok := fileCommand(c[0], c[1]); ok {
			t.Errorf("accepted %v", c)
		}
	}
}

func TestReadCapped(t *testing.T) {
	if d, err := readCapped(bytes.NewReader(make([]byte, 5<<20)), 5<<20); err != nil || len(d) != 5<<20 {
		t.Fatal("exactly 5 MB must be ok")
	}
	if _, err := readCapped(bytes.NewReader(make([]byte, 5<<20+1)), 5<<20); !errors.Is(err, errTooLarge) {
		t.Fatal("5 MB + 1 must be too large")
	}
	boom := errors.New("boom")
	if _, err := readCapped(iotest.ErrReader(boom), 10); !errors.Is(err, boom) {
		t.Fatalf("read error lost: %v", err)
	}
}
