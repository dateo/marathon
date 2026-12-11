package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// File reads for the web UI: the broker queues a request, the host worker
// reads the file and posts the bytes back. A file under a bind mount of the
// agent is read on the host; anything else is read with docker compose exec.
// A directory comes back as a listing ("dir"), and with mode "open" a
// directory under a bind mount opens in the host's file manager.

const (
	maxFileBytes  = 5 << 20
	maxDirEntries = 2000
)

type fileReq struct {
	ID    string `json:"id"`
	Agent string `json:"agent"`
	Path  string `json:"path"`
	Mode  string `json:"mode,omitempty"` // "" reads, "open" opens on the host
}

// dirListing is the body of a "dir" answer.
type dirListing struct {
	Host    string     `json:"host,omitempty"` // the folder on the host, for a bind mount
	Entries []dirEntry `json:"entries"`
	More    bool       `json:"more,omitempty"` // cut at maxDirEntries
}

type dirEntry struct {
	Name string `json:"name"`
	Dir  bool   `json:"dir,omitempty"`
	Size int64  `json:"size"`
}

type bindMount struct{ Source, Target string }

func (w *hostWorker) fileLoop(ctx context.Context) {
	for ctx.Err() == nil {
		c, _ := newBrokerClient(w.env())
		if c == nil {
			sleepCtx(ctx, 30*time.Second)
			continue
		}
		var req fileReq
		pctx, cancel := context.WithTimeout(ctx, 35*time.Second)
		err := c.do(pctx, http.MethodGet, "/host/file-next?wait=25", nil, &req)
		cancel()
		if err != nil {
			if ctx.Err() == nil && !strings.Contains(err.Error(), "EOF") {
				sleepCtx(ctx, 5*time.Second)
			}
			continue
		}
		if req.ID != "" {
			go w.serveFile(ctx, c, req)
		}
	}
}

// postFile answers one request: the status in X-File-Status, the bytes (or
// for "error" the message) as the raw body.
func (c *brokerClient) postFile(ctx context.Context, id, status string, body []byte) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.base+"/host/file?id="+url.QueryEscape(id), bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+c.token)
	req.Header.Set("Content-Type", "application/octet-stream")
	req.Header.Set("X-File-Status", status)
	resp, err := c.http.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, resp.Body)
	if resp.StatusCode >= 300 {
		return errors.New(resp.Status)
	}
	return nil
}

func (w *hostWorker) serveFile(ctx context.Context, c *brokerClient, req fileReq) {
	rctx, cancel := context.WithTimeout(ctx, 12*time.Second) // below the broker's 15 s
	defer cancel()
	status, body := w.readFile(rctx, req)
	if err := c.postFile(ctx, req.ID, status, body); err != nil {
		w.logf("file %s %s: %v", req.Agent, req.Path, err)
	}
}

// readFile returns the X-File-Status and the body to post.
func (w *hostWorker) readFile(ctx context.Context, req fileReq) (string, []byte) {
	if _, ok := fileCommand(req.Agent, req.Path); !ok {
		return "error", []byte("not a valid agent or path")
	}
	if req.Mode == "open" {
		return w.openOnHost(ctx, req)
	}
	if binds, err := agentBinds(ctx, w.root, req.Agent); err == nil {
		if source, rel, ok := resolveFile(binds, req.Path); ok {
			if status, body, ok := readHostFile(source, rel); ok {
				return status, body
			}
		}
	}
	return w.execFile(ctx, req)
}

// readHostFile reads rel below a mount's source. The open goes through an
// os.Root, so a symlink swapped in by the agent can never lead out of the
// mount. ok is false when the file cannot be opened that way (missing, escape,
// no access): the caller then reads through exec, never on the host.
func readHostFile(source, rel string) (status string, body []byte, ok bool) {
	root, err := os.OpenRoot(source)
	if err != nil {
		return "", nil, false
	}
	defer root.Close()
	// O_NONBLOCK: opening a FIFO must not wait for a writer.
	f, err := root.OpenFile(rel, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return "", nil, false
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return "error", []byte(err.Error()), true
	}
	if !st.Mode().IsRegular() {
		if st.IsDir() {
			return listHostDir(f, filepath.Join(source, rel))
		}
		return "error", []byte("not a regular file"), true
	}
	data, err := readCapped(f, maxFileBytes)
	if err != nil {
		return readStatus(err)
	}
	return "ok", data, true
}

// readStatus maps a read error to a status: too large, or a plain error.
func readStatus(err error) (string, []byte, bool) {
	if errors.Is(err, errTooLarge) {
		return "too-large", nil, true
	}
	return "error", []byte(err.Error()), true
}

func (w *hostWorker) execFile(ctx context.Context, req fileReq) (string, []byte) {
	args, _ := fileCommand(req.Agent, req.Path)
	cmd := exec.CommandContext(ctx, "docker", args...)
	cmd.Dir = w.root
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.StdoutPipe()
	if err != nil {
		return "error", []byte(err.Error())
	}
	if err := cmd.Start(); err != nil {
		return "error", []byte(err.Error())
	}
	data, err := readCapped(out, maxFileBytes)
	if err != nil {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		status, body, _ := readStatus(err)
		return status, body
	}
	if err := cmd.Wait(); err != nil {
		msg := strings.TrimSpace(stderr.String())
		if strings.Contains(msg, "No such file") {
			return "missing", nil
		}
		if strings.Contains(msg, "Is a directory") {
			return w.execDir(ctx, req)
		}
		if msg == "" {
			msg = err.Error()
		}
		return "error", []byte(msg)
	}
	return "ok", data
}

// listHostDir answers "dir" for an open directory under a bind mount.
func listHostDir(f *os.File, host string) (string, []byte, bool) {
	ents, err := f.ReadDir(maxDirEntries + 1)
	if err != nil && !errors.Is(err, io.EOF) {
		return "error", []byte(err.Error()), true
	}
	l := dirListing{Host: host, Entries: []dirEntry{}}
	if len(ents) > maxDirEntries {
		ents, l.More = ents[:maxDirEntries], true
	}
	for _, e := range ents {
		d := dirEntry{Name: e.Name(), Dir: e.IsDir()}
		if info, err := e.Info(); err == nil && !d.Dir {
			d.Size = info.Size()
		}
		l.Entries = append(l.Entries, d)
	}
	return dirStatus(l)
}

func dirStatus(l dirListing) (string, []byte, bool) {
	sort.Slice(l.Entries, func(i, j int) bool {
		a, b := l.Entries[i], l.Entries[j]
		return a.Dir != b.Dir && a.Dir || a.Dir == b.Dir && a.Name < b.Name
	})
	body, err := json.Marshal(l)
	if err != nil {
		return "error", []byte(err.Error()), true
	}
	return "dir", body, true
}

// execDir lists a directory in the container: one "type<TAB>size<TAB>name"
// record per entry, NUL-terminated, so any name survives.
func (w *hostWorker) execDir(ctx context.Context, req fileReq) (string, []byte) {
	cmd := exec.CommandContext(ctx, "docker", dirCommand(req.Agent, req.Path)...)
	cmd.Dir = w.root
	out, err := cmd.Output()
	if err != nil {
		return "error", []byte(err.Error())
	}
	status, body, _ := dirStatus(parseDirRecords(out))
	return status, body
}

// dirCommand is the docker command line that lists a directory in an agent.
// The path is checked by fileCommand first; absolute, so find never takes it
// for an option.
func dirCommand(agent, path string) []string {
	return []string{"compose", "exec", "-T", agent, "find", path, "-mindepth", "1", "-maxdepth", "1", "-printf", `%y\t%s\t%f\0`}
}

func parseDirRecords(out []byte) dirListing {
	l := dirListing{Entries: []dirEntry{}}
	for _, rec := range bytes.Split(out, []byte{0}) {
		typ, rest, ok := bytes.Cut(rec, []byte{'\t'})
		size, name, ok2 := bytes.Cut(rest, []byte{'\t'})
		if !ok || !ok2 || len(name) == 0 {
			continue
		}
		if len(l.Entries) == maxDirEntries {
			l.More = true
			break
		}
		d := dirEntry{Name: string(name), Dir: string(typ) == "d"}
		if !d.Dir {
			d.Size, _ = strconv.ParseInt(string(size), 10, 64)
		}
		l.Entries = append(l.Entries, d)
	}
	return l
}

// openOnHost opens a directory under a bind mount in the host's file manager.
// The path is resolved first: a symlink the agent placed must not lead the
// file manager out of the mount.
func (w *hostWorker) openOnHost(ctx context.Context, req fileReq) (string, []byte) {
	binds, err := agentBinds(ctx, w.root, req.Agent)
	if err != nil {
		return "error", []byte(err.Error())
	}
	source, rel, ok := resolveFile(binds, req.Path)
	if !ok {
		return "error", []byte("this folder is not mapped from the host")
	}
	dir, pin, err := pinHostDir(source, rel)
	if err != nil {
		return "error", []byte(err.Error())
	}
	defer pin.Close()
	// The agent can change the mount at any time: right before the opener runs,
	// the path must still resolve to the very folder checked above.
	if err := recheckHostDir(source, rel, dir, pin); err != nil {
		return "error", []byte(err.Error())
	}
	return runOpener(exec.Command(fileManager(), dir), 3*time.Second)
}

// pinHostDir is hostDir with the folder held open (no symlink at its end), so
// recheckHostDir can tell whether the path still names the same folder.
func pinHostDir(source, rel string) (string, *os.File, error) {
	dir, err := hostDir(source, rel)
	if err != nil {
		return "", nil, err
	}
	fd, err := syscall.Open(dir, syscall.O_RDONLY|syscall.O_DIRECTORY|syscall.O_NOFOLLOW|syscall.O_CLOEXEC, 0)
	if err != nil {
		return "", nil, errors.New("the folder changed while it was checked")
	}
	return dir, os.NewFile(uintptr(fd), dir), nil
}

// recheckHostDir resolves the path again and refuses when it no longer leads
// to the pinned folder: a component swapped for a symlink, or the folder for
// another one, since pinHostDir checked it.
func recheckHostDir(source, rel, dir string, pin *os.File) error {
	again, err := hostDir(source, rel)
	if err != nil || again != dir {
		return errors.New("the folder changed while it was checked")
	}
	if real, err := filepath.EvalSymlinks(dir); err != nil || real != dir {
		return errors.New("the folder changed while it was checked")
	}
	held, err1 := pin.Stat()
	now, err2 := os.Lstat(dir)
	if err1 != nil || err2 != nil || !now.IsDir() || !os.SameFile(held, now) {
		return errors.New("the folder changed while it was checked")
	}
	return nil
}

// runOpener starts the file manager's opener. One that fails does so at once
// (xdg-open without a desktop session: "no method available"); one still
// running after wait has opened the folder.
func runOpener(cmd *exec.Cmd, wait time.Duration) (string, []byte) {
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	if err := cmd.Start(); err != nil {
		return "error", []byte(err.Error())
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	select {
	case err := <-done:
		if err != nil {
			lines := strings.Split(strings.TrimSpace(out.String()), "\n")
			msg := lines[len(lines)-1]
			if msg == "" {
				msg = err.Error()
			}
			return "error", []byte(msg + " (is anyone logged in to a desktop on the host?)")
		}
	case <-time.After(wait):
	}
	return "ok", nil
}

// hostDir is the real path of rel below source, if it is a directory there.
func hostDir(source, rel string) (string, error) {
	root, err := filepath.EvalSymlinks(source)
	if err != nil {
		return "", err
	}
	dir, err := filepath.EvalSymlinks(filepath.Join(source, rel))
	if err != nil {
		return "", err
	}
	if dir != root && !strings.HasPrefix(dir, root+string(filepath.Separator)) {
		return "", errors.New("the folder leads out of the mount")
	}
	if st, err := os.Stat(dir); err != nil || !st.IsDir() {
		return "", errors.New("not a folder")
	}
	return dir, nil
}

func fileManager() string {
	if runtime.GOOS == "darwin" {
		return "open"
	}
	return "xdg-open"
}

var errTooLarge = errors.New("too large")

// readCapped reads at most max bytes; errTooLarge when the reader holds more.
func readCapped(r io.Reader, max int64) ([]byte, error) {
	data, err := io.ReadAll(io.LimitReader(r, max+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > max {
		return nil, errTooLarge
	}
	return data, nil
}

// fileCommand is the docker command line that prints a file in an agent. Only
// agents of this stack and absolute, clean paths: nothing reaches a shell.
func fileCommand(agent, path string) ([]string, bool) {
	if !termAgentRe.MatchString(agent) || !filepath.IsAbs(path) || filepath.Clean(path) != path || strings.ContainsRune(path, 0) {
		return nil, false
	}
	return []string{"compose", "exec", "-T", agent, "cat", "--", path}, true
}

// agentBinds lists the bind mounts of an agent's container.
func agentBinds(ctx context.Context, root, agent string) ([]bindMount, error) {
	if !termAgentRe.MatchString(agent) {
		return nil, errors.New("bad agent")
	}
	ps := exec.CommandContext(ctx, "docker", "compose", "ps", "-q", agent)
	ps.Dir = root
	out, err := ps.Output()
	if err != nil {
		return nil, err
	}
	id := strings.TrimSpace(strings.SplitN(string(out), "\n", 2)[0])
	if id == "" {
		return nil, errors.New("no container for " + agent)
	}
	ins := exec.CommandContext(ctx, "docker", "inspect", "--format", "{{json .Mounts}}", id)
	ins.Dir = root
	raw, err := ins.Output()
	if err != nil {
		return nil, err
	}
	var mounts []struct{ Type, Source, Destination string }
	if err := json.Unmarshal(bytes.TrimSpace(raw), &mounts); err != nil {
		return nil, err
	}
	var binds []bindMount
	for _, m := range mounts {
		if m.Type == "bind" {
			binds = append(binds, bindMount{Source: m.Source, Target: m.Destination})
		}
	}
	return binds, nil
}

func underDir(p, dir string) bool {
	return p == dir || strings.HasPrefix(p, strings.TrimSuffix(dir, "/")+"/")
}

// resolveFile finds the longest bind mount holding path and returns its host
// source and the path below it. ok is false when no mount holds the path. The
// symlink checks happen in readHostFile, at the open.
func resolveFile(binds []bindMount, path string) (source, rel string, ok bool) {
	best := -1
	for i, b := range binds {
		if underDir(path, b.Target) && (best < 0 || len(b.Target) > len(binds[best].Target)) {
			best = i
		}
	}
	if best < 0 {
		return "", "", false
	}
	b := binds[best]
	rel = strings.TrimPrefix(strings.TrimPrefix(path, strings.TrimSuffix(b.Target, "/")), "/")
	if rel == "" {
		rel = "."
	}
	return b.Source, rel, true
}
