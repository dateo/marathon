package main

import (
	"bytes"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"testing"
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
	host, ok, err := resolveFile(binds, "/home/u/src/repos/a/b.go")
	if err != nil || !ok || host != filepath.Join(repos, "a", "b.go") {
		t.Fatalf("got %q %v %v", host, ok, err)
	}
}

func TestResolveFileSymlinkOutOfMount(t *testing.T) {
	_, binds := fileTree(t)
	host, ok, _ := resolveFile(binds, "/home/u/src/repos/x/secret")
	if ok || host != "" {
		t.Fatalf("read on host: %q %v", host, ok)
	}
}

func TestResolveFileMissing(t *testing.T) {
	_, binds := fileTree(t)
	_, ok, err := resolveFile(binds, "/home/u/src/repos/a/none")
	if ok || !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("got %v %v", ok, err)
	}
}

func TestResolveFileNotMounted(t *testing.T) {
	_, binds := fileTree(t)
	if _, ok, _ := resolveFile(binds, "/tmp/out.html"); ok {
		t.Fatal("unmounted path resolved")
	}
}

func TestResolveFileLongestTarget(t *testing.T) {
	repos, binds := fileTree(t)
	inner := filepath.Join(filepath.Dir(repos), "outside")
	binds = append(binds, bindMount{Source: inner, Target: "/home/u/src/repos/x"})
	host, ok, err := resolveFile(binds, "/home/u/src/repos/x/secret")
	if err != nil || !ok || host != filepath.Join(inner, "secret") {
		t.Fatalf("longest mount not used: %q %v %v", host, ok, err)
	}
	if _, ok, _ := resolveFile(binds[:1], "/home/u/src/reposX/a/b.go"); ok {
		t.Fatal("reposX matched repos")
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
	if d, ok := readCapped(bytes.NewReader(make([]byte, 5<<20)), 5<<20); !ok || len(d) != 5<<20 {
		t.Fatal("exactly 5 MB must be ok")
	}
	if _, ok := readCapped(bytes.NewReader(make([]byte, 5<<20+1)), 5<<20); ok {
		t.Fatal("5 MB + 1 must be too large")
	}
}
