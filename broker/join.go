package main

// Joining a live view: the web UI's full screen opens a VNC viewer (noVNC)
// on a session's browser or a VM and takes part with mouse and keyboard.
// bmc-console's bridge speaks VNC to the viewer over a WebSocket; behind it
// one bridge.Backend per kind of screen (joinvm.go, joinbrowser.go) fetches
// pictures in the background and passes input on in order, so the bridge's
// single loop never waits on the network.
//
// The bridge drops the viewer's clipboard, so paste and copy are endpoints of
// their own: paste types the text (on a VM with the keyboard layout the
// viewer chose for it), copy reads the browser's selected text.
//
//	GET  /api/live/join?vm=<name>&layout=<id>    WebSocket, VNC (RFB)
//	GET  /api/live/join?agent=<a>&session=<s>    WebSocket, VNC (RFB)
//	GET  /api/live/join/layouts                  the VM keyboard layouts
//	POST /api/live/join/paste                    {vm, layout | agent, session; text}
//	GET  /api/live/join/copy?agent=&session=     {text}: the browser's selection

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/draw"
	_ "image/jpeg" // Chrome DevTools may answer with JPEG
	_ "image/png"
	"log"
	"net/http"
	"regexp"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/coder/websocket"
	"github.com/dateo/bmc-console/pkg/bridge"
	"github.com/dateo/bmc-console/pkg/keyboardmap"
)

var vmNameRe = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]{0,62}$`)

// maxPaste is the most characters one paste types.
const maxPaste = 4096

// screenFeed keeps the newest picture of a joined screen. A goroutine fetches
// it every `every`; Frame only reads what is there.
type screenFeed struct {
	mu    sync.Mutex
	img   *image.RGBA
	rev   uint64
	err   error
	raw   []byte
	since time.Time // when fetching began to fail
	first chan struct{}
	once  sync.Once
}

func startFeed(ctx context.Context, every time.Duration, fetch func(context.Context) ([]byte, error)) *screenFeed {
	f := &screenFeed{first: make(chan struct{})}
	go func() {
		for {
			f.load(ctx, fetch)
			select {
			case <-ctx.Done():
				return
			case <-time.After(every):
			}
		}
	}()
	return f
}

func (f *screenFeed) load(ctx context.Context, fetch func(context.Context) ([]byte, error)) {
	defer f.once.Do(func() { close(f.first) })
	fctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	raw, err := fetch(fctx)
	cancel()
	if ctx.Err() != nil {
		return
	}
	f.mu.Lock()
	same := err == nil && bytes.Equal(raw, f.raw)
	f.mu.Unlock()
	if same {
		return
	}
	var rgba *image.RGBA
	if err == nil {
		var img image.Image
		if img, _, err = image.Decode(bytes.NewReader(raw)); err == nil {
			rgba = image.NewRGBA(image.Rect(0, 0, img.Bounds().Dx(), img.Bounds().Dy()))
			draw.Draw(rgba, rgba.Rect, img, img.Bounds().Min, draw.Src)
		}
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if err != nil {
		// A picture already there stays a while (a slow screenshot, a
		// restarting server); feedGone later the viewer ends.
		if f.err == nil {
			f.since = time.Now()
		}
		f.err = err
		return
	}
	f.img, f.raw, f.err = rgba, raw, nil
	f.rev++
}

// wait: the first picture, or why there is none.
func (f *screenFeed) wait(ctx context.Context) error {
	select {
	case <-f.first:
	case <-ctx.Done():
		return ctx.Err()
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.img == nil {
		if f.err == nil {
			return errors.New("no picture")
		}
		return f.err
	}
	return nil
}

// feedGone: how long a screen may give no picture before the viewer ends.
const feedGone = 30 * time.Second

func (f *screenFeed) Frame() (*image.RGBA, uint64, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.img == nil || (f.err != nil && time.Since(f.since) > feedGone) {
		return nil, 0, f.err
	}
	return f.img, f.rev, nil
}

// size of the newest picture, for turning a viewer's position into the
// screen's.
func (f *screenFeed) size() (int, int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.img == nil {
		return 0, 0
	}
	return f.img.Rect.Dx(), f.img.Rect.Dy()
}

// inputQueue runs input in the order it came, off the bridge's loop. Pointer
// moves without a button change replace a move still waiting, so a fast mouse
// does not build a backlog.
type inputQueue struct {
	mu    sync.Mutex
	jobs  []func(context.Context) error
	move  func(context.Context) error // the waiting move, if any
	wake  chan struct{}
	after func() // after each input, so the next picture shows its effect
}

func startQueue(ctx context.Context, name string, after func()) *inputQueue {
	q := &inputQueue{wake: make(chan struct{}, 1), after: after}
	go func() {
		for {
			select {
			case <-ctx.Done():
				return
			case <-q.wake:
			}
			for {
				q.mu.Lock()
				var job func(context.Context) error
				switch {
				case len(q.jobs) > 0:
					job, q.jobs = q.jobs[0], q.jobs[1:]
				case q.move != nil:
					job, q.move = q.move, nil
				}
				q.mu.Unlock()
				if job == nil {
					break
				}
				jctx, cancel := context.WithTimeout(ctx, 10*time.Second)
				if err := job(jctx); err != nil && ctx.Err() == nil {
					log.Printf("join %s: input: %v", name, err)
				}
				cancel()
				if q.after != nil {
					q.after()
				}
			}
		}
	}()
	return q
}

func (q *inputQueue) add(job func(context.Context) error) {
	q.mu.Lock()
	if q.move != nil { // keep the order: the move before what follows it
		q.jobs, q.move = append(q.jobs, q.move), nil
	}
	if len(q.jobs) < 1024 {
		q.jobs = append(q.jobs, job)
	}
	q.mu.Unlock()
	q.poke()
}

func (q *inputQueue) setMove(job func(context.Context) error) {
	q.mu.Lock()
	q.move = job
	q.mu.Unlock()
	q.poke()
}

func (q *inputQueue) poke() {
	select {
	case q.wake <- struct{}{}:
	default:
	}
}

// joinTarget is what a join, paste or copy request names: a VM or a
// session's browser.
type joinTarget struct {
	VM      string `json:"vm"`
	Layout  string `json:"layout"`
	Agent   string `json:"agent"`
	Session string `json:"session"`
	Text    string `json:"text"`
}

func (t *joinTarget) check() error {
	switch {
	case t.VM != "":
		if !vmNameRe.MatchString(t.VM) {
			return errors.New("no such VM name")
		}
		if _, ok := keyboardmap.TargetByID(t.Layout); !ok {
			return fmt.Errorf("unknown keyboard layout %q", t.Layout)
		}
	case agentRe.MatchString(t.Agent) && sessionIDRe.MatchString(t.Session):
	default:
		return errors.New("vm, or agent and session, are required")
	}
	return nil
}

// browserFor: the session's open browser, or an error that says why there is
// none.
func (b *Broker) browserFor(agent, session string) (*browserSession, error) {
	pid := b.sessionPid(agent, session)
	if pid == "" {
		return nil, errors.New("the session is not running")
	}
	s := b.browsers.browserOf(agent, pid)
	if s == nil {
		return nil, errors.New("the session has no open browser")
	}
	return s, nil
}

// handleLiveJoin (web UI): the VNC viewer's WebSocket.
func (b *Broker) handleLiveJoin(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	t := joinTarget{VM: q.Get("vm"), Layout: q.Get("layout"), Agent: q.Get("agent"), Session: q.Get("session")}
	if err := t.check(); err != nil {
		fail(w, http.StatusBadRequest, err.Error())
		return
	}
	var open bridge.OpenFunc
	if t.VM != "" {
		open = func(ctx context.Context) (bridge.Backend, error) { return b.openVMJoin(ctx, t.VM, t.Layout) }
	} else {
		if _, err := b.browserFor(t.Agent, t.Session); err != nil {
			fail(w, http.StatusConflict, err.Error())
			return
		}
		open = func(ctx context.Context) (bridge.Backend, error) { return b.openBrowserJoin(ctx, t.Agent, t.Session) }
	}
	// Accept checks the Origin, as for the terminal (term.go). noVNC asks for
	// the "binary" subprotocol.
	ws, err := websocket.Accept(w, r, &websocket.AcceptOptions{Subprotocols: []string{"binary"}})
	if err != nil {
		return
	}
	defer ws.CloseNow()
	ws.SetReadLimit(1 << 20)
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	conn := websocket.NetConn(ctx, ws, websocket.MessageBinary)
	if err := bridge.ServeConn(ctx, conn, "", open); err != nil && ctx.Err() == nil {
		log.Printf("join %s%s: %v", t.VM, t.Agent, err)
		_ = ws.Close(websocket.StatusInternalError, closeReason(err.Error()))
		return
	}
	_ = ws.Close(websocket.StatusNormalClosure, "")
}

// closeReason: s cut to what a WebSocket close frame carries (123 bytes),
// on a character boundary.
func closeReason(s string) string {
	n := 120
	if len(s) <= n {
		return s
	}
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n]
}

// handleJoinLayouts (web UI): the keyboard layouts a VM can be typed in.
func (b *Broker) handleJoinLayouts(w http.ResponseWriter, _ *http.Request) {
	type layout struct {
		ID   string `json:"id"`
		Name string `json:"name"`
	}
	var out []layout
	for _, t := range keyboardmap.Targets() {
		out = append(out, layout{t.ID, t.DisplayName})
	}
	writeJSON(w, http.StatusOK, map[string]any{"layouts": out, "default": keyboardmap.DefaultTarget().ID})
}

// handleJoinPaste (web UI): types text into the VM or the browser.
func (b *Broker) handleJoinPaste(w http.ResponseWriter, r *http.Request) {
	var t joinTarget
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&t); err != nil {
		fail(w, http.StatusBadRequest, "bad request: "+err.Error())
		return
	}
	if err := t.check(); err != nil {
		fail(w, http.StatusBadRequest, err.Error())
		return
	}
	if n := utf8.RuneCountInString(t.Text); n == 0 || n > maxPaste {
		fail(w, http.StatusBadRequest, fmt.Sprintf("text: 1 to %d characters", maxPaste))
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Minute)
	defer cancel()
	var skipped []rune
	var err error
	if t.VM != "" {
		skipped, err = b.pasteVM(ctx, t.VM, t.Layout, t.Text)
	} else {
		var s *browserSession
		if s, err = b.browserFor(t.Agent, t.Session); err == nil {
			err = b.browsers.paste(ctx, s, b.cfg.GatewayKey, t.Text)
		}
	}
	if err != nil {
		fail(w, http.StatusBadGateway, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"typed": utf8.RuneCountInString(t.Text) - len(skipped), "skipped": string(skipped)})
}

// handleJoinCopy (web UI): the text selected in the session's browser.
func (b *Broker) handleJoinCopy(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	t := joinTarget{Agent: q.Get("agent"), Session: q.Get("session")}
	if t.Agent == "" || t.check() != nil {
		fail(w, http.StatusBadRequest, "agent and session are required")
		return
	}
	s, err := b.browserFor(t.Agent, t.Session)
	if err != nil {
		fail(w, http.StatusConflict, err.Error())
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	text, err := b.browsers.selection(ctx, s, b.cfg.GatewayKey)
	if err != nil {
		fail(w, http.StatusBadGateway, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"text": text})
}
