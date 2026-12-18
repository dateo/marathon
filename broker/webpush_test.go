package main

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/ecdh"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"io"
	"mime"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func b64(t *testing.T, s string) []byte {
	t.Helper()
	raw, err := decodeB64(s)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

// decryptWebPush is the browser's side of RFC 8291.
func decryptWebPush(t *testing.T, body []byte, ua *ecdh.PrivateKey, auth []byte) []byte {
	t.Helper()
	if len(body) < 21 {
		t.Fatalf("body of %d bytes", len(body))
	}
	salt, rs, idlen := body[:16], binary.BigEndian.Uint32(body[16:20]), int(body[20])
	if rs != webPushRecordSize || idlen != 65 {
		t.Fatalf("rs %d idlen %d", rs, idlen)
	}
	asPub, ct := body[21:21+idlen], body[21+idlen:]
	as, err := ecdh.P256().NewPublicKey(asPub)
	if err != nil {
		t.Fatal(err)
	}
	shared, err := ua.ECDH(as)
	if err != nil {
		t.Fatal(err)
	}
	info := append(append([]byte("WebPush: info\x00"), ua.PublicKey().Bytes()...), asPub...)
	ikm, _ := hkdf.Key(sha256.New, shared, auth, string(info), 32)
	prk, _ := hkdf.Extract(sha256.New, ikm, salt)
	cek, _ := hkdf.Expand(sha256.New, prk, "Content-Encoding: aes128gcm\x00", 16)
	nonce, _ := hkdf.Expand(sha256.New, prk, "Content-Encoding: nonce\x00", 12)
	block, _ := aes.NewCipher(cek)
	gcm, _ := cipher.NewGCM(block)
	plain, err := gcm.Open(nil, nonce, ct, nil)
	if err != nil {
		t.Fatalf("decrypt: %v", err)
	}
	plain = bytes.TrimRight(plain, "\x00")
	if len(plain) == 0 || plain[len(plain)-1] != 0x02 {
		t.Fatalf("no last-record delimiter: %x", plain)
	}
	return plain[:len(plain)-1]
}

// RFC 8291, Appendix A: the example's keys and salt give its ciphertext.
func TestWebPushEncryptionRFC8291(t *testing.T) {
	asPriv, err := ecdh.P256().NewPrivateKey(b64(t, "yfWPiYE-n46HLnH0KqZOF1fJJU3MYrct3AELtAQ-oRw"))
	if err != nil {
		t.Fatal(err)
	}
	uaPub := b64(t, "BCVxsr7N_eNgVRqvHtD0zTZsEc6-VV-JvLexhqUzORcxaOzi6-AYWXvTBHm4bjyPjs7Vd8pZGH6SRpkNtoIAiw4")
	got, err := encryptWebPush([]byte("When I grow up, I want to be a watermelon"), uaPub,
		b64(t, "BTBZMqHH6r4Tts7J_aSIgg"), asPriv, b64(t, "DGv6ra1nlYgDCS1FRnbzlw"))
	if err != nil {
		t.Fatal(err)
	}
	want := "DGv6ra1nlYgDCS1FRnbzlwAAEABBBP4z9KsN6nGRTbVYI_c7VJSPQTBtkgcy27mlmlMoZIIgDll6e3vCYLocInmYWAmS6TlzAC8wEqKK6PBru3jl7A_yl95bQpu6cVPTpK4Mqgkf1CXztLVBSt2Ks3oZwbuwXPXLWyouBWLVWGNWQexSgSxsj_Qulcy4a-fN"
	if g := base64.RawURLEncoding.EncodeToString(got); g != want {
		t.Errorf("ciphertext\n got %s\nwant %s", g, want)
	}
	// And the browser's side reads it back.
	uaPriv, _ := ecdh.P256().NewPrivateKey(b64(t, "q1dXpw3UpT5VOmu_cf_v6ih07Aems3njxI-JWgLcM94"))
	if p := decryptWebPush(t, got, uaPriv, b64(t, "BTBZMqHH6r4Tts7J_aSIgg")); string(p) != "When I grow up, I want to be a watermelon" {
		t.Errorf("plaintext %q", p)
	}
}

func TestVAPIDKeyFromConfig(t *testing.T) {
	for _, bad := range []string{"short", base64.RawURLEncoding.EncodeToString(make([]byte, 32)), "!!!"} {
		if w := newWebPusher(webPushConfig{PrivateKey: bad}, ""); w.enabled() || w.problem == "" {
			t.Errorf("%q accepted", bad)
		}
	}
	if w := newWebPusher(webPushConfig{}, ""); w.enabled() || w.problem != "" {
		t.Error("no key: off without a problem")
	}
	key, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	raw, _ := key.Bytes()
	w := newWebPusher(webPushConfig{PrivateKey: base64.StdEncoding.EncodeToString(raw)}, "")
	if !w.enabled() {
		t.Fatalf("off: %s", w.problem)
	}
	pub, _ := key.PublicKey.Bytes()
	if w.public != base64.RawURLEncoding.EncodeToString(pub) || w.subject != webPushDefaultSub {
		t.Errorf("public %s subject %s", w.public, w.subject)
	}
}

func TestWebPushHosts(t *testing.T) {
	for _, ok := range []string{"fcm.googleapis.com", "updates.push.services.mozilla.com", "web.push.apple.com", "wns2-par02p.notify.windows.com"} {
		if !webPushHostAllowed(ok) {
			t.Errorf("%s refused", ok)
		}
	}
	for _, bad := range []string{"session-broker", "127.0.0.1", "evilpush.apple.com.example", "push.apple.com.evil", "googleapis.com", "notify.windows.com"} {
		if webPushHostAllowed(bad) {
			t.Errorf("%s allowed", bad)
		}
	}
}

// ---- a fake push service ---------------------------------------------------------

type pushServiceReq struct {
	path   string
	header http.Header
	body   []byte
}

type pushService struct {
	*httptest.Server
	mu     sync.Mutex
	reqs   []pushServiceReq
	status map[string]int // path -> status; default 201
	got    chan struct{}
}

func newPushService(t *testing.T) *pushService {
	s := &pushService{status: map[string]int{}, got: make(chan struct{}, 16)}
	s.Server = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		s.mu.Lock()
		s.reqs = append(s.reqs, pushServiceReq{path: r.URL.Path, header: r.Header.Clone(), body: raw})
		code, ok := s.status[r.URL.Path]
		s.mu.Unlock()
		if !ok {
			code = http.StatusCreated
		}
		w.WriteHeader(code)
		s.got <- struct{}{}
	}))
	t.Cleanup(s.Close)
	return s
}

func (s *pushService) requests() []pushServiceReq {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]pushServiceReq{}, s.reqs...)
}

func (s *pushService) wait(t *testing.T) {
	t.Helper()
	select {
	case <-s.got:
	case <-time.After(5 * time.Second):
		t.Fatal("no request reached the push service")
	}
}

// browser is one subscribed browser: its keys and the JSON it sends.
type browser struct {
	key      *ecdh.PrivateKey
	auth     []byte
	endpoint string
}

func newBrowser(t *testing.T, endpoint string) browser {
	key, err := ecdh.P256().GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	auth := make([]byte, 16)
	_, _ = rand.Read(auth)
	return browser{key: key, auth: auth, endpoint: endpoint}
}

func (br browser) subscription(device string) map[string]any {
	enc := base64.RawURLEncoding
	return map[string]any{"endpoint": br.endpoint, "device": device,
		"keys": map[string]string{"p256dh": enc.EncodeToString(br.key.PublicKey().Bytes()), "auth": enc.EncodeToString(br.auth)}}
}

// webPushHarness: a broker with Web Push on, pointed at a fake push service;
// pushes go out at once.
func webPushHarness(t *testing.T, dir string) (*harness, *pushService, *ecdsa.PrivateKey) {
	h := newHarness(t)
	srv := newPushService(t)
	key, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	raw, _ := key.Bytes()
	w := newWebPusher(webPushConfig{PrivateKey: base64.RawURLEncoding.EncodeToString(raw), Subject: "mailto:ops@example.net"}, dir)
	w.client = srv.Client()
	w.allowHost = func(host string) bool { return host == "127.0.0.1" }
	p := h.b.push
	p.web = w
	p.settle = 0
	p.started = time.Now().Add(-time.Hour)
	p.open = func(id string) bool { return h.b.store.Get(id) != nil }
	h.b.store.onAdd = p.itemAdded
	go p.run()
	return h, srv, key
}

func TestWebPushSubscribeUnsubscribe(t *testing.T) {
	dir := t.TempDir()
	h, srv, _ := webPushHarness(t, dir)
	_, st := h.get(t, "/api/webpush")
	if st["enabled"] != true || st["publicKey"] != h.b.push.web.public || st["subscriptions"] != 0.0 {
		t.Fatalf("status %v", st)
	}
	br := newBrowser(t, srv.URL+"/push/a")
	resp, _ := h.post(context.Background(), h.ui.URL, "/api/webpush/subscribe", "ui", br.subscription("Firefox on Linux"), nil)
	if resp.StatusCode != http.StatusNoContent {
		t.Fatalf("subscribe: %d", resp.StatusCode)
	}
	// Again (the page renews it): still one.
	h.post(context.Background(), h.ui.URL, "/api/webpush/subscribe", "ui", br.subscription("Firefox on Linux"), nil)
	if _, st = h.get(t, "/api/webpush"); st["subscriptions"] != 1.0 {
		t.Fatalf("status %v", st)
	}
	raw, err := os.ReadFile(filepath.Join(dir, webPushFile))
	if err != nil || !strings.Contains(string(raw), br.endpoint) {
		t.Fatalf("not stored: %v %s", err, raw)
	}
	if fi, _ := os.Stat(filepath.Join(dir, webPushFile)); fi.Mode().Perm() != 0o600 {
		t.Errorf("mode %v", fi.Mode())
	}

	// Refused: other hosts, plain http, bad keys.
	bad := []map[string]any{
		newBrowser(t, "https://session-broker:8790/hook").subscription("x"),
		newBrowser(t, strings.Replace(srv.URL, "https", "http", 1)+"/push/b").subscription("x"),
		{"endpoint": srv.URL + "/push/c", "keys": map[string]string{"p256dh": "AAAA", "auth": "AAAAAAAAAAAAAAAAAAAAAA"}},
		{"endpoint": srv.URL + "/push/d", "keys": map[string]string{"p256dh": br.subscription("")["keys"].(map[string]string)["p256dh"], "auth": "AAAA"}},
	}
	for _, body := range bad {
		if resp, _ := h.post(context.Background(), h.ui.URL, "/api/webpush/subscribe", "ui", body, nil); resp.StatusCode != http.StatusBadRequest {
			t.Errorf("%v: %d", body["endpoint"], resp.StatusCode)
		}
	}
	// No session: no subscription.
	if resp, _ := h.post(context.Background(), h.ui.URL, "/api/webpush/subscribe", "wrong", br.subscription("x"), nil); resp.StatusCode != http.StatusUnauthorized {
		t.Errorf("without sign-in: %d", resp.StatusCode)
	}

	// A restart keeps it.
	if again := newWebPusher(webPushConfig{PrivateKey: base64.RawURLEncoding.EncodeToString(mustRaw(h.b.push.web.key))}, dir); len(again.snapshot()) != 1 {
		t.Error("lost across a restart")
	}

	if resp, _ := h.post(context.Background(), h.ui.URL, "/api/webpush/unsubscribe", "ui", map[string]string{"endpoint": br.endpoint}, nil); resp.StatusCode != http.StatusNoContent {
		t.Fatalf("unsubscribe: %d", resp.StatusCode)
	}
	if _, st = h.get(t, "/api/webpush"); st["subscriptions"] != 0.0 {
		t.Fatalf("status %v", st)
	}
}

func mustRaw(k *ecdsa.PrivateKey) []byte {
	raw, _ := k.Bytes()
	return raw
}

func TestWebPushDropsSubscriptionsOfAnotherKey(t *testing.T) {
	dir := t.TempDir()
	h, srv, _ := webPushHarness(t, dir)
	br := newBrowser(t, srv.URL+"/push/a")
	h.post(context.Background(), h.ui.URL, "/api/webpush/subscribe", "ui", br.subscription("Safari"), nil)
	other, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if again := newWebPusher(webPushConfig{PrivateKey: base64.RawURLEncoding.EncodeToString(mustRaw(other))}, dir); len(again.snapshot()) != 0 {
		t.Error("a subscription for the old key was kept")
	}
	raw, _ := os.ReadFile(filepath.Join(dir, webPushFile))
	if strings.Contains(string(raw), br.endpoint) {
		t.Error("the file still holds it")
	}
}

func TestWebPushOnNewItem(t *testing.T) {
	h, srv, key := webPushHarness(t, "")
	a, b := newBrowser(t, srv.URL+"/push/a"), newBrowser(t, srv.URL+"/push/b")
	h.post(context.Background(), h.ui.URL, "/api/webpush/subscribe", "ui", a.subscription("Chrome on Android"), nil)
	h.post(context.Background(), h.ui.URL, "/api/webpush/subscribe", "ui", b.subscription("Safari on iPhone"), nil)

	h.b.store.Add(&entry{Item: Item{ID: "item-1", Kind: "permission", Agent: "claude-2", Summary: "Bash: make  test\nand more"}})
	srv.wait(t)
	srv.wait(t)
	for _, r := range srv.requests() {
		br := map[string]browser{"/push/a": a, "/push/b": b}[r.path]
		hd := r.header
		if hd.Get("Content-Encoding") != "aes128gcm" || hd.Get("TTL") != "3600" || hd.Get("Urgency") != "high" {
			t.Errorf("headers %v", hd)
		}
		vapid, ok := strings.CutPrefix(hd.Get("Authorization"), "vapid t=")
		if !ok {
			t.Fatalf("authorization %q", hd.Get("Authorization"))
		}
		jwt, k, _ := strings.Cut(vapid, ", k=")
		if k != h.b.push.web.public {
			t.Errorf("k=%s", k)
		}
		jh, jc := verifyJWT(t, jwt, &key.PublicKey)
		if jh["alg"] != "ES256" || jc["aud"] != srv.URL || jc["sub"] != "mailto:ops@example.net" {
			t.Errorf("jwt %v %v", jh, jc)
		}
		if exp := time.Unix(int64(jc["exp"].(float64)), 0); time.Until(exp) > 24*time.Hour || time.Until(exp) < time.Hour {
			t.Errorf("exp %v", exp)
		}
		var msg webPushMessage
		if err := json.Unmarshal(decryptWebPush(t, r.body, br.key, br.auth), &msg); err != nil {
			t.Fatal(err)
		}
		if msg != (webPushMessage{Title: "claude-2 · Permission", Body: "Bash: make test and more", Item: "item-1", Kind: "permission"}) {
			t.Errorf("message %+v", msg)
		}
	}

	// An item settled before its push and a restored one send nothing.
	h.b.store.Add(&entry{Item: Item{ID: "quiet", Kind: "idle", Agent: "claude-1", Summary: "restored"}, quiet: true})
	h.b.store.Add(&entry{Item: Item{ID: "marker", Kind: "ask", Agent: "claude-3", Summary: "marker"}})
	srv.wait(t)
	srv.wait(t)
	if n := len(srv.requests()); n != 4 {
		t.Errorf("%d requests", n)
	}
}

func TestWebPushDropsGoneSubscriptions(t *testing.T) {
	dir := t.TempDir()
	h, srv, _ := webPushHarness(t, dir)
	gone, missing, broken, fine := newBrowser(t, srv.URL+"/push/gone"), newBrowser(t, srv.URL+"/push/missing"),
		newBrowser(t, srv.URL+"/push/broken"), newBrowser(t, srv.URL+"/push/fine")
	srv.status["/push/gone"], srv.status["/push/missing"], srv.status["/push/broken"] = 410, 404, 403
	for _, br := range []browser{gone, missing, broken, fine} {
		h.post(context.Background(), h.ui.URL, "/api/webpush/subscribe", "ui", br.subscription(br.endpoint[len(srv.URL):]), nil)
	}
	h.b.store.Add(&entry{Item: Item{ID: "x", Kind: "question", Agent: "claude-1", Summary: "Which port?"}})
	for range 4 {
		srv.wait(t)
	}
	// The last outcome is applied just after the answer.
	left := map[string]string{}
	for deadline := time.Now().Add(2 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		left = map[string]string{}
		for _, s := range h.b.push.web.snapshot() {
			left[s.Device] = s.LastError
		}
		if len(left) == 2 && left["/push/broken"] != "" {
			break
		}
	}
	if len(left) != 2 || left["/push/fine"] != "" || !strings.HasPrefix(left["/push/broken"], "403") {
		t.Errorf("left %v", left)
	}
	raw, _ := os.ReadFile(filepath.Join(dir, webPushFile))
	if strings.Contains(string(raw), "/push/gone") || strings.Contains(string(raw), "/push/missing") {
		t.Errorf("file %s", raw)
	}
}

func TestWebPushTestEndpoint(t *testing.T) {
	h, srv, _ := webPushHarness(t, "")
	br := newBrowser(t, srv.URL+"/push/a")
	if resp, _ := h.post(context.Background(), h.ui.URL, "/api/webpush/test", "ui", map[string]string{"endpoint": br.endpoint}, nil); resp.StatusCode != http.StatusNotFound {
		t.Errorf("not subscribed: %d", resp.StatusCode)
	}
	h.post(context.Background(), h.ui.URL, "/api/webpush/subscribe", "ui", br.subscription("Edge"), nil)
	resp, out := h.post(context.Background(), h.ui.URL, "/api/webpush/test", "ui", map[string]string{"endpoint": br.endpoint}, nil)
	if resp.StatusCode != 200 || out["ok"] != true || out["status"] != 201.0 {
		t.Fatalf("test: %d %v", resp.StatusCode, out)
	}
	var msg webPushMessage
	_ = json.Unmarshal(decryptWebPush(t, srv.requests()[0].body, br.key, br.auth), &msg)
	if msg.Kind != "test" || msg.Item != "" {
		t.Errorf("message %+v", msg)
	}
}

func TestWebPushOffSaysWhy(t *testing.T) {
	h := newHarness(t)
	_, st := h.get(t, "/api/webpush")
	if st["enabled"] != false || !strings.Contains(st["error"].(string), "BROKER_WEBPUSH_PRIVATE_KEY") {
		t.Errorf("status %v", st)
	}
	resp, _ := h.post(context.Background(), h.ui.URL, "/api/webpush/subscribe", "ui", newBrowser(t, "https://fcm.googleapis.com/fcm/send/x").subscription(""), nil)
	if resp.StatusCode != http.StatusConflict {
		t.Errorf("subscribe while off: %d", resp.StatusCode)
	}
}

func TestManifestContentType(t *testing.T) {
	if ct := mime.TypeByExtension(".webmanifest"); ct != "application/manifest+json" {
		t.Errorf("content type %q", ct)
	}
}
