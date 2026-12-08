package main

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"io"
	"math/big"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

// Test device tokens (32 bytes of hex); never real ones.
var (
	tokA = strings.Repeat("a1", 32)
	tokB = strings.Repeat("b2", 32)
	tokC = strings.Repeat("c3", 32)
)

func writeTestKey(t *testing.T, curve elliptic.Curve) (*ecdsa.PrivateKey, string) {
	t.Helper()
	key, err := ecdsa.GenerateKey(curve, rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	der, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "AuthKey_TESTKEY123.p8")
	if err := os.WriteFile(path, pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der}), 0o600); err != nil {
		t.Fatal(err)
	}
	return key, path
}

// verifyJWT checks an ES256 provider token against pub and returns its parts.
func verifyJWT(t *testing.T, tok string, pub *ecdsa.PublicKey) (hdr, claims map[string]any) {
	t.Helper()
	parts := strings.Split(tok, ".")
	if len(parts) != 3 {
		t.Fatalf("not a JWT: %q", tok)
	}
	enc := base64.RawURLEncoding
	sig, err := enc.DecodeString(parts[2])
	if err != nil || len(sig) != 64 {
		t.Fatalf("signature: %v, %d bytes", err, len(sig))
	}
	sum := sha256.Sum256([]byte(parts[0] + "." + parts[1]))
	if !ecdsa.Verify(pub, sum[:], new(big.Int).SetBytes(sig[:32]), new(big.Int).SetBytes(sig[32:])) {
		t.Fatal("signature does not verify with the public key")
	}
	for i, dst := range []*map[string]any{&hdr, &claims} {
		raw, _ := enc.DecodeString(parts[i])
		if err := json.Unmarshal(raw, dst); err != nil {
			t.Fatal(err)
		}
	}
	return hdr, claims
}

func TestAPNsJWTSignsWithTheKey(t *testing.T) {
	key, path := writeTestKey(t, elliptic.P256())
	loaded, err := loadAPNsKey(path)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Unix(1764500000, 0)
	tok, err := signAPNsJWT(loaded, "TESTKEY123", "TEAM123456", now)
	if err != nil {
		t.Fatal(err)
	}
	hdr, claims := verifyJWT(t, tok, &key.PublicKey)
	if hdr["alg"] != "ES256" || hdr["kid"] != "TESTKEY123" {
		t.Errorf("header %v", hdr)
	}
	if claims["iss"] != "TEAM123456" || claims["iat"] != float64(now.Unix()) {
		t.Errorf("claims %v", claims)
	}
	other, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	parts := strings.Split(tok, ".")
	sig, _ := base64.RawURLEncoding.DecodeString(parts[2])
	sum := sha256.Sum256([]byte(parts[0] + "." + parts[1]))
	if ecdsa.Verify(&other.PublicKey, sum[:], new(big.Int).SetBytes(sig[:32]), new(big.Int).SetBytes(sig[32:])) {
		t.Error("verifies with another key")
	}
}

func TestAPNsKeyMustBeP256PKCS8(t *testing.T) {
	_, path := writeTestKey(t, elliptic.P384())
	if _, err := loadAPNsKey(path); err == nil {
		t.Error("P-384 key accepted")
	}
	if _, err := parseAPNsKey([]byte("not a key")); err == nil {
		t.Error("garbage accepted")
	}
	if _, err := loadAPNsKey(filepath.Join(t.TempDir(), "missing.p8")); err == nil {
		t.Error("missing file accepted")
	}
}

func TestAPNsTokenIsCached(t *testing.T) {
	_, path := writeTestKey(t, elliptic.P256())
	p := newPusher(apnsConfig{KeyFile: path, KeyID: "K", TeamID: "T"}, "")
	a, _ := p.token()
	b, _ := p.token()
	if a != b {
		t.Error("token signed again within its lifetime")
	}
	p.mu.Lock()
	p.jwtAt = time.Now().Add(-51 * time.Minute)
	p.mu.Unlock()
	if c, _ := p.token(); c == a {
		t.Error("token not renewed after 50 minutes")
	}
}

func TestPushPayload(t *testing.T) {
	it := Item{ID: "abc123", Kind: "idle", Agent: "claude-2", SessionID: "s-1",
		Summary: "2 open points: " + strings.Repeat("é", 300)}
	p := pushPayload(it)
	aps := p["aps"].(map[string]any)
	alert := aps["alert"].(map[string]string)
	if alert["title"] != "claude-2 · Turn finished" {
		t.Errorf("title %q", alert["title"])
	}
	if n := len([]rune(alert["body"])); n != pushBodyMax || !strings.HasSuffix(alert["body"], "…") {
		t.Errorf("body has %d characters: %q", n, alert["body"])
	}
	if aps["sound"] != "default" || aps["thread-id"] != "claude-2" || aps["category"] != "MARATHON_IDLE" {
		t.Errorf("aps %v", aps)
	}
	if p["itemId"] != "abc123" || p["kind"] != "idle" || p["agent"] != "claude-2" || p["sessionId"] != "s-1" {
		t.Errorf("payload %v", p)
	}
	for kind, label := range map[string]string{"permission": "Permission", "question": "Question", "ask": "Question",
		"interrupted": "Interrupted", "dialog": "Startup question"} {
		a := pushPayload(Item{Kind: kind, Agent: "x", Summary: "line one\nline two"})["aps"].(map[string]any)
		al := a["alert"].(map[string]string)
		if al["title"] != "x · "+label || al["body"] != "line one line two" || a["category"] != "MARATHON_"+strings.ToUpper(kind) {
			t.Errorf("%s: %v", kind, a)
		}
	}
	if got := collapseID(pheiPrefix + strings.Repeat("9", 80)); len(got) != 64 {
		t.Errorf("collapse id %d bytes", len(got))
	}
}

// apnsServer is a fake APNs over HTTP/2 and TLS. status maps a device token to
// the answer (default 200).
type apnsServer struct {
	*httptest.Server
	mu     sync.Mutex
	reqs   []apnsReq
	status map[string][2]string // token -> {code, reason}
	got    chan struct{}
}

type apnsReq struct {
	proto  int
	path   string
	header http.Header
	body   map[string]any
}

func newAPNsServer(t *testing.T) *apnsServer {
	s := &apnsServer{status: map[string][2]string{}, got: make(chan struct{}, 16)}
	s.Server = httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		var body map[string]any
		_ = json.Unmarshal(raw, &body)
		s.mu.Lock()
		s.reqs = append(s.reqs, apnsReq{proto: r.ProtoMajor, path: r.URL.Path, header: r.Header.Clone(), body: body})
		st, ok := s.status[strings.TrimPrefix(r.URL.Path, "/3/device/")]
		s.mu.Unlock()
		w.Header().Set("apns-id", "00000000-0000-0000-0000-000000000001")
		if ok {
			code := map[string]int{"400": 400, "410": 410, "500": 500, "403": 403}[st[0]]
			writeJSON(w, code, map[string]string{"reason": st[1]})
		} else {
			w.WriteHeader(http.StatusOK)
		}
		s.got <- struct{}{}
	}))
	s.EnableHTTP2 = true
	s.StartTLS()
	t.Cleanup(s.Close)
	return s
}

func (s *apnsServer) requests() []apnsReq {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]apnsReq{}, s.reqs...)
}

// pushHarness is a broker with APNs on, pointed at a fake APNs; pushes go out
// at once.
func pushHarness(t *testing.T) (*harness, *apnsServer, *ecdsa.PrivateKey, string) {
	return pushHarnessSettle(t, 0)
}

// pushHarnessSettle: pushes wait settle, as pushSettle in the stack.
func pushHarnessSettle(t *testing.T, settle time.Duration) (*harness, *apnsServer, *ecdsa.PrivateKey, string) {
	h := newHarness(t)
	srv := newAPNsServer(t)
	key, path := writeTestKey(t, elliptic.P256())
	dir := t.TempDir()
	p := newPusher(apnsConfig{KeyFile: path, KeyID: "TESTKEY123", TeamID: "TEAM123456", Topic: "net.example.default",
		SandboxURL: srv.URL + "/sandbox", ProductionURL: srv.URL}, dir)
	if !p.enabled() {
		t.Fatalf("push not enabled: %s", p.problem)
	}
	p.client = srv.Client()
	p.started = time.Now().Add(-time.Hour) // past the startup grace
	h.b.push = p
	h.b.store.onAdd = p.itemAdded
	p.settle = settle
	p.open = func(id string) bool { return h.b.store.Get(id) != nil }
	go p.run()
	return h, srv, key, dir
}

func (h *harness) get(t *testing.T, path string) (*http.Response, map[string]any) {
	req, _ := http.NewRequest(http.MethodGet, h.ui.URL+path, nil)
	req.Header.Set("Authorization", "Bearer ui")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var out map[string]any
	_ = json.NewDecoder(resp.Body).Decode(&out)
	return resp, out
}

func register(t *testing.T, h *harness, body map[string]any) int {
	t.Helper()
	// A native client: Bearer token, no Origin, no cookie.
	resp, _ := h.post(context.Background(), h.ui.URL, "/api/push/register", "ui", body, nil)
	return resp.StatusCode
}

func TestPushRegisterUnregisterStatus(t *testing.T) {
	h := newHarness(t)
	dir := t.TempDir()
	h.b.push = newPusher(apnsConfig{}, dir)

	for name, body := range map[string]map[string]any{
		"not hex":     {"token": strings.Repeat("zz", 32), "environment": "production"},
		"too short":   {"token": strings.Repeat("ab", 31), "environment": "production"},
		"too long":    {"token": strings.Repeat("ab", 201), "environment": "production"},
		"environment": {"token": tokA, "environment": "staging"},
		"topic":       {"token": tokA, "environment": "production", "topic": "bad topic/"},
	} {
		if code := register(t, h, body); code != http.StatusBadRequest {
			t.Errorf("%s: %d", name, code)
		}
	}
	if code := register(t, h, map[string]any{"token": strings.ToUpper(tokA), "environment": "development", "device": "Ada's iPhone", "topic": "net.example.app"}); code != http.StatusNoContent {
		t.Fatalf("register: %d", code)
	}
	// Upsert: the same token again replaces the entry.
	if code := register(t, h, map[string]any{"token": tokA, "environment": "production", "device": "Ada's iPhone 2", "topic": "net.example.app"}); code != http.StatusNoContent {
		t.Fatalf("register again: %d", code)
	}
	if code := register(t, h, map[string]any{"token": tokB, "environment": "development", "device": "iPad"}); code != http.StatusNoContent {
		t.Fatalf("register B: %d", code)
	}

	resp, st := h.get(t, "/api/push/status")
	if resp.StatusCode != 200 || st["enabled"] != false {
		t.Fatalf("status %d %v", resp.StatusCode, st)
	}
	devs := st["devices"].([]any)
	if len(devs) != 2 {
		t.Fatalf("devices %v", devs)
	}
	d0 := devs[0].(map[string]any)
	if d0["device"] != "Ada's iPhone 2" || d0["environment"] != "production" || d0["tokenSuffix"] != tokA[len(tokA)-8:] {
		t.Errorf("device %v", d0)
	}
	if _, err := time.Parse(time.RFC3339, d0["registered"].(string)); err != nil {
		t.Errorf("registered: %v", err)
	}
	raw, _ := json.Marshal(st)
	if strings.Contains(string(raw), tokA) || strings.Contains(string(raw), tokB) {
		t.Error("status shows a full token")
	}

	// Stored across restarts, with the file private.
	if fi, err := os.Stat(filepath.Join(dir, pushDevicesFile)); err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("devices file: %v %v", err, fi)
	}
	if again := newPusher(apnsConfig{}, dir); len(again.snapshot("")) != 2 || again.snapshot(tokA)[0].Topic != "net.example.app" {
		t.Errorf("after restart: %+v", again.snapshot(""))
	}

	for _, tok := range []string{tokA, "unknown"} {
		if resp, _ := h.post(context.Background(), h.ui.URL, "/api/push/unregister", "ui", map[string]any{"token": tok}, nil); resp.StatusCode != http.StatusNoContent {
			t.Errorf("unregister %s: %d", tok, resp.StatusCode)
		}
	}
	if got := newPusher(apnsConfig{}, dir).snapshot(""); len(got) != 1 || got[0].Token != tokB {
		t.Errorf("after unregister: %+v", got)
	}

	// Off: the test endpoint says why.
	if resp, out := h.post(context.Background(), h.ui.URL, "/api/push/test", "ui", nil, nil); resp.StatusCode != http.StatusConflict {
		t.Errorf("test while off: %d %v", resp.StatusCode, out)
	}
	// Without the token nothing works.
	if resp, _ := h.post(context.Background(), h.ui.URL, "/api/push/register", "wrong", map[string]any{"token": tokC, "environment": "production"}, nil); resp.StatusCode != http.StatusUnauthorized {
		t.Errorf("no auth: %d", resp.StatusCode)
	}
}

func TestPushHalfConfiguredSaysWhy(t *testing.T) {
	p := newPusher(apnsConfig{KeyID: "K"}, "")
	if p.enabled() || p.problem == "" {
		t.Errorf("enabled %v problem %q", p.enabled(), p.problem)
	}
	p = newPusher(apnsConfig{KeyFile: "/nonexistent/key.p8", KeyID: "K", TeamID: "T"}, "")
	if p.enabled() || !strings.Contains(p.problem, "cannot read") {
		t.Errorf("enabled %v problem %q", p.enabled(), p.problem)
	}
}

func waitReq(t *testing.T, srv *apnsServer) {
	t.Helper()
	select {
	case <-srv.got:
	case <-time.After(5 * time.Second):
		t.Fatal("no request reached APNs")
	}
}

func TestPushOnNewItem(t *testing.T) {
	h, srv, key, _ := pushHarness(t)
	register(t, h, map[string]any{"token": tokA, "environment": "development", "device": "iPhone", "topic": "net.example.app"})
	register(t, h, map[string]any{"token": tokB, "environment": "production", "device": "iPad"})

	stop := map[string]any{"hook_event_name": "Stop", "session_id": "s-push", "cwd": "/w",
		"last_assistant_message": "Done.\n\nStill open:\n- Keep both targets? [both | web only]"}
	if resp, _ := h.post(context.Background(), h.hook.URL, "/hook", "hook", stop, hdr); resp.StatusCode != 200 {
		t.Fatalf("hook: %d", resp.StatusCode)
	}
	waitReq(t, srv)
	waitReq(t, srv)
	items := h.inbox(t)
	if len(items) != 1 {
		t.Fatalf("items %v", items)
	}
	reqs := srv.requests()
	byPath := map[string]apnsReq{}
	for _, r := range reqs {
		byPath[r.path] = r
	}
	dev, prod := byPath["/sandbox/3/device/"+tokA], byPath["/3/device/"+tokB]
	if dev.header == nil || prod.header == nil {
		t.Fatalf("paths %v", reqs)
	}
	if dev.proto != 2 {
		t.Errorf("APNs needs HTTP/2, got HTTP/%d", dev.proto)
	}
	if dev.header.Get("apns-topic") != "net.example.app" || prod.header.Get("apns-topic") != "net.example.default" {
		t.Errorf("topics %q %q", dev.header.Get("apns-topic"), prod.header.Get("apns-topic"))
	}
	hd := dev.header
	if hd.Get("apns-push-type") != "alert" || hd.Get("apns-priority") != "10" || hd.Get("apns-collapse-id") != items[0].ID {
		t.Errorf("headers %v", hd)
	}
	n, _ := strconv.ParseInt(hd.Get("apns-expiration"), 10, 64)
	if d := time.Until(time.Unix(n, 0)); d < 55*time.Minute || d > 61*time.Minute {
		t.Errorf("expiration in %v", d)
	}
	jwt, ok := strings.CutPrefix(hd.Get("authorization"), "bearer ")
	if !ok {
		t.Fatalf("authorization %q", hd.Get("authorization"))
	}
	jh, jc := verifyJWT(t, jwt, &key.PublicKey)
	if jh["kid"] != "TESTKEY123" || jc["iss"] != "TEAM123456" {
		t.Errorf("jwt %v %v", jh, jc)
	}
	alert := dev.body["aps"].(map[string]any)["alert"].(map[string]any)
	// One open point with options: answered from the notification, the options numbered.
	if alert["title"] != "claude-1 · Turn finished" || alert["body"] != "Keep both targets?\n1  Both\n2  Web only" {
		t.Errorf("alert %v", alert)
	}
	if aps := dev.body["aps"].(map[string]any); aps["category"] != "MARATHON_IDLE_PICK2" || len(dev.body["quick"].([]any)) != 2 {
		t.Errorf("quick answers %v %v", aps["category"], dev.body["quick"])
	}
	if dev.body["itemId"] != items[0].ID || dev.body["sessionId"] != "s-push" || dev.body["kind"] != "idle" {
		t.Errorf("body %v", dev.body)
	}

	// Updates, restored items and items still running in the background send nothing.
	h.b.store.Update(items[0].ID, func(it *Item) { it.Status = "sending" })
	h.b.store.Add(&entry{Item: Item{ID: newID(), Kind: "idle", Agent: "claude-1", SessionID: "s-r", Summary: "restored"}, quiet: true})
	h.b.store.Add(&entry{Item: Item{ID: newID(), Kind: "idle", Agent: "claude-1", SessionID: "s-bg", Summary: "bg", Background: 1}})
	h.b.store.Add(&entry{Item: Item{ID: "marker", Kind: "ask", Agent: "claude-3", Summary: "marker"}})
	waitReq(t, srv)
	waitReq(t, srv)
	for _, r := range srv.requests()[2:] {
		if r.body["itemId"] != "marker" {
			t.Errorf("unexpected push %v", r.body)
		}
	}
}

func TestPushStartupGrace(t *testing.T) {
	p := newPusher(apnsConfig{}, "")
	for _, it := range []Item{{Kind: "interrupted"}, {Kind: "dialog"}, {Kind: "ask", Source: "phei"}} {
		if p.wants(it) {
			t.Errorf("%s/%s pushed right after start", it.Kind, it.Source)
		}
	}
	if !p.wants(Item{Kind: "permission"}) || !p.wants(Item{Kind: "idle"}) {
		t.Error("hook items must push at once")
	}
	p.started = time.Now().Add(-pushStartupGrace - time.Second)
	if !p.wants(Item{Kind: "interrupted"}) {
		t.Error("interrupted not pushed after the grace period")
	}
}

func TestPushRemovesRefusedTokens(t *testing.T) {
	h, srv, _, dir := pushHarness(t)
	srv.status[tokA] = [2]string{"410", "Unregistered"}
	srv.status[tokB] = [2]string{"400", "BadDeviceToken"}
	srv.status[tokC] = [2]string{"500", "InternalServerError"}
	for _, tok := range []string{tokA, tokB, tokC} {
		register(t, h, map[string]any{"token": tok, "environment": "production", "device": "d-" + tok[:2]})
	}
	resp, out := h.post(context.Background(), h.ui.URL, "/api/push/test", "ui", nil, nil)
	if resp.StatusCode != 200 {
		t.Fatalf("test: %d %v", resp.StatusCode, out)
	}
	results := out["results"].([]any)
	if len(results) != 3 {
		t.Fatalf("results %v", results)
	}
	for _, r := range results {
		m := r.(map[string]any)
		if m["ok"] != false || m["status"] == float64(0) || m["reason"] == "" {
			t.Errorf("result %v", m)
		}
	}
	left := newPusher(apnsConfig{}, dir).snapshot("")
	if len(left) != 1 || left[0].Token != tokC || left[0].LastError != "500 InternalServerError" {
		t.Fatalf("left %+v", left)
	}
	_, st := h.get(t, "/api/push/status")
	if st["enabled"] != true || st["devices"].([]any)[0].(map[string]any)["lastError"] != "500 InternalServerError" {
		t.Errorf("status %v", st)
	}

	// One device; a success clears its error.
	delete(srv.status, tokC)
	resp, out = h.post(context.Background(), h.ui.URL, "/api/push/test", "ui", map[string]any{"token": tokC}, nil)
	if resp.StatusCode != 200 || len(out["results"].([]any)) != 1 || out["results"].([]any)[0].(map[string]any)["ok"] != true {
		t.Fatalf("test one: %d %v", resp.StatusCode, out)
	}
	if left := h.b.push.snapshot(tokC); left[0].LastError != "" {
		t.Errorf("error kept: %q", left[0].LastError)
	}
	if resp, _ := h.post(context.Background(), h.ui.URL, "/api/push/test", "ui", map[string]any{"token": tokA}, nil); resp.StatusCode != http.StatusNotFound {
		t.Errorf("unknown token: %d", resp.StatusCode)
	}
}
