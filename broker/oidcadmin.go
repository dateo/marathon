package main

import (
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"
)

// The OIDC sign-in settings in the web UI (Settings page). The broker cannot
// write .env: like the MCP list, a change goes to the host worker (operation
// oidc_save), which writes the BROKER_OIDC_* keys and recreates the broker so
// they apply. The client secret is write-only: the page learns only whether
// one is set, and the job hands it to the worker once (containers.go).

// oidcEnvKeys are the only keys oidc_save may write (checked by the worker too).
var oidcEnvKeys = []string{"BROKER_OIDC_ISSUER", "BROKER_OIDC_CLIENT_ID", "BROKER_OIDC_CLIENT_SECRET",
	"BROKER_OIDC_REDIRECT_URL", "BROKER_OIDC_ALLOW_EMAILS", "BROKER_OIDC_ALLOW_GROUPS", "BROKER_OIDC_ALLOW_ROLES",
	"BROKER_OIDC_ADMIN_EMAILS", "BROKER_OIDC_ADMIN_GROUPS", "BROKER_OIDC_ADMIN_ROLES",
	"BROKER_OIDC_ONLY", "BROKER_OIDC_SESSION_HOURS"}

type oidcSettings struct {
	Issuer       string `json:"issuer"`
	ClientID     string `json:"clientId"`
	ClientSecret string `json:"clientSecret,omitempty"` // only in requests: empty keeps the current one
	HasSecret    bool   `json:"hasSecret"`
	RedirectURL  string `json:"redirectUrl"`
	AllowEmails  string `json:"allowEmails"`
	AllowGroups  string `json:"allowGroups"`
	AllowRoles   string `json:"allowRoles"`
	AdminEmails  string `json:"adminEmails"`
	AdminGroups  string `json:"adminGroups"`
	AdminRoles   string `json:"adminRoles"`
	Only         bool   `json:"only"`
	SessionHours int    `json:"sessionHours"`
	Disable      bool   `json:"disable,omitempty"` // request: switch OIDC off
}

// handleOIDCSettings returns the settings the broker runs with, never the secret.
func (b *Broker) handleOIDCSettings(w http.ResponseWriter, r *http.Request) {
	hours, _ := strconv.Atoi(env("BROKER_OIDC_SESSION_HOURS", "12"))
	scheme := "http"
	if r.TLS != nil {
		scheme = "https"
	}
	connected, supported := b.hostWorkerState()
	writeJSON(w, http.StatusOK, map[string]any{
		"settings": oidcSettings{
			Issuer:       normalizeIssuer(os.Getenv("BROKER_OIDC_ISSUER")),
			ClientID:     os.Getenv("BROKER_OIDC_CLIENT_ID"),
			HasSecret:    os.Getenv("BROKER_OIDC_CLIENT_SECRET") != "",
			RedirectURL:  os.Getenv("BROKER_OIDC_REDIRECT_URL"),
			AllowEmails:  strings.Join(splitList(os.Getenv("BROKER_OIDC_ALLOW_EMAILS")), ", "),
			AllowGroups:  strings.Join(splitList(os.Getenv("BROKER_OIDC_ALLOW_GROUPS")), ", "),
			AllowRoles:   strings.Join(splitList(os.Getenv("BROKER_OIDC_ALLOW_ROLES")), ", "),
			AdminEmails:  strings.Join(splitList(os.Getenv("BROKER_OIDC_ADMIN_EMAILS")), ", "),
			AdminGroups:  strings.Join(splitList(os.Getenv("BROKER_OIDC_ADMIN_GROUPS")), ", "),
			AdminRoles:   strings.Join(splitList(os.Getenv("BROKER_OIDC_ADMIN_ROLES")), ", "),
			Only:         os.Getenv("BROKER_OIDC_ONLY") == "true",
			SessionHours: hours,
		},
		"active":            b.oidc != nil,
		"suggestedRedirect": scheme + "://" + r.Host + "/api/oidc/callback",
		"hostWorker":        connected,
		"workerOutdated":    connected && !supported,
	})
}

// hostWorkerState: whether a worker is connected and runs oidc_save.
func (b *Broker) hostWorkerState() (connected, supported bool) {
	b.host.mu.Lock()
	defer b.host.mu.Unlock()
	b.host.expire()
	return b.host.workerConnected(), b.host.workerSupports("oidc_save")
}

var discoverClient = &http.Client{Timeout: 10 * time.Second}

// handleOIDCDiscover imports a provider: issuer, Well-Known URL or document.
// It only reads; nothing is saved.
func (b *Broker) handleOIDCDiscover(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Source string `json:"source"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&req); err != nil {
		fail(w, http.StatusBadRequest, "expected {source}")
		return
	}
	info, err := discoverProvider(r.Context(), discoverClient, req.Source)
	if err != nil {
		fail(w, http.StatusUnprocessableEntity, capitalizeFirst(err.Error())+".")
		return
	}
	writeJSON(w, http.StatusOK, info)
}

// envSafe refuses values .env cannot hold literally: line breaks would add
// lines, and Compose expands $ in unquoted and double-quoted values.
func envSafe(name, v string) error {
	if strings.ContainsAny(v, "\r\n\x00$") {
		return errors.New(name + " must not contain line breaks or $")
	}
	return nil
}

// oidcSaveValues checks a settings change and returns the .env keys to write.
// The provider must be reachable from the broker, so a save cannot switch to
// an issuer the broker cannot use.
func (b *Broker) oidcSaveValues(r *http.Request, s oidcSettings) (map[string]string, error) {
	if s.Disable {
		return map[string]string{"BROKER_OIDC_ISSUER": "", "BROKER_OIDC_ONLY": "false"}, nil
	}
	info, err := discoverProvider(r.Context(), discoverClient, s.Issuer)
	if err != nil {
		return nil, err
	}
	secret := strings.TrimSpace(s.ClientSecret)
	if secret == "" {
		secret = os.Getenv("BROKER_OIDC_CLIENT_SECRET")
	}
	if s.SessionHours == 0 {
		s.SessionHours = 12
	}
	if s.SessionHours < 1 || s.SessionHours > 720 {
		return nil, errors.New("the session lasts 1 to 720 hours")
	}
	cfg := &oidcConfig{Issuer: info.Issuer, ClientID: strings.TrimSpace(s.ClientID), ClientSecret: secret,
		RedirectURL: strings.TrimSpace(s.RedirectURL), Scopes: []string{"openid"},
		AllowEmails: splitList(s.AllowEmails), AllowGroups: splitList(s.AllowGroups), AllowRoles: splitList(s.AllowRoles)}
	if err := cfg.validate(); err != nil {
		if secret == "" && cfg.ClientID != "" {
			return nil, errors.New("enter the client secret")
		}
		return nil, errors.New(strings.ReplaceAll(err.Error(), "BROKER_OIDC_", ""))
	}
	set := map[string]string{
		"BROKER_OIDC_ISSUER":        cfg.Issuer,
		"BROKER_OIDC_CLIENT_ID":     cfg.ClientID,
		"BROKER_OIDC_REDIRECT_URL":  cfg.RedirectURL,
		"BROKER_OIDC_ALLOW_EMAILS":  strings.Join(splitList(s.AllowEmails), ", "),
		"BROKER_OIDC_ALLOW_GROUPS":  strings.Join(splitList(s.AllowGroups), ", "),
		"BROKER_OIDC_ALLOW_ROLES":   strings.Join(splitList(s.AllowRoles), ", "),
		"BROKER_OIDC_ADMIN_EMAILS":  strings.Join(splitList(s.AdminEmails), ", "),
		"BROKER_OIDC_ADMIN_GROUPS":  strings.Join(splitList(s.AdminGroups), ", "),
		"BROKER_OIDC_ADMIN_ROLES":   strings.Join(splitList(s.AdminRoles), ", "),
		"BROKER_OIDC_ONLY":          strconv.FormatBool(s.Only),
		"BROKER_OIDC_SESSION_HOURS": strconv.Itoa(s.SessionHours),
	}
	if strings.TrimSpace(s.ClientSecret) != "" {
		set["BROKER_OIDC_CLIENT_SECRET"] = secret
	}
	for k, v := range set {
		if err := envSafe(strings.TrimPrefix(k, "BROKER_OIDC_"), v); err != nil {
			return nil, err
		}
	}
	return set, nil
}

// handleOIDCSave hands the new settings to the host worker, which writes .env
// and recreates the broker.
func (b *Broker) handleOIDCSave(w http.ResponseWriter, r *http.Request) {
	var s oidcSettings
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&s); err != nil {
		fail(w, http.StatusBadRequest, "expected the sign-in settings")
		return
	}
	set, err := b.oidcSaveValues(r, s)
	if err != nil {
		fail(w, http.StatusUnprocessableEntity, capitalizeFirst(err.Error())+".")
		return
	}
	data, _ := json.Marshal(map[string]any{"set": set})
	b.host.mu.Lock()
	defer b.host.mu.Unlock()
	b.host.expire()
	if !b.host.workerConnected() {
		fail(w, http.StatusConflict, "No host worker is connected, so the settings cannot be saved. Start stackctl, or stackctl serve, on the host.")
		return
	}
	if !b.host.workerSupports("oidc_save") {
		fail(w, http.StatusConflict, outdatedWorker+".")
		return
	}
	j, err := b.host.queue(&hostJob{Action: "oidc_save", Title: hostOps["oidc_save"].title, Data: data})
	if err != nil {
		fail(w, http.StatusConflict, err.Error())
		return
	}
	who, _ := b.sessionUser(r)
	log.Printf("web UI: %s asked to save the OIDC sign-in settings (issuer %q)", firstNonEmptyStr(who, "a token session"), set["BROKER_OIDC_ISSUER"])
	writeJSON(w, http.StatusAccepted, j)
}
