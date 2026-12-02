package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"
)

const appVerifier = "app-verifier-0123456789-0123456789-0123456789"

func appLogin(verifier string) string {
	return "/api/oidc/login?app=" + s256(verifier)
}

// appSignIn runs the app's flow and returns the code from the redirect to the
// app's URL scheme.
func (h *oidcHarness) appSignIn(t *testing.T, claims map[string]any) string {
	t.Helper()
	where, jar := h.signInFrom(t, appLogin(appVerifier), claims, nil)
	u, err := url.Parse(where)
	if err != nil || !strings.HasPrefix(where, defaultAppRedirect+"?") || u.Query().Get("code") == "" {
		t.Fatalf("app callback redirected to %q", where)
	}
	ui, _ := url.Parse(h.ui.URL)
	for _, c := range jar.Cookies(ui) {
		if c.Name == cookieName {
			t.Fatal("the app's flow set a session cookie")
		}
	}
	if s := h.sessionStatus(t, jar); s != http.StatusUnauthorized {
		t.Fatalf("the app's browser sheet got a session: %d", s)
	}
	return u.Query().Get("code")
}

type appSessionReply struct {
	Session, Expires, User, Error string
}

func (h *oidcHarness) exchange(t *testing.T, code, verifier string) (int, appSessionReply) {
	t.Helper()
	body, _ := json.Marshal(map[string]string{"code": code, "verifier": verifier})
	resp, err := http.Post(h.ui.URL+"/api/oidc/app-session", "application/json", strings.NewReader(string(body)))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var out appSessionReply
	_ = json.NewDecoder(resp.Body).Decode(&out)
	return resp.StatusCode, out
}

func (h *oidcHarness) withBearer(t *testing.T, method, path, value, contentType, body string) int {
	t.Helper()
	req, _ := http.NewRequest(method, h.ui.URL+path, strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+value)
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	return resp.StatusCode
}

func TestOIDCAppLoginChallenge(t *testing.T) {
	h := newOIDCHarness(t, nil)
	good := s256(appVerifier)
	for name, app := range map[string]string{
		"empty":       "",
		"short":       good[:42],
		"long":        good + "A",
		"padding":     good[:42] + "=",
		"plus":        "+" + good[1:],
		"slash":       "/" + good[1:],
		"hex sha-256": strings.Repeat("a", 64),
	} {
		resp, err := noRedirects(nil).Get(h.ui.URL + "/api/oidc/login?app=" + url.QueryEscape(app))
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusBadRequest {
			t.Errorf("%s challenge: status %d", name, resp.StatusCode)
		}
	}
	resp, err := noRedirects(nil).Get(h.ui.URL + "/api/oidc/login?app=" + good)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusFound {
		t.Fatalf("good challenge: status %d", resp.StatusCode)
	}
	r := httptest.NewRequest(http.MethodGet, "/api/oidc/callback", nil)
	for _, c := range resp.Cookies() {
		r.AddCookie(c)
	}
	f, ok := h.b.readFlow(r)
	if !ok || f.App != good {
		t.Fatalf("flow %+v (ok %v) does not keep the challenge", f, ok)
	}
	// The provider sees the broker's own PKCE challenge, not the app's.
	auth, _ := url.Parse(resp.Header.Get("Location"))
	if auth.Query().Get("code_challenge") == good {
		t.Fatal("the app's challenge went to the provider")
	}
}

func TestOIDCAppSignIn(t *testing.T) {
	h := newOIDCHarness(t, nil)
	code := h.appSignIn(t, verified("Ada@Example.org"))
	status, out := h.exchange(t, code, appVerifier)
	if status != http.StatusOK || out.User != "ada@example.org" || out.Session == "" {
		t.Fatalf("exchange: %d %+v", status, out)
	}
	exp, err := time.Parse(time.RFC3339, out.Expires)
	if err != nil || exp.Sub(time.Now()) < 59*time.Minute || exp.Sub(time.Now()) > time.Hour+time.Second {
		t.Fatalf("expires %q", out.Expires)
	}
	if out.Session != h.b.userSessionValue(exp, "ada@example.org", false) {
		t.Fatal("session is not the signed session value")
	}
	if s := h.withBearer(t, http.MethodGet, "/api/session", out.Session, "", ""); s != http.StatusNoContent {
		t.Fatalf("session with the app's Bearer: %d", s)
	}
	// Single use.
	if status, out := h.exchange(t, code, appVerifier); status != http.StatusBadRequest || out.Error == "" {
		t.Fatalf("second exchange: %d %+v", status, out)
	}
}

func TestOIDCAppSignInWhenOIDCOnly(t *testing.T) {
	h := newOIDCHarness(t, func(c *oidcConfig) { c.Only = true })
	code := h.appSignIn(t, verified("ada@example.org"))
	status, out := h.exchange(t, code, appVerifier)
	if status != http.StatusOK {
		t.Fatalf("exchange with BROKER_OIDC_ONLY: %d %+v", status, out)
	}
	if s := h.withBearer(t, http.MethodGet, "/api/session", out.Session, "", ""); s != http.StatusNoContent {
		t.Fatalf("app session with BROKER_OIDC_ONLY: %d", s)
	}
	// A token session value as Bearer does not count there, as the cookie does not.
	if s := h.withBearer(t, http.MethodGet, "/api/session", h.b.sessionValue(time.Now().Add(time.Hour)), "", ""); s != http.StatusUnauthorized {
		t.Fatalf("token session Bearer with BROKER_OIDC_ONLY: %d", s)
	}
}

func TestOIDCAppWrongVerifierUsesUpCode(t *testing.T) {
	h := newOIDCHarness(t, nil)
	code := h.appSignIn(t, verified("ada@example.org"))
	if status, out := h.exchange(t, code, "someone-elses-verifier-0123456789-0123456789"); status != http.StatusBadRequest || out.Error == "" {
		t.Fatalf("wrong verifier: %d %+v", status, out)
	}
	if status, _ := h.exchange(t, code, appVerifier); status != http.StatusBadRequest {
		t.Fatalf("code still usable after a wrong verifier: %d", status)
	}
}

func TestOIDCAppCodeExpires(t *testing.T) {
	h := newOIDCHarness(t, nil)
	code := h.appSignIn(t, verified("ada@example.org"))
	s := &h.b.oidc.appCodes
	s.mu.Lock()
	c := s.codes[code]
	c.created = time.Now().Add(-appCodeTTL - time.Second)
	s.codes[code] = c
	s.mu.Unlock()
	if status, _ := h.exchange(t, code, appVerifier); status != http.StatusBadRequest {
		t.Fatalf("expired code: %d", status)
	}
}

func TestOIDCAppExchangeBadRequests(t *testing.T) {
	h := newOIDCHarness(t, nil)
	if status, out := h.exchange(t, "never-issued", appVerifier); status != http.StatusBadRequest || out.Error == "" {
		t.Fatalf("unknown code: %d %+v", status, out)
	}
	if status, _ := h.exchange(t, "", ""); status != http.StatusBadRequest {
		t.Fatalf("empty request: %d", status)
	}
	resp, err := http.Post(h.ui.URL+"/api/oidc/app-session", "application/json", strings.NewReader("not json"))
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("not JSON: %d", resp.StatusCode)
	}
}

func TestOIDCAppSessionOffWithoutOIDC(t *testing.T) {
	h := newOIDCHarness(t, nil)
	h.b.oidc = nil
	if status, _ := h.exchange(t, "x", "y"); status != http.StatusNotFound {
		t.Fatalf("app-session with OIDC off: %d", status)
	}
}

func TestOIDCAppFailuresGoToTheApp(t *testing.T) {
	cases := []struct {
		name   string
		claims map[string]any
		tamper func(url.Values)
		want   string
	}{
		{"not allowed", verified("eve@example.org"), nil, "forbidden"},
		{"provider error", verified("ada@example.org"), func(q url.Values) { q.Set("error", "access_denied") }, "denied"},
		{"wrong state", verified("ada@example.org"), func(q url.Values) { q.Set("state", "x") }, "state"},
		{"wrong code", verified("ada@example.org"), func(q url.Values) { q.Set("code", "other") }, "exchange"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h := newOIDCHarness(t, nil)
			where, jar := h.signInFrom(t, appLogin(appVerifier), tc.claims, tc.tamper)
			if where != defaultAppRedirect+"?error="+tc.want {
				t.Fatalf("redirected to %q, want error %q", where, tc.want)
			}
			if s := h.sessionStatus(t, jar); s != http.StatusUnauthorized {
				t.Fatalf("session: %d", s)
			}
		})
	}
	t.Run("own redirect", func(t *testing.T) {
		h := newOIDCHarness(t, func(c *oidcConfig) { c.AppRedirect = "marathon-test://signed-in/cb?x=1" })
		where, _ := h.signInFrom(t, appLogin(appVerifier), verified("eve@example.org"), nil)
		if where != "marathon-test://signed-in/cb?error=forbidden&x=1" {
			t.Fatalf("redirected to %q", where)
		}
		where, _ = h.signInFrom(t, appLogin(appVerifier), verified("ada@example.org"), nil)
		if !strings.HasPrefix(where, "marathon-test://signed-in/cb?code=") {
			t.Fatalf("redirected to %q", where)
		}
	})
}

func TestAppRedirectFromEnv(t *testing.T) {
	for in, want := range map[string]string{
		"":                           defaultAppRedirect,
		"  ":                         defaultAppRedirect,
		"com.example.other://oidc":   "com.example.other://oidc",
		"com.example.other:/oidc":    "com.example.other:/oidc",
		"https://inbox.example/oidc": defaultAppRedirect,
		"http://inbox.example/oidc":  defaultAppRedirect,
		"/relative":                  defaultAppRedirect,
		"com.example.x://oidc#frag":  defaultAppRedirect,
		"::not a url":                defaultAppRedirect,
	} {
		if got := appRedirectFromEnv(in); got != want {
			t.Errorf("%q: got %q, want %q", in, got, want)
		}
	}
	t.Setenv("BROKER_OIDC_ISSUER", "https://kc.example/realms/m")
	t.Setenv("BROKER_OIDC_CLIENT_ID", "marathon")
	t.Setenv("BROKER_OIDC_CLIENT_SECRET", "s")
	t.Setenv("BROKER_OIDC_REDIRECT_URL", "https://inbox.example/api/oidc/callback")
	t.Setenv("BROKER_OIDC_ALLOW_GROUPS", "g")
	t.Setenv("BROKER_OIDC_APP_REDIRECT", "com.example.other://oidc")
	if c := oidcConfigFromEnv(); c == nil || c.AppRedirect != "com.example.other://oidc" {
		t.Fatalf("config %+v", c)
	}
}

func TestAppCodeStoreCap(t *testing.T) {
	var s appCodeStore
	var first string
	for i := 0; i < appCodeMax+5; i++ {
		c := s.add(s256(appVerifier), "ada")
		if i == 0 {
			first = c
		}
	}
	if len(s.codes) != appCodeMax {
		t.Fatalf("%d codes kept", len(s.codes))
	}
	if _, ok := s.codes[first]; ok {
		t.Fatal("the oldest code was kept over the cap")
	}
}

func TestSessionBearer(t *testing.T) {
	h := newOIDCHarness(t, nil)
	good := h.b.userSessionValue(time.Now().Add(time.Hour), "ada@example.org", false)
	parts := strings.Split(good, ".")
	tamperedUser := parts[0] + "." + strings.TrimRight(parts[1], "=") + "x." + parts[2]
	later := h.b.userSessionValue(time.Now().Add(2*time.Hour), "ada@example.org", false)
	tamperedExp := strings.Split(later, ".")[0] + "." + parts[1] + "." + parts[2]
	cases := map[string]string{
		"tampered user":   tamperedUser,
		"tampered expiry": tamperedExp,
		"expired":         h.b.userSessionValue(time.Now().Add(-time.Minute), "ada@example.org", false),
		"garbage":         "nope",
	}
	for name, v := range cases {
		if s := h.withBearer(t, http.MethodGet, "/api/session", v, "", ""); s != http.StatusUnauthorized {
			t.Errorf("%s: %d", name, s)
		}
	}
	if s := h.withBearer(t, http.MethodGet, "/api/session", good, "", ""); s != http.StatusNoContent {
		t.Fatalf("good session Bearer: %d", s)
	}
	// Like the BROKER_TOKEN Bearer, it skips the browser checks (JSON from this
	// origin): the request reaches the handler, which refuses the body itself.
	if s := h.withBearer(t, http.MethodPost, "/api/action", good, "text/plain", "x"); s == http.StatusForbidden || s == http.StatusUnauthorized {
		t.Fatalf("POST with session Bearer: %d", s)
	}
	// The host worker's endpoints take BROKER_TOKEN only.
	for _, p := range []string{"/host/next", "/host/term-next"} {
		if s := h.withBearer(t, http.MethodGet, p, good, "", ""); s != http.StatusUnauthorized {
			t.Errorf("%s with a session Bearer: %d", p, s)
		}
	}
	if s := h.withBearer(t, http.MethodPost, "/host/report", good, "application/json", "{}"); s != http.StatusUnauthorized {
		t.Errorf("/host/report with a session Bearer: %d", s)
	}
	// sessionUser names the app's user (logs, audit).
	r := httptest.NewRequest(http.MethodGet, "/api/oidc/save", nil)
	r.Header.Set("Authorization", "Bearer "+good)
	if who, ok := h.b.sessionUser(r); !ok || who != "ada@example.org" {
		t.Fatalf("sessionUser: %q %v", who, ok)
	}
	// With OIDC off, the OIDC session value is no longer accepted.
	h.b.oidc = nil
	if s := h.withBearer(t, http.MethodGet, "/api/session", good, "", ""); s != http.StatusUnauthorized {
		t.Fatalf("OIDC session Bearer with OIDC off: %d", s)
	}
}

func TestNodeTellsSSOApp(t *testing.T) {
	h := newOIDCHarness(t, nil)
	node := func() map[string]any {
		resp, err := http.Get(h.ui.URL + "/api/node")
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		var n map[string]any
		_ = json.NewDecoder(resp.Body).Decode(&n)
		return n
	}
	if n := node(); n["ssoApp"] != true || n["sso"] != true || n["tokenSignIn"] != true {
		t.Fatalf("node with OIDC: %v", n)
	}
	h.b.oidc = nil
	if n := node(); n["ssoApp"] != false || n["sso"] != false {
		t.Fatalf("node without OIDC: %v", n)
	}
}
