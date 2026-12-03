package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// File reads for the web UI: the broker queues a request, the host worker
// reads the file and posts the bytes back. A file under a bind mount of the
// agent is read on the host; anything else is read with docker compose exec.

const maxFileBytes = 5 << 20

type fileReq struct {
	ID    string `json:"id"`
	Agent string `json:"agent"`
	Path  string `json:"path"`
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
	rctx, cancel := context.WithTimeout(ctx, 20*time.Second)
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
	if binds, err := agentBinds(ctx, w.root, req.Agent); err == nil {
		host, ok, err := resolveFile(binds, req.Path)
		if err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				return "missing", nil
			}
			return "error", []byte(err.Error())
		}
		if ok {
			return readHostFile(host)
		}
	}
	return w.execFile(ctx, req)
}

func readHostFile(host string) (string, []byte) {
	f, err := os.Open(host)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return "missing", nil
		}
		return "error", []byte(err.Error())
	}
	defer f.Close()
	if st, err := f.Stat(); err == nil && st.IsDir() {
		return "error", []byte("is a directory")
	}
	data, ok := readCapped(f, maxFileBytes)
	if !ok {
		return "too-large", nil
	}
	return "ok", data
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
	data, ok := readCapped(out, maxFileBytes)
	if !ok {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		return "too-large", nil
	}
	if err := cmd.Wait(); err != nil {
		msg := strings.TrimSpace(stderr.String())
		if strings.Contains(msg, "No such file") {
			return "missing", nil
		}
		if msg == "" {
			msg = err.Error()
		}
		return "error", []byte(msg)
	}
	return "ok", data
}

// readCapped reads at most max bytes; false when the reader holds more.
func readCapped(r io.Reader, max int64) ([]byte, bool) {
	data, err := io.ReadAll(io.LimitReader(r, max+1))
	if err != nil || int64(len(data)) > max {
		return nil, false
	}
	return data, true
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

// resolveFile maps a container path to a host path through the longest
// matching bind mount. ok is false when the path is not under a mount or
// resolves (through symlinks) out of it: the caller then reads through exec,
// never on the host. A missing file is an error wrapping fs.ErrNotExist.
func resolveFile(binds []bindMount, path string) (host string, ok bool, err error) {
	best := -1
	for i, b := range binds {
		if underDir(path, b.Target) && (best < 0 || len(b.Target) > len(binds[best].Target)) {
			best = i
		}
	}
	if best < 0 {
		return "", false, nil
	}
	b := binds[best]
	src, err := filepath.EvalSymlinks(b.Source)
	if err != nil {
		return "", false, nil
	}
	joined := filepath.Join(b.Source, strings.TrimPrefix(path, strings.TrimSuffix(b.Target, "/")))
	real, err := filepath.EvalSymlinks(joined)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return "", false, err
		}
		return "", false, nil
	}
	if !underDir(real, src) {
		return "", false, nil
	}
	return real, true, nil
}
