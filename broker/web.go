package main

import (
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"embed"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"io/fs"
	"mime"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// The web inbox: static files embedded in the binary, signed session cookies.

//go:embed web
var webFiles embed.FS

// The web app manifest (webui/public/manifest.webmanifest): Go's table lacks
// its type, and browsers want this one.
func init() { _ = mime.AddExtensionType(".webmanifest", "application/manifest+json") }

const (
	cookieName = "stack_inbox"
	cookieTTL  = 30 * 24 * time.Hour
)

// sessionValue is "<expiry unix>.<hmac>"; it needs no server state, survives
// broker restarts and stops working when BROKER_UI_TOKEN changes.
func (b *Broker) sessionValue(exp time.Time) string {
	e := strconv.FormatInt(exp.Unix(), 10)
	mac := hmac.New(sha256.New, []byte(b.cfg.UIToken))
	mac.Write([]byte("stack-inbox-session:" + e))
	return e + "." + hex.EncodeToString(mac.Sum(nil))
}

// userSessionValue is "<expiry unix>.<base64 user>.<hmac>" for an OIDC
// sign-in (oidc.go), "<expiry unix>.<base64 user>.admin.<hmac>" for one of an
// admin (admin.go). Its MAC also covers the OIDC client, allow and admin
// lists, so changing them ends these sessions.
func (b *Broker) userSessionValue(exp time.Time, who string, admin bool) string {
	v := strconv.FormatInt(exp.Unix(), 10) + "." + base64.RawURLEncoding.EncodeToString([]byte(who))
	if admin {
		v += ".admin"
	}
	return v + "." + b.sign("oidc-session", v+"."+b.oidc.cfg.fingerprint())
}

// sessionUser checks the session cookie, or else a session value sent as
// Bearer (the iOS app, oidcapp.go). who is the OIDC user, "" for a token
// session.
func (b *Broker) sessionUser(r *http.Request) (who string, ok bool) {
	who, _, ok = b.sessionPrincipal(r)
	return who, ok
}

// sessionPrincipal is sessionUser with the admin flag: a token session is an
// admin's, an OIDC session one if it was marked at sign-in.
func (b *Broker) sessionPrincipal(r *http.Request) (who string, admin, ok bool) {
	// An app on an agent port can set a second, junk cookie of this name for a
	// path: the first valid one wins.
	for _, c := range r.Cookies() {
		if c.Name != cookieName {
			continue
		}
		if who, admin, ok := b.checkSessionAdmin(c.Value); ok {
			return who, admin, true
		}
	}
	v, found := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	if !found || v == "" {
		return "", false, false
	}
	return b.checkSessionAdmin(v)
}

// sessionBearer checks "Authorization: Bearer <session value>". BROKER_TOKEN
// itself is not a session value and is checked by bearer().
func (b *Broker) sessionBearer(r *http.Request) (who string, ok bool) {
	v, found := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	if !found || v == "" {
		return "", false
	}
	return b.checkSession(v)
}

// checkSession checks a session value's signature and expiry. A token session
// does not count when BROKER_OIDC_ONLY is set, an OIDC session not when OIDC
// is off.
func (b *Broker) checkSession(value string) (who string, ok bool) {
	who, _, ok = b.checkSessionAdmin(value)
	return who, ok
}

func (b *Broker) checkSessionAdmin(value string) (who string, admin, ok bool) {
	if b.cfg.UIToken == "" {
		return "", false, false
	}
	parts := strings.Split(value, ".")
	if len(parts) < 2 || len(parts) > 4 {
		return "", false, false
	}
	exp, err := strconv.ParseInt(parts[0], 10, 64)
	if err != nil || time.Now().Unix() > exp {
		return "", false, false
	}
	if len(parts) == 2 {
		if b.oidc != nil && b.oidc.cfg.Only {
			return "", false, false
		}
		want := b.sessionValue(time.Unix(exp, 0))
		ok := subtle.ConstantTimeCompare([]byte(value), []byte(want)) == 1
		return "", ok, ok // the token's holder is an admin
	}
	if b.oidc == nil || (len(parts) == 4 && parts[2] != "admin") {
		return "", false, false
	}
	v := strings.Join(parts[:len(parts)-1], ".")
	if subtle.ConstantTimeCompare([]byte(parts[len(parts)-1]), []byte(b.sign("oidc-session", v+"."+b.oidc.cfg.fingerprint()))) != 1 {
		return "", false, false
	}
	raw, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return "", false, false
	}
	return string(raw), len(parts) == 4, true
}

func (b *Broker) validSession(r *http.Request) bool {
	_, ok := b.sessionUser(r)
	return ok
}

// authUI accepts the Bearer token (stackctl), a session value as Bearer (the
// iOS app) or a session cookie (browser). Cookie requests that change state
// must be JSON from this origin: a cross-site page can neither send that
// without a CORS preflight nor fake the Origin. A Bearer needs no such check:
// browsers never add an Authorization header by themselves.
func (b *Broker) authUI(h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		if bearer(r, b.cfg.UIToken) {
			h(w, r)
			return
		}
		if _, ok := b.sessionBearer(r); ok {
			h(w, r)
			return
		}
		if !b.validSession(r) {
			fail(w, http.StatusUnauthorized, "sign in with the inbox token")
			return
		}
		// The cookie is sent from an agent port too (same site, other origin).
		if crossOrigin(r) {
			fail(w, http.StatusForbidden, "cross-origin request refused")
			return
		}
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			if !strings.HasPrefix(r.Header.Get("Content-Type"), "application/json") || !sameOrigin(r) {
				fail(w, http.StatusForbidden, "cross-site request refused")
				return
			}
		}
		h(w, r)
	}
}

// crossOrigin: the browser says the request comes from another origin, also
// another port of this host. Requests with neither header (curl, apps) pass.
func crossOrigin(r *http.Request) bool {
	if o := r.Header.Get("Origin"); o != "" {
		u, err := url.Parse(o)
		return err != nil || u.Host != r.Host
	}
	site := r.Header.Get("Sec-Fetch-Site")
	return site == "same-site" || site == "cross-site"
}

func sameOrigin(r *http.Request) bool {
	o := r.Header.Get("Origin")
	if o == "" {
		return r.Header.Get("Sec-Fetch-Site") == "" || r.Header.Get("Sec-Fetch-Site") == "same-origin"
	}
	u, err := url.Parse(o)
	return err == nil && u.Host == r.Host
}

func (b *Broker) handleLogin(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if !sameOrigin(r) || !strings.HasPrefix(r.Header.Get("Content-Type"), "application/json") {
		fail(w, http.StatusForbidden, "cross-site request refused")
		return
	}
	if b.oidc != nil && b.oidc.cfg.Only {
		fail(w, http.StatusForbidden, "token sign-in is off here; sign in with SSO")
		return
	}
	var req struct {
		Token string `json:"token"`
	}
	_ = json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&req)
	if b.cfg.UIToken == "" || subtle.ConstantTimeCompare([]byte(strings.TrimSpace(req.Token)), []byte(b.cfg.UIToken)) != 1 {
		time.Sleep(700 * time.Millisecond) // slows guessing; the token is 256 bits anyway
		fail(w, http.StatusUnauthorized, "that token does not match")
		return
	}
	exp := time.Now().Add(cookieTTL)
	http.SetCookie(w, &http.Cookie{Name: cookieName, Value: b.sessionValue(exp), Path: "/", Expires: exp,
		HttpOnly: true, SameSite: http.SameSiteStrictMode, Secure: b.secureCookies(r)})
	w.WriteHeader(http.StatusNoContent)
}

// secureCookies: the session cookie gets the Secure flag over TLS, also when
// TLS ends at a reverse proxy in front of the broker (an https
// BROKER_PUBLIC_URL or OIDC redirect URL says so).
func (b *Broker) secureCookies(r *http.Request) bool {
	if b.oidc != nil && b.oidc.cfg.secureCookies(r) {
		return true
	}
	return r.TLS != nil || strings.HasPrefix(strings.TrimSpace(env("BROKER_PUBLIC_URL", "")), "https://")
}

func (b *Broker) handleLogout(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if !sameOrigin(r) {
		fail(w, http.StatusForbidden, "cross-site request refused")
		return
	}
	who, ok := b.sessionUser(r)
	http.SetCookie(w, &http.Cookie{Name: cookieName, Value: "", Path: "/", MaxAge: -1,
		HttpOnly: true, SameSite: http.SameSiteStrictMode})
	// An OIDC session also ends at the provider: the page navigates there.
	if ok && who != "" && b.oidc != nil {
		if u := b.oidc.logoutURL(); u != "" {
			writeJSON(w, http.StatusOK, map[string]string{"redirect": u})
			return
		}
	}
	w.WriteHeader(http.StatusNoContent)
}

func (b *Broker) handleSession(w http.ResponseWriter, r *http.Request) {
	w.WriteHeader(http.StatusNoContent) // only reached through authUI
}

// securityHeaders applies to every response of the UI listener.
func securityHeaders(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		setSecurityHeaders(w)
		if r.URL.Path == "/terminal.html" {
			// xterm.js draws with <style> elements and has no nonce option: this page
			// alone allows inline styles. Scripts stay 'self' (no inline script).
			// The web UI frames it (#/terminal/…), so its own origin may.
			policy := strings.Replace(csp, "style-src "+styleSrc, "style-src 'self' 'unsafe-inline'", 1)
			w.Header().Set("Content-Security-Policy", strings.Replace(policy, "frame-ancestors 'none'", "frame-ancestors 'self'", 1))
			w.Header().Set("X-Frame-Options", "SAMEORIGIN")
		}
		h.ServeHTTP(w, r)
	})
}

// styleSrc allows the app's own stylesheets and, by hash only, the inline
// styles BoopFace (the Agents page's faces) puts in its shadow DOM: its shell,
// an empty block and its eye mask attribute ('unsafe-hashes' lets a hash match
// a style attribute). The face's colour is an SVG fill, which the CSP allows.
// Any other inline style stays blocked. webui's agentface.csp.test.jsx
// recomputes these from the installed boopface.
var styleSrc = strings.Join([]string{
	"'self'", "'unsafe-hashes'",
	"'sha256-8Ju48lfMIhB/Zk8KmcqvGSuoBEUPiD6uQ6s1By62jOo='", // the face's shell
	"'sha256-47DEQpj8HBSa+/TImW+5JCeuQeRkm5NMpJWZG3hSuFU='", // an empty block
	"'sha256-SgZQWsfLqFIbXUavZS4pxgi9Pr0JFuIh5pAp0LdrHPU='", // style="mask-type:luminance"
}, " ")

// img-src blob: shows the pictures you add to a chat message before they are sent.
var csp = "default-src 'self'; img-src 'self' data: blob:; style-src " + styleSrc + "; script-src 'self'; " +
	"font-src 'self'; connect-src 'self'; base-uri 'none'; form-action 'self'; frame-ancestors 'none'"

func setSecurityHeaders(w http.ResponseWriter) {
	hd := w.Header()
	hd.Set("Content-Security-Policy", csp)
	hd.Set("X-Content-Type-Options", "nosniff")
	hd.Set("Referrer-Policy", "no-referrer")
	hd.Set("X-Frame-Options", "DENY")
}

func staticHandler() http.Handler {
	sub, err := fs.Sub(webFiles, "web")
	if err != nil {
		panic(err)
	}
	files := http.FileServerFS(sub)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Unknown paths get the dateo error page instead of Go's plain "404 page not found".
		if p := strings.TrimPrefix(r.URL.Path, "/"); p != "" {
			if _, err := fs.Stat(sub, strings.TrimSuffix(p, "/")); err != nil {
				writeError(w, r, notFoundPage(r.URL.Path))
				return
			}
		}
		switch {
		case strings.HasPrefix(r.URL.Path, "/assets/"): // content-hashed by the build
			w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
		case strings.HasPrefix(r.URL.Path, "/vendor/dateo/fonts/"):
			w.Header().Set("Cache-Control", "public, max-age=604800")
		default:
			w.Header().Set("Cache-Control", "no-cache")
		}
		files.ServeHTTP(w, r)
	})
}

// handleNode tells the sign-in page which stack it is about to sign in to, before
// sign-in (dateo LoginPage: "am I on the right machine?"): the host name the host
// worker reported, the address this device connects from and which sign-in
// methods there are (ssoApp: the iOS app's sign-in, oidcapp.go). Nothing else.
func (b *Broker) handleNode(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	host := ""
	b.host.mu.Lock()
	if len(b.host.report) > 0 {
		var rep struct {
			Host string `json:"host"`
		}
		_ = json.Unmarshal(b.host.report, &rep)
		host = rep.Host
	}
	b.host.mu.Unlock()
	client, _, _ := net.SplitHostPort(r.RemoteAddr)
	writeJSON(w, http.StatusOK, map[string]any{"node": host, "address": r.Host, "client": client,
		"sso": b.oidc != nil, "ssoApp": b.oidc != nil, "tokenSignIn": b.oidc == nil || !b.oidc.cfg.Only})
}
