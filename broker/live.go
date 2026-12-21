package main

// The live view beside a conversation: a session's browser and the VMs.
//
// Browsers (Playwright, the shared Chrome DevTools): the agents reach them
// through the broker (/browser/<name>/mcp on the hook port), which passes MCP
// on unchanged and notes for each MCP session which Claude process holds it
// (X-Phei-Proc from phei mcp-headers), whether its browser is open and the
// protocol version. While someone watches the conversation, the web UI asks
// /api/live/browser for a picture: the broker calls the server's screenshot
// tool on that same MCP session, so it shows the session's own browser, and
// the answer goes only to the web UI, never into the agent's conversation.
//
// VMs (qemu-mcp): its /live endpoints, passed through with the gateway key.
//
// Docker (docker-gate): the agents' containers and their logs, from the
// gate's /live listener with DOCKER_GATE_TOKEN.

import (
	"bufio"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"
	"regexp"
	"strings"
	"sync"
	"time"
)

// browserBackend is a browser MCP server the broker can stand in front of.
type browserBackend struct {
	Name     string
	Upstream *url.URL
	Shot     string         // its screenshot tool
	Opens    *regexp.Regexp // tools that need (and so open) the browser
	Closes   string         // its tool that closes the browser
}

func browserBackends() map[string]*browserBackend {
	parse := func(env, def string) *url.URL {
		v := os.Getenv(env)
		if v == "" {
			v = def
		}
		u, err := url.Parse(v)
		if err != nil {
			log.Fatalf("%s: %v", env, err)
		}
		return u
	}
	return map[string]*browserBackend{
		"playwright": {Name: "playwright", Upstream: parse("PLAYWRIGHT_MCP_URL", "http://playwright-mcp:8931"),
			Shot: "browser_take_screenshot", Opens: regexp.MustCompile(`^browser_`), Closes: "browser_close"},
		"chrome-devtools": {Name: "chrome-devtools", Upstream: parse("CHROME_DEVTOOLS_MCP_URL", "http://chrome-devtools-mcp:8000"),
			Shot: "take_screenshot", Opens: regexp.MustCompile(`^(navigate_page|new_page|select_page|click|fill|fill_form|hover|press_key|type_text|take_screenshot|take_snapshot|evaluate_script|wait_for|resize_page|emulate|drag|upload_file|handle_dialog)$`),
			Closes: "close_page"},
	}
}

// browserSession is one MCP session of an agent with a browser server.
type browserSession struct {
	Backend  string
	ID       string // Mcp-Session-Id
	Agent    string
	Pid      string // the Claude process, from X-Phei-Proc
	Version  string // MCP-Protocol-Version the client uses
	Open     bool   // a browser tool ran and the browser was not closed since
	LastUsed time.Time

	shotMu   sync.Mutex
	shot     []byte
	shotMIME string
	shotAt   time.Time
}

type browserLive struct {
	mu       sync.Mutex
	sessions map[string]*browserSession // backend + "/" + Mcp-Session-Id
	backends map[string]*browserBackend
	client   *http.Client
	proxies  map[string]*httputil.ReverseProxy
	key      string // MCP_GATEWAY_KEY, for chrome-devtools
}

func newBrowserLive() *browserLive {
	l := &browserLive{sessions: map[string]*browserSession{}, backends: browserBackends(),
		client: &http.Client{Timeout: 20 * time.Second}, proxies: map[string]*httputil.ReverseProxy{}}
	for name, be := range l.backends {
		be := be
		l.proxies[name] = &httputil.ReverseProxy{
			Rewrite: func(pr *httputil.ProxyRequest) {
				pr.SetURL(be.Upstream)
				pr.Out.URL.Path = "/mcp"
				pr.Out.URL.RawPath = ""
				pr.Out.Header.Del("X-Phei-Proc")
				pr.Out.Header.Del("X-Phei-Agent")
				// The agent's hook token stays here: chrome-devtools gets the
				// gateway key, Playwright wants none.
				pr.Out.Header.Del("Authorization")
				if key := l.key; be.Name != "playwright" && key != "" {
					pr.Out.Header.Set("Authorization", "Bearer "+key)
				}
			},
			FlushInterval: -1, // MCP's SSE: every event as it comes
			ErrorHandler: func(w http.ResponseWriter, r *http.Request, err error) {
				if r.Context().Err() == nil {
					log.Printf("browser %s: %v", be.Name, err)
				}
				fail(w, http.StatusBadGateway, be.Name+" did not answer: "+err.Error())
			},
		}
	}
	return l
}

var pheiProcRe = regexp.MustCompile(`^([a-zA-Z0-9][a-zA-Z0-9_.-]{0,62}):(\d{1,10})$`)

// handleBrowserMCP (hook port, the agent's hook token, not for fenced local
// agents): /browser/<name>/mcp.
func (b *Broker) handleBrowserMCP(w http.ResponseWriter, r *http.Request) {
	l := b.browsers
	name := r.PathValue("name")
	be, proxy := l.backends[name], l.proxies[name]
	if be == nil {
		fail(w, http.StatusNotFound, "no such browser server")
		return
	}
	var tools []string
	if r.Method == http.MethodPost && r.Body != nil {
		raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 32<<20))
		if err != nil {
			fail(w, http.StatusRequestEntityTooLarge, "request too large")
			return
		}
		tools = toolCalls(raw)
		r.Body = io.NopCloser(bytes.NewReader(raw))
		r.ContentLength = int64(len(raw))
	}
	agent, pid := hookAgent(r), ""
	if m := pheiProcRe.FindStringSubmatch(r.Header.Get("X-Phei-Proc")); m != nil && m[1] == agent {
		pid = m[2]
	}
	version := r.Header.Get("Mcp-Protocol-Version")
	id := r.Header.Get("Mcp-Session-Id")
	rec := &headerSpy{ResponseWriter: w}
	proxy.ServeHTTP(rec, r)
	if id == "" {
		id = rec.Header().Get("Mcp-Session-Id") // the answer to initialize names it
	}
	if id == "" {
		return
	}
	key := name + "/" + id
	l.mu.Lock()
	defer l.mu.Unlock()
	if r.Method == http.MethodDelete {
		delete(l.sessions, key)
		return
	}
	s := l.sessions[key]
	if s == nil {
		s = &browserSession{Backend: name, ID: id}
		l.sessions[key] = s
	}
	if agent != "" {
		s.Agent, s.Pid = agent, pid
	}
	if version != "" {
		s.Version = version
	}
	s.LastUsed = time.Now()
	for _, t := range tools {
		switch {
		case t == be.Closes:
			s.Open = false
		case be.Opens.MatchString(t):
			s.Open = true
		}
	}
	// Forget sessions idle for a day (their server ended them long ago).
	for k, x := range l.sessions {
		if time.Since(x.LastUsed) > 24*time.Hour {
			delete(l.sessions, k)
		}
	}
}

// headerSpy lets the proxy's answer through and keeps its headers readable.
type headerSpy struct{ http.ResponseWriter }

func (h *headerSpy) Flush() {
	if f, ok := h.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}
func (h *headerSpy) Unwrap() http.ResponseWriter { return h.ResponseWriter }

// toolCalls: the tool names of the tools/call requests in a JSON-RPC body
// (one message or a batch).
func toolCalls(raw []byte) []string {
	type msg struct {
		Method string `json:"method"`
		Params struct {
			Name string `json:"name"`
		} `json:"params"`
	}
	var list []msg
	if bytes.HasPrefix(bytes.TrimSpace(raw), []byte("[")) {
		_ = json.Unmarshal(raw, &list)
	} else {
		var one msg
		if json.Unmarshal(raw, &one) == nil {
			list = []msg{one}
		}
	}
	var out []string
	for _, m := range list {
		if m.Method == "tools/call" && m.Params.Name != "" {
			out = append(out, m.Params.Name)
		}
	}
	return out
}

// browserOf is the newest MCP session with an open browser of the Claude
// process pid in agent, or nil.
func (l *browserLive) browserOf(agent, pid string) *browserSession {
	l.mu.Lock()
	defer l.mu.Unlock()
	var best *browserSession
	for _, s := range l.sessions {
		if s.Agent == agent && s.Pid == pid && s.Open && (best == nil || s.LastUsed.After(best.LastUsed)) {
			best = s
		}
	}
	return best
}

const liveShotEvery = 1500 * time.Millisecond

// screenshot is the current picture of s's browser, taken at most every
// liveShotEvery however many watch it (every joinShotEvery while someone has
// joined it, join.go).
func (l *browserLive) screenshot(ctx context.Context, s *browserSession, key string) ([]byte, string, error) {
	return l.screenshotEvery(ctx, s, key, liveShotEvery)
}

func (l *browserLive) screenshotEvery(ctx context.Context, s *browserSession, key string, every time.Duration) ([]byte, string, error) {
	s.shotMu.Lock()
	defer s.shotMu.Unlock()
	if s.shot != nil && time.Since(s.shotAt) < every {
		return s.shot, s.shotMIME, nil
	}
	content, err := l.call(ctx, s, key, l.backends[s.Backend].Shot, map[string]any{})
	if err != nil {
		return nil, "", err
	}
	for _, c := range content {
		if c.Type == "image" {
			img, err := base64.StdEncoding.DecodeString(c.Data)
			if err != nil {
				return nil, "", err
			}
			s.shot, s.shotMIME, s.shotAt = img, c.MimeType, time.Now()
			return img, c.MimeType, nil
		}
	}
	return nil, "", fmt.Errorf("no picture in the answer")
}

// staleShot makes the next screenshot a fresh one: after input the picture
// should show its effect.
func (s *browserSession) staleShot() {
	s.shotMu.Lock()
	s.shotAt = time.Time{}
	s.shotMu.Unlock()
}

// toolContent is one item of a tools/call answer.
type toolContent struct {
	Type     string `json:"type"`
	Data     string `json:"data"`
	MimeType string `json:"mimeType"`
	Text     string `json:"text"`
}

// call runs tool with args on s's own MCP session, as if the agent had, and
// returns the answer's content; the answer goes only to the caller here,
// never into the agent's conversation. A tool error is an error.
func (l *browserLive) call(ctx context.Context, s *browserSession, key, tool string, args map[string]any) ([]toolContent, error) {
	be := l.backends[s.Backend]
	body, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": fmt.Sprintf("marathon-live-%d", time.Now().UnixNano()),
		"method": "tools/call", "params": map[string]any{"name": tool, "arguments": args}})
	req, _ := http.NewRequestWithContext(ctx, http.MethodPost, be.Upstream.String()+"/mcp", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	req.Header.Set("Mcp-Session-Id", s.ID)
	if s.Version != "" {
		req.Header.Set("Mcp-Protocol-Version", s.Version)
	}
	if be.Name != "playwright" && key != "" {
		req.Header.Set("Authorization", "Bearer "+key)
	}
	resp, err := l.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		head, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return nil, fmt.Errorf("%s: %s %s", be.Name, resp.Status, strings.TrimSpace(string(head)))
	}
	return toolResult(resp)
}

// toolResult: the content of a tools/call answer, JSON or SSE.
func toolResult(resp *http.Response) ([]toolContent, error) {
	var payloads [][]byte
	if strings.HasPrefix(resp.Header.Get("Content-Type"), "text/event-stream") {
		sc := bufio.NewScanner(io.LimitReader(resp.Body, 32<<20))
		sc.Buffer(make([]byte, 64<<10), 32<<20)
		for sc.Scan() {
			if d, ok := strings.CutPrefix(sc.Text(), "data:"); ok {
				payloads = append(payloads, []byte(strings.TrimSpace(d)))
			}
		}
	} else {
		raw, err := io.ReadAll(io.LimitReader(resp.Body, 32<<20))
		if err != nil {
			return nil, err
		}
		payloads = [][]byte{raw}
	}
	for _, p := range payloads {
		var m struct {
			Result *struct {
				IsError bool          `json:"isError"`
				Content []toolContent `json:"content"`
			} `json:"result"`
			Error *struct {
				Message string `json:"message"`
			} `json:"error"`
		}
		if json.Unmarshal(p, &m) != nil {
			continue
		}
		if m.Error != nil {
			return nil, fmt.Errorf("%s", m.Error.Message)
		}
		if m.Result == nil {
			continue
		}
		if m.Result.IsError {
			for _, c := range m.Result.Content {
				if c.Type == "text" {
					return nil, fmt.Errorf("%s", c.Text)
				}
			}
			return nil, fmt.Errorf("the tool failed")
		}
		return m.Result.Content, nil
	}
	return nil, fmt.Errorf("no answer from the tool")
}

// sessionPid is the Claude process id of a session, from its relay's report.
func (b *Broker) sessionPid(agent, session string) string {
	b.activity.mu.Lock()
	defer b.activity.mu.Unlock()
	act := b.activity.agents[agent]
	if act == nil {
		return ""
	}
	for _, s := range act.Sessions {
		if s.SessionID == session {
			if s.Pid != 0 {
				return fmt.Sprint(s.Pid)
			}
			pid, _, _ := strings.Cut(s.Proc, ":")
			return pid
		}
	}
	return ""
}

// handleLiveBrowser (web UI): GET /api/live/browser?agent=&session= is the
// current picture of the session's browser; ?info=1 says whether there is one.
// 204: the session has no open browser the broker can see.
func (b *Broker) handleLiveBrowser(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	agent, session := q.Get("agent"), q.Get("session")
	if !agentRe.MatchString(agent) || !sessionIDRe.MatchString(session) {
		fail(w, http.StatusBadRequest, "agent and session are required")
		return
	}
	pid := b.sessionPid(agent, session)
	var s *browserSession
	if pid != "" {
		s = b.browsers.browserOf(agent, pid)
	}
	if q.Get("info") != "" {
		out := map[string]any{"live": s != nil}
		if s != nil {
			out["backend"], out["since"] = s.Backend, s.LastUsed
		}
		writeJSON(w, http.StatusOK, out)
		return
	}
	if s == nil {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	img, mime, err := b.browsers.screenshot(ctx, s, b.cfg.GatewayKey)
	if err != nil {
		fail(w, http.StatusBadGateway, err.Error())
		return
	}
	if mime == "" {
		mime = http.DetectContentType(img)
	}
	w.Header().Set("Content-Type", mime)
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write(img)
}

// handleLiveVM (web UI): GET /api/live/vm/{what} passes qemu-mcp's
// /live/{what} (vms, screen, console) through with the gateway key.
func (b *Broker) handleLiveVM(w http.ResponseWriter, r *http.Request) {
	what := r.PathValue("what")
	if what != "vms" && what != "screen" && what != "console" {
		fail(w, http.StatusNotFound, "no such view")
		return
	}
	q := url.Values{}
	for _, k := range []string{"name", "bytes"} {
		if v := r.URL.Query().Get(k); v != "" {
			q.Set(k, v)
		}
	}
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, qemuMCPURL()+"/live/"+what+"?"+q.Encode(), nil)
	req.Header.Set("Authorization", "Bearer "+b.cfg.GatewayKey)
	resp, err := b.browsers.client.Do(req)
	if err != nil {
		fail(w, http.StatusBadGateway, "qemu-mcp did not answer: "+err.Error())
		return
	}
	defer resp.Body.Close()
	for _, h := range []string{"Content-Type", "Cache-Control"} {
		if v := resp.Header.Get(h); v != "" {
			w.Header().Set(h, v)
		}
	}
	w.WriteHeader(resp.StatusCode)
	_, _ = io.Copy(w, io.LimitReader(resp.Body, 32<<20))
}

// handleLiveDocker (web UI): GET /api/live/docker/{what} passes docker-gate's
// /live/{what} (containers, logs) through with DOCKER_GATE_TOKEN. 404 with
// off: Docker for the agents is not switched on.
func (b *Broker) handleLiveDocker(w http.ResponseWriter, r *http.Request) {
	what := r.PathValue("what")
	if what != "containers" && what != "logs" {
		fail(w, http.StatusNotFound, "no such view")
		return
	}
	if b.cfg.DockerGateToken == "" {
		writeJSON(w, http.StatusNotFound, map[string]any{"off": true,
			"error": "Docker for the agents is off: set DOCKER_FOR_AGENTS=on in .env and run make up"})
		return
	}
	base := os.Getenv("DOCKER_GATE_LIVE_URL")
	if base == "" {
		base = "http://docker-gate:2380"
	}
	q := url.Values{}
	for _, k := range []string{"agent", "id", "lines"} {
		if v := r.URL.Query().Get(k); v != "" {
			q.Set(k, v)
		}
	}
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimRight(base, "/")+"/live/"+what+"?"+q.Encode(), nil)
	req.Header.Set("Authorization", "Bearer "+b.cfg.DockerGateToken)
	resp, err := b.browsers.client.Do(req)
	if err != nil {
		fail(w, http.StatusBadGateway, "docker-gate did not answer: "+err.Error())
		return
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		var e struct{ Message string }
		_ = json.NewDecoder(io.LimitReader(resp.Body, 64<<10)).Decode(&e)
		if e.Message == "" {
			e.Message = resp.Status
		}
		fail(w, resp.StatusCode, "docker-gate: "+e.Message)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = io.Copy(w, io.LimitReader(resp.Body, 4<<20))
}
