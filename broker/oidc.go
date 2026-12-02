package main

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"net/url"
	"os"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	"golang.org/x/oauth2"
)

// Sign-in to the web UI through an OpenID Connect provider (Keycloak, ...).
//
// Authorization Code flow with PKCE (S256), state and nonce. The ID token is
// verified (signature against the provider's JWKS, iss, aud, exp, nonce); the
// user must have a verified e-mail address in BROKER_OIDC_ALLOW_EMAILS, a group
// in BROKER_OIDC_ALLOW_GROUPS or a role in BROKER_OIDC_ALLOW_ROLES (client roles
// of this client, "realm:<role>" for realm roles, as Keycloak puts them into
// resource_access and realm_access). OIDC stays off without one of these lists,
// so "everyone in the realm" is never the accidental default. A successful
// callback gets the broker's own signed session cookie (web.go), naming the
// user; stackctl and the host worker keep using BROKER_TOKEN as Bearer.

const (
	oidcStateCookie = "stack_inbox_oidc"
	oidcStatePath   = "/api/oidc/"
	oidcStateTTL    = 10 * time.Minute
)

type oidcConfig struct {
	Issuer, ClientID, ClientSecret, RedirectURL string
	Scopes                                      []string
	AllowEmails, AllowGroups                    []string
	AllowRoles, AllowRealmRoles                 []string // client roles of ClientID; realm roles
	// Admins (BROKER_OIDC_ADMIN_*): who of those may sign in may also change the
	// stack's .env and see the phone sign-in code (admin.go).
	AdminEmails, AdminGroups    []string
	AdminRoles, AdminRealmRoles []string
	Only                        bool          // the browser cannot sign in with the token
	SessionTTL                  time.Duration // lifetime of an OIDC session cookie
	AppRedirect                 string        // where an app sign-in ends (oidcapp.go); "" = default
}

// principalLists reads <prefix>EMAILS, GROUPS and ROLES: e-mail addresses
// (lower case), groups (without a leading /), client roles and, written
// "realm:<role>", realm roles.
func principalLists(prefix string) (emails, groups, roles, realmRoles []string) {
	for _, e := range splitList(os.Getenv(prefix + "EMAILS")) {
		emails = append(emails, strings.ToLower(e))
	}
	for _, g := range splitList(os.Getenv(prefix + "GROUPS")) {
		groups = append(groups, strings.TrimPrefix(g, "/"))
	}
	for _, r := range splitList(os.Getenv(prefix + "ROLES")) {
		if realm, ok := strings.CutPrefix(r, "realm:"); ok {
			if realm != "" {
				realmRoles = append(realmRoles, realm)
			}
		} else {
			roles = append(roles, r)
		}
	}
	return
}

func splitList(s string) []string {
	return strings.FieldsFunc(s, func(r rune) bool { return r == ',' || r == ' ' || r == ';' || r == '\n' || r == '\t' })
}

// oidcConfigFromEnv reads BROKER_OIDC_*. It returns nil when OIDC is not
// configured or is misconfigured (with a log line saying why).
func oidcConfigFromEnv() *oidcConfig {
	c := &oidcConfig{
		Issuer:       normalizeIssuer(os.Getenv("BROKER_OIDC_ISSUER")), // a Well-Known URL works too
		ClientID:     strings.TrimSpace(os.Getenv("BROKER_OIDC_CLIENT_ID")),
		ClientSecret: strings.TrimSpace(os.Getenv("BROKER_OIDC_CLIENT_SECRET")),
		RedirectURL:  strings.TrimSpace(os.Getenv("BROKER_OIDC_REDIRECT_URL")),
		Scopes:       splitList(env("BROKER_OIDC_SCOPES", "openid email profile")),
		Only:         os.Getenv("BROKER_OIDC_ONLY") == "true",
	}
	c.AllowEmails, c.AllowGroups, c.AllowRoles, c.AllowRealmRoles = principalLists("BROKER_OIDC_ALLOW_")
	c.AdminEmails, c.AdminGroups, c.AdminRoles, c.AdminRealmRoles = principalLists("BROKER_OIDC_ADMIN_")
	hours, err := strconv.Atoi(env("BROKER_OIDC_SESSION_HOURS", "12"))
	if err != nil || hours < 1 || hours > 24*30 {
		hours = 12
	}
	c.SessionTTL = time.Duration(hours) * time.Hour
	c.AppRedirect = appRedirectFromEnv(os.Getenv("BROKER_OIDC_APP_REDIRECT"))
	if c.Issuer == "" {
		return nil
	}
	if err := c.validate(); err != nil {
		log.Printf("WARNING: OIDC sign-in is off: %v", err)
		return nil
	}
	return c
}

func (c *oidcConfig) validate() error {
	switch {
	case c.ClientID == "" || c.ClientSecret == "":
		return errors.New("BROKER_OIDC_CLIENT_ID and BROKER_OIDC_CLIENT_SECRET are required")
	case c.RedirectURL == "":
		return errors.New("BROKER_OIDC_REDIRECT_URL is required, e.g. https://inbox.example/api/oidc/callback")
	case len(c.AllowEmails) == 0 && len(c.AllowGroups) == 0 && len(c.AllowRoles) == 0 && len(c.AllowRealmRoles) == 0:
		return errors.New("set BROKER_OIDC_ALLOW_EMAILS, BROKER_OIDC_ALLOW_GROUPS or BROKER_OIDC_ALLOW_ROLES (who may sign in)")
	case !slices.Contains(c.Scopes, "openid"):
		return errors.New("BROKER_OIDC_SCOPES must contain openid")
	}
	u, err := url.Parse(c.RedirectURL)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" || u.Path != "/api/oidc/callback" {
		return errors.New("BROKER_OIDC_REDIRECT_URL must be http(s)://<host>/api/oidc/callback")
	}
	if iu, err := url.Parse(c.Issuer); err != nil || (iu.Scheme != "https" && iu.Scheme != "http") || iu.Host == "" {
		return errors.New("BROKER_OIDC_ISSUER must be an http(s) URL")
	}
	return nil
}

// fingerprint changes when the allow lists change, so that removing someone
// from them ends their existing sessions.
func (c *oidcConfig) fingerprint() string {
	parts := []string{c.Issuer, c.ClientID}
	for _, l := range [][]string{c.AllowEmails, c.AllowGroups, c.AllowRoles, c.AllowRealmRoles,
		c.AdminEmails, c.AdminGroups, c.AdminRoles, c.AdminRealmRoles} {
		l = slices.Clone(l)
		sort.Strings(l)
		parts = append(parts, strings.Join(l, ","))
	}
	h := sha256.Sum256([]byte(strings.Join(parts, "\x00")))
	return hex.EncodeToString(h[:8])
}

// secureCookies: cookies get the Secure flag over TLS, also when TLS ends at a
// reverse proxy in front of the broker (an https redirect URL says so).
func (c *oidcConfig) secureCookies(r *http.Request) bool {
	return r.TLS != nil || strings.HasPrefix(c.RedirectURL, "https://")
}

// oidcAuth discovers the provider lazily, so the broker starts even when the
// provider is not reachable yet, and retries on the next sign-in.
type oidcAuth struct {
	cfg    *oidcConfig
	client *http.Client

	appCodes appCodeStore // one-time codes of app sign-ins (oidcapp.go)

	mu       sync.Mutex
	provider *oidc.Provider
	endSess  string
	lastErr  time.Time
}

func newOIDCAuth(cfg *oidcConfig) *oidcAuth {
	if cfg == nil {
		return nil
	}
	return &oidcAuth{cfg: cfg, client: &http.Client{Timeout: 10 * time.Second}}
}

func (o *oidcAuth) ctx(parent context.Context) context.Context {
	return oidc.ClientContext(parent, o.client)
}

func (o *oidcAuth) discover(ctx context.Context) (*oidc.Provider, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.provider != nil {
		return o.provider, nil
	}
	if time.Since(o.lastErr) < 5*time.Second {
		return nil, errors.New("the sign-in provider was not reachable a moment ago")
	}
	p, err := oidc.NewProvider(o.ctx(ctx), o.cfg.Issuer)
	if err != nil {
		o.lastErr = time.Now()
		return nil, err
	}
	var extra struct {
		EndSession string `json:"end_session_endpoint"`
	}
	_ = p.Claims(&extra)
	o.provider, o.endSess = p, extra.EndSession
	return p, nil
}

func (o *oidcAuth) oauth2(p *oidc.Provider) *oauth2.Config {
	return &oauth2.Config{ClientID: o.cfg.ClientID, ClientSecret: o.cfg.ClientSecret,
		RedirectURL: o.cfg.RedirectURL, Endpoint: p.Endpoint(), Scopes: o.cfg.Scopes}
}

// oidcClaims are the ID token claims the broker looks at.
type oidcClaims struct {
	Subject       string   `json:"sub"`
	Email         string   `json:"email"`
	EmailVerified *bool    `json:"email_verified"`
	Username      string   `json:"preferred_username"`
	Groups        []string `json:"groups"`
	RealmAccess   struct {
		Roles []string `json:"roles"`
	} `json:"realm_access"`
	ResourceAccess map[string]struct {
		Roles []string `json:"roles"`
	} `json:"resource_access"`
}

// allowed says whether the user may use the web UI, and as whom (for the log
// and the session cookie).
func (c *oidcConfig) allowed(cl oidcClaims) (string, bool) {
	email := strings.ToLower(strings.TrimSpace(cl.Email))
	who := email
	if who == "" {
		who = cl.Username
	}
	if who == "" {
		who = cl.Subject
	}
	return who, c.matches(cl, c.AllowEmails, c.AllowGroups, c.AllowRoles, c.AllowRealmRoles)
}

// admin: the user is in BROKER_OIDC_ADMIN_EMAILS (verified), _GROUPS or _ROLES.
func (c *oidcConfig) admin(cl oidcClaims) bool {
	return c.matches(cl, c.AdminEmails, c.AdminGroups, c.AdminRoles, c.AdminRealmRoles)
}

func (c *oidcConfig) matches(cl oidcClaims, emails, groups, roles, realmRoles []string) bool {
	email := strings.ToLower(strings.TrimSpace(cl.Email))
	if email != "" && cl.EmailVerified != nil && *cl.EmailVerified && slices.Contains(emails, email) {
		return true
	}
	for _, g := range cl.Groups {
		if slices.Contains(groups, strings.TrimPrefix(g, "/")) {
			return true
		}
	}
	// Only roles of this client count: a role of the same name on another
	// client says nothing about this one.
	for _, r := range cl.ResourceAccess[c.ClientID].Roles {
		if slices.Contains(roles, r) {
			return true
		}
	}
	for _, r := range cl.RealmAccess.Roles {
		if slices.Contains(realmRoles, r) {
			return true
		}
	}
	return false
}

// ---- the state cookie of one sign-in --------------------------------------------

type oidcFlow struct {
	State    string `json:"s"`
	Nonce    string `json:"n"`
	Verifier string `json:"v"`
	Exp      int64  `json:"e"`
	App      string `json:"a,omitempty"` // PKCE challenge of the native app's sign-in (oidcapp.go); "" for the browser
}

func randomString() string {
	b := make([]byte, 32)
	_, _ = rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b)
}

func (b *Broker) macKey() []byte {
	h := sha256.Sum256([]byte("marathon-web-session\x00" + b.cfg.UIToken))
	return h[:]
}

func (b *Broker) sign(purpose, msg string) string {
	mac := hmac.New(sha256.New, b.macKey())
	mac.Write([]byte(purpose + ":" + msg))
	return hex.EncodeToString(mac.Sum(nil))
}

func (b *Broker) flowCookie(f oidcFlow) string {
	raw, _ := json.Marshal(f)
	v := base64.RawURLEncoding.EncodeToString(raw)
	return v + "." + b.sign("oidc-flow", v)
}

func (b *Broker) readFlow(r *http.Request) (oidcFlow, bool) {
	var f oidcFlow
	c, err := r.Cookie(oidcStateCookie)
	if err != nil {
		return f, false
	}
	v, mac, ok := strings.Cut(c.Value, ".")
	if !ok || subtle.ConstantTimeCompare([]byte(mac), []byte(b.sign("oidc-flow", v))) != 1 {
		return f, false
	}
	raw, err := base64.RawURLEncoding.DecodeString(v)
	if err != nil || json.Unmarshal(raw, &f) != nil || time.Now().Unix() > f.Exp {
		return f, false
	}
	return f, true
}

func (b *Broker) clearFlow(w http.ResponseWriter, r *http.Request) {
	http.SetCookie(w, &http.Cookie{Name: oidcStateCookie, Value: "", Path: oidcStatePath, MaxAge: -1,
		HttpOnly: true, SameSite: http.SameSiteLaxMode, Secure: b.oidc.cfg.secureCookies(r)})
}

// signInFailed sends the browser back to the sign-in page with a short reason
// code (Login.jsx turns it into a sentence); details go to the log only.
func signInFailed(w http.ResponseWriter, r *http.Request, code string, detail error) {
	if detail != nil {
		log.Printf("OIDC sign-in from %s refused (%s): %v", r.RemoteAddr, code, detail)
	}
	http.Redirect(w, r, "/?signin_error="+url.QueryEscape(code), http.StatusSeeOther)
}

// ---- handlers ---------------------------------------------------------------------

// handleOIDCLogin starts a sign-in: a top-level navigation from the sign-in page.
func (b *Broker) handleOIDCLogin(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if b.oidc == nil || b.cfg.UIToken == "" {
		writeError(w, r, notFoundPage(r.URL.Path))
		return
	}
	app := r.URL.Query().Get("app")
	if r.URL.Query().Has("app") && !validAppChallenge(app) {
		fail(w, http.StatusBadRequest, "app must be the base64url SHA-256 challenge of the app's verifier (43 characters)")
		return
	}
	p, err := b.oidc.discover(r.Context())
	if err != nil {
		b.oidcFailed(w, r, app, "provider", err)
		return
	}
	f := oidcFlow{State: randomString(), Nonce: randomString(), Verifier: oauth2.GenerateVerifier(),
		Exp: time.Now().Add(oidcStateTTL).Unix(), App: app}
	// Lax, not Strict: the callback is a navigation coming from the provider's site.
	http.SetCookie(w, &http.Cookie{Name: oidcStateCookie, Value: b.flowCookie(f), Path: oidcStatePath,
		MaxAge: int(oidcStateTTL.Seconds()), HttpOnly: true, SameSite: http.SameSiteLaxMode, Secure: b.oidc.cfg.secureCookies(r)})
	http.Redirect(w, r, b.oidc.oauth2(p).AuthCodeURL(f.State, oidc.Nonce(f.Nonce), oauth2.S256ChallengeOption(f.Verifier)),
		http.StatusFound)
}

func (b *Broker) handleOIDCCallback(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if b.oidc == nil || b.cfg.UIToken == "" {
		writeError(w, r, notFoundPage(r.URL.Path))
		return
	}
	f, ok := b.readFlow(r)
	b.clearFlow(w, r) // one attempt per flow
	if !ok {
		f = oidcFlow{} // not trusted, so not known to be an app's flow either
	}
	failed := func(code string, detail error) { b.oidcFailed(w, r, f.App, code, detail) }
	q := r.URL.Query()
	if e := q.Get("error"); e != "" {
		failed("denied", fmt.Errorf("provider answered %q: %.200s", e, q.Get("error_description")))
		return
	}
	if !ok || q.Get("state") == "" || subtle.ConstantTimeCompare([]byte(q.Get("state")), []byte(f.State)) != 1 {
		failed("state", errors.New("missing, expired or mismatching state"))
		return
	}
	p, err := b.oidc.discover(r.Context())
	if err != nil {
		failed("provider", err)
		return
	}
	ctx, cancel := context.WithTimeout(b.oidc.ctx(r.Context()), 15*time.Second)
	defer cancel()
	tok, err := b.oidc.oauth2(p).Exchange(ctx, q.Get("code"), oauth2.VerifierOption(f.Verifier))
	if err != nil {
		failed("exchange", err)
		return
	}
	rawID, _ := tok.Extra("id_token").(string)
	if rawID == "" {
		failed("token", errors.New("no id_token in the token response"))
		return
	}
	idt, err := p.Verifier(&oidc.Config{ClientID: b.oidc.cfg.ClientID}).Verify(ctx, rawID)
	if err != nil {
		failed("token", err)
		return
	}
	if subtle.ConstantTimeCompare([]byte(idt.Nonce), []byte(f.Nonce)) != 1 {
		failed("token", errors.New("nonce does not match"))
		return
	}
	var cl oidcClaims
	if err := idt.Claims(&cl); err != nil {
		failed("token", err)
		return
	}
	who, allowed := b.oidc.cfg.allowed(cl)
	if !allowed {
		failed("forbidden", fmt.Errorf("%q matches none of BROKER_OIDC_ALLOW_EMAILS (verified), BROKER_OIDC_ALLOW_GROUPS, BROKER_OIDC_ALLOW_ROLES", who))
		return
	}
	if f.App != "" {
		// The app's browser sheet gets no session cookie, only a one-time code
		// for the app to exchange at /api/oidc/app-session with its verifier.
		code := b.oidc.appCodes.add(f.App, who)
		log.Printf("app: %s passed OIDC sign-in from %s, waiting for the app to collect the session", who, r.RemoteAddr)
		http.Redirect(w, r, b.oidc.cfg.appRedirectWith("code", code), http.StatusSeeOther)
		return
	}
	exp := time.Now().Add(b.oidc.cfg.SessionTTL)
	admin := b.oidc.cfg.admin(cl)
	http.SetCookie(w, &http.Cookie{Name: cookieName, Value: b.userSessionValue(exp, who, admin), Path: "/", Expires: exp,
		HttpOnly: true, SameSite: http.SameSiteStrictMode, Secure: b.oidc.cfg.secureCookies(r)})
	log.Printf("web UI: %s signed in through OIDC from %s%s", who, r.RemoteAddr, map[bool]string{true: " (admin)"}[admin])
	http.Redirect(w, r, "/", http.StatusSeeOther)
}

// logoutURL is where the browser goes after the broker session ended, so the
// provider's session ends too (RP-initiated logout); "" when it has none.
func (o *oidcAuth) logoutURL() string {
	o.mu.Lock()
	end := o.endSess
	o.mu.Unlock()
	if end == "" {
		return ""
	}
	u, err := url.Parse(end)
	if err != nil {
		return ""
	}
	back, _ := url.Parse(o.cfg.RedirectURL)
	back.Path, back.RawQuery = "/", ""
	q := u.Query()
	q.Set("client_id", o.cfg.ClientID)
	q.Set("post_logout_redirect_uri", back.String())
	u.RawQuery = q.Encode()
	return u.String()
}
