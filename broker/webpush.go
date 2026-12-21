package main

// Web Push for the web UI (RFC 8030, 8291, 8292): a browser that turned on
// "Notifications on this device" in Settings subscribes with the push service
// of its vendor (Google, Mozilla, Apple, Microsoft) and sends the subscription
// here. The broker sends it the same news as the iOS app (push.go: a new inbox
// item that is still open after pushSettle), encrypted for that browser alone
// (aes128gcm) and signed with the VAPID key BROKER_WEBPUSH_PRIVATE_KEY, which
// scripts/agents-config.py writes into .env. Only the standard library: P-256
// ECDH, HKDF, AES-GCM and ES256.
//
// Subscriptions live in BROKER_STATE_DIR (webpush-subscriptions.json) with the
// public key they were made for: a new key drops them, the browsers subscribe
// again. A push service that answers 404 or 410 has dropped the subscription,
// so the broker drops it too; so it does after webPushMaxFailures failures in a
// row, or when one has failed for longer than webPushFailingFor.
//
// A subscription belongs to the user who made it: only they (or an admin) can
// renew, test or end it, and each user has at most webPushMaxPerUser. It is
// signed for that user and the sign-in settings of the time (webPushGrant): a
// change of the token or of the OIDC client and allow lists, which ends the
// sessions (web.go), ends it too, and so does a month without a renewal (the
// web UI renews at every start). Web pushes go out beside the iOS ones, never
// before them (push.go), webPushParallel at a time, each within webPushTimeout.

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/ecdh"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/hkdf"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

const (
	webPushFile        = "webpush-subscriptions.json"
	webPushTTL         = 3600 // seconds a push service keeps an undelivered message, as apnsExpiration
	webPushJWTLifetime = 12 * time.Hour
	webPushRecordSize  = 4096
	webPushMaxSubs     = 200
	webPushMaxPerUser  = 10
	webPushDefaultSub  = "https://github.com/dateo/marathon"

	webPushTimeout     = 5 * time.Second // one request to a push service, connecting included
	webPushParallel    = 8               // requests to push services at a time
	webPushMaxFailures = 5               // failures in a row that drop a subscription
	webPushFailingFor  = 72 * time.Hour  // or failing for longer than this
	webPushRenewWithin = 30 * 24 * time.Hour
)

// webPushHosts are the push services of the browsers: a subscription must
// name one of them, so the broker posts nowhere else (no requests into the
// stack's own network on behalf of whoever is signed in).
var webPushHosts = []string{
	"fcm.googleapis.com", "android.googleapis.com", // Chrome, Edge on Android, Brave, Opera
	".push.services.mozilla.com", // Firefox
	".push.apple.com",            // Safari, iOS home-screen apps
	".notify.windows.com",        // Edge on Windows
}

func webPushHostAllowed(host string) bool {
	host = strings.ToLower(host)
	for _, h := range webPushHosts {
		if host == h || (strings.HasPrefix(h, ".") && strings.HasSuffix(host, h)) {
			return true
		}
	}
	return false
}

type webPushConfig struct {
	PrivateKey string // base64url, the 32-byte P-256 scalar
	Subject    string // the VAPID contact: mailto: or https:
}

func webPushConfigFromEnv() webPushConfig {
	sub := strings.TrimSpace(os.Getenv("BROKER_WEBPUSH_SUBJECT"))
	if sub == "" {
		if u := strings.TrimSpace(os.Getenv("BROKER_PUBLIC_URL")); strings.HasPrefix(u, "https://") {
			sub = u
		}
	}
	return webPushConfig{PrivateKey: strings.TrimSpace(os.Getenv("BROKER_WEBPUSH_PRIVATE_KEY")), Subject: sub}
}

// webSubscription is one browser's PushSubscription.
type webSubscription struct {
	Endpoint  string    `json:"endpoint"`
	P256dh    string    `json:"p256dh"` // the browser's public key, base64url
	Auth      string    `json:"auth"`   // its 16-byte secret, base64url
	Key       string    `json:"key"`    // the VAPID public key it was made for
	ID        string    `json:"id"`     // opaque, for the admins' list
	User      string    `json:"user,omitempty"`
	Grant     string    `json:"grant,omitempty"` // webPushGrant of User when it was made or renewed
	Device    string    `json:"device,omitempty"`
	Created   time.Time `json:"created"`
	Renewed   time.Time `json:"renewed,omitzero"`
	LastOK    time.Time `json:"lastOK,omitzero"`
	LastError string    `json:"lastError,omitempty"`
	Failures  int       `json:"failures,omitempty"`    // in a row
	FailingAt time.Time `json:"failingSince,omitzero"` // the first of them
}

// renewed: when it was last made or renewed (files of 0.x have Created only).
func (s *webSubscription) renewed() time.Time {
	if s.Renewed.IsZero() {
		return s.Created
	}
	return s.Renewed
}

type webPusher struct {
	key       *ecdsa.PrivateKey // nil: off
	public    string            // the VAPID public key, base64url (uncompressed point)
	subject   string
	problem   string // why it is off although a key is set
	client    *http.Client
	path      string                 // "" keeps subscriptions in memory only
	allowHost func(host string) bool // webPushHostAllowed; tests allow their server
	anyPort   bool                   // tests: their server is not on 443
	// allowed says why a subscription's user may no longer get pushes ("" if
	// they may); the broker's webPushAllowed. nil allows everyone (tests).
	allowed func(s webSubscription) string
	slots   chan struct{} // webPushParallel requests at a time

	mu     sync.Mutex
	subs   map[string]*webSubscription // by endpoint
	saveMu sync.Mutex                  // one save at a time: snapshot, write, rename
}

func newWebPusher(cfg webPushConfig, stateDir string) *webPusher {
	w := &webPusher{subject: firstNonEmptyStr(cfg.Subject, webPushDefaultSub), subs: map[string]*webSubscription{},
		client: newWebPushClient(), allowHost: webPushHostAllowed, slots: make(chan struct{}, webPushParallel)}
	if cfg.PrivateKey != "" {
		key, err := parseVAPIDKey(cfg.PrivateKey)
		if err != nil {
			w.problem = err.Error()
			log.Printf("webpush: off: %s", w.problem)
		} else {
			w.key = key
			pub, _ := key.PublicKey.Bytes()
			w.public = base64.RawURLEncoding.EncodeToString(pub)
		}
	}
	if stateDir != "" {
		w.path = filepath.Join(stateDir, webPushFile)
	}
	// Without a key the file stays as it is: a start with a lost or garbled key
	// must not drop every browser's subscription.
	if w.path != "" && w.key != nil {
		if err := w.load(); err != nil {
			log.Printf("webpush: %v", err)
		}
	}
	if w.key != nil {
		log.Printf("webpush: on (%d subscriptions)", len(w.subs))
	}
	return w
}

func (w *webPusher) enabled() bool { return w != nil && w.key != nil }

// newWebPushClient: every step of a request within webPushTimeout, and no
// redirects: a push service answers, it never sends the broker elsewhere (that
// would be a request to a host that is not on webPushHosts).
func newWebPushClient() *http.Client {
	dialer := &net.Dialer{Timeout: webPushTimeout, KeepAlive: 30 * time.Second}
	return &http.Client{
		Timeout: webPushTimeout,
		Transport: &http.Transport{
			Proxy: http.ProxyFromEnvironment, DialContext: dialer.DialContext, ForceAttemptHTTP2: true,
			TLSHandshakeTimeout: webPushTimeout, ResponseHeaderTimeout: webPushTimeout,
			MaxIdleConns: 20, IdleConnTimeout: 90 * time.Second,
		},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
}

// parseVAPIDKey reads the private key: 32 bytes, base64url (padding and the
// standard alphabet are accepted too).
func parseVAPIDKey(s string) (*ecdsa.PrivateKey, error) {
	raw, err := decodeB64(s)
	if err != nil || len(raw) != 32 {
		return nil, errors.New("BROKER_WEBPUSH_PRIVATE_KEY is not a P-256 private key (32 bytes, base64url); delete it and run make up to make a new one")
	}
	key, err := ecdsa.ParseRawPrivateKey(elliptic.P256(), raw)
	if err != nil {
		return nil, errors.New("BROKER_WEBPUSH_PRIVATE_KEY is not a valid P-256 private key; delete it and run make up to make a new one")
	}
	return key, nil
}

func decodeB64(s string) ([]byte, error) {
	s = strings.TrimRight(strings.TrimSpace(s), "=")
	s = strings.NewReplacer("+", "-", "/", "_").Replace(s)
	return base64.RawURLEncoding.DecodeString(s)
}

// ---- encryption (RFC 8291) ---------------------------------------------------------

// encryptWebPush encrypts plaintext for one subscription as a single
// aes128gcm record. ephemeral and salt are random unless a test sets them.
func encryptWebPush(plaintext []byte, uaPublic, authSecret []byte, ephemeral *ecdh.PrivateKey, salt []byte) ([]byte, error) {
	curve := ecdh.P256()
	ua, err := curve.NewPublicKey(uaPublic)
	if err != nil {
		return nil, fmt.Errorf("the subscription's key is not a P-256 point: %v", err)
	}
	if ephemeral == nil {
		if ephemeral, err = curve.GenerateKey(rand.Reader); err != nil {
			return nil, err
		}
	}
	if salt == nil {
		salt = make([]byte, 16)
		if _, err := rand.Read(salt); err != nil {
			return nil, err
		}
	}
	shared, err := ephemeral.ECDH(ua)
	if err != nil {
		return nil, err
	}
	asPublic := ephemeral.PublicKey().Bytes()
	// IKM = HKDF(auth, ecdh, "WebPush: info" 0x00 ua_public as_public, 32)
	info := append(append([]byte("WebPush: info\x00"), uaPublic...), asPublic...)
	ikm, err := hkdf.Key(sha256.New, shared, authSecret, string(info), 32)
	if err != nil {
		return nil, err
	}
	prk, err := hkdf.Extract(sha256.New, ikm, salt)
	if err != nil {
		return nil, err
	}
	cek, err := hkdf.Expand(sha256.New, prk, "Content-Encoding: aes128gcm\x00", 16)
	if err != nil {
		return nil, err
	}
	nonce, err := hkdf.Expand(sha256.New, prk, "Content-Encoding: nonce\x00", 12)
	if err != nil {
		return nil, err
	}
	if len(plaintext)+1+16 > webPushRecordSize-86 {
		return nil, errors.New("the message is too long for one record")
	}
	block, err := aes.NewCipher(cek)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	// Header: salt, record size, key id length, key id (the sender's public key).
	out := make([]byte, 0, 86+len(plaintext)+17)
	out = append(out, salt...)
	out = binary.BigEndian.AppendUint32(out, webPushRecordSize)
	out = append(out, byte(len(asPublic)))
	out = append(out, asPublic...)
	padded := append(append([]byte{}, plaintext...), 0x02) // the last record's delimiter
	return gcm.Seal(out, nonce, padded, nil), nil
}

// ---- VAPID (RFC 8292) ----------------------------------------------------------

// vapidAuth is the Authorization header for one push service (its origin is
// the token's audience).
func (w *webPusher) vapidAuth(endpoint string, now time.Time) (string, error) {
	u, err := url.Parse(endpoint)
	if err != nil {
		return "", err
	}
	enc := base64.RawURLEncoding
	h, _ := json.Marshal(map[string]string{"typ": "JWT", "alg": "ES256"})
	c, _ := json.Marshal(map[string]any{"aud": webPushOrigin(u), "exp": now.Add(webPushJWTLifetime).Unix(), "sub": w.subject})
	signing := enc.EncodeToString(h) + "." + enc.EncodeToString(c)
	sum := sha256.Sum256([]byte(signing))
	r, s, err := ecdsa.Sign(rand.Reader, w.key, sum[:])
	if err != nil {
		return "", err
	}
	sig := make([]byte, 64)
	r.FillBytes(sig[:32])
	s.FillBytes(sig[32:])
	return "vapid t=" + signing + "." + enc.EncodeToString(sig) + ", k=" + w.public, nil
}

// webPushOrigin is the endpoint's origin as RFC 6454 serializes it: lower
// case, without the scheme's default port.
func webPushOrigin(u *url.URL) string {
	host := strings.ToLower(u.Hostname())
	if strings.Contains(host, ":") {
		host = "[" + host + "]"
	}
	if p := u.Port(); p != "" && p != "443" {
		host += ":" + p
	}
	return strings.ToLower(u.Scheme) + "://" + host
}

// ---- payload and sending -----------------------------------------------------------

// webPushMessage is what the service worker (webui/public/sw.js) shows: the
// same title and text as the iOS alert, and the item to open on a tap.
type webPushMessage struct {
	Title string `json:"title"`
	Body  string `json:"body"`
	Item  string `json:"item,omitempty"`
	Kind  string `json:"kind"`
}

func webPushPayload(it Item) webPushMessage {
	label := pushKindLabels[it.Kind]
	if label == "" {
		label = it.Kind
	}
	body := it.Summary
	if strings.TrimSpace(body) == "" {
		body = firstLine(it.Message)
	}
	return webPushMessage{Title: it.Agent + " · " + label, Body: trimRunes(oneLine(body), pushBodyMax), Item: it.ID, Kind: it.Kind}
}

type webPushResult struct {
	Device string `json:"device"`
	OK     bool   `json:"ok"`
	Status int    `json:"status"`
	Reason string `json:"reason,omitempty"`
}

// send delivers one message to one subscription and applies the outcome: 404
// and 410 (the push service dropped it) remove the subscription, other errors
// are kept as its lastError.
func (w *webPusher) send(ctx context.Context, s webSubscription, msg webPushMessage) webPushResult {
	res := webPushResult{Device: s.Device}
	plain, _ := json.Marshal(msg)
	ua, err1 := decodeB64(s.P256dh)
	auth, err2 := decodeB64(s.Auth)
	if err1 != nil || err2 != nil {
		res.Reason = "the subscription's keys are not base64url"
		w.noteResult(s.Endpoint, res)
		return res
	}
	if len(auth) != 16 {
		res.Reason = "the subscription's auth secret is not 16 bytes"
		w.noteResult(s.Endpoint, res)
		return res
	}
	body, err := encryptWebPush(plain, ua, auth, nil, nil)
	if err != nil {
		res.Reason = err.Error()
		w.noteResult(s.Endpoint, res)
		return res
	}
	authz, err := w.vapidAuth(s.Endpoint, time.Now())
	if err != nil {
		res.Reason = err.Error()
		w.noteResult(s.Endpoint, res)
		return res
	}
	ctx, cancel := context.WithTimeout(ctx, webPushTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, s.Endpoint, bytes.NewReader(body))
	if err != nil {
		res.Reason = err.Error()
		w.noteResult(s.Endpoint, res)
		return res
	}
	req.Header.Set("Authorization", authz)
	req.Header.Set("Content-Encoding", "aes128gcm")
	req.Header.Set("Content-Type", "application/octet-stream")
	req.Header.Set("TTL", fmt.Sprint(webPushTTL))
	req.Header.Set("Urgency", "high")
	resp, err := w.client.Do(req)
	if err != nil {
		res.Reason = err.Error()
		w.noteResult(s.Endpoint, res)
		return res
	}
	defer resp.Body.Close()
	text, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
	res.Status = resp.StatusCode
	switch {
	case resp.StatusCode >= 200 && resp.StatusCode < 300:
		res.OK = true
	case resp.StatusCode >= 300 && resp.StatusCode < 400:
		res.Reason = "the push service answered with a redirect, which the broker does not follow"
	default:
		res.Reason = firstNonEmptyStr(strings.TrimSpace(oneLine(string(text))), http.StatusText(resp.StatusCode))
		res.Reason = trimRunes(res.Reason, 200)
	}
	w.noteResult(s.Endpoint, res)
	return res
}

func (w *webPusher) noteResult(endpoint string, res webPushResult) {
	gone := res.Status == http.StatusNotFound || res.Status == http.StatusGone
	now := time.Now().UTC()
	w.mu.Lock()
	s := w.subs[endpoint]
	if s == nil {
		w.mu.Unlock()
		return
	}
	changed := false
	switch {
	case gone:
		delete(w.subs, endpoint)
		changed = true
		log.Printf("webpush: subscription of %q removed: the push service answered %d", s.Device, res.Status)
	case res.OK:
		s.LastOK = now // kept with the next save, not worth a write of its own
		if s.LastError != "" || s.Failures != 0 {
			s.LastError, s.Failures, s.FailingAt, changed = "", 0, time.Time{}, true
		}
	default:
		msg := res.Reason
		if res.Status != 0 {
			msg = fmt.Sprintf("%d %s", res.Status, res.Reason)
		}
		s.LastError, changed = msg, true
		s.Failures++
		if s.FailingAt.IsZero() {
			s.FailingAt = now
		}
		// A push service that never answers (a black hole) is not 404 or 410:
		// without this such a subscription would cost every push forever.
		if s.Failures >= webPushMaxFailures || now.Sub(s.FailingAt) > webPushFailingFor {
			delete(w.subs, endpoint)
			log.Printf("webpush: subscription of %q removed after %d failures since %s: %s", s.Device, s.Failures, s.FailingAt.Format(time.RFC3339), msg)
		}
	}
	w.mu.Unlock()
	if changed {
		w.save()
	}
}

// sendAll sends one item to every subscription whose user may still have it,
// webPushParallel at a time, and returns when all are done. pusher.run calls
// it in a goroutine of its own, so APNs never waits for it.
func (w *webPusher) sendAll(it Item) {
	msg := webPushPayload(it)
	var wg sync.WaitGroup
	for _, s := range w.snapshot() {
		if why := w.refuse(s); why != "" {
			w.drop(s.Endpoint, why)
			continue
		}
		w.slots <- struct{}{}
		wg.Add(1)
		go func() {
			defer func() { <-w.slots; wg.Done() }()
			if res := w.send(context.Background(), s, msg); !res.OK {
				log.Printf("webpush: %s item to %q failed: %d %s", it.Kind, s.Device, res.Status, res.Reason)
			}
		}()
	}
	wg.Wait()
}

// refuse says why a stored subscription gets no more pushes: its endpoint is
// no longer acceptable (a file from before the port check), its user may no
// longer sign in, or it was not renewed for webPushRenewWithin.
func (w *webPusher) refuse(s webSubscription) string {
	if err := w.checkEndpoint(s.Endpoint); err != nil {
		return err.Error()
	}
	if time.Since(s.renewed()) > webPushRenewWithin {
		return fmt.Sprintf("not renewed since %s: the web UI was not opened on that device", s.renewed().Format(time.DateOnly))
	}
	if w.allowed != nil {
		return w.allowed(s)
	}
	return ""
}

// drop removes a subscription and says why in the log.
func (w *webPusher) drop(endpoint, why string) {
	w.mu.Lock()
	s, ok := w.subs[endpoint]
	delete(w.subs, endpoint)
	w.mu.Unlock()
	if ok {
		log.Printf("webpush: subscription of %q (%s) removed: %s", s.Device, s.User, why)
		w.save()
	}
}

func (w *webPusher) snapshot() []webSubscription {
	w.mu.Lock()
	defer w.mu.Unlock()
	out := make([]webSubscription, 0, len(w.subs))
	for _, s := range w.subs {
		out = append(out, *s)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Created.Before(out[j].Created) })
	return out
}

// ---- subscriptions file --------------------------------------------------------

func (w *webPusher) load() error {
	raw, err := os.ReadFile(w.path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("cannot read the subscriptions: %v", err)
	}
	var list []*webSubscription
	if err := json.Unmarshal(raw, &list); err != nil {
		return fmt.Errorf("%s is damaged, starting without subscriptions: %v", w.path, err)
	}
	stale, broken := 0, 0
	for _, s := range list {
		if s == nil || s.Endpoint == "" {
			broken++ // null or empty in a hand-edited file
			continue
		}
		if s.Key != w.public {
			stale++ // made for another key: the push service would refuse it
			continue
		}
		if s.ID == "" {
			s.ID = newWebPushID()
		}
		w.subs[s.Endpoint] = s
	}
	if stale > 0 {
		log.Printf("webpush: %d subscriptions were made for another key and are dropped; those browsers subscribe again", stale)
	}
	if broken > 0 {
		log.Printf("webpush: %d empty entries in %s are dropped", broken, w.path)
	}
	if stale+broken > 0 {
		w.save()
	}
	return nil
}

// save writes the subscriptions; saveMu makes concurrent saves (sends finish
// together) write one after the other, each with the state of its time.
func (w *webPusher) save() {
	if w.path == "" || w.key == nil {
		return
	}
	w.saveMu.Lock()
	defer w.saveMu.Unlock()
	raw, _ := json.MarshalIndent(w.snapshot(), "", "  ")
	f, err := os.CreateTemp(filepath.Dir(w.path), webPushFile+".*.tmp") // 0600
	if err != nil {
		log.Printf("webpush: cannot save the subscriptions: %v", err)
		return
	}
	_, err = f.Write(raw)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Rename(f.Name(), w.path)
	}
	if err != nil {
		_ = os.Remove(f.Name())
		log.Printf("webpush: cannot save the subscriptions: %v", err)
	}
}

func newWebPushID() string {
	b := make([]byte, 12)
	_, _ = rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b)
}

// ---- HTTP API ------------------------------------------------------------------

// checkEndpoint: an https URL of a known push service, on its standard port
// (another port of a push service's host answers nothing, and every push to it
// would wait for the timeout).
func (w *webPusher) checkEndpoint(endpoint string) error {
	u, err := url.Parse(endpoint)
	if err != nil || len(endpoint) > 2048 || u.Scheme != "https" || u.Host == "" || u.User != nil {
		return errors.New("endpoint must be the https URL of the browser's push service")
	}
	if !w.allowHost(u.Hostname()) {
		return fmt.Errorf("%s is not a known browser push service", u.Hostname())
	}
	if p := u.Port(); p != "" && p != "443" && !w.anyPort {
		return fmt.Errorf("endpoint must use the push service's standard port 443, not %s", p)
	}
	return nil
}

// handleWebPushStatus: whether Web Push is on, and the key to subscribe with.
func (b *Broker) handleWebPushStatus(rw http.ResponseWriter, r *http.Request) {
	w := b.push.web
	out := map[string]any{"enabled": w.enabled(), "publicKey": w.public, "subscriptions": len(w.snapshot())}
	if !w.enabled() {
		out["error"] = firstNonEmptyStr(w.problem, "Web Push is off: BROKER_WEBPUSH_PRIVATE_KEY is not set (make up writes one)")
	}
	writeJSON(rw, http.StatusOK, out)
}

// webPushGrant signs a subscription for its user and the sign-in settings it
// was made under: the inbox token (macKey) and, for an OIDC user, the OIDC
// client and allow and admin lists (their fingerprint, as in the sessions).
// Changing them ends the sessions (web.go) and, with this, the subscriptions.
func (b *Broker) webPushGrant(who string) string {
	fp := ""
	if who != "" && b.oidc != nil {
		fp = b.oidc.cfg.fingerprint()
	}
	return b.sign("webpush-grant", base64.RawURLEncoding.EncodeToString([]byte(who))+"."+fp)
}

// webPushAllowed says why a subscription's user may no longer sign in, as far
// as the broker can tell without a session: whether a user is still in the
// provider's groups and roles is known only at sign-in, so a change at the
// provider takes effect when the allow lists here change, or after
// webPushRenewWithin without a renewal (refuse).
func (b *Broker) webPushAllowed(s webSubscription) string {
	switch {
	case b.cfg.UIToken == "":
		return "the stack has no inbox token, so nobody signs in"
	case s.User == "" && b.oidc != nil && b.oidc.cfg.Only:
		return "made with the inbox token, and token sign-in is off (BROKER_OIDC_ONLY)"
	case s.User != "" && b.oidc == nil:
		return "made by an OIDC user, and OIDC sign-in is off"
	case !hmac.Equal([]byte(s.Grant), []byte(b.webPushGrant(s.User))):
		return "the sign-in settings (inbox token, OIDC client or allow lists) changed since it was made"
	}
	return ""
}

// webPushOwner: the request may change the subscription (its own user's, or
// the request is an admin's).
func (b *Broker) webPushOwner(r *http.Request, s *webSubscription) bool {
	who, _ := b.sessionUser(r)
	return s.User == who || b.isAdmin(r)
}

const webPushNotYours = "notifications on this device were turned on by another user; sign in as them to change them, or ask an admin to remove them"

// handleWebPushSubscribe stores (or renews) a browser's subscription; the body
// is PushSubscription.toJSON().
func (b *Broker) handleWebPushSubscribe(rw http.ResponseWriter, r *http.Request) {
	w := b.push.web
	if !w.enabled() {
		fail(rw, http.StatusConflict, firstNonEmptyStr(w.problem, "Web Push is off: BROKER_WEBPUSH_PRIVATE_KEY is not set"))
		return
	}
	var req struct {
		Endpoint string `json:"endpoint"`
		Keys     struct {
			P256dh string `json:"p256dh"`
			Auth   string `json:"auth"`
		} `json:"keys"`
		Device string `json:"device"`
		// OldEndpoint: the subscription this one replaces (the service
		// worker's pushsubscriptionchange); it ends, its device name stays.
		OldEndpoint string `json:"oldEndpoint"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(rw, r.Body, 8192)).Decode(&req); err != nil {
		fail(rw, http.StatusBadRequest, "expected JSON with endpoint and keys (PushSubscription.toJSON())")
		return
	}
	if err := w.checkEndpoint(req.Endpoint); err != nil {
		fail(rw, http.StatusBadRequest, err.Error())
		return
	}
	ua, err := decodeB64(req.Keys.P256dh)
	if err == nil {
		_, err = ecdh.P256().NewPublicKey(ua)
	}
	if err != nil {
		fail(rw, http.StatusBadRequest, "keys.p256dh must be the browser's P-256 public key, base64url")
		return
	}
	if auth, err := decodeB64(req.Keys.Auth); err != nil || len(auth) != 16 {
		fail(rw, http.StatusBadRequest, "keys.auth must be 16 bytes, base64url")
		return
	}
	who, _ := b.sessionUser(r)
	name := trimRunes(oneLine(req.Device), 100)
	grant := b.webPushGrant(who)
	now := time.Now().UTC()
	w.mu.Lock()
	if old := w.subs[req.OldEndpoint]; old != nil && req.OldEndpoint != req.Endpoint && b.webPushOwner(r, old) {
		delete(w.subs, req.OldEndpoint)
		name = firstNonEmptyStr(name, old.Device)
		log.Printf("webpush: %q of %q replaced by the browser", old.Device, old.User)
	}
	s := w.subs[req.Endpoint]
	if s != nil && !b.webPushOwner(r, s) {
		w.mu.Unlock()
		fail(rw, http.StatusForbidden, webPushNotYours)
		return
	}
	if s == nil {
		mine := 0
		for _, o := range w.subs {
			if o.User == who {
				mine++
			}
		}
		switch {
		case mine >= webPushMaxPerUser:
			w.mu.Unlock()
			fail(rw, http.StatusConflict, fmt.Sprintf("you have notifications on %d devices already; turn them off on one you no longer use", webPushMaxPerUser))
			return
		case len(w.subs) >= webPushMaxSubs:
			w.mu.Unlock()
			fail(rw, http.StatusConflict, fmt.Sprintf("there are %d subscriptions already; an admin can remove old ones in Settings", webPushMaxSubs))
			return
		}
		s = &webSubscription{Endpoint: req.Endpoint, ID: newWebPushID(), Created: now}
		w.subs[req.Endpoint] = s
		log.Printf("webpush: %q of %q subscribed", name, who)
	}
	s.P256dh, s.Auth, s.Key, s.User, s.Device = base64.RawURLEncoding.EncodeToString(ua), strings.TrimRight(req.Keys.Auth, "="), w.public, who, name
	s.Grant, s.Renewed = grant, now
	w.mu.Unlock()
	w.save()
	rw.WriteHeader(http.StatusNoContent)
}

// handleWebPushUnsubscribe ends this browser's subscription: its own user's,
// or any for an admin. An unknown endpoint is fine (already gone).
func (b *Broker) handleWebPushUnsubscribe(rw http.ResponseWriter, r *http.Request) {
	var req struct {
		Endpoint string `json:"endpoint"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(rw, r.Body, 8192)).Decode(&req); err != nil {
		fail(rw, http.StatusBadRequest, "expected JSON with the endpoint")
		return
	}
	w := b.push.web
	w.mu.Lock()
	s, ok := w.subs[req.Endpoint]
	if ok && !b.webPushOwner(r, s) {
		w.mu.Unlock()
		fail(rw, http.StatusForbidden, webPushNotYours)
		return
	}
	delete(w.subs, req.Endpoint)
	w.mu.Unlock()
	if ok {
		w.save()
		log.Printf("webpush: %q of %q unsubscribed", s.Device, s.User)
	}
	rw.WriteHeader(http.StatusNoContent)
}

// handleWebPushTest sends a test notification to one subscription (this
// browser's) and returns the push service's answer.
func (b *Broker) handleWebPushTest(rw http.ResponseWriter, r *http.Request) {
	var req struct {
		Endpoint string `json:"endpoint"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(rw, r.Body, 8192)).Decode(&req); err != nil {
		fail(rw, http.StatusBadRequest, "expected JSON with the endpoint")
		return
	}
	w := b.push.web
	if !w.enabled() {
		fail(rw, http.StatusConflict, firstNonEmptyStr(w.problem, "Web Push is off: BROKER_WEBPUSH_PRIVATE_KEY is not set"))
		return
	}
	w.mu.Lock()
	s, ok := w.subs[req.Endpoint]
	var sub webSubscription
	mine := ok && b.webPushOwner(r, s)
	if ok {
		sub = *s
	}
	w.mu.Unlock()
	if !ok {
		fail(rw, http.StatusNotFound, "this browser is not subscribed")
		return
	}
	if !mine {
		fail(rw, http.StatusForbidden, webPushNotYours)
		return
	}
	if why := w.refuse(sub); why != "" {
		w.drop(sub.Endpoint, why)
		fail(rw, http.StatusNotFound, "this browser's subscription has ended ("+why+"); turn notifications on again")
		return
	}
	res := w.send(r.Context(), sub, webPushMessage{Title: "Test notification", Body: "Notifications from this stack reach this device.", Kind: "test"})
	writeJSON(rw, http.StatusOK, res)
}

// webPushListed is one subscription as admins see it: no endpoint, no keys
// (the endpoint is the capability to push to that browser).
type webPushListed struct {
	ID           string    `json:"id"`
	User         string    `json:"user"`
	Device       string    `json:"device"`
	Created      time.Time `json:"created"`
	LastOK       time.Time `json:"lastOK,omitzero"`
	LastError    string    `json:"lastError,omitempty"`
	Failures     int       `json:"failures,omitempty"`
	FailingSince time.Time `json:"failingSince,omitzero"`
}

// handleWebPushList: every subscription, for admins.
func (b *Broker) handleWebPushList(rw http.ResponseWriter, r *http.Request) {
	out := []webPushListed{}
	for _, s := range b.push.web.snapshot() {
		out = append(out, webPushListed{ID: s.ID, User: s.User, Device: s.Device, Created: s.Created, LastOK: s.LastOK,
			LastError: s.LastError, Failures: s.Failures, FailingSince: s.FailingAt})
	}
	writeJSON(rw, http.StatusOK, map[string]any{"subscriptions": out})
}

// handleWebPushRemove ends one subscription by its id, for admins.
func (b *Broker) handleWebPushRemove(rw http.ResponseWriter, r *http.Request) {
	w := b.push.web
	id := r.PathValue("id")
	endpoint := ""
	w.mu.Lock()
	for ep, s := range w.subs {
		if id != "" && s.ID == id {
			endpoint = ep
		}
	}
	w.mu.Unlock()
	if endpoint == "" {
		fail(rw, http.StatusNotFound, "no such subscription; it may have ended already")
		return
	}
	who, _ := b.sessionUser(r)
	w.drop(endpoint, "removed by an admin ("+firstNonEmptyStr(who, "inbox token")+")")
	rw.WriteHeader(http.StatusNoContent)
}
