package main

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"os/exec"
	"regexp"
	"strings"
	"time"

	"github.com/coder/websocket"
	"github.com/creack/pty"
)

// Terminals for the web UI: the broker hands the host worker a request, the
// worker connects back over a WebSocket and runs the same attach the Containers
// and Sessions tabs use (docker compose exec <agent> … tmux attach) in a pty.
// Binary frames carry terminal bytes; text frames carry control JSON.

type termReq struct {
	ID    string `json:"id"`
	Agent string `json:"agent"`
	Pane  string `json:"pane"`
	Mode  string `json:"mode"` // "login": claude auth login, as the Setup tab runs it
	Cols  int    `json:"cols"`
	Rows  int    `json:"rows"`
}

var (
	termAgentRe = regexp.MustCompile(`^claude-(local-)?\d+$`)
	termPaneRe  = regexp.MustCompile(`^%\d+$`)
	termViewRe  = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`) // the view id reaches tmux as a session name
)

func (w *hostWorker) termLoop(ctx context.Context) {
	for ctx.Err() == nil {
		c, _ := newBrokerClient(w.env())
		if c == nil {
			sleepCtx(ctx, 30*time.Second)
			continue
		}
		var req termReq
		pctx, cancel := context.WithTimeout(ctx, 35*time.Second)
		err := c.do(pctx, http.MethodGet, "/host/term-next?wait=25", nil, &req)
		cancel()
		if err != nil {
			if ctx.Err() == nil && !strings.Contains(err.Error(), "EOF") {
				sleepCtx(ctx, 5*time.Second)
			}
			continue
		}
		if req.ID != "" {
			go w.serveTerm(ctx, c, req)
		}
	}
}

// serveTerm runs one terminal until either side ends it.
// termCommand is the docker command line for a terminal: its own tmux view
// (viewScript, optionally at one pane), or in login mode claude auth login. Only agents of this stack and
// a pane id: nothing from the request reaches a shell.
func termCommand(req termReq) ([]string, bool) {
	if !termAgentRe.MatchString(req.Agent) || (req.Pane != "" && !termPaneRe.MatchString(req.Pane)) {
		return nil, false
	}
	switch {
	case req.Mode == "login" && req.Pane == "":
		return []string{"compose", "exec", req.Agent, "claude", "auth", "login"}, true
	case req.Mode != "":
		return nil, false
	case !termViewRe.MatchString(req.ID):
		return nil, false
	}
	args := []string{"compose", "exec", req.Agent, "bash", "-c", viewScript, "view", req.ID}
	if req.Pane != "" {
		args = append(args, req.Pane)
	}
	return args, true
}

// termCleanupCommand ends a closed terminal's tmux view. Killing the docker CLI
// does not end the process in the container (docker exec outlives its client),
// so without it every terminal left an attached tmux client and view behind.
// Login terminals have no view; nil means nothing to clean up.
func termCleanupCommand(req termReq) []string {
	if _, ok := termCommand(req); !ok || req.Mode != "" {
		return nil
	}
	return []string{"compose", "exec", "-T", req.Agent, "tmux", "kill-session", "-t", "=view-" + req.ID}
}

func (w *hostWorker) serveTerm(ctx context.Context, c *brokerClient, req termReq) {
	args, ok := termCommand(req)
	if !ok {
		return
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	url := "ws" + strings.TrimPrefix(c.base, "http") + "/host/term?id=" + req.ID
	conn, _, err := websocket.Dial(ctx, url, &websocket.DialOptions{HTTPHeader: http.Header{"Authorization": {"Bearer " + c.token}}})
	if err != nil {
		w.logf("terminal %s: %v", req.Agent, err)
		return
	}
	defer conn.CloseNow()
	conn.SetReadLimit(1 << 20)

	cmd := exec.CommandContext(ctx, "docker", args...)
	cmd.Dir = w.root
	cmd.Env = append(os.Environ(), "TERM=xterm-256color")
	f, err := pty.StartWithSize(cmd, &pty.Winsize{Rows: uint16(max(req.Rows, 5)), Cols: uint16(max(req.Cols, 20))})
	if err != nil {
		conn.Close(websocket.StatusInternalError, "could not start the terminal: "+err.Error())
		return
	}
	defer f.Close()
	w.logf("terminal %s %s opened", req.Agent, req.Pane)

	go func() { // pty → browser
		defer cancel()
		buf := make([]byte, 32<<10)
		for {
			n, err := f.Read(buf)
			if n > 0 {
				if werr := conn.Write(ctx, websocket.MessageBinary, buf[:n]); werr != nil {
					return
				}
			}
			if err != nil {
				return
			}
		}
	}()
	go func() { // browser → pty
		defer cancel()
		for {
			typ, data, err := conn.Read(ctx)
			if err != nil {
				return
			}
			if typ == websocket.MessageText {
				var ctl struct {
					Type       string `json:"type"`
					Cols, Rows int
				}
				if json.Unmarshal(data, &ctl) == nil && ctl.Type == "resize" && ctl.Cols > 0 && ctl.Rows > 0 {
					_ = pty.Setsize(f, &pty.Winsize{Rows: uint16(min(ctl.Rows, 300)), Cols: uint16(min(ctl.Cols, 600))})
				}
				continue
			}
			if _, err := f.Write(data); err != nil {
				return
			}
		}
	}()
	<-ctx.Done()
	if cleanup := termCleanupCommand(req); cleanup != nil {
		// Ends the view and so its client; the code session and Claude keep running.
		cctx, ccancel := context.WithTimeout(context.Background(), 15*time.Second)
		kill := exec.CommandContext(cctx, "docker", cleanup...)
		kill.Dir = w.root
		_ = kill.Run()
		ccancel()
	}
	if cmd.Process != nil {
		_ = cmd.Process.Kill()
	}
	_ = cmd.Wait()
	conn.Close(websocket.StatusNormalClosure, "detached")
	w.logf("terminal %s %s closed", req.Agent, req.Pane)
}
