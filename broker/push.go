package main

// Apple Push Notifications (APNs) for the native iOS app. The app registers its
// device token with POST /api/push/register; when a new item enters the inbox,
// the broker sends every registered device an alert through APNs, signed with a
// token-based provider key (.p8, ES256 JWT). Sends run in a background queue,
// never on the hook path. Without BROKER_APNS_* the endpoints still work and
// store devices, but nothing is sent. See
// docs/how-to/get-push-notifications-on-iphone.md.

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

const (
	apnsSandboxURL    = "https://api.sandbox.push.apple.com"
	apnsProductionURL = "https://api.push.apple.com"
	apnsJWTLifetime   = 50 * time.Minute // Apple refuses tokens older than an hour
	apnsExpiration    = time.Hour        // APNs keeps an undelivered alert this long
	apnsSendTimeout   = 15 * time.Second
	pushBodyMax       = 180  // characters of the summary in the alert body
	pushQuickMaxBytes = 3800 // APNs takes 4096 bytes; quick answers are left out above this
	pushQueueSize     = 64
	pushDevicesFile   = "push-devices.json"
	// pushStartupGrace: items the relays and phei re-report right after a broker
	// restart (interrupted sessions, startup questions, phei's open questions)
	// are not new to the person, so they send no push in this window.
	pushStartupGrace = 90 * time.Second
	// pushSettle: how long a new item waits before its push. Many are settled
	// within seconds without the person: answered in the terminal, by another
	// agent or by phei, or a finished turn that a goal continues at once. Only
	// what is still open then is news.
	pushSettle = 5 * time.Second
	// pushWithdrawEvery: how often pushed items are checked; one that left the
	// inbox gets a silent push, so the app removes its notification.
	pushWithdrawEvery = 5 * time.Second
	pushTrackMax      = 500 // pushed items remembered for withdrawal
)

// pushKindLabels name an item kind in the alert title.
var pushKindLabels = map[string]string{
	"permission":  "Permission",
	"question":    "Question",
	"idle":        "Turn finished",
	"ask":         "Question",
	"interrupted": "Interrupted",
	"dialog":      "Startup question",
}

type apnsConfig struct {
	KeyFile, KeyID, TeamID, Topic string
	SandboxURL, ProductionURL     string // injectable for tests
}

func apnsConfigFromEnv() apnsConfig {
	return apnsConfig{
		KeyFile: strings.TrimSpace(os.Getenv("BROKER_APNS_KEY_FILE")),
		KeyID:   strings.TrimSpace(os.Getenv("BROKER_APNS_KEY_ID")),
		TeamID:  strings.TrimSpace(os.Getenv("BROKER_APNS_TEAM_ID")),
		Topic:   strings.TrimSpace(os.Getenv("BROKER_APNS_TOPIC")),
	}
}

// pushDevice is one registered app installation.
type pushDevice struct {
	Token       string    `json:"token"`
	Environment string    `json:"environment"` // development | production
	Device      string    `json:"device"`
	Topic       string    `json:"topic,omitempty"`
	Registered  time.Time `json:"registered"`
	LastError   string    `json:"lastError,omitempty"`
}

type pusher struct {
	cfg     apnsConfig
	key     *ecdsa.PrivateKey // nil: sending is off
	problem string            // why sending is off although credentials are set
	client  *http.Client
	path    string // devices file; "" keeps them in memory only
	started time.Time
	queue   chan queuedPush
	settle  time.Duration        // pushSettle; tests shorten it
	open    func(id string) bool // whether the item is still in the inbox; nil: always
	pushed  map[string]time.Time // items with a notification out, for withdrawal (mu)
	web     *webPusher           // the web UI's browsers (webpush.go)

	mu      sync.Mutex
	devices map[string]*pushDevice
	jwt     string
	jwtAt   time.Time
}

// newPusher loads the key and the stored devices. stateDir "" keeps devices in
// memory only.
func newPusher(cfg apnsConfig, stateDir string) *pusher {
	if cfg.SandboxURL == "" {
		cfg.SandboxURL = apnsSandboxURL
	}
	if cfg.ProductionURL == "" {
		cfg.ProductionURL = apnsProductionURL
	}
	p := &pusher{cfg: cfg, devices: map[string]*pushDevice{}, started: time.Now(),
		queue: make(chan queuedPush, pushQueueSize), settle: pushSettle, web: newWebPusher(webPushConfig{}, ""),
		client: &http.Client{Timeout: apnsSendTimeout, Transport: &http.Transport{ForceAttemptHTTP2: true}}}
	if stateDir != "" {
		p.path = filepath.Join(stateDir, pushDevicesFile)
		if err := p.load(); err != nil {
			log.Printf("push: %v", err)
		}
	}
	switch {
	case cfg.KeyFile == "" && cfg.KeyID == "" && cfg.TeamID == "":
		// off; nothing to report
	case cfg.KeyFile == "" || cfg.KeyID == "" || cfg.TeamID == "":
		p.problem = "set BROKER_APNS_KEY_FILE, BROKER_APNS_KEY_ID and BROKER_APNS_TEAM_ID together"
	default:
		key, err := loadAPNsKey(cfg.KeyFile)
		if err != nil {
			p.problem = err.Error()
		} else {
			p.key = key
		}
	}
	if p.problem != "" {
		log.Printf("push: off: %s", p.problem)
	} else if p.key != nil {
		log.Printf("push: APNs on (key %s, team %s, %d devices)", cfg.KeyID, cfg.TeamID, len(p.devices))
	}
	return p
}

func (p *pusher) enabled() bool { return p != nil && p.key != nil }

// loadAPNsKey reads Apple's .p8 file: a PEM "PRIVATE KEY" (PKCS#8) with a
// P-256 EC key.
func loadAPNsKey(path string) (*ecdsa.PrivateKey, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("cannot read the APNs key: %v", err)
	}
	return parseAPNsKey(raw)
}

func parseAPNsKey(raw []byte) (*ecdsa.PrivateKey, error) {
	block, _ := pem.Decode(raw)
	if block == nil {
		return nil, errors.New("the APNs key file is not a PEM .p8 file")
	}
	k, err := x509.ParsePKCS8PrivateKey(block.Bytes)
	if err != nil {
		return nil, fmt.Errorf("the APNs key file holds no PKCS#8 key: %v", err)
	}
	ec, ok := k.(*ecdsa.PrivateKey)
	if !ok || ec.Curve != elliptic.P256() {
		return nil, errors.New("the APNs key is not a P-256 EC key")
	}
	return ec, nil
}

// signAPNsJWT makes the provider token: ES256 over header {alg, kid} and
// claims {iss, iat}.
func signAPNsJWT(key *ecdsa.PrivateKey, keyID, teamID string, now time.Time) (string, error) {
	enc := base64.RawURLEncoding
	h, _ := json.Marshal(map[string]string{"alg": "ES256", "kid": keyID})
	c, _ := json.Marshal(map[string]any{"iss": teamID, "iat": now.Unix()})
	signing := enc.EncodeToString(h) + "." + enc.EncodeToString(c)
	sum := sha256.Sum256([]byte(signing))
	r, s, err := ecdsa.Sign(rand.Reader, key, sum[:])
	if err != nil {
		return "", err
	}
	sig := make([]byte, 64) // JWS: R and S, 32 bytes each, big-endian
	r.FillBytes(sig[:32])
	s.FillBytes(sig[32:])
	return signing + "." + enc.EncodeToString(sig), nil
}

// token returns the cached provider token, renewed after apnsJWTLifetime.
func (p *pusher) token() (string, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.jwt != "" && time.Since(p.jwtAt) < apnsJWTLifetime {
		return p.jwt, nil
	}
	now := time.Now()
	t, err := signAPNsJWT(p.key, p.cfg.KeyID, p.cfg.TeamID, now)
	if err != nil {
		return "", err
	}
	p.jwt, p.jwtAt = t, now
	return t, nil
}

func (p *pusher) dropToken() {
	p.mu.Lock()
	p.jwt = ""
	p.mu.Unlock()
}

// ---- payload -------------------------------------------------------------------

// pushPayload is the APNs body for a new inbox item.
func pushPayload(it Item) map[string]any {
	label := pushKindLabels[it.Kind]
	if label == "" {
		label = it.Kind
	}
	body := it.Summary
	if strings.TrimSpace(body) == "" {
		body = firstLine(it.Message)
	}
	category := "MARATHON_" + strings.ToUpper(it.Kind)
	text := trimRunes(oneLine(body), pushBodyMax)
	plan, quick := planQuick(it)
	if quick {
		category, text = plan.Category, plan.body(body)
	}
	p := map[string]any{
		"aps": map[string]any{
			"alert":     map[string]string{"title": it.Agent + " · " + label, "body": text},
			"sound":     "default",
			"thread-id": it.Agent,
			"category":  category,
		},
		"itemId":    it.ID,
		"kind":      it.Kind,
		"agent":     it.Agent,
		"sessionId": it.SessionID,
	}
	if quick {
		p["quick"] = plan.Actions // the action each button sends, in button order (pushanswer.go)
		if raw, _ := json.Marshal(p); len(raw) > pushQuickMaxBytes {
			// Long options: APNs refuses payloads over 4 KB, so the plain alert.
			it.Questions, it.OpenPoints, it.Choices, it.Options, it.AskKind = nil, nil, nil, nil, ""
			return pushPayload(it)
		}
	}
	return p
}

func oneLine(s string) string { return strings.Join(strings.Fields(s), " ") }

// trimRunes cuts s to at most n characters, ending with "…" when cut.
func trimRunes(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	r := []rune(s)
	return strings.TrimSpace(string(r[:n-1])) + "…"
}

// collapseID is the item id, cut to the 64 bytes APNs allows.
func collapseID(id string) string {
	if len(id) <= 64 {
		return id
	}
	return id[:64]
}

// ---- sending -------------------------------------------------------------------

type pushResult struct {
	TokenSuffix string `json:"tokenSuffix"`
	OK          bool   `json:"ok"`
	Status      int    `json:"status"`
	Reason      string `json:"reason,omitempty"`
}

func tokenSuffix(t string) string {
	if len(t) <= 8 {
		return t
	}
	return t[len(t)-8:]
}

// send delivers one notification to one device and applies the outcome: a
// token APNs no longer accepts removes the device, other errors are kept as
// its lastError.
func (p *pusher) send(ctx context.Context, d pushDevice, payload map[string]any, collapse string) pushResult {
	return p.post(ctx, d, payload, collapse, false)
}

// post sends an alert, or with background a silent push (content-available)
// that only wakes the app.
func (p *pusher) post(ctx context.Context, d pushDevice, payload map[string]any, collapse string, background bool) pushResult {
	res := pushResult{TokenSuffix: tokenSuffix(d.Token)}
	topic := firstNonEmptyStr(d.Topic, p.cfg.Topic)
	if topic == "" {
		res.Reason = "no topic: the app sent none and BROKER_APNS_TOPIC is empty"
		p.noteResult(d.Token, res)
		return res
	}
	jwt, err := p.token()
	if err != nil {
		res.Reason = "cannot sign the provider token: " + err.Error()
		p.noteResult(d.Token, res)
		return res
	}
	base := p.cfg.ProductionURL
	if d.Environment == "development" {
		base = p.cfg.SandboxURL
	}
	raw, _ := json.Marshal(payload)
	ctx, cancel := context.WithTimeout(ctx, apnsSendTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimSuffix(base, "/")+"/3/device/"+d.Token, bytes.NewReader(raw))
	if err != nil {
		res.Reason = err.Error()
		p.noteResult(d.Token, res)
		return res
	}
	req.Header.Set("authorization", "bearer "+jwt)
	if background {
		req.Header.Set("apns-push-type", "background")
		req.Header.Set("apns-priority", "5") // Apple requires 5 for background pushes
	} else {
		req.Header.Set("apns-push-type", "alert")
		req.Header.Set("apns-priority", "10")
	}
	req.Header.Set("apns-topic", topic)
	req.Header.Set("apns-expiration", strconv.FormatInt(time.Now().Add(apnsExpiration).Unix(), 10))
	if collapse != "" {
		req.Header.Set("apns-collapse-id", collapseID(collapse))
	}
	req.Header.Set("content-type", "application/json")
	resp, err := p.client.Do(req)
	if err != nil {
		res.Reason = err.Error()
		p.noteResult(d.Token, res)
		return res
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
	res.Status = resp.StatusCode
	if resp.StatusCode == http.StatusOK {
		res.OK = true
	} else {
		var e struct {
			Reason string `json:"reason"`
		}
		_ = json.Unmarshal(body, &e)
		res.Reason = firstNonEmptyStr(e.Reason, http.StatusText(resp.StatusCode))
		if res.Reason == "ExpiredProviderToken" || res.Reason == "InvalidProviderToken" {
			p.dropToken() // the next send signs a new one
		}
	}
	p.noteResult(d.Token, res)
	return res
}

// noteResult removes a device APNs refuses for good, or records the last error.
func (p *pusher) noteResult(token string, res pushResult) {
	gone := res.Status == http.StatusGone ||
		(res.Status == http.StatusBadRequest && (res.Reason == "BadDeviceToken" || res.Reason == "DeviceTokenNotForTopic"))
	p.mu.Lock()
	d := p.devices[token]
	if d == nil {
		p.mu.Unlock()
		return
	}
	changed := false
	switch {
	case gone:
		delete(p.devices, token)
		changed = true
		log.Printf("push: device %q (…%s) removed: %s", d.Device, tokenSuffix(token), res.Reason)
	case res.OK && d.LastError != "":
		d.LastError, changed = "", true
	case !res.OK:
		msg := res.Reason
		if res.Status != 0 {
			msg = fmt.Sprintf("%d %s", res.Status, res.Reason)
		}
		changed = d.LastError != msg
		d.LastError = msg
	}
	p.mu.Unlock()
	if changed {
		p.save()
	}
}

// itemAdded is called by the store for every new inbox item; it only queues.
func (p *pusher) itemAdded(it Item) {
	if (!p.enabled() && !p.web.enabled()) || !p.wants(it) {
		return
	}
	select {
	case p.queue <- queuedPush{it, time.Now()}:
	default:
		log.Printf("push: queue full, no push for %s item %s", it.Kind, it.ID)
	}
}

// wants decides whether a new item is news to the person.
func (p *pusher) wants(it Item) bool {
	if it.Kind == "idle" && it.Background > 0 {
		return false // background commands still run: Claude goes on by itself
	}
	if time.Since(p.started) < pushStartupGrace && (it.Kind == "interrupted" || it.Kind == "dialog" || it.Source == "phei") {
		return false // re-reported after a broker restart
	}
	return true
}

type queuedPush struct {
	it Item
	at time.Time
}

// run sends queued items to every device and browser, one item at a time,
// each once it has waited p.settle and only if it is still open then. Web
// pushes go out in their own goroutine, so a slow push service never delays
// the iOS devices.
func (p *pusher) run() {
	for q := range p.queue {
		it := q.it
		time.Sleep(time.Until(q.at.Add(p.settle)))
		if p.open != nil && !p.open(it.ID) {
			log.Printf("push: %s item %s settled within %s, no push", it.Kind, it.ID, p.settle)
			continue
		}
		if p.web.enabled() {
			go p.web.sendAll(it) // beside APNs, never before it (webpush.go)
		}
		if !p.enabled() {
			continue
		}
		payload := pushPayload(it)
		for _, d := range p.snapshot("") {
			if res := p.send(context.Background(), d, payload, it.ID); !res.OK {
				log.Printf("push: %s item to %q (…%s) failed: %d %s", it.Kind, d.Device, res.TokenSuffix, res.Status, res.Reason)
			}
		}
		p.track(it.ID)
	}
}

// track remembers a pushed item until it leaves the inbox; the oldest goes
// when more than pushTrackMax are out.
func (p *pusher) track(id string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.pushed == nil {
		p.pushed = map[string]time.Time{}
	}
	p.pushed[id] = time.Now()
	for len(p.pushed) > pushTrackMax {
		oldest, at := "", time.Time{}
		for k, t := range p.pushed {
			if oldest == "" || t.Before(at) {
				oldest, at = k, t
			}
		}
		delete(p.pushed, oldest)
	}
}

// withdrawPayload is the silent push for items whose notification is out of
// date: the app removes the notifications of these items.
func withdrawPayload(ids []string) map[string]any {
	return map[string]any{"aps": map[string]any{"content-available": 1}, "withdraw": ids}
}

// withdrawSettled sends one silent push for the pushed items that left the
// inbox since the last check (answered here, elsewhere or by nobody).
func (p *pusher) withdrawSettled() {
	if p.open == nil {
		return
	}
	p.mu.Lock()
	var gone []string
	for id := range p.pushed {
		if !p.open(id) {
			gone = append(gone, id)
			delete(p.pushed, id)
		}
	}
	p.mu.Unlock()
	if len(gone) == 0 {
		return
	}
	sort.Strings(gone)
	payload := withdrawPayload(gone)
	for _, d := range p.snapshot("") {
		if res := p.post(context.Background(), d, payload, "", true); !res.OK {
			log.Printf("push: withdrawal to %q (…%s) failed: %d %s", d.Device, res.TokenSuffix, res.Status, res.Reason)
		}
	}
}

// runWithdraw checks the pushed items every interval.
func (p *pusher) runWithdraw(interval time.Duration) {
	for range time.Tick(interval) {
		p.withdrawSettled()
	}
}

// snapshot copies the devices (one token, or all for "").
func (p *pusher) snapshot(token string) []pushDevice {
	p.mu.Lock()
	defer p.mu.Unlock()
	var out []pushDevice
	for _, d := range p.devices {
		if token == "" || d.Token == token {
			out = append(out, *d)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Registered.Before(out[j].Registered) })
	return out
}

// ---- devices file --------------------------------------------------------------

func (p *pusher) load() error {
	raw, err := os.ReadFile(p.path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("cannot read the push devices: %v", err)
	}
	var list []*pushDevice
	if err := json.Unmarshal(raw, &list); err != nil {
		return fmt.Errorf("%s is damaged, starting without devices: %v", p.path, err)
	}
	for _, d := range list {
		if validPushToken(d.Token) {
			p.devices[d.Token] = d
		}
	}
	return nil
}

// save writes the devices file atomically (temp file and rename).
func (p *pusher) save() {
	if p.path == "" {
		return
	}
	list := p.snapshot("")
	if list == nil {
		list = []pushDevice{}
	}
	raw, _ := json.MarshalIndent(list, "", "  ")
	tmp := p.path + ".tmp"
	if err := os.WriteFile(tmp, raw, 0o600); err != nil {
		log.Printf("push: cannot save the devices: %v", err)
		return
	}
	if err := os.Rename(tmp, p.path); err != nil {
		log.Printf("push: cannot save the devices: %v", err)
	}
}

// ---- HTTP API ------------------------------------------------------------------

var pushTopicRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9.-]{0,154}$`)

// validPushToken: hex, 32 to 200 bytes.
func validPushToken(t string) bool {
	if len(t) < 64 || len(t) > 400 || len(t)%2 != 0 {
		return false
	}
	_, err := hex.DecodeString(t)
	return err == nil
}

func normToken(t string) string { return strings.ToLower(strings.TrimSpace(t)) }

func (b *Broker) handlePushRegister(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Token       string `json:"token"`
		Environment string `json:"environment"`
		Device      string `json:"device"`
		Topic       string `json:"topic"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8192)).Decode(&req); err != nil {
		fail(w, http.StatusBadRequest, "expected JSON with token, environment, device and topic")
		return
	}
	tok := normToken(req.Token)
	if !validPushToken(tok) {
		fail(w, http.StatusBadRequest, "token must be the device token in hex, 32 to 200 bytes")
		return
	}
	if req.Environment != "development" && req.Environment != "production" {
		fail(w, http.StatusBadRequest, `environment must be "development" or "production"`)
		return
	}
	topic := strings.TrimSpace(req.Topic)
	if topic != "" && !pushTopicRe.MatchString(topic) {
		fail(w, http.StatusBadRequest, "topic must be the app's bundle ID")
		return
	}
	name := trimRunes(oneLine(req.Device), 100)
	p := b.push
	p.mu.Lock()
	d := p.devices[tok]
	if d == nil {
		d = &pushDevice{Token: tok}
		p.devices[tok] = d
	}
	d.Environment, d.Device, d.Topic, d.Registered, d.LastError = req.Environment, name, topic, time.Now().UTC(), ""
	p.mu.Unlock()
	p.save()
	log.Printf("push: device %q (…%s, %s) registered", name, tokenSuffix(tok), req.Environment)
	w.WriteHeader(http.StatusNoContent)
}

func (b *Broker) handlePushUnregister(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Token string `json:"token"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8192)).Decode(&req); err != nil {
		fail(w, http.StatusBadRequest, "expected JSON with the token")
		return
	}
	tok := normToken(req.Token)
	p := b.push
	p.mu.Lock()
	_, ok := p.devices[tok]
	delete(p.devices, tok)
	p.mu.Unlock()
	if ok {
		p.save()
		log.Printf("push: device …%s unregistered", tokenSuffix(tok))
	}
	w.WriteHeader(http.StatusNoContent)
}

func (b *Broker) handlePushStatus(w http.ResponseWriter, r *http.Request) {
	type device struct {
		Device      string    `json:"device"`
		Environment string    `json:"environment"`
		Registered  time.Time `json:"registered"`
		LastError   string    `json:"lastError"`
		TokenSuffix string    `json:"tokenSuffix"`
	}
	devices := []device{}
	for _, d := range b.push.snapshot("") {
		devices = append(devices, device{Device: d.Device, Environment: d.Environment,
			Registered: d.Registered.UTC().Truncate(time.Second), LastError: d.LastError, TokenSuffix: tokenSuffix(d.Token)})
	}
	out := map[string]any{"enabled": b.push.enabled(), "devices": devices}
	if b.push.problem != "" {
		out["error"] = b.push.problem
	}
	writeJSON(w, http.StatusOK, out)
}

// handlePushTest sends a test notification now, to one device or all, and
// returns APNs' answer for each.
func (b *Broker) handlePushTest(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Token string `json:"token"`
	}
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 8192))
	if err != nil || (len(bytes.TrimSpace(raw)) > 0 && json.Unmarshal(raw, &req) != nil) {
		fail(w, http.StatusBadRequest, "expected JSON with an optional token")
		return
	}
	p := b.push
	if !p.enabled() {
		msg := "push notifications are off: set BROKER_APNS_KEY_FILE, BROKER_APNS_KEY_ID and BROKER_APNS_TEAM_ID"
		if p.problem != "" {
			msg = "push notifications are off: " + p.problem
		}
		fail(w, http.StatusConflict, msg)
		return
	}
	tok := normToken(req.Token)
	devices := p.snapshot(tok)
	if tok != "" && len(devices) == 0 {
		fail(w, http.StatusNotFound, "this device is not registered")
		return
	}
	payload := map[string]any{
		"aps": map[string]any{
			"alert":     map[string]string{"title": "marathon · Test", "body": "Push notifications from the session-broker work."},
			"sound":     "default",
			"thread-id": "marathon",
			"category":  "MARATHON_TEST",
		},
		"kind": "test",
	}
	results := []pushResult{}
	for _, d := range devices {
		results = append(results, p.send(r.Context(), d, payload, "marathon-test"))
	}
	writeJSON(w, http.StatusOK, map[string]any{"results": results})
}
