package main

import (
	"bufio"
	"bytes"
	"crypto/rand"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httptest"
	"sync"
)

// MCP sessions survive broker restarts. The MCP Go SDK keeps its sessions in
// memory, so after a redeploy every request of a connected agent got 404 and
// the stack tools failed until the agent reconnected (not every client starts
// over by itself). When the SDK no longer knows a session, the broker
// initializes it again under the same id and then serves the request.
//
// Ported from phei (internal/mcpserver/revive.go, Apache-2.0), with one
// difference: phei stores each session's initialize params; the broker keeps
// no state on disk and rebuilds them from the request (the protocol version
// the client sends with every request, the agent named by X-Agent). The tools
// use neither client capabilities nor client info, so nothing is lost.

const (
	mcpSessionHeader = "Mcp-Session-Id"
	mcpVersionHeader = "Mcp-Protocol-Version"
	mcpMaxReplay     = 4 << 20
	mcpFallbackProto = "2025-06-18"
)

type mcpReviver struct {
	newMu  sync.Mutex // new sessions and revivals take turns, so a revival's id goes to the revival
	slotMu sync.Mutex
	slot   string // the id the next new session gets (a revival), or "" for a random one
}

// nextSessionID is the SDK's GetSessionID.
func (v *mcpReviver) nextSessionID() string {
	v.slotMu.Lock()
	defer v.slotMu.Unlock()
	if id := v.slot; id != "" {
		v.slot = ""
		return id
	}
	const alphabet = "ABCDEFGHIJKLMNOPQRSTUVWXYZ234567"
	b := make([]byte, 26)
	_, _ = rand.Read(b)
	for i := range b {
		b[i] = alphabet[int(b[i])%len(alphabet)]
	}
	return string(b)
}

func (v *mcpReviver) wrap(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		id := r.Header.Get(mcpSessionHeader)
		switch {
		case id == "" && r.Method == http.MethodPost:
			v.newMu.Lock() // an initialize: not while a revival waits for its id
			next.ServeHTTP(w, r)
			v.newMu.Unlock()
			return
		case id == "" || r.Method == http.MethodDelete:
			next.ServeHTTP(w, r) // a session the client ends stays ended
			return
		case r.Method != http.MethodPost:
			// GET (the event stream) of a forgotten session: revive it first.
			first := &notFoundCatcher{ResponseWriter: w}
			next.ServeHTTP(first, r)
			if !first.caught {
				return
			}
			if err := v.revive(r, next, id); err != nil {
				log.Printf("mcp: session %s not revived: %v", id, err)
				first.release()
				return
			}
			next.ServeHTTP(w, r)
			return
		}
		body, err := io.ReadAll(io.LimitReader(r.Body, mcpMaxReplay+1))
		if err != nil || len(body) > mcpMaxReplay {
			http.Error(w, "request too large", http.StatusRequestEntityTooLarge)
			return
		}
		first := &notFoundCatcher{ResponseWriter: w}
		next.ServeHTTP(first, withBody(r, body))
		if !first.caught {
			return
		}
		if err := v.revive(r, next, id); err != nil {
			log.Printf("mcp: session %s not revived: %v", id, err)
			first.release()
			return
		}
		log.Printf("%s: MCP session revived after a restart", firstNonEmptyStr(r.Header.Get("X-Agent"), "agent"))
		next.ServeHTTP(w, withBody(r, body))
	})
}

// revive initializes session id again on behalf of orig's client.
func (v *mcpReviver) revive(orig *http.Request, next http.Handler, id string) error {
	v.newMu.Lock()
	defer v.newMu.Unlock()
	v.slotMu.Lock()
	v.slot = id
	v.slotMu.Unlock()
	defer func() { // never leave the slot to someone else
		v.slotMu.Lock()
		v.slot = ""
		v.slotMu.Unlock()
	}()
	proto := orig.Header.Get(mcpVersionHeader)
	if proto == "" {
		proto = mcpFallbackProto
	}
	params := map[string]any{"protocolVersion": proto, "capabilities": map[string]any{},
		"clientInfo": map[string]any{"name": firstNonEmptyStr(orig.Header.Get("X-Agent"), "agent"), "version": "revived"}}
	init, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": "stack-revive", "method": "initialize", "params": params})
	rr := httptest.NewRecorder()
	next.ServeHTTP(rr, synthetic(orig, init, ""))
	if got := rr.Header().Get(mcpSessionHeader); rr.Code >= 300 || got != id {
		return errors.New("initialize gave " + rr.Result().Status + ", session " + got)
	}
	note, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "method": "notifications/initialized"})
	rr = httptest.NewRecorder()
	next.ServeHTTP(rr, synthetic(orig, note, id))
	if rr.Code >= 300 {
		return errors.New("initialized gave " + rr.Result().Status)
	}
	return nil
}

// synthetic is a POST of body on behalf of orig's client (same auth, URL).
func synthetic(orig *http.Request, body []byte, session string) *http.Request {
	r := orig.Clone(orig.Context())
	r.Method = http.MethodPost
	r.Body = io.NopCloser(bytes.NewReader(body))
	r.ContentLength = int64(len(body))
	r.Header = orig.Header.Clone()
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("Accept", "application/json, text/event-stream")
	r.Header.Del(mcpSessionHeader)
	if session != "" {
		r.Header.Set(mcpSessionHeader, session)
	}
	return r
}

func withBody(r *http.Request, body []byte) *http.Request {
	r2 := r.Clone(r.Context())
	r2.Body = io.NopCloser(bytes.NewReader(body))
	r2.ContentLength = int64(len(body))
	return r2
}

// notFoundCatcher holds back a 404 so the request can be revived and served
// again; any other response goes straight through.
type notFoundCatcher struct {
	http.ResponseWriter
	caught, decided bool
	header          http.Header
	body            bytes.Buffer
}

func (c *notFoundCatcher) Header() http.Header {
	if c.caught {
		return c.header
	}
	return c.ResponseWriter.Header()
}

func (c *notFoundCatcher) WriteHeader(code int) {
	if c.decided {
		return
	}
	c.decided = true
	if code == http.StatusNotFound {
		c.caught = true
		c.header = c.ResponseWriter.Header().Clone()
		return
	}
	c.ResponseWriter.WriteHeader(code)
}

func (c *notFoundCatcher) Write(b []byte) (int, error) {
	if !c.decided {
		c.WriteHeader(http.StatusOK)
	}
	if c.caught {
		return c.body.Write(b)
	}
	return c.ResponseWriter.Write(b)
}

func (c *notFoundCatcher) Flush() {
	if !c.caught {
		if f, ok := c.ResponseWriter.(http.Flusher); ok {
			f.Flush()
		}
	}
}

// release sends the held-back 404 after all.
func (c *notFoundCatcher) release() {
	for k, v := range c.header {
		c.ResponseWriter.Header()[k] = v
	}
	c.ResponseWriter.WriteHeader(http.StatusNotFound)
	_, _ = c.ResponseWriter.Write(c.body.Bytes())
}

func (c *notFoundCatcher) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	if h, ok := c.ResponseWriter.(http.Hijacker); ok {
		return h.Hijack()
	}
	return nil, nil, errors.New("hijack not supported")
}
