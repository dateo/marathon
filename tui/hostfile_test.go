package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"syscall"
	"testing"
	"testing/iotest"
	"time"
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
		{"a", "dir", true},    // directory: a listing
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

// A directory comes back as its entries, folders first, with the host folder.
func TestReadHostDir(t *testing.T) {
	repos, _ := fileTree(t)
	status, body, ok := readHostFile(repos, ".")
	var l dirListing
	if !ok || status != "dir" || json.Unmarshal(body, &l) != nil {
		t.Fatalf("got %q %q %v", status, body, ok)
	}
	want := dirListing{Host: repos, Entries: []dirEntry{{Name: "a", Dir: true}, {Name: "x", Size: l.Entries[1].Size}}}
	if !reflect.DeepEqual(l, want) {
		t.Fatalf("got %+v, want %+v", l, want)
	}
}

func TestParseDirRecords(t *testing.T) {
	out := []byte("f\t12\tb.go\x00d\t4096\tsub dir\x00f\t1\tline\nbreak\x00")
	_, body, _ := dirStatus(parseDirRecords(out))
	var l dirListing
	if err := json.Unmarshal(body, &l); err != nil {
		t.Fatal(err)
	}
	want := []dirEntry{{Name: "sub dir", Dir: true}, {Name: "b.go", Size: 12}, {Name: "line\nbreak", Size: 1}}
	if !reflect.DeepEqual(l.Entries, want) || l.Host != "" {
		t.Fatalf("got %+v", l)
	}
}

func TestDirCommand(t *testing.T) {
	got := dirCommand("claude-1", "/tmp/a b")
	want := []string{"compose", "exec", "-T", "claude-1", "find", "/tmp/a b", "-mindepth", "1", "-maxdepth", "1", "-printf", `%y\t%s\t%f\0`}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v", got)
	}
}

// The file manager opens only a real folder inside the mount.
func TestHostDir(t *testing.T) {
	repos, _ := fileTree(t)
	if dir, err := hostDir(repos, "a"); err != nil || dir != filepath.Join(repos, "a") {
		t.Fatalf("a: %q %v", dir, err)
	}
	for _, rel := range []string{"x", "a/b.go", "none"} { // symlink out, a file, missing
		if dir, err := hostDir(repos, rel); err == nil {
			t.Errorf("%s: opened %q", rel, dir)
		}
	}
}

// A folder swapped after the check (for a symlink out of the mount, or for
// another folder) is refused right before the opener runs.
func TestRecheckHostDir(t *testing.T) {
	repos, _ := fileTree(t)
	dir, pin, err := pinHostDir(repos, "a")
	if err != nil {
		t.Fatal(err)
	}
	defer pin.Close()
	if err := recheckHostDir(repos, "a", dir, pin); err != nil {
		t.Fatalf("unchanged folder refused: %v", err)
	}
	a := filepath.Join(repos, "a")
	if err := os.Rename(a, a+".old"); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(filepath.Dir(repos), "outside"), a); err != nil {
		t.Fatal(err)
	}
	if err := recheckHostDir(repos, "a", dir, pin); err == nil {
		t.Error("a symlink out of the mount passed the recheck")
	}
	if err := os.Remove(a); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(a, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := recheckHostDir(repos, "a", dir, pin); err == nil {
		t.Error("another folder at the same path passed the recheck")
	}
}

// An opener that fails says why; one that keeps running has opened the folder.
func TestRunOpener(t *testing.T) {
	if status, body := runOpener(exec.Command("sh", "-c", "echo noise; echo 'xdg-open: no method available' >&2; exit 3"), time.Second); status != "error" || !strings.HasPrefix(string(body), "xdg-open: no method available") {
		t.Fatalf("failing opener: %q %q", status, body)
	}
	for _, sh := range []string{"exit 0", "sleep 5"} {
		if status, body := runOpener(exec.Command("sh", "-c", sh), 200*time.Millisecond); status != "ok" {
			t.Errorf("%s: %q %q", sh, status, body)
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
