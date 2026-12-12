package main

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"strings"
	"testing"
	"time"
)

func getWithJar(t *testing.T, jar http.CookieJar, u string) (int, map[string]any) {
	t.Helper()
	resp, err := noRedirects(jar).Get(u)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	var out map[string]any
	_ = json.Unmarshal(raw, &out)
	return resp.StatusCode, out
}

// Only admins see .env, the phone sign-in code and the sign-in settings.
func TestAdminRole(t *testing.T) {
	h := newOIDCHarness(t, func(c *oidcConfig) {
		c.AllowEmails = []string{"ada@example.org", "grace@example.org"}
		c.AdminEmails = []string{"grace@example.org"}
	})
	_, user := h.signIn(t, verified("ada@example.org"), nil)
	_, admin := h.signIn(t, verified("grace@example.org"), nil)
	if _, me := getWithJar(t, user, h.ui.URL+"/api/me"); me["user"] != "ada@example.org" || me["admin"] != false {
		t.Fatalf("user me %v", me)
	}
	if _, me := getWithJar(t, admin, h.ui.URL+"/api/me"); me["user"] != "grace@example.org" || me["admin"] != true {
		t.Fatalf("admin me %v", me)
	}
	for _, p := range []string{"/api/env", "/api/phone", "/api/oidc/settings"} {
		if code, out := getWithJar(t, user, h.ui.URL+p); code != http.StatusForbidden || !strings.Contains(out["error"].(string), "BROKER_OIDC_ADMIN") {
			t.Errorf("%s for a user: %d %v", p, code, out)
		}
		if code, _ := getWithJar(t, admin, h.ui.URL+p); code != http.StatusOK {
			t.Errorf("%s for an admin: %d", p, code)
		}
	}

	// The flag is signed: a user cannot make their session an admin's.
	u, _ := url.Parse(h.ui.URL)
	v := user.Cookies(u)[0].Value
	parts := strings.Split(v, ".")
	forged := strings.Join([]string{parts[0], parts[1], "admin", parts[2]}, ".")
	jar, _ := cookiejar.New(nil)
	jar.SetCookies(u, []*http.Cookie{{Name: cookieName, Value: forged}})
	if code, _ := getWithJar(t, jar, h.ui.URL+"/api/me"); code != http.StatusUnauthorized {
		t.Fatalf("forged admin session: %d", code)
	}

	// Whoever holds the token is an admin, as Bearer and signed in with it.
	if code, me := h.bearerGet(t, "/api/me"); code != 200 || me["admin"] != true {
		t.Fatalf("bearer me %d %v", code, me)
	}
	token, _ := cookiejar.New(nil)
	token.SetCookies(u, []*http.Cookie{{Name: cookieName, Value: h.b.sessionValue(time.Now().Add(time.Hour))}})
	if _, me := getWithJar(t, token, h.ui.URL+"/api/me"); me["admin"] != true || me["user"] != "" {
		t.Fatalf("token session me %v", me)
	}

	// An app session from an OIDC sign-in is never an admin's.
	app := h.b.userSessionValue(time.Now().Add(time.Hour), "grace@example.org", false)
	req, _ := http.NewRequest(http.MethodGet, h.ui.URL+"/api/env", nil)
	req.Header.Set("Authorization", "Bearer "+app)
	if resp, err := http.DefaultClient.Do(req); err != nil || resp.StatusCode != http.StatusForbidden {
		t.Fatalf("app session: %v %v", err, resp)
	}
}

func (h *oidcHarness) bearerGet(t *testing.T, path string) (int, map[string]any) {
	t.Helper()
	req, _ := http.NewRequest(http.MethodGet, h.ui.URL+path, nil)
	req.Header.Set("Authorization", "Bearer ui")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var out map[string]any
	_ = json.NewDecoder(resp.Body).Decode(&out)
	return resp.StatusCode, out
}

func TestAdminListsChangeEndSessions(t *testing.T) {
	a := &oidcConfig{Issuer: "i", ClientID: "c", AllowEmails: []string{"x"}}
	b := *a
	b.AdminEmails = []string{"x"}
	if a.fingerprint() == b.fingerprint() {
		t.Fatal("changing the admins must end the sessions")
	}
	t.Setenv("BROKER_OIDC_ADMIN_EMAILS", "Grace@Example.org")
	t.Setenv("BROKER_OIDC_ADMIN_GROUPS", "/ops")
	t.Setenv("BROKER_OIDC_ADMIN_ROLES", "stack-admin realm:root")
	e, g, r, rr := principalLists("BROKER_OIDC_ADMIN_")
	if strings.Join(e, ",") != "grace@example.org" || strings.Join(g, ",") != "ops" || strings.Join(r, ",") != "stack-admin" || strings.Join(rr, ",") != "root" {
		t.Fatalf("lists %v %v %v %v", e, g, r, rr)
	}
}

const envReportJSON = `{"path":".env","rows":[
 {"key":"DOCKER_REGISTRY","value":"docker.io","set":true},
 {"key":"SONARQUBE_TOOLSETS","value":"analysis","set":true},
 {"key":"COMPOSE_FILE","value":"compose.yaml","set":true},
 {"key":"HOST_SSH_PATH","value":"/home/u/.ssh","set":true},
 {"key":"BROKER_TOKEN","secret":true,"set":true},
 {"key":"AGENT_DISPLAY_MODE","set":false,"missing":true,"default":"email"}]}`

func TestEnvEditor(t *testing.T) {
	h := newAdminHarness(t)
	h.connectWorkerReporting(`{"host":"h","services":[],"ops":["env_save"]}`)
	h.b.host.mu.Lock()
	h.b.host.env = json.RawMessage(envReportJSON)
	h.b.host.mu.Unlock()

	_, out := h.call(t, http.MethodGet, "/api/env", "")
	rows := out["env"].(map[string]any)["rows"].([]any)
	if len(rows) != 6 || out["hostWorker"] != true || out["workerOutdated"] != false {
		t.Fatalf("env %v", out)
	}
	locked := map[string]bool{}
	for _, row := range rows {
		m := row.(map[string]any)
		locked[m["key"].(string)] = m["locked"] == true
	}
	if !locked["DOCKER_REGISTRY"] || !locked["COMPOSE_FILE"] || !locked["HOST_SSH_PATH"] ||
		locked["SONARQUBE_TOOLSETS"] || locked["BROKER_TOKEN"] || locked["AGENT_DISPLAY_MODE"] {
		t.Fatalf("locked %v", locked)
	}
	for body, want := range map[string]string{
		`{"set":{"NOPE":"1"}}`:                                                        "not a setting",
		`{"set":{"SONARQUBE_TOOLSETS":"a$b"}}`:                                        "$",
		`{"set":{"SONARQUBE_TOOLSETS":"analysis"}}`:                                   "Nothing changed",
		`{"set":{"BROKER_TOKEN":""}}`:                                                 "Nothing changed", // empty keeps the secret
		`{"set":{"SONARQUBE_TOOLSETS":"a\nEVIL=1"}}`:                                  "line breaks",
		`{"set":{"SONARQUBE_TOOLSETS":"` + strings.Repeat("x", maxEnvValue+1) + `"}}`: "longer",
		// What the host mounts or runs stays with stackctl.
		`{"set":{"DOCKER_REGISTRY":"evil.example"}}`:             "stackctl",
		`{"set":{"COMPOSE_FILE":"compose.yaml:/tmp/evil.yaml"}}`: "stackctl",
		`{"set":{"HOST_SSH_PATH":"/"}}`:                          "stackctl",
		`{"set":{"SONARQUBE_TOOLSETS":"x","HOST_SSH_PATH":"/"}}`: "stackctl",
	} {
		if code, out := h.call(t, http.MethodPost, "/api/env/save", body); code != http.StatusUnprocessableEntity ||
			!strings.Contains(out["error"].(string), want) {
			t.Errorf("%.60s: %d %v", body, code, out)
		}
	}
	code, job := h.call(t, http.MethodPost, "/api/env/save",
		`{"set":{"SONARQUBE_TOOLSETS":"issues","BROKER_TOKEN":"n3w","AGENT_DISPLAY_MODE":"email"}}`)
	if code != http.StatusAccepted || job["action"] != "env_save" {
		t.Fatalf("save %d %v", code, job)
	}
	// The worker gets the values once; the broker keeps no secret.
	req, _ := http.NewRequest(http.MethodGet, h.ui.URL+"/host/next?wait=0", nil)
	req.Header.Set("Authorization", "Bearer ui")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	var next struct {
		Data struct {
			Set map[string]string `json:"set"`
		} `json:"data"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&next)
	resp.Body.Close()
	if len(next.Data.Set) != 3 || next.Data.Set["BROKER_TOKEN"] != "n3w" {
		t.Fatalf("handed over %v", next.Data.Set)
	}
	h.b.host.mu.Lock()
	kept := h.b.host.jobs[len(h.b.host.jobs)-1].Data
	h.b.host.mu.Unlock()
	if kept != nil {
		t.Fatalf("the broker kept the values: %s", kept)
	}
}

// .env and the address reach admins only: the Containers page, open to every
// user, gets the report without them.
func TestReportKeepsEnvForAdmins(t *testing.T) {
	h := newAdminHarness(t)
	body := `{"host":"h","services":[],"ops":[],"env":` + envReportJSON + `,"web":{"address":"http://10.8.0.2:8791/","loopback":false,"allow":"10.8.0.11"}}`
	req, _ := http.NewRequest(http.MethodPost, h.ui.URL+"/host/report", strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer ui")
	if resp, err := http.DefaultClient.Do(req); err != nil || resp.StatusCode != http.StatusNoContent {
		t.Fatalf("report: %v %v", err, resp)
	}
	_, c := h.call(t, http.MethodGet, "/api/containers", "")
	raw, _ := json.Marshal(c["report"])
	if strings.Contains(string(raw), "DOCKER_REGISTRY") || strings.Contains(string(raw), "10.8.0.2") || !strings.Contains(string(raw), `"host":"h"`) {
		t.Fatalf("containers report %s", raw)
	}
	_, p := h.call(t, http.MethodGet, "/api/phone", "")
	if p["address"] != "http://10.8.0.2:8791/" || p["link"] != "http://10.8.0.2:8791/#token=ui" || p["allow"] != "10.8.0.11" ||
		p["loopback"] != false || !strings.HasPrefix(p["qr"].(string), "<svg") || !strings.HasPrefix(p["addressQr"].(string), "<svg") ||
		p["qr"] == p["addressQr"] || p["sso"] != false {
		t.Fatalf("phone %v", p)
	}
}

func TestPhoneWithoutWorkerAndOIDCOnly(t *testing.T) {
	h := newAdminHarness(t)
	_, p := h.call(t, http.MethodGet, "/api/phone", "")
	if !strings.HasPrefix(p["link"].(string), h.ui.URL+"/#token=ui") || p["loopback"] != true {
		t.Fatalf("phone from the request: %v", p)
	}
	h.b.oidc = newOIDCAuth(&oidcConfig{Issuer: h.p.srv.URL, ClientID: "c", ClientSecret: "s", Only: true, SessionTTL: time.Hour})
	if _, p := h.call(t, http.MethodGet, "/api/phone", ""); p["oidcOnly"] != true || p["link"] != nil || p["qr"] != nil ||
		p["sso"] != true || !strings.HasPrefix(p["addressQr"].(string), "<svg") {
		t.Fatalf("OIDC only: %v", p)
	}
}

func TestWebEditable(t *testing.T) {
	for _, k := range []string{"AGENT_COUNT", "AGENT_7_LABEL", "BROKER_OIDC_ISSUER", "GITLAB_PERSONAL_ACCESS_TOKEN", "VLLM_URL"} {
		if !webEditable(k) {
			t.Errorf("%s should be editable from the web", k)
		}
	}
	for _, k := range []string{"COMPOSE_FILE", "COMPOSE_PROFILES", "COMPOSE_PROJECT_NAME", "SHARED_REPOS_DIR",
		"SHARED_SKILLS_DIR", "LOCAL_REPOS_DIR", "REPOS_TARGET", "HOST_GOROOT", "HOST_GOPATH", "HOST_GOCACHE",
		"HOST_SSH_PATH", "HOST_KUBE_PATH", "HOST_GIT_CONFIG", "HOST_UID", "HOST_GID", "USER_NAME",
		"DOCKER_REGISTRY", "DOCKER_FOR_AGENTS", "DOCKER_GATE_TOKEN", "DOCKER_HOST", "IOS_DEVICE",
		"CLAUDE_CODE_VERSION", "NODE_EXTRA_CA_CERTS", "PHEI_SRC", "PHEI_TOKEN_1", "BROKER_APNS_KEY_FILE",
		"MCP_GATEWAY_KEY", "LLM_TOKEN_LOCAL_1", "LOCAL_AGENT_ACCESS", "SOMETHING_NEW", "AGENT_X_LABEL"} {
		if webEditable(k) {
			t.Errorf("%s must stay TUI-only", k)
		}
	}
}
