package main

import (
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
	"time"
)

func portLink(t *testing.T, b *Broker, agent, target string) *httptest.ResponseRecorder {
	t.Helper()
	q := url.Values{"agent": {agent}, "url": {target}}
	req := httptest.NewRequest(http.MethodGet, "http://192.168.42.154:8791/port-link?"+q.Encode(), nil)
	req.AddCookie(sessionCookie(b))
	req.RemoteAddr = "127.0.0.1:5000"
	rec := httptest.NewRecorder()
	b.uiMux().ServeHTTP(rec, req)
	return rec
}

func TestParsePortMapSpare(t *testing.T) {
	got, err := parsePortMap("claude-1:3000=8800,claude-1:*=8805")
	if err != nil || len(got) != 2 || got[1] != (portForward{"claude-1", 0, 8805}) {
		t.Fatalf("got %v, %v", got, err)
	}
	if _, err := parsePortMap("claude-1:0=8805"); err == nil {
		t.Error("port 0 accepted")
	}
}

func TestPortLinkForwardedPort(t *testing.T) {
	b := &Broker{cfg: Config{UIToken: "tok"}}
	b.ports, _ = parsePortMap("claude-1:3000=8800,claude-1:*=8805")
	rec := portLink(t, b, "claude-1", "http://localhost:3000/app/x?y=1#top")
	if rec.Code != http.StatusFound || rec.Header().Get("Location") != "http://192.168.42.154:8800/app/x?y=1#top" {
		t.Fatalf("%d %q %s", rec.Code, rec.Header().Get("Location"), rec.Body.String())
	}
	// The agent's own name as host counts as local too; BROKER_PUBLIC_URL gives scheme and host.
	t.Setenv("BROKER_PUBLIC_URL", "https://stack.example.org")
	rec = portLink(t, b, "claude-1", "http://claude-1:3000/")
	if rec.Header().Get("Location") != "https://stack.example.org:8800/" {
		t.Fatalf("public: %q", rec.Header().Get("Location"))
	}
}

func TestPortLinkLendsSpareSlots(t *testing.T) {
	b := &Broker{cfg: Config{UIToken: "tok"}}
	b.ports, _ = parsePortMap("claude-1:3000=8800,claude-1:*=8805,claude-1:*=8806,claude-2:*=8815")
	now := time.Unix(1000, 0)
	b.spare.clock = func() time.Time { now = now.Add(time.Second); return now }
	loc := func(agent, target string) string {
		rec := portLink(t, b, agent, target)
		if rec.Code != http.StatusFound {
			t.Fatalf("%s %s: %d %s", agent, target, rec.Code, rec.Body.String())
		}
		return rec.Header().Get("Location")
	}
	if got := loc("claude-1", "http://localhost:8080/"); got != "http://192.168.42.154:8805/" {
		t.Fatalf("first: %s", got)
	}
	if got := loc("claude-1", "http://127.0.0.1:8080/a"); got != "http://192.168.42.154:8805/a" {
		t.Errorf("same port again: %s", got)
	}
	if got := loc("claude-1", "http://localhost:9090/"); got != "http://192.168.42.154:8806/" {
		t.Errorf("second port: %s", got)
	}
	loc("claude-1", "http://localhost:9090/") // 9090 is now the newer loan
	// Both slots lent: the one asked for longest ago (8080's) goes to 7070.
	if got := loc("claude-1", "http://localhost:7070/"); got != "http://192.168.42.154:8805/" {
		t.Errorf("evicted: %s", got)
	}
	if p, _ := b.spare.target(8806); p != 9090 {
		t.Errorf("8806 serves %d", p)
	}
	// Another agent's slots are its own.
	if got := loc("claude-2", "http://localhost:8080/"); got != "http://192.168.42.154:8815/" {
		t.Errorf("claude-2: %s", got)
	}
}

func TestPortLinkRefuses(t *testing.T) {
	b := &Broker{cfg: Config{UIToken: "tok"}}
	b.ports, _ = parsePortMap("claude-1:3000=8800")
	for _, c := range []struct {
		agent, url string
		code       int
	}{
		{"claude-1", "http://example.org:8080/", http.StatusBadRequest},
		{"claude-1", "http://claude-2:8080/", http.StatusBadRequest},
		{"web-1", "http://localhost:8080/", http.StatusBadRequest},
		{"claude-1", "ftp://localhost:21/", http.StatusBadRequest},
		{"claude-1", "http://localhost:8080/", http.StatusConflict}, // no spare slots
	} {
		if rec := portLink(t, b, c.agent, c.url); rec.Code != c.code {
			t.Errorf("%s %s: %d %s", c.agent, c.url, rec.Code, rec.Body.String())
		}
	}
	req := httptest.NewRequest(http.MethodGet, "/port-link?agent=claude-1&url=http://localhost:3000/", nil)
	req.RemoteAddr = "127.0.0.1:5000"
	rec := httptest.NewRecorder()
	b.uiMux().ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Errorf("no session: %d", rec.Code)
	}
}

func TestSpareSlotProxiesTheLentPort(t *testing.T) {
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, "anketa") }))
	defer backend.Close()
	b := &Broker{cfg: Config{UIToken: "tok"}}
	var asked portForward
	b.portTarget = func(f portForward) string { asked = f; return backend.URL }
	h := b.portProxy(portForward{"claude-1", 0, 8805})
	get := func() *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodGet, "http://myhost:8805/", nil)
		req.AddCookie(sessionCookie(b))
		req.RemoteAddr = "127.0.0.1:5000"
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}
	if rec := get(); rec.Code != http.StatusNotFound {
		t.Fatalf("before a link: %d %s", rec.Code, rec.Body.String())
	}
	b.spare.lend([]int{8805}, 8080)
	if rec := get(); rec.Code != http.StatusOK || rec.Body.String() != "anketa" || asked != (portForward{"claude-1", 8080, 8805}) {
		t.Fatalf("lent: %d %s %v", rec.Code, rec.Body.String(), asked)
	}
}
