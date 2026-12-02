package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"
)

// Importing an OpenID provider from its discovery document
// (/.well-known/openid-configuration) in the setup guide. The same checks as
// the broker's (broker/oidcdiscover.go; keep the two in step): issuer, its
// Well-Known URL or the document itself. Only the issuer is kept and written to
// .env; the broker reads the endpoints from the provider at start. Everything
// else in the document is discarded. Client ID and secret are not part of the
// document and are always entered by hand.

const wellKnownPath = "/.well-known/openid-configuration"

// normalizeIssuer turns an issuer or Well-Known URL into the issuer: no
// trailing slash, no /.well-known/openid-configuration.
func normalizeIssuer(s string) string {
	s = strings.TrimSpace(s)
	s = strings.TrimSuffix(s, "/")
	s = strings.TrimSuffix(s, wellKnownPath)
	return strings.TrimSuffix(s, "/")
}

// providerInfo is what the import shows before anything is saved.
type providerInfo struct {
	Issuer        string   `json:"issuer"`
	Authorization string   `json:"authorization_endpoint"`
	Token         string   `json:"token_endpoint"`
	JWKS          string   `json:"jwks_uri"`
	EndSession    string   `json:"end_session_endpoint,omitempty"`
	Warnings      []string `json:"warnings,omitempty"`
}

// discoveryDoc holds the fields of the document the checks look at.
type discoveryDoc struct {
	Issuer         string   `json:"issuer"`
	Authorization  string   `json:"authorization_endpoint"`
	Token          string   `json:"token_endpoint"`
	JWKS           string   `json:"jwks_uri"`
	EndSession     string   `json:"end_session_endpoint"`
	ResponseTypes  []string `json:"response_types_supported"`
	GrantTypes     []string `json:"grant_types_supported"`
	PKCEMethods    []string `json:"code_challenge_methods_supported"`
	IDTokenAlgs    []string `json:"id_token_signing_alg_values_supported"`
	TokenEndpAuths []string `json:"token_endpoint_auth_methods_supported"`
}

// signing algorithms the broker's verifier accepts (go-oidc).
var supportedAlgs = []string{"RS256", "RS384", "RS512", "ES256", "ES384", "ES512", "PS256", "PS384", "PS512", "EdDSA"}

func httpURL(s string) bool {
	u, err := url.Parse(s)
	return err == nil && (u.Scheme == "https" || u.Scheme == "http") && u.Host != ""
}

// checkDiscovery checks a discovery document. expectIssuer, when set, is the
// issuer the document was fetched for: OpenID Connect Discovery requires the
// document's issuer to be exactly that.
func checkDiscovery(raw []byte, expectIssuer string) (*providerInfo, error) {
	var d discoveryDoc
	if err := json.Unmarshal(raw, &d); err != nil {
		return nil, errors.New("this is not an OpenID configuration (no JSON object)")
	}
	switch {
	case d.Issuer == "":
		return nil, errors.New("the document has no issuer")
	case !httpURL(d.Issuer):
		return nil, fmt.Errorf("the issuer %q is not an http(s) URL", d.Issuer)
	case expectIssuer != "" && strings.TrimSuffix(d.Issuer, "/") != expectIssuer:
		return nil, fmt.Errorf("the provider calls itself %q, not %q. Use the address the provider calls itself (for Keycloak: set KC_HOSTNAME), so browser and broker see the same issuer", d.Issuer, expectIssuer)
	case !httpURL(d.Authorization) || !httpURL(d.Token) || !httpURL(d.JWKS):
		return nil, errors.New("the document lacks an authorization, token or jwks_uri endpoint")
	case len(d.ResponseTypes) > 0 && !slices.Contains(d.ResponseTypes, "code"):
		return nil, errors.New("the provider does not offer the authorization code flow (response type code)")
	case len(d.GrantTypes) > 0 && !slices.Contains(d.GrantTypes, "authorization_code"):
		return nil, errors.New("the provider does not offer the authorization_code grant")
	case len(d.PKCEMethods) > 0 && !slices.Contains(d.PKCEMethods, "S256"):
		return nil, errors.New("the provider does not support PKCE with S256")
	case len(d.IDTokenAlgs) > 0 && !slices.ContainsFunc(d.IDTokenAlgs, func(a string) bool { return slices.Contains(supportedAlgs, a) }):
		return nil, fmt.Errorf("the provider signs ID tokens only with %s, which the broker does not verify", strings.Join(d.IDTokenAlgs, ", "))
	}
	info := &providerInfo{Issuer: strings.TrimSuffix(d.Issuer, "/"), Authorization: d.Authorization, Token: d.Token,
		JWKS: d.JWKS, EndSession: d.EndSession}
	if len(d.PKCEMethods) == 0 {
		info.Warnings = append(info.Warnings, "The provider does not say whether it supports PKCE; the broker uses S256 anyway.")
	}
	if len(d.TokenEndpAuths) > 0 && !slices.Contains(d.TokenEndpAuths, "client_secret_basic") && !slices.Contains(d.TokenEndpAuths, "client_secret_post") {
		info.Warnings = append(info.Warnings, "The provider lists no client-secret authentication at its token endpoint.")
	}
	if d.EndSession == "" {
		info.Warnings = append(info.Warnings, "No end_session_endpoint: signing out ends only the web UI session, not the provider's.")
	}
	if strings.HasPrefix(d.Issuer, "http://") {
		info.Warnings = append(info.Warnings, "The issuer uses plain HTTP. Use HTTPS for anything but a local test.")
	}
	return info, nil
}

// discoverProvider imports from an issuer or Well-Known URL (fetched) or from
// a pasted document (source starting with "{").
func discoverProvider(ctx context.Context, client *http.Client, source string) (*providerInfo, error) {
	source = strings.TrimSpace(source)
	if source == "" {
		return nil, errors.New("enter the issuer, its Well-Known URL or the OpenID configuration document")
	}
	if strings.HasPrefix(source, "{") {
		return checkDiscovery([]byte(source), "")
	}
	issuer := normalizeIssuer(source)
	if !httpURL(issuer) {
		return nil, errors.New("not an http(s) URL")
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, issuer+wellKnownPath, nil)
	if err != nil {
		return nil, errors.New("not a valid URL")
	}
	req.Header.Set("Accept", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("the provider cannot be reached from this machine: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("%s answered %s", issuer+wellKnownPath, resp.Status)
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return nil, fmt.Errorf("reading the document: %v", err)
	}
	return checkDiscovery(raw, issuer)
}

// oidcEnvKeys are the only keys an OIDC import or the web UI's oidc_save may
// write to .env (the broker's list in broker/oidcadmin.go).
var oidcEnvKeys = []string{"BROKER_OIDC_ISSUER", "BROKER_OIDC_CLIENT_ID", "BROKER_OIDC_CLIENT_SECRET",
	"BROKER_OIDC_REDIRECT_URL", "BROKER_OIDC_ALLOW_EMAILS", "BROKER_OIDC_ALLOW_GROUPS", "BROKER_OIDC_ALLOW_ROLES",
	"BROKER_OIDC_ADMIN_EMAILS", "BROKER_OIDC_ADMIN_GROUPS", "BROKER_OIDC_ADMIN_ROLES",
	"BROKER_OIDC_ONLY", "BROKER_OIDC_SESSION_HOURS"}

// setOIDCEnv writes OIDC settings into env. It refuses other keys and values
// .env cannot hold literally (line breaks, $), so a web request cannot touch
// anything else in .env.
func setOIDCEnv(env *EnvFile, set map[string]string) error {
	for k, v := range set {
		if !slices.Contains(oidcEnvKeys, k) {
			return fmt.Errorf("%s is not an OIDC setting", k)
		}
		if strings.ContainsAny(v, "\r\n\x00$") {
			return fmt.Errorf("%s must not contain line breaks or $", k)
		}
	}
	keys := make([]string, 0, len(set))
	for k := range set {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	for _, k := range keys {
		env.Set(k, set[k])
	}
	return nil
}
