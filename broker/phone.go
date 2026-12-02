package main

import (
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"strings"

	"rsc.io/qr"
)

// The phone sign-in codes in the web UI (Settings and Sign-in pages, admins
// only): the web UI's address as a QR code, for signing in with SSO on the
// phone, and the sign-in link stackctl shows (Inbox tab, w) as one. The
// link carries the inbox token in its fragment, which browsers do not send to
// the server; the page exchanges it for a session cookie, and the iOS app reads
// it when it scans the code.

type webAddress struct {
	Address  string `json:"address"`  // e.g. http://10.8.0.2:8791/
	Loopback bool   `json:"loopback"` // only the host itself reaches it
	Allow    string `json:"allow"`    // BROKER_ALLOW
}

// phoneAddress is the address the host worker computed (BROKER_BIND, or for all
// interfaces the first VPN or LAN address, as stackctl does), else the one
// this page was opened on.
func (b *Broker) phoneAddress(r *http.Request) webAddress {
	b.host.mu.Lock()
	raw := b.host.web
	b.host.mu.Unlock()
	var a webAddress
	if len(raw) > 0 && json.Unmarshal(raw, &a) == nil && strings.HasPrefix(a.Address, "http") {
		return a
	}
	scheme := "http"
	if r.TLS != nil || r.Header.Get("X-Forwarded-Proto") == "https" {
		scheme = "https"
	}
	host, _, err := net.SplitHostPort(r.Host)
	if err != nil {
		host = r.Host
	}
	ip := net.ParseIP(strings.Trim(host, "[]"))
	return webAddress{Address: scheme + "://" + r.Host + "/", Loopback: host == "localhost" || (ip != nil && ip.IsLoopback())}
}

func (b *Broker) handlePhone(w http.ResponseWriter, r *http.Request) {
	a := b.phoneAddress(r)
	// The address alone: the phone opens the web UI and signs in with SSO.
	addressQR, err := qrSVG(a.Address)
	if err != nil {
		fail(w, http.StatusInternalServerError, "could not draw the QR code: "+err.Error())
		return
	}
	out := map[string]any{"address": a.Address, "loopback": a.Loopback, "allow": a.Allow,
		"addressQr": addressQR, "sso": b.oidc != nil}
	if b.oidc != nil && b.oidc.cfg.Only {
		out["oidcOnly"] = true // the token no longer signs in a browser
		writeJSON(w, http.StatusOK, out)
		return
	}
	link := a.Address + "#token=" + b.cfg.UIToken
	if out["qr"], err = qrSVG(link); err != nil {
		fail(w, http.StatusInternalServerError, "could not draw the QR code: "+err.Error())
		return
	}
	out["link"] = link
	writeJSON(w, http.StatusOK, out)
}

// qrSVG draws text as a QR code (error correction M, as stackctl's) in SVG,
// dark modules on white with a four-module quiet zone, so it scans in dark
// mode too.
func qrSVG(text string) (string, error) {
	code, err := qr.Encode(text, qr.M)
	if err != nil {
		return "", err
	}
	const quiet = 4
	n := code.Size + 2*quiet
	var b strings.Builder
	fmt.Fprintf(&b, `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 %d %d" shape-rendering="crispEdges">`, n, n)
	fmt.Fprintf(&b, `<rect width="%d" height="%d" fill="#ffffff"/><path fill="#121823" d="`, n, n)
	for y := 0; y < code.Size; y++ {
		for x := 0; x < code.Size; x++ {
			if code.Black(x, y) {
				fmt.Fprintf(&b, "M%d %dh1v1h-1z", x+quiet, y+quiet)
			}
		}
	}
	b.WriteString(`"/></svg>`)
	return b.String(), nil
}
