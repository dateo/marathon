package main

import (
	"crypto/hmac"
	"encoding/base64"
	"encoding/json"
	"io"
	"mime"
	"net/http"
	"net/url"
	pathpkg "path"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Files: the web UI's file viewer. The broker has no Docker access and no host
// mounts, so it queues the request for the host worker (stackctl), which reads
// the file and posts the bytes back:
//
//	browser → GET /api/file → queue → worker GET /host/file-next
//	                                  worker POST /host/file?id= → browser
//
// A directory comes back as a JSON listing (X-Stack-File-Kind: dir). POST
// /api/file/open asks the worker to open a directory under a bind mount in the
// host's file manager.
//
// HTML never comes back from /api/file as HTML: the broker's origin holds the
// session. The viewer opens GET /files/<token>/<path> instead, a signed grant
// for one agent and one directory, answered with a sandbox CSP.

const (
	maxFileBytes = 5 << 20
	fileGrantTTL = time.Hour
	// fileCSP puts the page in an opaque origin: no cookie, no broker API.
	// There is no allow-same-origin on purpose.
	// default-src keeps a page from reaching other hosts: it may load its own
	// files and inline or data: content only.
	fileCSP = "sandbox allow-scripts allow-forms allow-popups; default-src 'self' 'unsafe-inline' data: blob:"
)

const noWorkerText = "No host worker answered, so the file cannot be read. Start stackctl, or stackctl serve, on the host."

// fileWait is how long the worker has to pick a request up, and again to answer it.
// A variable so tests can shorten it.
var fileWait = 15 * time.Second

type fileRequest struct {
	ID     string `json:"id"`
	Agent  string `json:"agent"`
	Path   string `json:"path"`
	Mode   string `json:"mode,omitempty"` // "" reads, "open" opens on the host
	picked bool
	result chan fileResult
}

type fileResult struct {
	status string // the worker's X-File-Status
	body   []byte
}

type fileStore struct {
	mu      sync.Mutex
	pending []*fileRequest
	byID    map[string]*fileRequest
	wake    chan struct{}
}

func (f *fileStore) signal() {
	if f.wake == nil {
		f.wake = make(chan struct{})
	}
	close(f.wake)
	f.wake = make(chan struct{})
}

func (f *fileStore) waitChan() chan struct{} {
	if f.wake == nil {
		f.wake = make(chan struct{})
	}
	return f.wake
}

// validFilePath: absolute and already clean, so nothing climbs out of a directory.
func validFilePath(p string) bool {
	return strings.HasPrefix(p, "/") && pathpkg.Clean(p) == p && len(p) <= 4096 && !strings.ContainsRune(p, 0)
}

// relayFile queues one read (mode "") or open ("open") and waits for the
// worker. It returns the HTTP status for the browser and, for 200, the bytes,
// which are a listing when dir is set; for errors the message.
func (b *Broker) relayFile(r *http.Request, agent, p, mode string) (code int, body []byte, msg string, dir bool) {
	op, what := "file_read", "cannot read files"
	if mode == "open" {
		op, what = "file_open", "cannot open folders on the host"
	}
	// A missing or outdated worker is known at once: do not make the user wait for it.
	b.host.mu.Lock()
	connected, capable := b.host.workerConnected(), b.host.workerSupports(op)
	b.host.mu.Unlock()
	if !connected {
		return http.StatusServiceUnavailable, nil, noWorkerText, false
	}
	if !capable {
		return http.StatusServiceUnavailable, nil, "The host worker (stackctl on the host) is older than the broker and " + what + ". " + rebuildWorker + ".", false
	}
	req := &fileRequest{ID: newID(), Agent: agent, Path: p, Mode: mode, result: make(chan fileResult, 1)}
	b.files.mu.Lock()
	if b.files.byID == nil {
		b.files.byID = map[string]*fileRequest{}
	}
	b.files.pending = append(b.files.pending, req)
	b.files.byID[req.ID] = req
	b.files.signal()
	b.files.mu.Unlock()
	defer func() {
		b.files.mu.Lock()
		delete(b.files.byID, req.ID)
		for i, q := range b.files.pending {
			if q == req {
				b.files.pending = append(b.files.pending[:i], b.files.pending[i+1:]...)
				break
			}
		}
		b.files.mu.Unlock()
	}()

	timer := time.NewTimer(fileWait)
	defer timer.Stop()
	for {
		select {
		case res := <-req.result:
			switch res.status {
			case "ok":
				return http.StatusOK, res.body, "", false
			case "dir":
				return http.StatusOK, res.body, "", true
			case "missing":
				return http.StatusNotFound, nil, "No such file in " + agent + ": " + p, false
			case "too-large":
				return http.StatusRequestEntityTooLarge, nil, "The file is larger than 5 MB.", false
			default:
				m := res.body
				if len(m) > 500 {
					m = m[:500]
				}
				if mode == "open" {
					return http.StatusBadGateway, nil, "The host worker could not open the folder: " + strings.TrimSpace(string(m)), false
				}
				return http.StatusBadGateway, nil, "The host worker could not read the file: " + strings.TrimSpace(string(m)), false
			}
		case <-timer.C:
			b.files.mu.Lock()
			picked := req.picked
			b.files.mu.Unlock()
			if picked {
				return http.StatusServiceUnavailable, nil, "The host worker took the request but did not answer in time. Is stackctl serve still running on the host?", false
			}
			return http.StatusServiceUnavailable, nil, noWorkerText, false
		case <-r.Context().Done():
			return http.StatusServiceUnavailable, nil, "cancelled", false
		}
	}
}

// ---- web UI side ---------------------------------------------------------------

func (b *Broker) handleFile(w http.ResponseWriter, r *http.Request) {
	agent, p := r.URL.Query().Get("agent"), r.URL.Query().Get("path")
	if !stackAgentRe.MatchString(agent) || !validFilePath(p) {
		fail(w, http.StatusBadRequest, "agent (like claude-1) and an absolute, clean path required")
		return
	}
	code, body, msg, dir := b.relayFile(r, agent, p, "")
	if code != http.StatusOK {
		fail(w, code, msg)
		return
	}
	h := w.Header()
	h.Set("X-Content-Type-Options", "nosniff")
	if dir {
		h.Set("X-Stack-File-Kind", "dir")
		h.Set("Content-Type", "application/json")
		_, _ = w.Write(body)
		return
	}
	ct := sniffType(p, body)
	h.Set("Content-Disposition", "inline")
	html := isHTML(p, ct)
	if html {
		// Not rendered here: this origin holds the session. The viewer opens the grant.
		ct = "text/plain; charset=utf-8"
	}
	// Without BROKER_TOKEN the signing key is a public constant: no grant then.
	if (html || isPDF(p, body)) && b.cfg.UIToken != "" {
		h.Set("X-Stack-File-Grant", b.fileGrantURL(agent, p))
	}
	h.Set("Content-Type", ct)
	h.Set("Content-Length", strconv.Itoa(len(body)))
	_, _ = w.Write(body)
}

// handleFileOpen opens a directory under one of an agent's bind mounts in the
// host's file manager. The worker checks that it is one.
func (b *Broker) handleFileOpen(w http.ResponseWriter, r *http.Request) {
	var in struct{ Agent, Path string }
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8192)).Decode(&in); err != nil || !stackAgentRe.MatchString(in.Agent) || !validFilePath(in.Path) {
		fail(w, http.StatusBadRequest, "agent (like claude-1) and an absolute, clean path required")
		return
	}
	if code, _, msg, _ := b.relayFile(r, in.Agent, in.Path, "open"); code != http.StatusOK {
		fail(w, code, msg)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func isHTML(p, ct string) bool {
	ext := strings.ToLower(pathpkg.Ext(p))
	return ext == ".html" || ext == ".htm" || strings.HasPrefix(ct, "text/html")
}

// isPDF: a PDF stays a download here, like every document, and renders from its
// grant, sandboxed as an HTML page is.
func isPDF(p string, body []byte) bool {
	return strings.ToLower(pathpkg.Ext(p)) == ".pdf" || http.DetectContentType(body) == "application/pdf"
}

// sniffType is what /api/file answers on the broker's origin. Only plain text and
// common images keep their type: anything a browser would run or render as a
// document (HTML, XML, SVG, PDF) is sent as text or a download.
func sniffType(p string, body []byte) string {
	ct := http.DetectContentType(body)
	switch {
	case strings.HasPrefix(ct, "image/png"), strings.HasPrefix(ct, "image/jpeg"), strings.HasPrefix(ct, "image/gif"),
		strings.HasPrefix(ct, "image/webp"), strings.HasPrefix(ct, "image/bmp"), strings.HasPrefix(ct, "image/x-icon"):
		return ct
	case strings.HasPrefix(ct, "text/"):
		return ct2plain(ct)
	}
	return "application/octet-stream"
}

// ct2plain keeps text/html (the caller turns it into a grant) and makes every other text type plain.
func ct2plain(ct string) string {
	if strings.HasPrefix(ct, "text/html") {
		return ct
	}
	return "text/plain; charset=utf-8"
}

// ---- grants --------------------------------------------------------------------

// fileGrantURL is the path the viewer opens for an HTML file: a token for the
// file's directory and the file's name below it.
func (b *Broker) fileGrantURL(agent, p string) string {
	dir, name := pathpkg.Split(p)
	dir = pathpkg.Clean(dir)
	return "/files/" + b.fileGrant(agent, dir, time.Now().Add(fileGrantTTL)) + "/" + url.PathEscape(name)
}

func (b *Broker) fileGrant(agent, dir string, expiry time.Time) string {
	msg := agent + "|" + dir + "|" + strconv.FormatInt(expiry.Unix(), 10)
	return base64.RawURLEncoding.EncodeToString([]byte(msg + "|" + b.sign("file-grant", msg)))
}

// parseFileGrant returns the agent and directory of a valid, unexpired token.
func (b *Broker) parseFileGrant(token string) (agent, dir string, ok bool) {
	raw, err := base64.RawURLEncoding.DecodeString(token)
	if err != nil {
		return "", "", false
	}
	// The directory may hold a "|": the agent is the first field, expiry and signature the last two.
	s := string(raw)
	i := strings.LastIndex(s, "|")
	if i < 0 {
		return "", "", false
	}
	msg, sig := s[:i], s[i+1:]
	if !hmac.Equal([]byte(sig), []byte(b.sign("file-grant", msg))) {
		return "", "", false
	}
	j := strings.LastIndex(msg, "|")
	if j < 0 {
		return "", "", false
	}
	exp, err := strconv.ParseInt(msg[j+1:], 10, 64)
	if err != nil || time.Now().Unix() > exp {
		return "", "", false
	}
	agent, dir, ok = strings.Cut(msg[:j], "|")
	if !ok || !stackAgentRe.MatchString(agent) || !validFilePath(dir) {
		return "", "", false
	}
	return agent, dir, true
}

// handleGrantedFile serves one file below a grant's directory. No cookie: the
// page is sandboxed in an opaque origin and the token is the credential.
func (b *Broker) handleGrantedFile(w http.ResponseWriter, r *http.Request) {
	h := w.Header()
	h.Set("Cache-Control", "no-store")
	agent, dir, ok := b.parseFileGrant(r.PathValue("token"))
	if b.cfg.UIToken == "" || !ok {
		fail(w, http.StatusForbidden, "This file link is invalid or has expired. Open the file from the web UI again.")
		return
	}
	rel := r.PathValue("path")
	full := pathpkg.Join(dir, rel)
	// Join cleans, so a ".." is caught by comparing with the plain concatenation.
	if rel == "" || strings.Contains("/"+rel+"/", "/../") || full != strings.TrimSuffix(dir, "/")+"/"+rel ||
		!validFilePath(full) || !strings.HasPrefix(full, strings.TrimSuffix(dir, "/")+"/") {
		fail(w, http.StatusForbidden, "That path is outside the folder this link covers.")
		return
	}
	code, body, msg, isDir := b.relayFile(r, agent, full, "")
	if isDir {
		code, msg = http.StatusNotFound, "That is a folder, not a file."
	}
	// The sandbox CSP replaces the broker's own, it is not added to it. The file
	// viewer shows the page in a frame: only the UI itself may frame it.
	h.Set("Content-Security-Policy", fileCSP+"; frame-ancestors 'self'")
	h.Set("X-Frame-Options", "SAMEORIGIN")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Content-Disposition", "inline")
	if code != http.StatusOK {
		fail(w, code, msg)
		return
	}
	ct := mime.TypeByExtension(strings.ToLower(pathpkg.Ext(full)))
	if ct == "" {
		ct = http.DetectContentType(body)
	}
	h.Set("Content-Type", ct)
	h.Set("Content-Length", strconv.Itoa(len(body)))
	_, _ = w.Write(body)
}

// ---- worker side ---------------------------------------------------------------

// handleHostFileNext hands the worker the next file to read.
func (b *Broker) handleHostFileNext(w http.ResponseWriter, r *http.Request) {
	wait, _ := strconv.Atoi(r.URL.Query().Get("wait"))
	deadline := time.After(time.Duration(min(max(wait, 0), 30)) * time.Second)
	for {
		b.files.mu.Lock()
		if len(b.files.pending) > 0 {
			req := b.files.pending[0]
			b.files.pending = b.files.pending[1:]
			req.picked = true
			b.files.mu.Unlock()
			writeJSON(w, http.StatusOK, req)
			return
		}
		ch := b.files.waitChan()
		b.files.mu.Unlock()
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

// handleHostFile takes the worker's answer: the raw bytes, or for an error the message.
func (b *Broker) handleHostFile(w http.ResponseWriter, r *http.Request) {
	b.files.mu.Lock()
	req := b.files.byID[r.URL.Query().Get("id")]
	b.files.mu.Unlock()
	if req == nil {
		fail(w, http.StatusNotFound, "no such file request")
		return
	}
	status := r.Header.Get("X-File-Status")
	switch status {
	case "ok", "dir", "missing", "too-large", "error":
	default:
		fail(w, http.StatusBadRequest, "X-File-Status is ok, dir, missing, too-large or error")
		return
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, maxFileBytes+1))
	if err != nil {
		fail(w, http.StatusBadRequest, "body not readable")
		return
	}
	if (status == "ok" || status == "dir") && len(body) > maxFileBytes {
		status, body = "too-large", nil
	}
	select {
	case req.result <- fileResult{status: status, body: body}:
		w.WriteHeader(http.StatusNoContent)
	default:
		fail(w, http.StatusConflict, "already answered")
	}
}
