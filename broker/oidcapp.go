package main

import (
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"log"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

// OIDC sign-in for the native iOS app, after RFC 8252 (OAuth 2.0 for Native
// Apps). The app cannot use the browser's session cookie, so:
//
//  1. The app makes a verifier, opens GET /api/oidc/login?app=<S256 challenge>
//     in an ASWebAuthenticationSession; the broker keeps the challenge in the
//     signed flow cookie and runs the usual flow with the provider.
//  2. The callback sets no cookie: it redirects to the app's URL scheme
//     (BROKER_OIDC_APP_REDIRECT, default com.dateo.marathon://oidc) with a
//     one-time code, or with ?error=<code> when the sign-in failed.
//  3. The app posts {code, verifier} to /api/oidc/app-session and gets the
//     same signed session value a browser gets as its cookie, which it sends
//     as Authorization: Bearer (authUI, web.go).
//
// The challenge binds the code to the app instance that started the sign-in:
// another app that registered the same URL scheme and caught the redirect
// cannot exchange the code without the verifier.

const (
	defaultAppRedirect = "com.dateo.marathon://oidc"
	appCodeTTL         = 2 * time.Minute
	appCodeMax         = 1000
)

// appRedirectFromEnv checks BROKER_OIDC_APP_REDIRECT: a URL with an app's own
// scheme (not http or https). Empty or invalid gives the default.
func appRedirectFromEnv(v string) string {
	v = strings.TrimSpace(v)
	if v == "" {
		return defaultAppRedirect
	}
	u, err := url.Parse(v)
	if err != nil || u.Scheme == "" || u.Scheme == "http" || u.Scheme == "https" || u.Fragment != "" ||
		(u.Host == "" && u.Opaque == "" && u.Path == "") {
		log.Printf("WARNING: BROKER_OIDC_APP_REDIRECT %q is not a URL with the app's own scheme (like %s); using %s",
			v, defaultAppRedirect, defaultAppRedirect)
		return defaultAppRedirect
	}
	return v
}

// appRedirectWith is the app redirect URL with one query parameter added.
func (c *oidcConfig) appRedirectWith(key, value string) string {
	base := c.AppRedirect
	if base == "" {
		base = defaultAppRedirect
	}
	u, err := url.Parse(base)
	if err != nil {
		u, _ = url.Parse(defaultAppRedirect)
	}
	q := u.Query()
	q.Set(key, value)
	u.RawQuery = q.Encode()
	return u.String()
}

// validAppChallenge: base64url without padding of a SHA-256 hash.
func validAppChallenge(s string) bool {
	if len(s) != 43 {
		return false
	}
	for _, c := range s {
		if !(c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '-' || c == '_') {
			return false
		}
	}
	return true
}

func s256(verifier string) string {
	sum := sha256.Sum256([]byte(verifier))
	return base64.RawURLEncoding.EncodeToString(sum[:])
}

// oidcFailed ends a failed sign-in: the browser goes back to the sign-in page,
// the app's browser sheet to the app's URL scheme. code is one of denied,
// state, provider, exchange, token, forbidden.
func (b *Broker) oidcFailed(w http.ResponseWriter, r *http.Request, app, code string, detail error) {
	if app == "" {
		signInFailed(w, r, code, detail)
		return
	}
	if detail != nil {
		log.Printf("OIDC sign-in from the app at %s refused (%s): %v", r.RemoteAddr, code, detail)
	}
	http.Redirect(w, r, b.oidc.cfg.appRedirectWith("error", code), http.StatusSeeOther)
}

// ---- one-time codes ---------------------------------------------------------------

type appCode struct {
	challenge, who string
	created        time.Time
}

// appCodeStore keeps the codes in memory only: a broker restart in the two
// minutes between callback and exchange means signing in again.
type appCodeStore struct {
	mu    sync.Mutex
	codes map[string]appCode
}

// add stores a new code for the user and returns it.
func (s *appCodeStore) add(challenge, who string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now()
	if s.codes == nil {
		s.codes = map[string]appCode{}
	}
	for k, c := range s.codes {
		if now.Sub(c.created) > appCodeTTL {
			delete(s.codes, k)
		}
	}
	for len(s.codes) >= appCodeMax { // full of fresh codes: the oldest goes
		oldest := ""
		for k, c := range s.codes {
			if oldest == "" || c.created.Before(s.codes[oldest].created) {
				oldest = k
			}
		}
		delete(s.codes, oldest)
	}
	code := randomString()
	s.codes[code] = appCode{challenge: challenge, who: who, created: now}
	return code
}

// take removes the code (every attempt uses it up) and returns its user when
// it is unexpired and the verifier matches its challenge.
func (s *appCodeStore) take(code, verifier string) (string, bool) {
	s.mu.Lock()
	c, ok := s.codes[code]
	delete(s.codes, code)
	s.mu.Unlock()
	if !ok || time.Since(c.created) > appCodeTTL {
		return "", false
	}
	if subtle.ConstantTimeCompare([]byte(s256(verifier)), []byte(c.challenge)) != 1 {
		return "", false
	}
	return c.who, true
}

// ---- handler ----------------------------------------------------------------------

// handleOIDCAppSession exchanges an app sign-in's one-time code and the app's
// verifier for a session value. Public (behind the access list): the code and
// the verifier are the credentials.
func (b *Broker) handleOIDCAppSession(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if b.oidc == nil || b.cfg.UIToken == "" {
		writeError(w, r, notFoundPage(r.URL.Path))
		return
	}
	var req struct {
		Code     string `json:"code"`
		Verifier string `json:"verifier"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&req); err != nil || req.Code == "" || req.Verifier == "" {
		fail(w, http.StatusBadRequest, "send the sign-in code and the verifier as JSON: {\"code\": …, \"verifier\": …}")
		return
	}
	who, ok := b.oidc.appCodes.take(req.Code, req.Verifier)
	if !ok {
		log.Printf("OIDC sign-in from the app at %s refused: unknown, used or expired code, or wrong verifier", r.RemoteAddr)
		fail(w, http.StatusBadRequest, "this sign-in code is unknown, used up, expired or does not belong to this verifier; sign in again")
		return
	}
	exp := time.Now().Add(b.oidc.cfg.SessionTTL)
	log.Printf("web UI: %s signed in through OIDC from the app at %s", who, r.RemoteAddr)
	writeJSON(w, http.StatusOK, map[string]string{"session": b.userSessionValue(exp, who, false), // the app needs no admin rights
		"expires": exp.UTC().Format(time.RFC3339), "user": who})
}
