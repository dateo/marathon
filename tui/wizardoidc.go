package main

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/charmbracelet/huh"
)

// The setup guide's "Web inbox sign-in (OIDC)" step: import the provider from
// its issuer, Well-Known URL or a saved openid-configuration file, then enter
// what the document cannot carry (client ID, secret) and who may sign in. Only
// the issuer is taken from the document (oidcimport.go); everything else in it
// is discarded. The values go to .env with the rest of the guide.

type oidcValues struct {
	Source                               string // what was entered; empty: OIDC off
	ClientID, Secret                     string
	HasSecret                            bool // .env already has a secret: empty keeps it
	RedirectURL                          string
	AllowRoles, AllowGroups, AllowEmails string
	Only                                 bool
	info                                 *providerInfo // the last successful import
	imported                             string        // ... and the source it came from
}

var oidcHTTP = &http.Client{Timeout: 10 * time.Second}

// importOIDC reads the provider: a file holding the document, or a URL.
func importOIDC(source string) (*providerInfo, error) {
	source = strings.TrimSpace(source)
	if st, err := os.Stat(expandPath("", source)); err == nil && !st.IsDir() {
		raw, err := os.ReadFile(expandPath("", source))
		if err != nil {
			return nil, err
		}
		if len(raw) > 1<<20 {
			return nil, errors.New("the file is larger than an OpenID configuration")
		}
		return checkDiscovery(raw, "")
	}
	return discoverProvider(context.Background(), oidcHTTP, source)
}

func (o *oidcValues) on() bool { return strings.TrimSpace(o.Source) != "" }

// suggestedRedirect is the callback under the address the web inbox is published on.
func suggestedRedirect(v *wizardValues) string {
	host := v.BrokerBind
	if host == "" || host == "0.0.0.0" {
		host = "127.0.0.1"
	}
	return "http://" + net.JoinHostPort(host, firstNonEmpty(strings.TrimSpace(v.BrokerPort), "8791")) + "/api/oidc/callback"
}

func oidcProviderGroup(root string, v *wizardValues) *huh.Group {
	o := &v.OIDC
	return huh.NewGroup(
		huh.NewInput().Title("OIDC provider (optional)").
			Description("Sign in to the web inbox through Keycloak or another OpenID provider instead of sharing the token.\n"+
				"Enter the issuer, its Well-Known URL (Keycloak: Realm settings › Endpoints › OpenID Endpoint Configuration)\n"+
				"or a saved openid-configuration file. Empty: no OIDC sign-in.").
			Placeholder("https://keycloak.example/realms/marathon/.well-known/openid-configuration").
			Value(&o.Source).Validate(func(s string) error {
			s = strings.TrimSpace(s)
			if s == "" {
				o.info, o.imported = nil, ""
				return nil
			}
			if o.info != nil && o.imported == s {
				return nil
			}
			info, err := importOIDC(s)
			if err != nil {
				o.info, o.imported = nil, ""
				return err
			}
			o.info, o.imported = info, s
			return nil
		}),
		huh.NewNote().Title("Imported").DescriptionFunc(func() string { return o.summary() }, o),
	).Title("Web inbox sign-in (OIDC)")
}

func (o *oidcValues) summary() string {
	if !o.on() {
		return dimStyle.Render("No provider: the web inbox keeps the token sign-in only.")
	}
	if o.info == nil {
		return dimStyle.Render("Press enter to import the provider.")
	}
	i := o.info
	var b strings.Builder
	fmt.Fprintf(&b, "%s issuer   %s\n", mark(true), i.Issuer)
	fmt.Fprintf(&b, "%s login    %s\n%s token    %s\n%s keys     %s\n", mark(true), i.Authorization, mark(true), i.Token, mark(true), i.JWKS)
	if i.EndSession != "" {
		fmt.Fprintf(&b, "%s logout   %s\n", mark(true), i.EndSession)
	}
	for _, w := range i.Warnings {
		b.WriteString(warnStyle.Render("! "+w) + "\n")
	}
	b.WriteString(dimStyle.Render("Only the issuer goes to .env; the broker reads the endpoints itself at start.\nClient ID and secret are not in this document: the next step asks for them."))
	return b.String()
}

func oidcClientGroup(v *wizardValues) *huh.Group {
	o := &v.OIDC
	required := func(s string) error {
		if strings.TrimSpace(s) == "" {
			return errors.New("required")
		}
		return envChars(s)
	}
	secretHint := "From the client's Credentials tab. Stays in .env (mode 0600)."
	if o.HasSecret {
		secretHint = "A secret is set; leave empty to keep it."
	}
	return huh.NewGroup(
		huh.NewInput().Title("Client ID").Value(&o.ClientID).Validate(required),
		huh.NewInput().Title("Client secret").Description(secretHint).EchoMode(huh.EchoModePassword).
			Value(&o.Secret).Validate(func(s string) error {
			if strings.TrimSpace(s) == "" && o.HasSecret {
				return nil
			}
			return required(s)
		}),
		huh.NewInput().Title("Redirect URL").
			DescriptionFunc(func() string {
				return "Register exactly this URL at the client. Empty: " + suggestedRedirect(v)
			}, v).
			Value(&o.RedirectURL).Validate(func(s string) error {
			s = strings.TrimSpace(s)
			if s == "" {
				return nil
			}
			if p := checkURL(s); p != "" {
				return errors.New(p)
			}
			if !strings.HasSuffix(s, "/api/oidc/callback") {
				return errors.New("must end with /api/oidc/callback")
			}
			return envChars(s)
		}),
		huh.NewInput().Title("Allowed roles").
			Description("Client roles of this client, realm:<name> for realm roles, e.g. inbox-user.").
			Value(&o.AllowRoles).Validate(envChars),
		huh.NewInput().Title("Allowed groups").Description("From the groups claim, e.g. marathon-operators.").
			Value(&o.AllowGroups).Validate(envChars),
		huh.NewInput().Title("Allowed e-mail addresses").Description("Count only when the provider has verified them.").
			Value(&o.AllowEmails).Validate(func(s string) error {
			if strings.TrimSpace(o.AllowRoles+o.AllowGroups+s) == "" {
				return errors.New("allow at least one role, group or e-mail address: nobody else may sign in")
			}
			return envChars(s)
		}),
		huh.NewConfirm().Title("SSO only?").
			Description("Yes: the browser no longer accepts the token, and the QR code no longer signs in. stackctl keeps working.").
			Affirmative("SSO only").Negative("SSO and token").Value(&o.Only),
	).Title("OIDC client").WithHideFunc(func() bool { return !o.on() })
}

func envChars(s string) error {
	if strings.ContainsAny(s, "\r\n\x00$") {
		return errors.New("must not contain $")
	}
	return nil
}

func normList(s string) string { return strings.Join(splitList(s), ", ") }

func splitList(s string) []string {
	return strings.FieldsFunc(s, func(r rune) bool { return r == ',' || r == ' ' || r == ';' || r == '\n' || r == '\t' })
}

// envValues are the BROKER_OIDC_* keys the guide writes.
func (o *oidcValues) envValues(v *wizardValues) map[string]string {
	if !o.on() {
		return map[string]string{"BROKER_OIDC_ISSUER": "", "BROKER_OIDC_ONLY": "false"}
	}
	issuer := normalizeIssuer(o.Source)
	if o.info != nil {
		issuer = o.info.Issuer
	}
	set := map[string]string{
		"BROKER_OIDC_ISSUER":       issuer,
		"BROKER_OIDC_CLIENT_ID":    strings.TrimSpace(o.ClientID),
		"BROKER_OIDC_REDIRECT_URL": firstNonEmpty(strings.TrimSpace(o.RedirectURL), suggestedRedirect(v)),
		"BROKER_OIDC_ALLOW_ROLES":  normList(o.AllowRoles),
		"BROKER_OIDC_ALLOW_GROUPS": normList(o.AllowGroups),
		"BROKER_OIDC_ALLOW_EMAILS": normList(o.AllowEmails),
		"BROKER_OIDC_ONLY":         fmt.Sprint(o.Only),
	}
	if s := strings.TrimSpace(o.Secret); s != "" {
		set["BROKER_OIDC_CLIENT_SECRET"] = s
	}
	return set
}
