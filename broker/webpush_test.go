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
	"crypto/tls"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"mime"
	"net"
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
	w.client.Transport = srv.Client().Transport // trust the test server, keep the broker's client
	w.allowHost = func(host string) bool { return host == "127.0.0.1" }
	w.anyPort = true
	w.allowed = h.b.webPushAllowed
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
	// Sends run side by side: the file follows just after the memory.
	var raw []byte
	for deadline := time.Now().Add(2 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		raw, _ = os.ReadFile(filepath.Join(dir, webPushFile))
		if !strings.Contains(string(raw), "/push/gone") && !strings.Contains(string(raw), "/push/missing") {
			return
		}
	}
	t.Errorf("file %s", raw)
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

// ---- regression tests of the review of #137 --------------------------------------
// Ported from the reviewer's proofs of concept. They use only what the broker had
// at #137 (allowAnyPort aside), so they also run against it, and fail there.

// allowAnyPort lets a test's push service listen on a port other than 443.
func allowAnyPort(w *webPusher) { w.anyPort = true }

func newKeyedPusher(t *testing.T, dir string) (*webPusher, *ecdsa.PrivateKey) {
	t.Helper()
	key, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	raw, _ := key.Bytes()
	w := newWebPusher(webPushConfig{PrivateKey: base64.RawURLEncoding.EncodeToString(raw)}, dir)
	if !w.enabled() {
		t.Fatal(w.problem)
	}
	return w, key
}

// blackHole accepts connections and never answers.
func blackHole(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	var conns []net.Conn
	t.Cleanup(func() {
		ln.Close()
		mu.Lock()
		for _, c := range conns {
			c.Close()
		}
		mu.Unlock()
	})
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			mu.Lock()
			conns = append(conns, c)
			mu.Unlock()
		}
	}()
	return "https://" + ln.Addr().String()
}

func storedSub(w *webPusher, br browser, user string) *webSubscription {
	keys := br.subscription("")["keys"].(map[string]string)
	s := &webSubscription{Endpoint: br.endpoint, P256dh: keys["p256dh"], Auth: keys["auth"], Key: w.public, User: user, Device: br.endpoint, Created: time.Now()}
	w.mu.Lock()
	w.subs[br.endpoint] = s
	w.mu.Unlock()
	return s
}

func vapidAud(t *testing.T, w *webPusher, endpoint string) string {
	t.Helper()
	a, err := w.vapidAuth(endpoint, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	jwt := strings.TrimPrefix(strings.Split(a, ", k=")[0], "vapid t=")
	raw, _ := base64.RawURLEncoding.DecodeString(strings.Split(jwt, ".")[1])
	var c map[string]any
	_ = json.Unmarshal(raw, &c)
	aud, _ := c["aud"].(string)
	return aud
}

// Finding 1: a push service's host on another port is refused (it would answer
// nothing); :443 and upper case are fine and give the plain origin as aud.
func TestWebPushPoC_EndpointPortAndAudience(t *testing.T) {
	w, _ := newKeyedPusher(t, "")
	for _, ep := range []string{"https://fcm.googleapis.com:8443/fcm/send/x", "https://fcm.googleapis.com:1/x", "https://web.push.apple.com:80/x"} {
		if w.checkEndpoint(ep) == nil {
			t.Errorf("%s accepted", ep)
		}
	}
	for _, ep := range []string{"https://fcm.googleapis.com/x", "https://fcm.googleapis.com:443/x", "https://FCM.GOOGLEAPIS.COM/x"} {
		if err := w.checkEndpoint(ep); err != nil {
			t.Errorf("%s refused: %v", ep, err)
		}
	}
	for _, ep := range []string{"https://fcm.googleapis.com:443/x", "https://FCM.googleapis.com/x"} {
		if aud := vapidAud(t, w, ep); aud != "https://fcm.googleapis.com" {
			t.Errorf("aud for %s: %s", ep, aud)
		}
	}
}

// Finding 1 and 2: one signed-in user can neither end another's subscription
// nor fill the list so that others cannot subscribe.
func TestWebPushPoC_AuthZ(t *testing.T) {
	h := newOIDCHarness(t, nil)
	w, _ := newKeyedPusher(t, "")
	h.b.push = newPusher(apnsConfig{}, "")
	h.b.push.web = w // the real allow-list
	grace := h.b.userSessionValue(time.Now().Add(time.Hour), "grace@example.org", false)
	mallory := h.b.userSessionValue(time.Now().Add(time.Hour), "mallory@example.org", false)
	post := func(sess, path string, body any) int {
		raw, _ := json.Marshal(body)
		req, _ := http.NewRequest(http.MethodPost, h.ui.URL+path, bytes.NewReader(raw))
		req.Header.Set("Authorization", "Bearer "+sess)
		req.Header.Set("Content-Type", "application/json")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		io.Copy(io.Discard, resp.Body)
		resp.Body.Close()
		return resp.StatusCode
	}
	g := newBrowser(t, "https://fcm.googleapis.com/fcm/send/grace-device")
	if c := post(grace, "/api/webpush/subscribe", g.subscription("grace phone")); c != http.StatusNoContent {
		t.Fatalf("grace subscribes: %d", c)
	}
	post(mallory, "/api/webpush/unsubscribe", map[string]string{"endpoint": g.endpoint})
	post(mallory, "/api/webpush/subscribe", g.subscription("taken over"))
	post(mallory, "/api/webpush/test", map[string]string{"endpoint": g.endpoint})
	if s := w.snapshot(); len(s) != 1 || s[0].User != "grace@example.org" || s[0].Device != "grace phone" {
		t.Fatalf("mallory changed grace's subscription: %+v", s)
	}
	for i := range webPushMaxSubs {
		post(mallory, "/api/webpush/subscribe", newBrowser(t, fmt.Sprintf("https://fcm.googleapis.com/fcm/send/junk-%d", i)).subscription("junk"))
	}
	if n := len(w.snapshot()) - 1; n > 10 {
		t.Errorf("mallory holds %d subscriptions", n)
	}
	if c := post(grace, "/api/webpush/subscribe", newBrowser(t, "https://fcm.googleapis.com/fcm/send/grace-laptop").subscription("grace laptop")); c != http.StatusNoContent {
		t.Errorf("grace locked out: %d", c)
	}
}

// Finding 1: a push service that never answers costs a bounded time, and is
// dropped after repeated failures.
func TestWebPushPoC_BlackHoleBoundedAndDropped(t *testing.T) {
	w, _ := newKeyedPusher(t, "")
	w.allowHost = func(string) bool { return true }
	allowAnyPort(w)
	br := newBrowser(t, blackHole(t)+"/x")
	s := storedSub(w, br, "")
	start := time.Now()
	res := w.send(t.Context(), *s, webPushMessage{Title: "x"})
	if took := time.Since(start); res.OK || took > 8*time.Second {
		t.Errorf("one send took %v (ok %v)", took, res.OK)
	}
	for range 4 {
		w.noteResult(br.endpoint, webPushResult{Reason: "context deadline exceeded"})
	}
	if len(w.snapshot()) != 0 {
		t.Error("a subscription that failed 5 times in a row is kept")
	}
}

// Finding 1: APNs does not wait for web pushes.
func TestWebPushPoC_APNsNotDelayed(t *testing.T) {
	h, srv, _, _ := pushHarness(t)
	w, _ := newKeyedPusher(t, "")
	w.allowHost = func(string) bool { return true }
	allowAnyPort(w)
	hole := blackHole(t)
	for i := range 3 {
		storedSub(w, newBrowser(t, fmt.Sprintf("%s/x%d", hole, i)), "")
	}
	h.b.push.web = w // before the item: the queue orders it before run reads it
	register(t, h, map[string]any{"token": tokA, "environment": "production", "device": "iPhone"})
	start := time.Now()
	h.b.store.Add(&entry{Item: Item{ID: "item-apns", Kind: "question", Agent: "claude-1", Summary: "Which port?"}})
	select {
	case <-srv.got:
	case <-time.After(3 * time.Second):
		t.Fatal("APNs waited for the web pushes")
	}
	t.Logf("APNs request after %v", time.Since(start).Round(time.Millisecond))
}

// Finding 5: a push service's redirect is not followed.
func TestWebPushPoC_RedirectNotFollowed(t *testing.T) {
	var mu sync.Mutex
	var got []string
	internal := httptest.NewTLSServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		mu.Lock()
		got = append(got, r.Method+" "+r.URL.Path)
		mu.Unlock()
		rw.WriteHeader(http.StatusCreated)
	}))
	defer internal.Close()
	allowed := httptest.NewTLSServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		http.Redirect(rw, r, internal.URL+"/internal-admin-api", http.StatusTemporaryRedirect)
	}))
	defer allowed.Close()
	w, _ := newKeyedPusher(t, "")
	w.client.Transport = &http.Transport{TLSClientConfig: &tls.Config{InsecureSkipVerify: true}}
	allowedURL := strings.Replace(allowed.URL, "127.0.0.1", "localhost", 1)
	w.allowHost = func(h string) bool { return h == "localhost" }
	br := newBrowser(t, allowedURL+"/push")
	s := storedSub(w, br, "")
	res := w.send(t.Context(), *s, webPushMessage{Title: "x"})
	mu.Lock()
	defer mu.Unlock()
	if len(got) != 0 {
		t.Errorf("the redirect was followed to a host not on the list: %v", got)
	}
	if res.OK {
		t.Errorf("a redirect counts as delivered: %+v", res)
	}
}

// Finding 3: concurrent saves neither tear the file nor lose subscriptions.
func TestWebPushPoC_SaveRace(t *testing.T) {
	torn, lost := 0, 0
	for range 100 {
		dir := t.TempDir()
		w, _ := newKeyedPusher(t, dir)
		var wg sync.WaitGroup
		for i := range 8 {
			wg.Add(1)
			go func() {
				defer wg.Done()
				ep := fmt.Sprintf("https://fcm.googleapis.com/fcm/send/%d-%s", i, strings.Repeat("p", 50*i))
				w.mu.Lock()
				w.subs[ep] = &webSubscription{Endpoint: ep, Key: w.public, Created: time.Now()}
				w.mu.Unlock()
				w.save()
			}()
		}
		wg.Wait()
		raw, _ := os.ReadFile(filepath.Join(dir, webPushFile))
		var list []webSubscription
		if err := json.Unmarshal(raw, &list); err != nil {
			torn++
		} else if len(list) != 8 {
			lost++
		}
	}
	if torn+lost > 0 {
		t.Errorf("100 rounds of 8 concurrent saves: %d torn files, %d with subscriptions missing", torn, lost)
	}
}

// Finding 6: null in the file does not stop the broker.
func TestWebPushPoC_NullEntry(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, webPushFile), []byte(`[null, {}]`), 0o600); err != nil {
		t.Fatal(err)
	}
	defer func() {
		if r := recover(); r != nil {
			t.Errorf("newWebPusher panicked: %v", r)
		}
	}()
	if w, _ := newKeyedPusher(t, dir); len(w.snapshot()) != 0 {
		t.Errorf("kept %+v", w.snapshot())
	}
}

// Finding 4: a start without the key leaves the file alone.
func TestWebPushPoC_MissingKeyKeepsFile(t *testing.T) {
	dir := t.TempDir()
	w, _ := newKeyedPusher(t, dir)
	storedSub(w, newBrowser(t, "https://fcm.googleapis.com/fcm/send/a"), "")
	w.save()
	before, _ := os.ReadFile(filepath.Join(dir, webPushFile))
	for _, key := range []string{"", "garbled"} {
		newWebPusher(webPushConfig{PrivateKey: key}, dir)
		if after, _ := os.ReadFile(filepath.Join(dir, webPushFile)); !bytes.Equal(before, after) {
			t.Errorf("a start with key %q changed the file: %s", key, after)
		}
	}
}

// Finding 8: an auth secret that is not 16 bytes (an edited file) is refused
// at send time too.
func TestWebPushPoC_AuthSecretLengthAtSend(t *testing.T) {
	srv := newPushService(t)
	w, _ := newKeyedPusher(t, "")
	w.client.Transport = srv.Client().Transport
	w.allowHost = func(string) bool { return true }
	br := newBrowser(t, srv.URL+"/push/a")
	s := storedSub(w, br, "")
	s.Auth = base64.RawURLEncoding.EncodeToString(make([]byte, 8))
	if res := w.send(t.Context(), *s, webPushMessage{Title: "x"}); res.OK || !strings.Contains(res.Reason, "16 bytes") {
		t.Errorf("sent with an 8-byte auth secret: %+v", res)
	}
	if n := len(srv.requests()); n != 0 {
		t.Errorf("%d requests", n)
	}
}

// ---- ownership, admins and revocation -------------------------------------------

type oidcCall func(method, sess, path string, body any) (int, []byte)

func oidcWebPush(t *testing.T) (*oidcHarness, *webPusher, oidcCall) {
	h := newOIDCHarness(t, nil)
	w, _ := newKeyedPusher(t, "")
	h.b.push = newPusher(apnsConfig{}, "")
	h.b.push.web = w
	w.allowed = h.b.webPushAllowed
	call := func(method, sess, path string, body any) (int, []byte) {
		var rd io.Reader
		if body != nil {
			raw, _ := json.Marshal(body)
			rd = bytes.NewReader(raw)
		}
		req, _ := http.NewRequest(method, h.ui.URL+path, rd)
		req.Header.Set("Authorization", "Bearer "+sess)
		req.Header.Set("Content-Type", "application/json")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		raw, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, raw
	}
	return h, w, call
}

func TestWebPushPerUserCap(t *testing.T) {
	h, w, call := oidcWebPush(t)
	ada := h.b.userSessionValue(time.Now().Add(time.Hour), "ada@example.org", false)
	for i := range webPushMaxPerUser + 2 {
		c, _ := call("POST", ada, "/api/webpush/subscribe", newBrowser(t, fmt.Sprintf("https://fcm.googleapis.com/fcm/send/%d", i)).subscription("d"))
		if want := map[bool]int{true: 204, false: 409}[i < webPushMaxPerUser]; c != want {
			t.Errorf("subscription %d: %d, want %d", i+1, c, want)
		}
	}
	// Renewing one of them is not a new one.
	if c, _ := call("POST", ada, "/api/webpush/subscribe", newBrowser(t, "https://fcm.googleapis.com/fcm/send/0").subscription("d")); c != 204 {
		t.Errorf("renew at the cap: %d", c)
	}
	if n := len(w.snapshot()); n != webPushMaxPerUser {
		t.Errorf("%d subscriptions", n)
	}
}

func TestWebPushAdminListAndRemove(t *testing.T) {
	h, w, call := oidcWebPush(t)
	grace := h.b.userSessionValue(time.Now().Add(time.Hour), "grace@example.org", false)
	admin := h.b.userSessionValue(time.Now().Add(time.Hour), "boss@example.org", true)
	g1, g2 := newBrowser(t, "https://fcm.googleapis.com/fcm/send/g1"), newBrowser(t, "https://fcm.googleapis.com/fcm/send/g2")
	call("POST", grace, "/api/webpush/subscribe", g1.subscription("Firefox on Linux"))
	call("POST", grace, "/api/webpush/subscribe", g2.subscription("Safari on iPhone"))

	for _, r := range [][2]string{{"GET", "/api/webpush/subscriptions"}, {"DELETE", "/api/webpush/subscriptions/x"}} {
		if c, _ := call(r[0], grace, r[1], nil); c != http.StatusForbidden {
			t.Errorf("%s %s as a user: %d", r[0], r[1], c)
		}
	}
	c, raw := call("GET", admin, "/api/webpush/subscriptions", nil)
	var out struct{ Subscriptions []map[string]any }
	if err := json.Unmarshal(raw, &out); c != 200 || err != nil || len(out.Subscriptions) != 2 {
		t.Fatalf("list: %d %s", c, raw)
	}
	for _, secret := range []string{"fcm.googleapis.com", "endpoint", "p256dh", "auth", "grant", g1.subscription("")["keys"].(map[string]string)["auth"]} {
		if bytes.Contains(raw, []byte(secret)) {
			t.Errorf("the list shows %q: %s", secret, raw)
		}
	}
	first := out.Subscriptions[0]
	if first["user"] != "grace@example.org" || first["device"] != "Firefox on Linux" || first["id"] == "" || first["created"] == nil {
		t.Errorf("entry %v", first)
	}
	if c, _ := call("DELETE", admin, "/api/webpush/subscriptions/nope", nil); c != http.StatusNotFound {
		t.Errorf("unknown id: %d", c)
	}
	if c, _ := call("DELETE", admin, "/api/webpush/subscriptions/"+first["id"].(string), nil); c != http.StatusNoContent {
		t.Errorf("remove: %d", c)
	}
	if s := w.snapshot(); len(s) != 1 || s[0].Device != "Safari on iPhone" {
		t.Errorf("left %+v", s)
	}
	// An admin may also end any one by its endpoint, and test it.
	if c, _ := call("POST", admin, "/api/webpush/unsubscribe", map[string]string{"endpoint": g2.endpoint}); c != http.StatusNoContent || len(w.snapshot()) != 0 {
		t.Errorf("admin unsubscribe: %d, %d left", c, len(w.snapshot()))
	}
}

// Subscriptions whose user may no longer sign in, or that were not renewed,
// get nothing and are dropped at the next push.
func TestWebPushRevokedAtSend(t *testing.T) {
	h, srv, _ := webPushHarness(t, t.TempDir())
	subscribe := func(name string) *webSubscription {
		br := newBrowser(t, srv.URL+"/push/"+name)
		h.post(context.Background(), h.ui.URL, "/api/webpush/subscribe", "ui", br.subscription(name), nil)
		w := h.b.push.web
		w.mu.Lock()
		defer w.mu.Unlock()
		return w.subs[br.endpoint]
	}
	w := h.b.push.web
	subscribe("fine")
	edit := func(s *webSubscription, f func(*webSubscription)) { w.mu.Lock(); f(s); w.mu.Unlock() }
	edit(subscribe("old-settings"), func(s *webSubscription) { s.Grant = h.b.sign("webpush-grant", "other") })
	edit(subscribe("no-grant"), func(s *webSubscription) { s.Grant = "" }) // a file from #137
	edit(subscribe("oidc-user"), func(s *webSubscription) { s.User = "ada@example.org" })
	edit(subscribe("stale"), func(s *webSubscription) { s.Renewed = time.Now().Add(-webPushRenewWithin - time.Hour) })

	h.b.store.Add(&entry{Item: Item{ID: "x", Kind: "question", Agent: "claude-1", Summary: "Which port?"}})
	srv.wait(t)
	for deadline := time.Now().Add(2 * time.Second); len(w.snapshot()) != 1 && time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
	}
	time.Sleep(100 * time.Millisecond)
	if reqs := srv.requests(); len(reqs) != 1 || reqs[0].path != "/push/fine" {
		t.Errorf("requests %v", reqs)
	}
	if s := w.snapshot(); len(s) != 1 || s[0].Device != "fine" {
		t.Errorf("left %+v", s)
	}
	// Token sign-in turned off: the token's subscriptions end too.
	h.b.oidc = newOIDCAuth(&oidcConfig{Issuer: "https://idp.example", ClientID: "c", Only: true})
	if why := h.b.webPushAllowed(w.snapshot()[0]); !strings.Contains(why, "BROKER_OIDC_ONLY") {
		t.Errorf("token subscription with OIDC only: %q", why)
	}
}

// A subscription that has failed for more than webPushFailingFor goes even
// before webPushMaxFailures; a success in between starts the count again.
func TestWebPushDropsLongFailing(t *testing.T) {
	w, _ := newKeyedPusher(t, "")
	a, b := newBrowser(t, "https://fcm.googleapis.com/fcm/send/a"), newBrowser(t, "https://fcm.googleapis.com/fcm/send/b")
	storedSub(w, a, "")
	storedSub(w, b, "")
	w.noteResult(a.endpoint, webPushResult{Reason: "timeout"})
	w.mu.Lock()
	w.subs[a.endpoint].FailingAt = time.Now().Add(-webPushFailingFor - time.Minute)
	w.mu.Unlock()
	w.noteResult(a.endpoint, webPushResult{Status: 500, Reason: "Internal Server Error"})
	for range webPushMaxFailures - 1 {
		w.noteResult(b.endpoint, webPushResult{Reason: "timeout"})
	}
	w.noteResult(b.endpoint, webPushResult{OK: true, Status: 201})
	w.noteResult(b.endpoint, webPushResult{Reason: "timeout"})
	s := w.snapshot()
	if len(s) != 1 || s[0].Endpoint != b.endpoint || s[0].Failures != 1 || s[0].LastError != "timeout" || s[0].LastOK.IsZero() {
		t.Errorf("left %+v", s)
	}
}

// The service worker's pushsubscriptionchange sends the new subscription with
// the old endpoint: the old one ends, the device name stays.
func TestWebPushSubscriptionChange(t *testing.T) {
	h, srv, _ := webPushHarness(t, "")
	old, renewed := newBrowser(t, srv.URL+"/push/old"), newBrowser(t, srv.URL+"/push/new")
	h.post(context.Background(), h.ui.URL, "/api/webpush/subscribe", "ui", old.subscription("Chrome on Mac"), nil)
	body := renewed.subscription("")
	body["oldEndpoint"] = old.endpoint
	if resp, _ := h.post(context.Background(), h.ui.URL, "/api/webpush/subscribe", "ui", body, nil); resp.StatusCode != http.StatusNoContent {
		t.Fatalf("subscribe: %d", resp.StatusCode)
	}
	if s := h.b.push.web.snapshot(); len(s) != 1 || s[0].Endpoint != renewed.endpoint || s[0].Device != "Chrome on Mac" {
		t.Errorf("subscriptions %+v", s)
	}
}
