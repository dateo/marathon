package main

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
)

func TestParsePortMap(t *testing.T) {
	got, err := parsePortMap("claude-1:3000=8800,claude-1:3001=8801,claude-local-2:80=8805")
	want := []portForward{{"claude-1", 3000, 8800}, {"claude-1", 3001, 8801}, {"claude-local-2", 80, 8805}}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v, %v", got, err)
	}
	if got, err := parsePortMap(""); err != nil || len(got) != 0 {
		t.Fatalf("empty: %v, %v", got, err)
	}
	for _, bad := range []string{"claude-1:3000", "claude-1=8800", "web-1:3000=8800", "claude-1:x=8800",
		"claude-1:0=8800", "claude-1:3000=70000", "claude-1:3000=8800,claude-2:3000=8800"} {
		if _, err := parsePortMap(bad); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
}

// portBroker serves one forward whose target is the given backend.
func portBroker(t *testing.T, backend *httptest.Server) (*Broker, http.Handler) {
	t.Helper()
	b := &Broker{cfg: Config{UIToken: "tok"}}
	b.portTarget = func(portForward) string { return backend.URL }
	return b, b.portProxy(portForward{"claude-1", 3000, 8800})
}

func sessionCookie(b *Broker) *http.Cookie {
	return &http.Cookie{Name: cookieName, Value: b.sessionValue(time.Now().Add(time.Hour))}
}

func TestPortProxyNeedsSession(t *testing.T) {
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, "app page") }))
	defer backend.Close()
	b, h := portBroker(t, backend)

	req := httptest.NewRequest(http.MethodGet, "http://myhost:8800/", nil)
	req.Header.Set("Accept", "text/html")
	req.RemoteAddr = "127.0.0.1:5000"
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized || !strings.Contains(rec.Body.String(), `href="http://myhost:8791/"`) ||
		strings.Contains(rec.Body.String(), "app page") {
		t.Fatalf("no cookie: %d %s", rec.Code, rec.Body.String())
	}

	req = httptest.NewRequest(http.MethodGet, "http://myhost:8800/", nil)
	req.AddCookie(sessionCookie(b))
	req.RemoteAddr = "127.0.0.1:5000"
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || rec.Body.String() != "app page" {
		t.Fatalf("cookie: %d %s", rec.Code, rec.Body.String())
	}
	// With BROKER_PUBLIC_URL the link is that address.
	t.Setenv("BROKER_PUBLIC_URL", "http://10.0.0.4:9000")
	req = httptest.NewRequest(http.MethodGet, "http://myhost:8800/", nil)
	req.Header.Set("Accept", "text/html")
	req.RemoteAddr = "127.0.0.1:5000"
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if !strings.Contains(rec.Body.String(), `href="http://10.0.0.4:9000"`) {
		t.Errorf("public url: %s", rec.Body.String())
	}
	rec = httptest.NewRecorder() // back to the app's response below
	req = httptest.NewRequest(http.MethodGet, "http://myhost:8800/", nil)
	req.AddCookie(sessionCookie(b))
	req.RemoteAddr = "127.0.0.1:5000"
	h.ServeHTTP(rec, req)
	// The app's own headers are not replaced by the UI's.
	if rec.Header().Get("Content-Security-Policy") != "" {
		t.Errorf("the proxied response got the UI's CSP")
	}
}

func TestPortProxyStripsBrokerCookies(t *testing.T) {
	var seen string
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen = r.Header.Get("Cookie")
		w.Header().Add("Set-Cookie", "stack_inbox=x; Path=/")
		w.Header().Add("Set-Cookie", "stack_inbox_oidc=y; Path=/")
		w.Header().Add("Set-Cookie", "app=2; Path=/")
	}))
	defer backend.Close()
	b, h := portBroker(t, backend)

	req := httptest.NewRequest(http.MethodGet, "http://myhost:8800/", nil)
	req.Header.Set("Cookie", "stack_inbox_oidc=z; "+sessionCookie(b).String()+"; app=1")
	req.RemoteAddr = "127.0.0.1:5000"
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if seen != "app=1" {
		t.Errorf("the app saw cookies %q", seen)
	}
	if got := rec.Header().Values("Set-Cookie"); len(got) != 1 || got[0] != "app=2; Path=/" {
		t.Errorf("client got Set-Cookie %q", got)
	}
}

func TestPortProxyWebSocket(t *testing.T) {
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true})
		if err != nil {
			return
		}
		defer c.CloseNow()
		typ, msg, err := c.Read(r.Context())
		if err == nil {
			c.Write(r.Context(), typ, msg)
		}
	}))
	defer backend.Close()
	b, h := portBroker(t, backend)
	front := httptest.NewServer(h)
	defer front.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	c, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(front.URL, "http"), &websocket.DialOptions{
		HTTPHeader: http.Header{"Cookie": {sessionCookie(b).String()}}})
	if err != nil {
		t.Fatal(err)
	}
	defer c.CloseNow()
	if err := c.Write(ctx, websocket.MessageText, []byte("ping")); err != nil {
		t.Fatal(err)
	}
	_, msg, err := c.Read(ctx)
	if err != nil || string(msg) != "ping" {
		t.Fatalf("echo: %q, %v", msg, err)
	}

	// Without the cookie the upgrade is refused before it reaches the app.
	if _, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(front.URL, "http"), nil); err == nil {
		t.Error("upgrade without a session worked")
	}
}

func TestPortProxyNothingListening(t *testing.T) {
	backend := httptest.NewServer(http.NotFoundHandler())
	b, h := portBroker(t, backend)
	backend.Close()

	req := httptest.NewRequest(http.MethodGet, "http://myhost:8800/", nil)
	req.Header.Set("Accept", "text/html")
	req.AddCookie(sessionCookie(b))
	req.RemoteAddr = "127.0.0.1:5000"
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	body := rec.Body.String()
	if rec.Code != http.StatusBadGateway || !strings.Contains(body, "0.0.0.0") || !strings.Contains(body, "claude-1:3000") {
		t.Fatalf("%d %s", rec.Code, body)
	}
}

func TestPortProxyRestricted(t *testing.T) {
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, "app page") }))
	defer backend.Close()
	b, h := portBroker(t, backend)
	nets, _ := parseAllow("10.8.0.11")
	b.access = accessList{nets: nets}

	hits := 0
	backend.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { hits++ })
	// The UI's public assets do not apply here: they are the app's paths.
	for _, path := range []string{"/errors/x.css", "/brand/x.svg", "/vendor/dateo/x.css"} {
		req := httptest.NewRequest(http.MethodGet, "http://myhost:8800"+path, nil)
		req.AddCookie(sessionCookie(b))
		req.RemoteAddr = "10.8.0.50:5000"
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusForbidden || hits != 0 {
			t.Errorf("%s from a refused address: %d, backend hits %d", path, rec.Code, hits)
		}
	}
	for addr, code := range map[string]int{"10.8.0.11:5000": http.StatusOK, "10.8.0.50:5000": http.StatusForbidden} {
		req := httptest.NewRequest(http.MethodGet, "http://myhost:8800/", nil)
		req.AddCookie(sessionCookie(b))
		req.RemoteAddr = addr
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != code {
			t.Errorf("%s: %d, want %d", addr, rec.Code, code)
		}
	}
}

// An agent's app on a forwarded port is another origin than the web UI: its
// pages must not be able to use the UI's cookie.
func TestAgentPortOriginRefused(t *testing.T) {
	b := &Broker{cfg: Config{UIToken: "tok"}, store: NewStore()}
	b.host.polledAt = time.Now() // a worker is connected: only the origin check can refuse
	h := b.uiMux()
	for _, c := range []struct{ method, path string }{{http.MethodPost, "/api/session/rename"}, {http.MethodPost, "/api/chat/send"}, {http.MethodGet, "/api/term?agent=claude-1&pane=%253"}} {
		req := httptest.NewRequest(c.method, "http://host:8791"+c.path, strings.NewReader("{}"))
		req.Header.Set("Origin", "http://host:8800")
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Connection", "Upgrade")
		req.Header.Set("Upgrade", "websocket")
		req.Header.Set("Sec-WebSocket-Version", "13")
		req.Header.Set("Sec-WebSocket-Key", "dGhlIHNhbXBsZSBub25jZQ==")
		req.AddCookie(sessionCookie(b))
		req.RemoteAddr = "127.0.0.1:5000"
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusForbidden {
			t.Errorf("%s %s from the agent port origin: %d %s", c.method, c.path, rec.Code, rec.Body.String())
		}
	}
	// Positive control: the same requests from the UI's own origin are not refused.
	for _, c := range []struct{ method, path string }{{http.MethodPost, "/api/session/rename"}, {http.MethodGet, "/api/activity"}} {
		req := httptest.NewRequest(c.method, "http://host:8791"+c.path, strings.NewReader("{}"))
		req.Header.Set("Origin", "http://host:8791")
		req.Header.Set("Content-Type", "application/json")
		req.AddCookie(sessionCookie(b))
		req.RemoteAddr = "127.0.0.1:5000"
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code == http.StatusForbidden {
			t.Errorf("%s %s from the UI origin refused: %s", c.method, c.path, rec.Body.String())
		}
	}
	// A plain GET from the agent port origin is refused too, by Origin or by Sec-Fetch-Site.
	for _, hd := range []http.Header{{"Origin": {"http://host:8800"}}, {"Sec-Fetch-Site": {"same-site"}}, {"Sec-Fetch-Site": {"cross-site"}}} {
		req := httptest.NewRequest(http.MethodGet, "http://host:8791/api/activity", nil)
		req.Header = hd
		req.AddCookie(sessionCookie(b))
		req.RemoteAddr = "127.0.0.1:5000"
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusForbidden {
			t.Errorf("GET /api/activity with %v: %d", hd, rec.Code)
		}
	}
	for _, hd := range []http.Header{{}, {"Sec-Fetch-Site": {"same-origin"}}, {"Sec-Fetch-Site": {"none"}}} {
		req := httptest.NewRequest(http.MethodGet, "http://host:8791/api/activity", nil)
		req.Header = hd
		req.AddCookie(sessionCookie(b))
		req.RemoteAddr = "127.0.0.1:5000"
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code == http.StatusForbidden {
			t.Errorf("GET /api/activity with %v refused", hd)
		}
	}
}

// An app on an agent port can set a junk stack_inbox cookie for a path; the
// valid one still counts.
func TestSessionSurvivesJunkCookie(t *testing.T) {
	b := &Broker{cfg: Config{UIToken: "tok"}}
	req := httptest.NewRequest(http.MethodGet, "/api/session", nil)
	req.AddCookie(&http.Cookie{Name: cookieName, Value: "junk"})
	req.AddCookie(sessionCookie(b))
	if !b.validSession(req) {
		t.Error("a junk cookie in front of the valid one logged the user out")
	}
}

func TestPortProxyOtherErrorIsPlain502(t *testing.T) {
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, _, _ := w.(http.Hijacker).Hijack()
		c.Close() // closes without an answer: not a refused connection
	}))
	defer backend.Close()
	b, h := portBroker(t, backend)
	req := httptest.NewRequest(http.MethodGet, "http://myhost:8800/", nil)
	req.Header.Set("Accept", "text/html")
	req.AddCookie(sessionCookie(b))
	req.RemoteAddr = "127.0.0.1:5000"
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadGateway || strings.Contains(rec.Body.String(), "0.0.0.0") {
		t.Fatalf("%d %s", rec.Code, rec.Body.String())
	}
}

func TestParsePortMapReserved(t *testing.T) {
	if _, err := parsePortMap("claude-1:3000=8791", 8790, 8791); err == nil {
		t.Error("the UI port was accepted as a host port")
	}
	if _, err := parsePortMap("claude-1:3000=8800", 8790, 8791); err != nil {
		t.Error(err)
	}
	if addrPort(":8791") != 8791 || addrPort("0.0.0.0:8790") != 8790 || addrPort("x") != 0 {
		t.Error("addrPort")
	}
}

func TestAPIPorts(t *testing.T) {
	get := func(b *Broker) string {
		req := httptest.NewRequest(http.MethodGet, "/api/ports", nil)
		req.AddCookie(sessionCookie(b))
		req.RemoteAddr = "127.0.0.1:5000"
		rec := httptest.NewRecorder()
		b.uiMux().ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("%d %s", rec.Code, rec.Body.String())
		}
		return strings.TrimSpace(rec.Body.String())
	}
	b := &Broker{cfg: Config{UIToken: "tok"}}
	if got := get(b); got != `{"agents":{}}` {
		t.Errorf("no map: %s", got)
	}
	b.ports, _ = parsePortMap("claude-1:3000=8800,claude-1:3001=8801,claude-2:80=8805")
	var out struct {
		Agents map[string][]struct{ Port, Host int }
	}
	if err := json.Unmarshal([]byte(get(b)), &out); err != nil {
		t.Fatal(err)
	}
	if len(out.Agents) != 2 || len(out.Agents["claude-1"]) != 2 || out.Agents["claude-1"][1].Port != 3001 || out.Agents["claude-1"][1].Host != 8801 || out.Agents["claude-2"][0].Port != 80 {
		t.Errorf("grouped: %+v", out)
	}
}
