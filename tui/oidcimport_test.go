package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const kcDoc = `{"issuer":"https://kc.example/realms/m","authorization_endpoint":"https://kc.example/realms/m/auth",
"token_endpoint":"https://kc.example/realms/m/token","jwks_uri":"https://kc.example/realms/m/certs",
"end_session_endpoint":"https://kc.example/realms/m/logout","response_types_supported":["code"],
"code_challenge_methods_supported":["S256"],"id_token_signing_alg_values_supported":["RS256"],
"userinfo_endpoint":"https://kc.example/realms/m/userinfo","registration_endpoint":"https://kc.example/realms/m/reg"}`

func fakeIssuer(t *testing.T) *httptest.Server {
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != wellKnownPath {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(strings.ReplaceAll(kcDoc, "https://kc.example/realms/m", srv.URL)))
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestImportOIDCFromURLAndFile(t *testing.T) {
	srv := fakeIssuer(t)
	for _, src := range []string{srv.URL, srv.URL + wellKnownPath} {
		info, err := importOIDC(src)
		if err != nil || info.Issuer != srv.URL {
			t.Fatalf("%s: %+v %v", src, info, err)
		}
	}
	f := filepath.Join(t.TempDir(), "openid-configuration.json")
	os.WriteFile(f, []byte(kcDoc), 0o600)
	info, err := importOIDC(f)
	if err != nil || info.Issuer != "https://kc.example/realms/m" || info.EndSession == "" {
		t.Fatalf("file: %+v %v", info, err)
	}
	if info, err := importOIDC(kcDoc); err != nil || info.Issuer != "https://kc.example/realms/m" {
		t.Fatalf("pasted: %+v %v", info, err)
	}
	if _, err := importOIDC(srv.URL + "/other"); err == nil {
		t.Fatal("a URL without a document was accepted")
	}
	bad := filepath.Join(t.TempDir(), "x.json")
	os.WriteFile(bad, []byte(`{"issuer":"https://kc.example/realms/m","response_types_supported":["code"]}`), 0o600)
	if _, err := importOIDC(bad); err == nil {
		t.Fatal("a document without endpoints was accepted")
	}
}

func TestSetOIDCEnvTouchesOnlyOIDCKeys(t *testing.T) {
	env := ParseEnv("/x/.env", "BROKER_TOKEN=abc\nBROKER_ALLOW=10.8.0.11\n")
	if err := setOIDCEnv(env, map[string]string{"BROKER_ALLOW": "0.0.0.0/0"}); err == nil {
		t.Fatal("a non-OIDC key was written")
	}
	if err := setOIDCEnv(env, map[string]string{"BROKER_OIDC_CLIENT_SECRET": "a\nBROKER_ALLOW=0.0.0.0/0"}); err == nil {
		t.Fatal("a line break was written")
	}
	if err := setOIDCEnv(env, map[string]string{"BROKER_OIDC_ALLOW_ROLES": "${BROKER_TOKEN}"}); err == nil {
		t.Fatal("a $ was written")
	}
	if v, _ := env.Get("BROKER_ALLOW"); v != "10.8.0.11" || strings.Contains(env.String(), "BROKER_OIDC") {
		t.Fatalf("a refused change was applied:\n%s", env.String())
	}
	if err := setOIDCEnv(env, map[string]string{"BROKER_OIDC_ISSUER": "https://kc.example/realms/m", "BROKER_OIDC_ALLOW_ROLES": "inbox-user, realm:admin"}); err != nil {
		t.Fatal(err)
	}
	if v, _ := env.Get("BROKER_OIDC_ALLOW_ROLES"); v != "inbox-user, realm:admin" {
		t.Fatalf("roles %q", v)
	}
}

func TestWorkerReportsItsOperations(t *testing.T) {
	r := newHostWorker(t.TempDir(), "serve", nil).buildReport()
	raw, _ := json.Marshal(r)
	if !strings.Contains(string(raw), `"ops":["mcp_save","oidc_save","env_save","file_read","file_open","check_run"]`) {
		t.Fatalf("report %s", raw)
	}
}

func TestWorkerSavesOIDC(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, ".env"), []byte("BROKER_TOKEN=abc\nBROKER_OIDC_CLIENT_SECRET=old\n"), 0o600)
	w := newHostWorker(dir, "serve", nil)
	data, _ := json.Marshal(map[string]any{"set": map[string]string{"BROKER_OIDC_ISSUER": "https://kc.example/realms/m", "BROKER_OIDC_CLIENT_ID": "marathon"}})
	if _, err := w.saveOIDC(data); err != nil {
		t.Fatal(err)
	}
	env, _ := LoadEnv(filepath.Join(dir, ".env"))
	for k, want := range map[string]string{"BROKER_TOKEN": "abc", "BROKER_OIDC_CLIENT_SECRET": "old", "BROKER_OIDC_ISSUER": "https://kc.example/realms/m", "BROKER_OIDC_CLIENT_ID": "marathon"} {
		if v, _ := env.Get(k); v != want {
			t.Errorf("%s=%q want %q", k, v, want)
		}
	}
	if info, _ := os.Stat(filepath.Join(dir, ".env")); info.Mode().Perm() != 0o600 {
		t.Fatalf(".env mode %v", info.Mode().Perm())
	}
	data, _ = json.Marshal(map[string]any{"set": map[string]string{"BROKER_TOKEN": "mine"}})
	if _, err := w.saveOIDC(data); err == nil {
		t.Fatal("the worker wrote BROKER_TOKEN for a web request")
	}
	if _, err := newHostWorker(t.TempDir(), "serve", nil).saveOIDC(data); err == nil {
		t.Fatal("saved without a .env")
	}
}

func TestWizardWritesOIDC(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, ".env"), []byte("BROKER_OIDC_CLIENT_SECRET=kept\nBROKER_BIND=10.8.0.2\nBROKER_PORT=8791\n"), 0o600)
	env, _ := LoadEnv(filepath.Join(dir, ".env"))
	w := newWizard(dir, env, 80)
	if !w.v.OIDC.HasSecret {
		t.Fatal("the existing secret was not noticed")
	}
	w.v.OIDC = oidcValues{Source: "https://kc.example/realms/m/.well-known/openid-configuration", ClientID: "marathon",
		HasSecret: true, AllowRoles: "inbox-user  realm:admin", Only: true}
	if err := w.apply(dir); err != nil {
		t.Fatal(err)
	}
	env, _ = LoadEnv(filepath.Join(dir, ".env"))
	for k, want := range map[string]string{
		"BROKER_OIDC_ISSUER":        "https://kc.example/realms/m",
		"BROKER_OIDC_CLIENT_SECRET": "kept",
		"BROKER_OIDC_REDIRECT_URL":  "http://10.8.0.2:8791/api/oidc/callback",
		"BROKER_OIDC_ALLOW_ROLES":   "inbox-user, realm:admin",
		"BROKER_OIDC_ONLY":          "true",
	} {
		if v, _ := env.Get(k); v != want {
			t.Errorf("%s=%q want %q", k, v, want)
		}
	}
	// Empty provider: OIDC off, and the token sign-in comes back.
	w.v.OIDC = oidcValues{}
	if err := w.apply(dir); err != nil {
		t.Fatal(err)
	}
	env, _ = LoadEnv(filepath.Join(dir, ".env"))
	if v, _ := env.Get("BROKER_OIDC_ISSUER"); v != "" {
		t.Fatalf("issuer %q after switching off", v)
	}
	if v, _ := env.Get("BROKER_OIDC_ONLY"); v != "false" {
		t.Fatalf("only %q after switching off", v)
	}
}
