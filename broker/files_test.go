package main

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

type fileRig struct {
	b  *Broker
	ui *httptest.Server

	workers sync.WaitGroup
	stop    chan struct{}
	stopped sync.Once
}

func newFileRig(t *testing.T) *fileRig {
	t.Helper()
	b := &Broker{cfg: Config{UIToken: "ui"}, store: NewStore()}
	r := &fileRig{b: b, ui: httptest.NewServer(b.uiMux()), stop: make(chan struct{})}
	t.Cleanup(r.ui.Close)
	t.Cleanup(r.stopWorkers)
	r.connect(`{"ops":["file_read"]}`)
	return r
}

// connect makes a host worker look connected, with the given report.
func (r *fileRig) connect(report string) {
	r.b.host.mu.Lock()
	r.b.host.polledAt = time.Now()
	r.b.host.report = json.RawMessage(report)
	r.b.host.mu.Unlock()
}

func (r *fileRig) do(t *testing.T, method, p string, hdr map[string]string, body []byte) *http.Response {
	t.Helper()
	req, _ := http.NewRequest(method, r.ui.URL+p, bytes.NewReader(body))
	for k, v := range hdr {
		req.Header.Set(k, v)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	return resp
}

// worker answers every request with the given status and body, and reports the paths it saw.
func (r *fileRig) worker(t *testing.T, status string, body []byte) chan string {
	t.Helper()
	seen := make(chan string, 8)
	stop := r.stop
	r.workers.Add(1)
	go func() {
		defer r.workers.Done()
		auth := map[string]string{"Authorization": "Bearer ui"}
		for {
			select {
			case <-stop:
				return
			default:
			}
			req, _ := http.NewRequest("GET", r.ui.URL+"/host/file-next?wait=1", nil)
			req.Header.Set("Authorization", auth["Authorization"])
			resp, err := http.DefaultClient.Do(req)
			if err != nil {
				return
			}
			var job struct{ ID, Agent, Path, Mode string }
			ok := resp.StatusCode == http.StatusOK && json.NewDecoder(resp.Body).Decode(&job) == nil
			resp.Body.Close()
			if !ok {
				continue
			}
			seen <- strings.TrimSpace(job.Agent + " " + job.Path + " " + job.Mode)
			post, _ := http.NewRequest("POST", r.ui.URL+"/host/file?id="+job.ID, bytes.NewReader(body))
			post.Header.Set("Authorization", "Bearer ui")
			post.Header.Set("X-File-Status", status)
			if pr, err := http.DefaultClient.Do(post); err == nil {
				pr.Body.Close()
			}
		}
	}()
	return seen
}

// stopWorkers ends the fake host workers and waits for them, so a test can
// change the broker's config without racing their requests.
func (r *fileRig) stopWorkers() {
	r.stopped.Do(func() { close(r.stop) })
	r.workers.Wait()
}

var uiAuth = map[string]string{"Authorization": "Bearer ui"}

func (r *fileRig) apiFile(t *testing.T, agent, p string) (*http.Response, string) {
	t.Helper()
	resp := r.do(t, "GET", "/api/file?agent="+agent+"&path="+p, uiAuth, nil)
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp, string(b)
}

func TestFileRelayText(t *testing.T) {
	r := newFileRig(t)
	r.worker(t, "ok", []byte("package main\n"))
	resp, body := r.apiFile(t, "claude-1", "/home/dev/main.go")
	if resp.StatusCode != 200 || body != "package main\n" || !strings.HasPrefix(resp.Header.Get("Content-Type"), "text/plain") {
		t.Fatalf("%d %q %q", resp.StatusCode, body, resp.Header.Get("Content-Type"))
	}
	if resp.Header.Get("X-Content-Type-Options") != "nosniff" || resp.Header.Get("Content-Disposition") != "inline" {
		t.Fatalf("headers: %v", resp.Header)
	}
}

func TestFileRelayMissing(t *testing.T) {
	r := newFileRig(t)
	r.worker(t, "missing", nil)
	if resp, _ := r.apiFile(t, "claude-1", "/nope"); resp.StatusCode != 404 {
		t.Fatalf("got %d", resp.StatusCode)
	}
}

func TestFileRelayTooLarge(t *testing.T) {
	r := newFileRig(t)
	r.worker(t, "too-large", nil)
	if resp, _ := r.apiFile(t, "claude-1", "/big"); resp.StatusCode != 413 {
		t.Fatalf("status too-large: %d", resp.StatusCode)
	}
	r2 := newFileRig(t)
	r2.worker(t, "ok", make([]byte, maxFileBytes+1))
	if resp, _ := r2.apiFile(t, "claude-1", "/big"); resp.StatusCode != 413 {
		t.Fatalf("oversized body: %d", resp.StatusCode)
	}
}

func TestFileRelayError(t *testing.T) {
	r := newFileRig(t)
	r.worker(t, "error", []byte(strings.Repeat("x", 800)))
	resp, body := r.apiFile(t, "claude-1", "/x")
	if resp.StatusCode != 502 || len(body) > 700 || !strings.Contains(body, "xxx") {
		t.Fatalf("%d len %d", resp.StatusCode, len(body))
	}
}

func TestFileRelayNoWorker(t *testing.T) {
	old := fileWait
	fileWait = 100 * time.Millisecond
	t.Cleanup(func() { fileWait = old })
	r := newFileRig(t)
	resp, body := r.apiFile(t, "claude-1", "/x")
	if resp.StatusCode != 503 || !strings.Contains(body, "stackctl serve") {
		t.Fatalf("%d %s", resp.StatusCode, body)
	}
}

func TestFileNoWorkerAnswersAtOnce(t *testing.T) {
	r := newFileRig(t) // fileWait stays at 15 s: an answer in time proves it did not wait
	r.b.host.mu.Lock()
	r.b.host.polledAt = time.Time{}
	r.b.host.mu.Unlock()
	start := time.Now()
	resp, body := r.apiFile(t, "claude-1", "/x")
	if resp.StatusCode != 503 || !strings.Contains(body, "Start stackctl") || time.Since(start) > 2*time.Second {
		t.Fatalf("%d %s after %s", resp.StatusCode, body, time.Since(start))
	}
}

func TestFileOutdatedWorkerAnswersAtOnce(t *testing.T) {
	for _, report := range []string{`{"ops":["env_save"]}`, `{"services":[]}`} {
		r := newFileRig(t)
		r.connect(report)
		start := time.Now()
		resp, body := r.apiFile(t, "claude-1", "/x")
		if resp.StatusCode != 503 || !strings.Contains(body, "make tui-build") || !strings.Contains(body, "cannot read files") ||
			time.Since(start) > 2*time.Second {
			t.Fatalf("%q: %d %s after %s", report, resp.StatusCode, body, time.Since(start))
		}
	}
}

// Without BROKER_TOKEN the signing key is public: no grant is made or accepted.
func TestFileGrantNeedsToken(t *testing.T) {
	r := newFileRig(t)
	r.worker(t, "ok", []byte("<html></html>"))
	resp, _ := r.apiFile(t, "claude-1", "/r/index.html")
	grant := resp.Header.Get("X-Stack-File-Grant")
	if grant == "" {
		t.Fatal("no grant with a token")
	}
	r.stopWorkers() // the worker polls with the token: stop it before changing the config
	r.b.cfg.UIToken = ""
	g := r.do(t, "GET", grant, nil, nil)
	g.Body.Close()
	if g.StatusCode != 403 {
		t.Fatalf("grant without token: %d", g.StatusCode)
	}
	fresh := r.b.fileGrantURL("claude-1", "/r/index.html")
	g = r.do(t, "GET", fresh, nil, nil)
	g.Body.Close()
	if g.StatusCode != 403 {
		t.Fatalf("grant signed with the public key: %d", g.StatusCode)
	}
}

func TestFileHTMLGetsGrant(t *testing.T) {
	r := newFileRig(t)
	r.worker(t, "ok", []byte("<html><script>alert(1)</script></html>"))
	resp, _ := r.apiFile(t, "claude-1", "/r/site/index.html")
	if !strings.HasPrefix(resp.Header.Get("Content-Type"), "text/plain") {
		t.Fatalf("html served as %q", resp.Header.Get("Content-Type"))
	}
	grant := resp.Header.Get("X-Stack-File-Grant")
	if !strings.HasPrefix(grant, "/files/") || !strings.HasSuffix(grant, "/index.html") {
		t.Fatalf("grant %q", grant)
	}
	// No cookie, no bearer.
	g := r.do(t, "GET", grant, nil, nil)
	defer g.Body.Close()
	if g.StatusCode != 200 {
		t.Fatalf("grant fetch: %d", g.StatusCode)
	}
	if got := g.Header.Values("Content-Security-Policy"); len(got) != 1 || got[0] != "sandbox allow-scripts allow-forms allow-popups; default-src 'self' 'unsafe-inline' data: blob:; frame-ancestors 'self'" {
		t.Fatalf("CSP %q", got)
	}
	if got := g.Header.Get("X-Frame-Options"); got != "SAMEORIGIN" {
		t.Fatalf("CSP %q", got)
	}
	if !strings.HasPrefix(g.Header.Get("Content-Type"), "text/html") {
		t.Fatalf("type %q", g.Header.Get("Content-Type"))
	}
}

// A directory comes back as the worker's listing, marked as one.
func TestFileDirListing(t *testing.T) {
	r := newFileRig(t)
	listing := `{"host":"/srv/repos/a","entries":[{"name":"b.go","size":1}]}`
	r.worker(t, "dir", []byte(listing))
	resp, body := r.apiFile(t, "claude-1", "/r/a")
	if resp.StatusCode != 200 || body != listing || resp.Header.Get("X-Stack-File-Kind") != "dir" || resp.Header.Get("Content-Type") != "application/json" {
		t.Fatalf("%d %q %q %q", resp.StatusCode, body, resp.Header.Get("X-Stack-File-Kind"), resp.Header.Get("Content-Type"))
	}
	// A grant serves files only.
	g := r.do(t, "GET", "/files/"+r.b.fileGrant("claude-1", "/r", time.Now().Add(time.Hour))+"/a", nil, nil)
	g.Body.Close()
	if g.StatusCode != 404 {
		t.Fatalf("grant on a folder: %d", g.StatusCode)
	}
}

// Opening a folder on the host goes to a worker that can, in mode "open".
func TestFileOpenOnHost(t *testing.T) {
	r := newFileRig(t)
	open := func() int {
		resp := r.do(t, "POST", "/api/file/open", uiAuth, []byte(`{"agent":"claude-1","path":"/r/a"}`))
		resp.Body.Close()
		return resp.StatusCode
	}
	if c := open(); c != 503 { // the worker reports file_read only
		t.Fatalf("old worker: %d", c)
	}
	r.connect(`{"ops":["file_read","file_open"]}`)
	seen := r.worker(t, "ok", nil)
	if c := open(); c != 204 {
		t.Fatalf("open: %d", c)
	}
	if got := <-seen; got != "claude-1 /r/a open" {
		t.Fatalf("worker saw %q", got)
	}
	resp := r.do(t, "POST", "/api/file/open", uiAuth, []byte(`{"agent":"claude-1","path":"/r/../etc"}`))
	resp.Body.Close()
	if resp.StatusCode != 400 {
		t.Fatalf("unclean path: %d", resp.StatusCode)
	}
}

// A PDF is a download on the broker's origin and renders from its grant, by its extension.
func TestFilePDFGetsGrant(t *testing.T) {
	r := newFileRig(t)
	r.worker(t, "ok", []byte("%PDF-1.7\n%\xe2\xe3\xcf\xd3\n"))
	resp, _ := r.apiFile(t, "claude-1", "/r/out/report.pdf")
	if got := resp.Header.Get("Content-Type"); got != "application/octet-stream" {
		t.Fatalf("pdf served as %q", got)
	}
	grant := resp.Header.Get("X-Stack-File-Grant")
	if !strings.HasPrefix(grant, "/files/") || !strings.HasSuffix(grant, "/report.pdf") {
		t.Fatalf("grant %q", grant)
	}
	g := r.do(t, "GET", grant, nil, nil)
	defer g.Body.Close()
	if g.StatusCode != 200 || g.Header.Get("Content-Type") != "application/pdf" {
		t.Fatalf("grant fetch: %d %q", g.StatusCode, g.Header.Get("Content-Type"))
	}
	if !strings.HasPrefix(g.Header.Get("Content-Security-Policy"), "sandbox ") {
		t.Fatalf("CSP %q", g.Header.Get("Content-Security-Policy"))
	}
}

// A sniffed-HTML or SVG body must not render on the broker's origin either.
func TestFileNeverRendersOnBrokerOrigin(t *testing.T) {
	r := newFileRig(t)
	r.worker(t, "ok", []byte("<html><body>hi</body></html>"))
	resp, _ := r.apiFile(t, "claude-1", "/r/notes.txt")
	if !strings.HasPrefix(resp.Header.Get("Content-Type"), "text/plain") || resp.Header.Get("X-Stack-File-Grant") == "" {
		t.Fatalf("%q %q", resp.Header.Get("Content-Type"), resp.Header.Get("X-Stack-File-Grant"))
	}
	r2 := newFileRig(t)
	r2.worker(t, "ok", []byte(`<?xml version="1.0"?><svg xmlns="http://www.w3.org/2000/svg"><script>1</script></svg>`))
	resp, _ = r2.apiFile(t, "claude-1", "/r/a.svg")
	if ct := resp.Header.Get("Content-Type"); strings.Contains(ct, "xml") || strings.Contains(ct, "svg") {
		t.Fatalf("svg served as %q", ct)
	}
}

func TestFileGrantScope(t *testing.T) {
	r := newFileRig(t)
	seen := r.worker(t, "ok", []byte("body{}"))
	tok := r.b.fileGrant("claude-1", "/r/site", time.Now().Add(time.Hour))
	get := func(token, p string) int {
		req := httptest.NewRequest("GET", "/files/"+token+"/x", nil)
		req.SetPathValue("token", token)
		req.SetPathValue("path", p)
		rec := httptest.NewRecorder()
		r.b.handleGrantedFile(rec, req)
		return rec.Code
	}
	if c := get(tok, "style.css"); c != 200 {
		t.Fatalf("inside: %d", c)
	}
	if s := <-seen; s != "claude-1 /r/site/style.css" {
		t.Fatalf("worker saw %q", s)
	}
	for _, p := range []string{"../other/x.css", "a/../../x", "", "/etc/passwd", "a/./b"} {
		if c := get(tok, p); c != 403 {
			t.Errorf("%q: %d", p, c)
		}
	}
	if c := get(r.b.fileGrant("claude-1", "/r/site", time.Now().Add(-time.Minute)), "a.css"); c != 403 {
		t.Errorf("expired: %d", c)
	}
	if c := get(tok[:len(tok)-2]+"AA", "a.css"); c != 403 {
		t.Errorf("tampered: %d", c)
	}
	if c := get("!!", "a.css"); c != 403 {
		t.Errorf("garbage: %d", c)
	}
	// Through the mux, a path that climbs is cleaned away from the handler (redirect), never served.
	resp := r.do(t, "GET", "/files/"+tok+"/../x", nil, nil)
	resp.Body.Close()
	if resp.StatusCode == 200 {
		t.Errorf("climbing path served through the mux")
	}
	select {
	case s := <-seen:
		t.Errorf("worker saw %q for a refused path", s)
	default:
	}
}

func TestFileRelayValidates(t *testing.T) {
	r := newFileRig(t)
	seen := r.worker(t, "ok", []byte("x"))
	for _, q := range []string{"agent=web-1&path=/x", "agent=claude-1&path=rel/x", "agent=claude-1&path=/a/../b", "agent=claude-1&path=/a/", "agent=&path=/x"} {
		resp := r.do(t, "GET", "/api/file?"+q, uiAuth, nil)
		resp.Body.Close()
		if resp.StatusCode != 400 {
			t.Errorf("%s: %d", q, resp.StatusCode)
		}
	}
	select {
	case s := <-seen:
		t.Errorf("worker saw %q", s)
	default:
	}
}

func TestHostFileNeedsBearer(t *testing.T) {
	r := newFileRig(t)
	for _, c := range [][2]string{{"GET", "/host/file-next"}, {"POST", "/host/file?id=x"}} {
		resp := r.do(t, c[0], c[1], nil, nil)
		resp.Body.Close()
		if resp.StatusCode != 401 {
			t.Errorf("%v: %d", c, resp.StatusCode)
		}
	}
}
