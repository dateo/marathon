package main

import (
	"net/http"
)

// Admins may change the stack's .env from the web UI (envadmin.go), the
// sign-in settings (oidcadmin.go) and see the phone sign-in code with the inbox
// token (phone.go). An admin is whoever holds BROKER_TOKEN: stackctl and the
// host worker as Bearer, a browser signed in with the token. With OIDC, a user
// in BROKER_OIDC_ADMIN_EMAILS (verified), _GROUPS or _ROLES; that is decided
// at sign-in and kept in the signed session (web.go). App sessions from an
// OIDC sign-in are never admin.

// isAdmin reports whether the request comes from an admin.
func (b *Broker) isAdmin(r *http.Request) bool {
	if bearer(r, b.cfg.UIToken) {
		return true
	}
	_, admin, ok := b.sessionPrincipal(r)
	return ok && admin
}

// adminUI is authUI for admins only.
func (b *Broker) adminUI(h http.HandlerFunc) http.HandlerFunc {
	return b.authUI(func(w http.ResponseWriter, r *http.Request) {
		if !b.isAdmin(r) {
			fail(w, http.StatusForbidden, adminRequired)
			return
		}
		h(w, r)
	})
}

const adminRequired = "this needs an admin: sign in with the inbox token, or be in BROKER_OIDC_ADMIN_EMAILS, " +
	"BROKER_OIDC_ADMIN_GROUPS or BROKER_OIDC_ADMIN_ROLES"

// handleMe tells the web UI who is signed in and what they may do.
func (b *Broker) handleMe(w http.ResponseWriter, r *http.Request) {
	who, _, _ := b.sessionPrincipal(r)
	writeJSON(w, http.StatusOK, map[string]any{"user": who, "admin": b.isAdmin(r)})
}
