package main

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestNormalizeIssuer(t *testing.T) {
	for in, want := range map[string]string{
		"https://kc.example/realms/m":                                   "https://kc.example/realms/m",
		" https://kc.example/realms/m/ ":                                "https://kc.example/realms/m",
		"https://kc.example/realms/m/.well-known/openid-configuration":  "https://kc.example/realms/m",
		"https://kc.example/realms/m/.well-known/openid-configuration/": "https://kc.example/realms/m",
	} {
		if got := normalizeIssuer(in); got != want {
			t.Errorf("normalizeIssuer(%q) = %q, want %q", in, got, want)
		}
	}
}

func discoveryJSON(mut func(map[string]any)) string {
	d := map[string]any{
		"issuer": "https://kc.example/realms/m", "authorization_endpoint": "https://kc.example/realms/m/auth",
		"token_endpoint": "https://kc.example/realms/m/token", "jwks_uri": "https://kc.example/realms/m/certs",
		"end_session_endpoint": "https://kc.example/realms/m/logout", "response_types_supported": []string{"code", "id_token"},
		"grant_types_supported": []string{"authorization_code", "refresh_token"}, "code_challenge_methods_supported": []string{"plain", "S256"},
		"id_token_signing_alg_values_supported": []string{"RS256", "HS256"},
		"token_endpoint_auth_methods_supported": []string{"client_secret_basic", "private_key_jwt"},
		"userinfo_endpoint":                     "https://kc.example/realms/m/userinfo", // not kept
	}
	if mut != nil {
		mut(d)
	}
	b, _ := json.Marshal(d)
	return string(b)
}

func TestCheckDiscovery(t *testing.T) {
	info, err := checkDiscovery([]byte(discoveryJSON(nil)), "https://kc.example/realms/m")
	if err != nil {
		t.Fatal(err)
	}
	if info.Issuer != "https://kc.example/realms/m" || info.JWKS == "" || len(info.Warnings) != 0 {
		t.Fatalf("info %+v", info)
	}
	bad := map[string]func(map[string]any){
		"no issuer":         func(d map[string]any) { delete(d, "issuer") },
		"no token endpoint": func(d map[string]any) { delete(d, "token_endpoint") },
		"no jwks":           func(d map[string]any) { d["jwks_uri"] = "ftp://x" },
		"no code flow":      func(d map[string]any) { d["response_types_supported"] = []string{"id_token"} },
		"no auth code":      func(d map[string]any) { d["grant_types_supported"] = []string{"client_credentials"} },
		"no S256":           func(d map[string]any) { d["code_challenge_methods_supported"] = []string{"plain"} },
		"HMAC only":         func(d map[string]any) { d["id_token_signing_alg_values_supported"] = []string{"HS256"} },
		"other issuer":      func(d map[string]any) { d["issuer"] = "https://evil.example/realms/m" },
	}
	for name, mut := range bad {
		if _, err := checkDiscovery([]byte(discoveryJSON(mut)), "https://kc.example/realms/m"); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	if _, err := checkDiscovery([]byte("<html>"), ""); err == nil {
		t.Error("HTML accepted")
	}
	info, err = checkDiscovery([]byte(discoveryJSON(func(d map[string]any) {
		delete(d, "code_challenge_methods_supported")
		delete(d, "end_session_endpoint")
		d["issuer"] = "http://kc.example/realms/m"
	})), "")
	if err != nil || len(info.Warnings) != 3 {
		t.Fatalf("warnings %v, err %v", info, err)
	}
}

func TestDiscoverProvider(t *testing.T) {
	p := newFakeProvider(t)
	for _, src := range []string{p.srv.URL, p.srv.URL + "/", p.srv.URL + wellKnownPath} {
		info, err := discoverProvider(context.Background(), http.DefaultClient, src)
		if err != nil || info.Issuer != p.srv.URL || info.EndSession != p.srv.URL+"/logout" {
			t.Fatalf("%s: %+v, %v", src, info, err)
		}
	}
	// A pasted document is checked without fetching anything.
	if info, err := discoverProvider(context.Background(), nil, discoveryJSON(nil)); err != nil || info.Issuer != "https://kc.example/realms/m" {
		t.Fatalf("pasted: %+v, %v", info, err)
	}
	if _, err := discoverProvider(context.Background(), http.DefaultClient, p.srv.URL+"/nothing-here"); err == nil {
		t.Fatal("a URL without a discovery document was accepted")
	}
	if _, err := discoverProvider(context.Background(), http.DefaultClient, "kc.example"); err == nil {
		t.Fatal("a URL without scheme was accepted")
	}
}

type adminHarness struct {
	b  *Broker
	ui *httptest.Server
	p  *fakeProvider
}

func newAdminHarness(t *testing.T) *adminHarness {
	p := newFakeProvider(t)
	b := &Broker{cfg: Config{HookSecret: testHookSecret, UIToken: "ui", QuestionWait: 5 * time.Second}, store: NewStore()}
	ui := httptest.NewServer(b.uiMux())
	t.Cleanup(ui.Close)
	for _, k := range oidcEnvKeys {
		t.Setenv(k, "")
	}
	return &adminHarness{b: b, ui: ui, p: p}
}

func (h *adminHarness) call(t *testing.T, method, path, body string) (int, map[string]any) {
	t.Helper()
	req, _ := http.NewRequest(method, h.ui.URL+path, strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer ui")
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	var out map[string]any
	_ = json.Unmarshal(raw, &out)
	return resp.StatusCode, out
}

func (h *adminHarness) connectWorker() {
	h.connectWorkerReporting(`{"host":"h","services":[],"ops":["mcp_save","oidc_save"]}`)
}

func (h *adminHarness) connectWorkerReporting(report string) {
	h.b.host.mu.Lock()
	h.b.host.polledAt = time.Now()
	h.b.host.report = json.RawMessage(report)
	h.b.host.mu.Unlock()
}

func TestOIDCSaveNeedsACurrentWorker(t *testing.T) {
	h := newAdminHarness(t)
	h.connectWorkerReporting(`{"host":"h","services":[]}`) // stackctl from before oidc_save
	code, out := h.call(t, http.MethodPost, "/api/oidc/save", h.settings(`,"clientSecret":"s3cret"`))
	if code != http.StatusConflict || !strings.Contains(out["error"].(string), "make tui-build") {
		t.Fatalf("outdated worker: %d %v", code, out)
	}
	h.b.host.mu.Lock()
	n := len(h.b.host.jobs)
	h.b.host.mu.Unlock()
	if n != 0 {
		t.Fatal("a job was queued for a worker that cannot run it")
	}
	if _, s := h.call(t, http.MethodGet, "/api/oidc/settings", ""); s["hostWorker"] != true || s["workerOutdated"] != true {
		t.Fatalf("settings: %v", s)
	}
	h.connectWorker()
	if _, s := h.call(t, http.MethodGet, "/api/oidc/settings", ""); s["workerOutdated"] != false {
		t.Fatalf("settings with a current worker: %v", s)
	}
}

func (h *adminHarness) settings(extra string) string {
	return `{"issuer":"` + h.p.srv.URL + wellKnownPath + `","clientId":"marathon","redirectUrl":"https://inbox.example/api/oidc/callback","allowRoles":"inbox-user realm:admin"` + extra + `}`
}

func TestOIDCSettingsNeverShowTheSecret(t *testing.T) {
	h := newAdminHarness(t)
	t.Setenv("BROKER_OIDC_ISSUER", h.p.srv.URL+wellKnownPath)
	t.Setenv("BROKER_OIDC_CLIENT_SECRET", "very-secret")
	t.Setenv("BROKER_OIDC_ALLOW_ROLES", "a,b")
	code, out := h.call(t, http.MethodGet, "/api/oidc/settings", "")
	raw, _ := json.Marshal(out)
	if code != 200 || strings.Contains(string(raw), "very-secret") {
		t.Fatalf("%d %s", code, raw)
	}
	s := out["settings"].(map[string]any)
	if s["hasSecret"] != true || s["issuer"] != h.p.srv.URL || s["allowRoles"] != "a, b" || out["hostWorker"] != false {
		t.Fatalf("settings %v", out)
	}
	if !strings.HasSuffix(out["suggestedRedirect"].(string), "/api/oidc/callback") {
		t.Fatalf("suggested redirect %v", out["suggestedRedirect"])
	}
}

func TestOIDCDiscoverEndpoint(t *testing.T) {
	h := newAdminHarness(t)
	code, out := h.call(t, http.MethodPost, "/api/oidc/discover", `{"source":"`+h.p.srv.URL+wellKnownPath+`"}`)
	if code != 200 || out["issuer"] != h.p.srv.URL || out["token_endpoint"] != h.p.srv.URL+"/token" {
		t.Fatalf("%d %v", code, out)
	}
	if code, _ := h.call(t, http.MethodPost, "/api/oidc/discover", `{"source":"https://127.0.0.1:1/x"}`); code != http.StatusUnprocessableEntity {
		t.Fatalf("unreachable provider: %d", code)
	}
	// Cookie-less and token-less callers get nothing.
	resp, _ := http.Post(h.ui.URL+"/api/oidc/discover", "application/json", strings.NewReader(`{"source":"x"}`))
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("unauthenticated discover: %d", resp.StatusCode)
	}
}

func TestOIDCSaveQueuesForTheWorker(t *testing.T) {
	h := newAdminHarness(t)
	if code, out := h.call(t, http.MethodPost, "/api/oidc/save", h.settings(`,"clientSecret":"s3cret"`)); code != http.StatusConflict {
		t.Fatalf("without a worker: %d %v", code, out)
	}
	h.connectWorker()
	code, out := h.call(t, http.MethodPost, "/api/oidc/save", h.settings(`,"clientSecret":"s3cret","only":true`))
	if code != http.StatusAccepted || out["action"] != "oidc_save" {
		t.Fatalf("%d %v", code, out)
	}
	if raw, _ := json.Marshal(out); strings.Contains(string(raw), "s3cret") {
		t.Fatal("the job shows the secret")
	}
	// The worker gets the keys once; the broker keeps no copy of the secret.
	req, _ := http.NewRequest(http.MethodGet, h.ui.URL+"/host/next?wait=0", nil)
	req.Header.Set("Authorization", "Bearer ui")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	var job struct {
		Action string `json:"action"`
		Data   struct {
			Set map[string]string `json:"set"`
		} `json:"data"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&job)
	resp.Body.Close()
	set := job.Data.Set
	if job.Action != "oidc_save" || set["BROKER_OIDC_ISSUER"] != h.p.srv.URL || set["BROKER_OIDC_CLIENT_SECRET"] != "s3cret" ||
		set["BROKER_OIDC_ALLOW_ROLES"] != "inbox-user, realm:admin" || set["BROKER_OIDC_ONLY"] != "true" || set["BROKER_OIDC_SESSION_HOURS"] != "12" {
		t.Fatalf("job %+v", job)
	}
	for k := range set {
		if !strings.HasPrefix(k, "BROKER_OIDC_") {
			t.Fatalf("unexpected key %s", k)
		}
	}
	h.b.host.mu.Lock()
	for _, j := range h.b.host.jobs {
		if j.Data != nil {
			t.Error("the broker kept the job data")
		}
	}
	h.b.host.mu.Unlock()
}

func TestOIDCSaveKeepsTheSecret(t *testing.T) {
	h := newAdminHarness(t)
	h.connectWorker()
	if code, out := h.call(t, http.MethodPost, "/api/oidc/save", h.settings("")); code != http.StatusUnprocessableEntity ||
		!strings.Contains(out["error"].(string), "client secret") {
		t.Fatalf("no secret at all: %d %v", code, out)
	}
	t.Setenv("BROKER_OIDC_CLIENT_SECRET", "kept")
	set, err := h.b.oidcSaveValues(httptest.NewRequest(http.MethodPost, "/", nil), oidcSettings{Issuer: h.p.srv.URL,
		ClientID: "marathon", RedirectURL: "https://inbox.example/api/oidc/callback", AllowGroups: "ops"})
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := set["BROKER_OIDC_CLIENT_SECRET"]; ok {
		t.Fatal("an empty secret field must leave the secret in .env alone")
	}
}

func TestOIDCSaveRefusals(t *testing.T) {
	h := newAdminHarness(t)
	h.connectWorker()
	r := httptest.NewRequest(http.MethodPost, "/", nil)
	base := oidcSettings{Issuer: h.p.srv.URL, ClientID: "marathon", ClientSecret: "s", RedirectURL: "https://inbox.example/api/oidc/callback", AllowRoles: "inbox-user"}
	cases := map[string]func(*oidcSettings){
		"unreachable issuer": func(s *oidcSettings) { s.Issuer = "https://127.0.0.1:1/realms/x" },
		"no allow list":      func(s *oidcSettings) { s.AllowRoles = "" },
		"bad redirect":       func(s *oidcSettings) { s.RedirectURL = "https://inbox.example/" },
		"session too long":   func(s *oidcSettings) { s.SessionHours = 1000 },
		"newline in secret":  func(s *oidcSettings) { s.ClientSecret = "a\nBROKER_ALLOW=0.0.0.0/0" },
		"dollar in roles":    func(s *oidcSettings) { s.AllowRoles = "${HOME}" },
		"no client id":       func(s *oidcSettings) { s.ClientID = "" },
	}
	for name, mut := range cases {
		s := base
		mut(&s)
		if _, err := h.b.oidcSaveValues(r, s); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	set, err := h.b.oidcSaveValues(r, oidcSettings{Disable: true})
	if err != nil || len(set) != 2 || set["BROKER_OIDC_ISSUER"] != "" || set["BROKER_OIDC_ONLY"] != "false" {
		t.Fatalf("disable: %v %v", set, err)
	}
}

func TestOIDCSaveNotThroughContainerActions(t *testing.T) {
	h := newAdminHarness(t)
	h.connectWorker()
	if code, _ := h.call(t, http.MethodPost, "/api/containers/action", `{"action":"oidc_save"}`); code != http.StatusBadRequest {
		t.Fatalf("oidc_save through /api/containers/action: %d", code)
	}
}
