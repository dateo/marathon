package main

import (
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestAccessList(t *testing.T) {
	if _, err := parseAllow("10.8.0.11, 10.8.2.0/24 fd00::/8"); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{"10.8.1", "wg0", "10.0.0.0/33"} {
		if _, err := parseAllow(bad); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
	nets, _ := parseAllow("10.8.0.11 10.8.2.0/24")
	a := accessList{nets: nets, local: []net.IP{net.ParseIP("172.20.0.1"), net.ParseIP("10.8.0.2")}}
	cases := map[string]bool{
		"10.8.0.11": true, "10.8.0.12": false, "10.8.2.77": true, // listed
		"127.0.0.1": true, "172.20.0.1": true, "10.8.0.2": true, // this machine
		"192.168.1.5": false,
	}
	for ip, want := range cases {
		if got := a.allows(net.ParseIP(ip)); got != want {
			t.Errorf("%s: got %v, want %v", ip, got, want)
		}
	}
	if !(&accessList{}).allows(net.ParseIP("192.168.1.5")) {
		t.Error("an empty list must allow everyone")
	}

	b := &Broker{access: a}
	h := b.restrict(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) }))
	for addr, code := range map[string]int{"10.8.0.11:5000": http.StatusNoContent, "10.8.0.50:5000": http.StatusForbidden} {
		req := httptest.NewRequest(http.MethodGet, "/", nil)
		req.RemoteAddr = addr
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != code {
			t.Errorf("%s: %d, want %d", addr, rec.Code, code)
		}
	}
}

func TestDefaultGatewaysParses(t *testing.T) {
	_ = defaultGateways() // reads /proc/net/route; must not panic on any host
}

func TestErrorPages(t *testing.T) {
	nets, _ := parseAllow("10.8.0.11")
	b := &Broker{access: accessList{nets: nets}}
	h := b.restrict(securityHeaders(staticHandler()))
	get := func(addr, path, accept string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		req.RemoteAddr, req.Header = addr, http.Header{"Accept": {accept}}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}
	// A refused browser gets the dateo page, with its address and what to do.
	rec := get("10.8.0.50:4000", "/", "text/html")
	body := rec.Body.String()
	if rec.Code != 403 || !strings.Contains(body, "This device may not use the stack inbox") || !strings.Contains(body, "10.8.0.50") ||
		!strings.Contains(body, `href="/errors/error.css"`) || rec.Header().Get("Content-Security-Policy") == "" {
		t.Fatalf("refused page: %d %s", rec.Code, body)
	}
	// It may load the page's own styles and fonts, nothing else.
	if rec := get("10.8.0.50:4000", "/errors/error.css", "text/css"); rec.Code != 200 {
		t.Errorf("error.css for a refused client: %d", rec.Code)
	}
	if rec := get("10.8.0.50:4000", "/vendor/dateo/tokens.css", "text/css"); rec.Code != 200 {
		t.Errorf("tokens.css for a refused client: %d", rec.Code)
	}
	if !strings.Contains(body, `src="/brand/marathon-wordmark-dark.svg"`) || !strings.Contains(body, `href="/brand/favicon.svg"`) {
		t.Errorf("refused page without the logo or favicon: %s", body)
	}
	if rec := get("10.8.0.50:4000", "/brand/favicon.svg", "image/*"); rec.Code != 200 {
		t.Errorf("favicon for a refused client: %d", rec.Code)
	}
	if rec := get("10.8.0.50:4000", "/assets/", "*/*"); rec.Code != 403 {
		t.Errorf("assets for a refused client: %d", rec.Code)
	}
	// An API client gets JSON, never HTML.
	if rec := get("10.8.0.50:4000", "/api/inbox", "application/json"); rec.Code != 403 || !strings.Contains(rec.Body.String(), `"error"`) {
		t.Errorf("refused API call: %d %s", rec.Code, rec.Body.String())
	}
	// Unknown pages: the dateo 404 for browsers.
	if rec := get("10.8.0.11:4000", "/nope", "text/html"); rec.Code != 404 || !strings.Contains(rec.Body.String(), "This page does not exist") {
		t.Errorf("404 page: %d", rec.Code)
	}
	// Markup in the path is escaped.
	if rec := get("10.8.0.11:4000", "/%3Cscript%3E", "text/html"); strings.Contains(rec.Body.String(), "<script>") {
		t.Error("the path reached the page unescaped")
	}
}

func TestTerminalPageCSP(t *testing.T) {
	h := securityHeaders(staticHandler())
	for path, inline := range map[string]bool{"/terminal.html": true, "/": false, "/index.html": false} {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		c := rec.Header().Get("Content-Security-Policy")
		if strings.Contains(c, "'unsafe-inline'") != inline || !strings.Contains(c, "script-src 'self';") {
			t.Errorf("%s: CSP %q", path, c)
		}
		// A hash next to 'unsafe-inline' makes browsers ignore 'unsafe-inline': the
		// terminal page has none; the app allows BoopFace's style block by its hash.
		style := c[strings.Index(c, "style-src"):]
		style = style[:strings.Index(style, ";")]
		if strings.Contains(style, "'sha256-") == inline {
			t.Errorf("%s: style-src %q", path, style)
		}
		// The web UI frames the terminal page; nothing frames the rest.
		framed := strings.Contains(c, "frame-ancestors 'self'") && rec.Header().Get("X-Frame-Options") == "SAMEORIGIN"
		denied := strings.Contains(c, "frame-ancestors 'none'") && rec.Header().Get("X-Frame-Options") == "DENY"
		if framed != inline || denied == inline {
			t.Errorf("%s: framing %q, X-Frame-Options %q", path, c, rec.Header().Get("X-Frame-Options"))
		}
	}
}
