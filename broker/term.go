package main

import (
	"context"
	"log"
	"net/http"
	"strconv"
	"sync"
	"time"

	"github.com/coder/websocket"
)

// Terminals: tmux of an agent in the browser. The broker has no Docker access,
// so the host worker (stackctl) runs `docker compose exec <agent> … tmux attach`
// in a pty, as the TUI's embedded terminal does, and connects it here:
//
//	browser ⇄ WebSocket /api/term ⇄ broker ⇄ WebSocket /host/term ⇄ worker ⇄ pty
//
// Frames pass through unchanged: binary = terminal bytes, text = control JSON
// ({"type":"resize","cols":…,"rows":…} from the browser).

type termRequest struct {
	ID     string `json:"id"`
	Agent  string `json:"agent"`
	Pane   string `json:"pane,omitempty"`
	Mode   string `json:"mode,omitempty"` // "login": claude auth login instead of tmux
	Cols   int    `json:"cols"`
	Rows   int    `json:"rows"`
	worker chan *websocket.Conn
	ctx    context.Context
}

type termStore struct {
	mu      sync.Mutex
	pending []*termRequest
	byID    map[string]*termRequest
	wake    chan struct{}
}

func (t *termStore) signal() {
	if t.wake == nil {
		t.wake = make(chan struct{})
	}
	close(t.wake)
	t.wake = make(chan struct{})
}

func (t *termStore) waitChan() chan struct{} {
	if t.wake == nil {
		t.wake = make(chan struct{})
	}
	return t.wake
}

// handleTerm is the browser's end.
func (b *Broker) handleTerm(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	agent, pane, mode := q.Get("agent"), q.Get("pane"), q.Get("mode")
	if !agentRe.MatchString(agent) || (pane != "" && !paneRe.MatchString(pane)) {
		fail(w, http.StatusBadRequest, "agent (and pane like %3) required")
		return
	}
	if (mode != "" && mode != "login") || (mode == "login" && pane != "") {
		fail(w, http.StatusBadRequest, "mode is login (without a pane) or empty")
		return
	}
	if b.llm.IsLocal(agent) {
		fail(w, http.StatusConflict, agent+" runs on your own model server: it has no terminal here. Use its conversation in the web UI.")
		return
	}
	b.host.mu.Lock()
	connected := b.host.workerConnected()
	b.host.mu.Unlock()
	if !connected {
		fail(w, http.StatusConflict, "No host worker is connected, so no terminal can be opened. Start stackctl, or stackctl serve, on the host.")
		return
	}
	cols, _ := strconv.Atoi(q.Get("cols"))
	rows, _ := strconv.Atoi(q.Get("rows"))
	// Accept checks the Origin: a page of another site cannot open a terminal
	// (and the SameSite=Strict cookie would not be sent anyway).
	browser, err := websocket.Accept(w, r, nil)
	if err != nil {
		return
	}
	defer browser.CloseNow()
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	req := &termRequest{ID: newID(), Agent: agent, Pane: pane, Mode: mode, Cols: min(max(cols, 20), 500), Rows: min(max(rows, 5), 200),
		worker: make(chan *websocket.Conn, 1), ctx: ctx}
	b.term.mu.Lock()
	if b.term.byID == nil {
		b.term.byID = map[string]*termRequest{}
	}
	b.term.pending = append(b.term.pending, req)
	b.term.byID[req.ID] = req
	b.term.signal()
	b.term.mu.Unlock()
	defer func() {
		b.term.mu.Lock()
		delete(b.term.byID, req.ID)
		for i, p := range b.term.pending {
			if p == req {
				b.term.pending = append(b.term.pending[:i], b.term.pending[i+1:]...)
				break
			}
		}
		b.term.mu.Unlock()
	}()

	var worker *websocket.Conn
	select {
	case worker = <-req.worker:
	case <-time.After(15 * time.Second):
		browser.Close(websocket.StatusTryAgainLater, "The host worker did not open the terminal. Is stackctl running on the host?")
		return
	case <-ctx.Done():
		return
	}
	defer worker.CloseNow()
	log.Printf("%s: terminal opened%s", agent, map[bool]string{true: " on " + pane, false: ""}[pane != ""])
	pipe := func(dst, src *websocket.Conn) {
		defer cancel()
		for {
			typ, data, err := src.Read(ctx)
			if err != nil {
				return
			}
			if err := dst.Write(ctx, typ, data); err != nil {
				return
			}
		}
	}
	go pipe(worker, browser)
	pipe(browser, worker)
	browser.Close(websocket.StatusNormalClosure, "The terminal ended.")
	worker.Close(websocket.StatusNormalClosure, "")
	log.Printf("%s: terminal closed", agent)
}

// handleHostTermNext hands the worker the next terminal to open.
func (b *Broker) handleHostTermNext(w http.ResponseWriter, r *http.Request) {
	wait, _ := strconv.Atoi(r.URL.Query().Get("wait"))
	deadline := time.After(time.Duration(min(max(wait, 0), 30)) * time.Second)
	for {
		b.term.mu.Lock()
		if len(b.term.pending) > 0 {
			req := b.term.pending[0]
			b.term.pending = b.term.pending[1:]
			b.term.mu.Unlock()
			writeJSON(w, http.StatusOK, req)
			return
		}
		ch := b.term.waitChan()
		b.term.mu.Unlock()
		select {
		case <-ch:
		case <-deadline:
			w.WriteHeader(http.StatusNoContent)
			return
		case <-r.Context().Done():
			return
		}
	}
}

// handleHostTerm is the worker's end of one terminal.
func (b *Broker) handleHostTerm(w http.ResponseWriter, r *http.Request) {
	b.term.mu.Lock()
	req := b.term.byID[r.URL.Query().Get("id")]
	b.term.mu.Unlock()
	if req == nil {
		fail(w, http.StatusNotFound, "no such terminal request")
		return
	}
	conn, err := websocket.Accept(w, r, nil)
	if err != nil {
		return
	}
	select {
	case req.worker <- conn:
		// handleTerm owns the connection now; keep this handler alive with it.
		<-req.ctx.Done()
	default:
		conn.Close(websocket.StatusPolicyViolation, "already connected")
	}
}
