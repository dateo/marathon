package main

import (
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"embed"
	"encoding/hex"
	"encoding/json"
	"io/fs"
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

func (b *Broker) validSession(r *http.Request) bool {
	if b.cfg.UIToken == "" {
		return false
	}
	c, err := r.Cookie(cookieName)
	if err != nil {
		return false
	}
	e, _, ok := strings.Cut(c.Value, ".")
	if !ok {
		return false
	}
	exp, err := strconv.ParseInt(e, 10, 64)
	if err != nil || time.Now().Unix() > exp {
		return false
	}
	want := b.sessionValue(time.Unix(exp, 0))
	return subtle.ConstantTimeCompare([]byte(c.Value), []byte(want)) == 1
}

// authUI accepts the Bearer token (stackctl) or a session cookie (browser).
// Cookie requests that change state must be JSON from this origin: a cross-site
// page can neither send that without a CORS preflight nor fake the Origin.
func (b *Broker) authUI(h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		if bearer(r, b.cfg.UIToken) {
			h(w, r)
			return
		}
		if !b.validSession(r) {
			fail(w, http.StatusUnauthorized, "sign in with the inbox token")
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
		HttpOnly: true, SameSite: http.SameSiteStrictMode, Secure: r.TLS != nil})
	w.WriteHeader(http.StatusNoContent)
}

func (b *Broker) handleLogout(w http.ResponseWriter, r *http.Request) {
	if !sameOrigin(r) {
		fail(w, http.StatusForbidden, "cross-site request refused")
		return
	}
	http.SetCookie(w, &http.Cookie{Name: cookieName, Value: "", Path: "/", MaxAge: -1,
		HttpOnly: true, SameSite: http.SameSiteStrictMode})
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
			w.Header().Set("Content-Security-Policy", strings.Replace(csp, "style-src 'self'", "style-src 'self' 'unsafe-inline'", 1))
		}
		h.ServeHTTP(w, r)
	})
}

const csp = "default-src 'self'; img-src 'self' data:; style-src 'self'; script-src 'self'; " +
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
// worker reported and the address this device connects from. Nothing else.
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
	writeJSON(w, http.StatusOK, map[string]string{"node": host, "address": r.Host, "client": client})
}
