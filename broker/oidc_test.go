package main

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	jose "github.com/go-jose/go-jose/v4"
)

// fakeProvider is a minimal OpenID provider: discovery, JWKS, a token endpoint
// that checks the PKCE verifier, and an ID token the test can shape.
type fakeProvider struct {
	srv    *httptest.Server
	key    *rsa.PrivateKey // publishes this key in its JWKS
	signer *rsa.PrivateKey // signs with this one (another key: forged token)

	mu        sync.Mutex
	challenge string         // code_challenge of the last authorization request
	nonce     string         // nonce of the last authorization request
	claims    map[string]any // ID token claims; iss, aud, exp, iat, nonce are filled in unless set
}

func newFakeProvider(t *testing.T) *fakeProvider {
	k, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	p := &fakeProvider{key: k, signer: k}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /.well-known/openid-configuration", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, 200, map[string]any{
			"issuer": p.srv.URL, "authorization_endpoint": p.srv.URL + "/auth", "token_endpoint": p.srv.URL + "/token",
			"jwks_uri": p.srv.URL + "/jwks", "end_session_endpoint": p.srv.URL + "/logout",
			"id_token_signing_alg_values_supported": []string{"RS256"},
		})
	})
	mux.HandleFunc("GET /jwks", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, 200, jose.JSONWebKeySet{Keys: []jose.JSONWebKey{{Key: &p.key.PublicKey, KeyID: "k1", Algorithm: "RS256", Use: "sig"}}})
	})
	mux.HandleFunc("POST /token", func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		p.mu.Lock()
		defer p.mu.Unlock()
		sum := sha256.Sum256([]byte(r.Form.Get("code_verifier")))
		if r.Form.Get("code") != "good-code" || base64.RawURLEncoding.EncodeToString(sum[:]) != p.challenge {
			writeJSON(w, 400, map[string]string{"error": "invalid_grant"})
			return
		}
		if id, secret, _ := r.BasicAuth(); id != "marathon" || secret != "s3cret" {
			writeJSON(w, 401, map[string]string{"error": "invalid_client"})
			return
		}
		c := map[string]any{"iss": p.srv.URL, "aud": "marathon", "exp": time.Now().Add(5 * time.Minute).Unix(),
			"iat": time.Now().Unix(), "nonce": p.nonce}
		for k, v := range p.claims {
			c[k] = v
		}
		sig, _ := jose.NewSigner(jose.SigningKey{Algorithm: jose.RS256, Key: p.signer}, (&jose.SignerOptions{}).WithHeader("kid", "k1"))
		raw, _ := json.Marshal(c)
		obj, _ := sig.Sign(raw)
		idt, _ := obj.CompactSerialize()
		writeJSON(w, 200, map[string]any{"access_token": "at", "token_type": "Bearer", "expires_in": 300, "id_token": idt})
	})
	p.srv = httptest.NewServer(mux)
	t.Cleanup(p.srv.Close)
	return p
}

type oidcHarness struct {
	b  *Broker
	ui *httptest.Server
	p  *fakeProvider
}

func newOIDCHarness(t *testing.T, mutate func(*oidcConfig)) *oidcHarness {
	p := newFakeProvider(t)
	b := &Broker{cfg: Config{HookSecret: testHookSecret, UIToken: "ui", QuestionWait: 5 * time.Second}, store: NewStore()}
	ui := httptest.NewUnstartedServer(nil)
	ui.Start()
	cfg := &oidcConfig{Issuer: p.srv.URL, ClientID: "marathon", ClientSecret: "s3cret",
		RedirectURL: ui.URL + "/api/oidc/callback", Scopes: []string{"openid", "email"},
		AllowEmails: []string{"ada@example.org"}, AllowGroups: []string{"marathon-users"}, SessionTTL: time.Hour}
	if mutate != nil {
		mutate(cfg)
	}
	b.oidc = newOIDCAuth(cfg)
	ui.Config.Handler = b.uiMux()
	t.Cleanup(ui.Close)
	return &oidcHarness{b: b, ui: ui, p: p}
}

func noRedirects(jar http.CookieJar) *http.Client {
	return &http.Client{Jar: jar, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
}

// signIn runs the flow with the given claims and returns where the callback
// sent the browser and the browser's cookie jar.
func (h *oidcHarness) signIn(t *testing.T, claims map[string]any, tamper func(q url.Values)) (string, http.CookieJar) {
	t.Helper()
	return h.signInFrom(t, "/api/oidc/login", claims, tamper)
}

// signInFrom is signIn starting at the given login path (the app adds ?app=).
func (h *oidcHarness) signInFrom(t *testing.T, login string, claims map[string]any, tamper func(q url.Values)) (string, http.CookieJar) {
	t.Helper()
	jar, _ := cookiejar.New(nil)
	c := noRedirects(jar)
	resp, err := c.Get(h.ui.URL + login)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusFound {
		t.Fatalf("login: status %d", resp.StatusCode)
	}
	auth, _ := url.Parse(resp.Header.Get("Location"))
	aq := auth.Query()
	if !strings.HasPrefix(auth.String(), h.p.srv.URL+"/auth?") || aq.Get("code_challenge_method") != "S256" ||
		aq.Get("client_id") != "marathon" || aq.Get("nonce") == "" || aq.Get("state") == "" {
		t.Fatalf("authorization request: %s", auth)
	}
	h.p.mu.Lock()
	h.p.challenge, h.p.nonce, h.p.claims = aq.Get("code_challenge"), aq.Get("nonce"), claims
	h.p.mu.Unlock()
	cb := url.Values{"code": {"good-code"}, "state": {aq.Get("state")}}
	if tamper != nil {
		tamper(cb)
	}
	resp, err = c.Get(h.ui.URL + "/api/oidc/callback?" + cb.Encode())
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("callback: status %d", resp.StatusCode)
	}
	return resp.Header.Get("Location"), jar
}

func (h *oidcHarness) sessionStatus(t *testing.T, jar http.CookieJar) int {
	t.Helper()
	resp, err := noRedirects(jar).Get(h.ui.URL + "/api/session")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	return resp.StatusCode
}

func verified(email string) map[string]any {
	return map[string]any{"sub": "u1", "email": email, "email_verified": true}
}

func TestOIDCSignIn(t *testing.T) {
	h := newOIDCHarness(t, nil)
	where, jar := h.signIn(t, verified("Ada@Example.org"), nil)
	if where != "/" {
		t.Fatalf("redirected to %q", where)
	}
	if s := h.sessionStatus(t, jar); s != http.StatusNoContent {
		t.Fatalf("session: %d", s)
	}
	// The state cookie is used up: replaying the callback fails.
	u, _ := url.Parse(h.ui.URL)
	for _, c := range jar.Cookies(&url.URL{Scheme: "http", Host: u.Host, Path: "/api/oidc/"}) {
		if c.Name == oidcStateCookie {
			t.Fatal("state cookie left after the callback")
		}
	}
}

func TestOIDCGroupSignIn(t *testing.T) {
	h := newOIDCHarness(t, nil)
	where, jar := h.signIn(t, map[string]any{"sub": "u2", "preferred_username": "bob", "groups": []string{"/other", "/marathon-users"}}, nil)
	if where != "/" || h.sessionStatus(t, jar) != http.StatusNoContent {
		t.Fatalf("group member refused: %q", where)
	}
}

func TestOIDCRoleSignIn(t *testing.T) {
	roles := func(c *oidcConfig) {
		c.AllowEmails, c.AllowGroups, c.AllowRoles, c.AllowRealmRoles = nil, nil, []string{"inbox-user"}, []string{"marathon-admin"}
	}
	cases := []struct {
		name   string
		claims map[string]any
		want   string
	}{
		{"client role", map[string]any{"sub": "r1", "resource_access": map[string]any{
			"account": map[string]any{"roles": []string{"view-profile"}}, "marathon": map[string]any{"roles": []string{"inbox-user"}}}}, "/"},
		{"realm role", map[string]any{"sub": "r2", "realm_access": map[string]any{"roles": []string{"offline_access", "marathon-admin"}}}, "/"},
		{"role of another client", map[string]any{"sub": "r3", "resource_access": map[string]any{
			"other-app": map[string]any{"roles": []string{"inbox-user"}}}}, "/?signin_error=forbidden"},
		{"client role name as realm role", map[string]any{"sub": "r4", "realm_access": map[string]any{"roles": []string{"inbox-user"}}}, "/?signin_error=forbidden"},
		{"realm role name as client role", map[string]any{"sub": "r5", "resource_access": map[string]any{
			"marathon": map[string]any{"roles": []string{"marathon-admin"}}}}, "/?signin_error=forbidden"},
		{"no roles", map[string]any{"sub": "r6"}, "/?signin_error=forbidden"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h := newOIDCHarness(t, roles)
			if where, _ := h.signIn(t, tc.claims, nil); where != tc.want {
				t.Fatalf("redirected to %q, want %q", where, tc.want)
			}
		})
	}
}

func TestOIDCRolesFromEnv(t *testing.T) {
	t.Setenv("BROKER_OIDC_ISSUER", "https://kc.example/realms/m")
	t.Setenv("BROKER_OIDC_CLIENT_ID", "marathon")
	t.Setenv("BROKER_OIDC_CLIENT_SECRET", "s")
	t.Setenv("BROKER_OIDC_REDIRECT_URL", "https://inbox.example/api/oidc/callback")
	t.Setenv("BROKER_OIDC_ALLOW_ROLES", "inbox-user, realm:marathon-admin realm:")
	c := oidcConfigFromEnv()
	if c == nil {
		t.Fatal("roles alone should enable OIDC")
	}
	if strings.Join(c.AllowRoles, ",") != "inbox-user" || strings.Join(c.AllowRealmRoles, ",") != "marathon-admin" {
		t.Fatalf("roles %q, realm roles %q", c.AllowRoles, c.AllowRealmRoles)
	}
	before := c.fingerprint()
	c.AllowRoles = append(c.AllowRoles, "other")
	if c.fingerprint() == before {
		t.Fatal("changing the roles must end existing sessions")
	}
}

func TestOIDCRefusals(t *testing.T) {
	expired := verified("ada@example.org")
	expired["exp"] = time.Now().Add(-time.Minute).Unix()
	wrongAud := verified("ada@example.org")
	wrongAud["aud"] = "someone-else"
	wrongIss := verified("ada@example.org")
	wrongIss["iss"] = "https://evil.example"
	wrongNonce := verified("ada@example.org")
	wrongNonce["nonce"] = "replayed"
	cases := []struct {
		name   string
		claims map[string]any
		tamper func(url.Values)
		forge  bool
		want   string
	}{
		{"not allowed", verified("eve@example.org"), nil, false, "forbidden"},
		{"unverified email", map[string]any{"sub": "u1", "email": "ada@example.org", "email_verified": false}, nil, false, "forbidden"},
		{"no email_verified", map[string]any{"sub": "u1", "email": "ada@example.org"}, nil, false, "forbidden"},
		{"other group", map[string]any{"sub": "u1", "groups": []string{"admins"}}, nil, false, "forbidden"},
		{"wrong state", verified("ada@example.org"), func(q url.Values) { q.Set("state", "x") }, false, "state"},
		{"no state", verified("ada@example.org"), func(q url.Values) { q.Del("state") }, false, "state"},
		{"wrong code", verified("ada@example.org"), func(q url.Values) { q.Set("code", "other") }, false, "exchange"},
		{"provider error", verified("ada@example.org"), func(q url.Values) { q.Set("error", "access_denied") }, false, "denied"},
		{"expired", expired, nil, false, "token"},
		{"wrong audience", wrongAud, nil, false, "token"},
		{"wrong issuer", wrongIss, nil, false, "token"},
		{"wrong nonce", wrongNonce, nil, false, "token"},
		{"forged signature", verified("ada@example.org"), nil, true, "token"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h := newOIDCHarness(t, nil)
			if tc.forge {
				h.p.signer, _ = rsa.GenerateKey(rand.Reader, 2048)
			}
			where, jar := h.signIn(t, tc.claims, tc.tamper)
			if where != "/?signin_error="+tc.want {
				t.Fatalf("redirected to %q, want error %q", where, tc.want)
			}
			if s := h.sessionStatus(t, jar); s != http.StatusUnauthorized {
				t.Fatalf("session: %d", s)
			}
		})
	}
}

func TestOIDCStateCookieRequired(t *testing.T) {
	h := newOIDCHarness(t, nil)
	jar, _ := cookiejar.New(nil)
	resp, err := noRedirects(jar).Get(h.ui.URL + "/api/oidc/callback?code=good-code&state=abc")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.Header.Get("Location") != "/?signin_error=state" {
		t.Fatalf("callback without a flow: %q", resp.Header.Get("Location"))
	}
}

func TestOIDCSessionEndsWhenAllowListChanges(t *testing.T) {
	h := newOIDCHarness(t, nil)
	_, jar := h.signIn(t, verified("ada@example.org"), nil)
	h.b.oidc.cfg.AllowEmails = []string{"bob@example.org"}
	if s := h.sessionStatus(t, jar); s != http.StatusUnauthorized {
		t.Fatalf("session survived the allow list change: %d", s)
	}
}

func TestOIDCOnly(t *testing.T) {
	h := newOIDCHarness(t, func(c *oidcConfig) { c.Only = true })
	req, _ := http.NewRequest(http.MethodPost, h.ui.URL+"/api/login", strings.NewReader(`{"token":"ui"}`))
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("token sign-in with BROKER_OIDC_ONLY: %d", resp.StatusCode)
	}
	// An old token cookie no longer counts, the Bearer token (stackctl) still does.
	var jar http.CookieJar
	jar, _ = cookiejar.New(nil)
	u, _ := url.Parse(h.ui.URL)
	jar.SetCookies(u, []*http.Cookie{{Name: cookieName, Value: h.b.sessionValue(time.Now().Add(time.Hour)), Path: "/"}})
	if s := h.sessionStatus(t, jar); s != http.StatusUnauthorized {
		t.Fatalf("token cookie accepted with BROKER_OIDC_ONLY: %d", s)
	}
	req, _ = http.NewRequest(http.MethodGet, h.ui.URL+"/api/session", nil)
	req.Header.Set("Authorization", "Bearer ui")
	resp, _ = http.DefaultClient.Do(req)
	resp.Body.Close()
	if resp.StatusCode != http.StatusNoContent {
		t.Fatalf("Bearer with BROKER_OIDC_ONLY: %d", resp.StatusCode)
	}
	_, jar = h.signIn(t, verified("ada@example.org"), nil)
	if s := h.sessionStatus(t, jar); s != http.StatusNoContent {
		t.Fatalf("OIDC session with BROKER_OIDC_ONLY: %d", s)
	}
}

func TestOIDCLogoutEndsProviderSession(t *testing.T) {
	h := newOIDCHarness(t, nil)
	_, jar := h.signIn(t, verified("ada@example.org"), nil)
	req, _ := http.NewRequest(http.MethodPost, h.ui.URL+"/api/logout", nil)
	req.Header.Set("Origin", h.ui.URL)
	resp, err := noRedirects(jar).Do(req)
	if err != nil {
		t.Fatal(err)
	}
	var out struct{ Redirect string }
	_ = json.NewDecoder(resp.Body).Decode(&out)
	resp.Body.Close()
	u, _ := url.Parse(out.Redirect)
	if !strings.HasPrefix(out.Redirect, h.p.srv.URL+"/logout?") || u.Query().Get("client_id") != "marathon" ||
		u.Query().Get("post_logout_redirect_uri") != h.ui.URL+"/" {
		t.Fatalf("logout redirect %q", out.Redirect)
	}
	if s := h.sessionStatus(t, jar); s != http.StatusUnauthorized {
		t.Fatalf("session after logout: %d", s)
	}
}

func TestOIDCSessionNotValidWhenOff(t *testing.T) {
	h := newOIDCHarness(t, nil)
	_, jar := h.signIn(t, verified("ada@example.org"), nil)
	h.b.oidc = nil
	if s := h.sessionStatus(t, jar); s != http.StatusUnauthorized {
		t.Fatalf("OIDC session accepted with OIDC off: %d", s)
	}
}

func TestOIDCConfigValidation(t *testing.T) {
	ok := oidcConfig{Issuer: "https://kc.example/realms/m", ClientID: "c", ClientSecret: "s",
		RedirectURL: "https://inbox.example/api/oidc/callback", Scopes: []string{"openid"}, AllowGroups: []string{"g"}}
	if err := ok.validate(); err != nil {
		t.Fatal(err)
	}
	bad := map[string]func(*oidcConfig){
		"no allow list":   func(c *oidcConfig) { c.AllowGroups = nil },
		"no secret":       func(c *oidcConfig) { c.ClientSecret = "" },
		"no redirect":     func(c *oidcConfig) { c.RedirectURL = "" },
		"redirect path":   func(c *oidcConfig) { c.RedirectURL = "https://inbox.example/elsewhere" },
		"no openid scope": func(c *oidcConfig) { c.Scopes = []string{"email"} },
		"issuer scheme":   func(c *oidcConfig) { c.Issuer = "ftp://kc" },
	}
	for name, mut := range bad {
		c := ok
		mut(&c)
		if c.validate() == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

func TestNodeTellsSignInMethods(t *testing.T) {
	h := newOIDCHarness(t, func(c *oidcConfig) { c.Only = true })
	resp, err := http.Get(h.ui.URL + "/api/node")
	if err != nil {
		t.Fatal(err)
	}
	var n map[string]any
	_ = json.NewDecoder(resp.Body).Decode(&n)
	resp.Body.Close()
	if n["sso"] != true || n["tokenSignIn"] != false {
		t.Fatalf("node: %v", n)
	}
}
