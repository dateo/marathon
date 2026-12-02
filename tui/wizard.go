package main

import (
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/charmbracelet/huh"
)

type wizardValues struct {
	Instances, UserName, DisplayMode, Registry    string
	ReposDir, SkillsDir                           string
	GitlabURL, GitlabToken                        string
	SentryURL, SentryToken, SentryOrg             string
	SonarURL, SonarToken                          string
	GoRoot, GoPath, GoCache, SSH, Kube, GitConfig string
	BrokerBind, BrokerPort, BrokerAllow           string
	OIDC                                          oidcValues
	Write                                         bool
}

type wizard struct {
	form *huh.Form
	v    *wizardValues
}

func goEnv() (goroot, gopath, gocache string) {
	home, _ := os.UserHomeDir()
	goroot, gopath, gocache = "/usr/local/go", filepath.Join(home, "go"), filepath.Join(home, ".cache/go-build")
	out, err := exec.Command("go", "env", "GOROOT", "GOPATH", "GOCACHE").Output()
	if err != nil {
		return
	}
	f := strings.Split(strings.TrimSpace(string(out)), "\n")
	if len(f) == 3 {
		goroot, gopath, gocache = f[0], f[1], f[2]
	}
	return
}

var registryRe = regexp.MustCompile(`^[a-z0-9.-]+(:\d+)?(/[a-z0-9._/-]+)?$`)

// newWizard pre-fills every field from the current .env (when present) or
// from host detection, so re-running it is a guided review, not a reset.
func newWizard(root string, env *EnvFile, width int) *wizard {
	home, _ := os.UserHomeDir()
	goroot, gopath, gocache := goEnv()
	get := func(key, def string) string {
		if env != nil {
			if v, ok := env.Get(key); ok && v != "" && !isPlaceholder(v) {
				return v
			}
		}
		return def
	}
	user := os.Getenv("USER")
	if user == "" {
		user = "developer"
	}
	v := &wizardValues{
		Instances:   get(agentCountKey, strings.TrimPrefix(get("COMPOSE_PROFILES", "instances-2"), "instances-")),
		UserName:    get("USER_NAME", user),
		DisplayMode: get("AGENT_DISPLAY_MODE", "email"),
		Registry:    get("DOCKER_REGISTRY", "docker.io"),
		ReposDir:    expandPath(root, get("SHARED_REPOS_DIR", filepath.Join(home, "src/repos"))),
		SkillsDir:   get("SHARED_SKILLS_DIR", "./skills"),
		GitlabURL:   get("GITLAB_API_URL", ""),
		GitlabToken: get("GITLAB_PERSONAL_ACCESS_TOKEN", ""),
		SentryURL:   get("SENTRY_BASE_URL", ""),
		SentryToken: get("SENTRY_AUTH_TOKEN", ""),
		SentryOrg:   get("SENTRY_ORG_SLUG", ""),
		SonarURL:    get("SONARQUBE_URL", ""),
		SonarToken:  get("SONARQUBE_TOKEN", ""),
		GoRoot:      get("HOST_GOROOT", goroot),
		GoPath:      expandPath(root, get("HOST_GOPATH", gopath)),
		GoCache:     expandPath(root, get("HOST_GOCACHE", gocache)),
		SSH:         expandPath(root, get("HOST_SSH_PATH", filepath.Join(home, ".ssh"))),
		Kube:        expandPath(root, get("HOST_KUBE_PATH", filepath.Join(home, ".kube"))),
		GitConfig:   expandPath(root, get("HOST_GIT_CONFIG", filepath.Join(home, ".gitconfig"))),
		BrokerBind:  get("BROKER_BIND", "127.0.0.1"),
		BrokerPort:  get("BROKER_PORT", "8791"),
		BrokerAllow: get("BROKER_ALLOW", ""),
		OIDC: oidcValues{
			Source:      get("BROKER_OIDC_ISSUER", ""),
			ClientID:    get("BROKER_OIDC_CLIENT_ID", ""),
			HasSecret:   get("BROKER_OIDC_CLIENT_SECRET", "") != "",
			RedirectURL: get("BROKER_OIDC_REDIRECT_URL", ""),
			AllowRoles:  get("BROKER_OIDC_ALLOW_ROLES", ""),
			AllowGroups: get("BROKER_OIDC_ALLOW_GROUPS", ""),
			AllowEmails: get("BROKER_OIDC_ALLOW_EMAILS", ""),
			Only:        get("BROKER_OIDC_ONLY", "false") == "true",
		},
		Write: true,
	}
	binds := bindChoices()
	if !slices.ContainsFunc(binds, func(c bindChoice) bool { return c.addr == v.BrokerBind }) {
		binds = append(binds, bindChoice{addr: v.BrokerBind, label: "configured, but no interface has it now"})
	}
	bindOpts := make([]huh.Option[string], len(binds))
	for i, c := range binds {
		bindOpts[i] = huh.NewOption(pad(c.addr, 16)+c.label, c.addr)
	}

	required := func(s string) error {
		if strings.TrimSpace(s) == "" {
			return errors.New("required")
		}
		if isPlaceholder(s) {
			return errors.New("replace the placeholder")
		}
		return nil
	}
	url := func(s string) error {
		if err := required(s); err != nil {
			return err
		}
		if p := checkURL(s); p != "" {
			return errors.New(p)
		}
		return nil
	}
	exists := func(s string) error {
		if _, err := os.Stat(expandPath(root, s)); err != nil {
			return errors.New("does not exist on this host")
		}
		return nil
	}

	form := huh.NewForm(
		huh.NewGroup(
			huh.NewNote().
				Title("Welcome to marathon").
				Description(
					"This guide asks for each setting and writes .env. The Setup tab then\n"+
						"builds the images, starts the stack and logs in every agent.\n\n"+
						hostChecks()+"\n\n"+
						"Values already in .env are pre-filled. Secrets stay in .env (mode 0600).\n"+
						"enter: next · shift+tab: back · esc: leave the guide"),
		),
		huh.NewGroup(
			huh.NewInput().Title("How many Claude agents?").
				Description("Each agent is a separate container with its own login and tmux.\n"+
					"Change it later on the Containers tab (+ and -) or in the web UI.").
				Value(&v.Instances).Validate(func(s string) error {
				if p := Validate("", agentCountKey, strings.TrimSpace(s)); p != "" {
					return errors.New(p)
				}
				return nil
			}),
			huh.NewInput().Title("Container user name").
				Description("Linux user inside the agents; matching your host user keeps paths familiar.").
				Value(&v.UserName).Validate(required),
			huh.NewSelect[string]().Title("Account label in tmux / prompt").
				Options(
					huh.NewOption("e-mail address", "email"),
					huh.NewOption("e-mail local part", "localpart"),
					huh.NewOption("organisation name", "organization"),
					huh.NewOption("manual labels (AGENT_n_LABEL)", "manual"),
				).Value(&v.DisplayMode),
		).Title("Agents"),
		huh.NewGroup(
			huh.NewInput().Title("Registry for Docker Hub images").
				Description("docker.io is Docker Hub itself; a pull-through cache avoids its rate limit.").
				Value(&v.Registry).Validate(func(s string) error {
				if !registryRe.MatchString(strings.TrimSpace(s)) {
					return errors.New("a registry host such as docker.io, without https://")
				}
				return nil
			}),
		).Title("Images"),
		huh.NewGroup(
			huh.NewInput().Title("Shared repositories directory").
				Description("All agents and MegaLinter mount this host directory read-write.").
				Value(&v.ReposDir).Validate(exists),
			huh.NewInput().Title("Shared skills directory").
				Description("Mounted read-only into every agent. ./skills is bundled.").
				Value(&v.SkillsDir).Validate(exists),
		).Title("Workspace"),
		huh.NewGroup(
			huh.NewInput().Title("GitLab API URL").Placeholder("https://gitlab.example.org/api/v4").
				Value(&v.GitlabURL).Validate(url),
			huh.NewInput().Title("GitLab personal access token").
				Description("Scope api. Only the gitlab-mcp container and the agents' git see it.").
				EchoMode(huh.EchoModePassword).Value(&v.GitlabToken).Validate(required),
		).Title("GitLab"),
		huh.NewGroup(
			huh.NewInput().Title("Sentry API base URL").Placeholder("https://sentry.example.org/api/0/").
				Value(&v.SentryURL).Validate(func(s string) error {
				if err := url(s); err != nil {
					return err
				}
				if !strings.HasSuffix(s, "/api/0/") {
					return errors.New("must end with /api/0/")
				}
				return nil
			}),
			huh.NewInput().Title("Sentry auth token").EchoMode(huh.EchoModePassword).
				Value(&v.SentryToken).Validate(required),
			huh.NewInput().Title("Sentry organisation slug").Value(&v.SentryOrg).Validate(required),
		).Title("Sentry"),
		huh.NewGroup(
			huh.NewInput().Title("SonarQube URL").Placeholder("https://sonarqube.example.org").
				Value(&v.SonarURL).Validate(url),
			huh.NewInput().Title("SonarQube token").EchoMode(huh.EchoModePassword).
				Value(&v.SonarToken).Validate(required),
		).Title("SonarQube"),
		huh.NewGroup(
			huh.NewSelect[string]().Title("Publish the web inbox on").
				Description("The address phones and laptops open. Pick the VPN interface (wg0, tailscale …) to reach it over the VPN.").
				Options(bindOpts...).Value(&v.BrokerBind),
			huh.NewInput().Title("Port").Value(&v.BrokerPort).Validate(func(s string) error {
				if p := Validate(root, "BROKER_PORT", strings.TrimSpace(s)); p != "" {
					return errors.New(p)
				}
				return nil
			}),
			huh.NewInput().Title("Allowed clients").
				DescriptionFunc(func() string { return allowHint(binds, v.BrokerBind) }, &v.BrokerBind).
				Placeholder("empty: anyone who reaches the address").Value(&v.BrokerAllow).
				Validate(func(s string) error {
					if _, err := parseAllowList(s); err != nil {
						return err
					}
					return nil
				}),
			huh.NewNote().Title("Who reaches the web inbox").
				DescriptionFunc(func() string { return accessSummary(binds, v) }, v),
		).Title("Web inbox access"),
		oidcProviderGroup(root, v),
		oidcClientGroup(v),
		huh.NewGroup(
			huh.NewNote().Title("Host paths").
				Description("Bind-mounted into every agent. Detected from `go env` and your home."),
			huh.NewInput().Title("Go SDK (GOROOT)").Value(&v.GoRoot).Validate(exists),
			huh.NewInput().Title("GOPATH").Value(&v.GoPath).Validate(exists),
			huh.NewInput().Title("Go build cache").Value(&v.GoCache).Validate(exists),
			huh.NewInput().Title("SSH directory").Value(&v.SSH).Validate(exists),
			huh.NewInput().Title("Kube config directory").Value(&v.Kube).Validate(exists),
			huh.NewInput().Title("Git config file").Value(&v.GitConfig).Validate(exists),
		).Title("Host paths"),
		huh.NewGroup(
			huh.NewNote().Title("Review").DescriptionFunc(func() string { return mountChecks(root, v) }, v),
			huh.NewConfirm().Title("Write .env now?").
				Description("The next steps build the images, start the stack and log in the agents.").
				Affirmative("Write .env").Negative("Cancel").Value(&v.Write),
		).Title("Finish"),
	).WithTheme(huhTheme()).WithWidth(width).WithShowHelp(true)

	return &wizard{form: form, v: v}
}

func mark(ok bool) string {
	if ok {
		return okStyle.Render("✓")
	}
	return errStyle.Render("✗")
}

// hostChecks covers the tools the stack needs on the host.
func hostChecks() string {
	var b strings.Builder
	b.WriteString("Host checks:\n")
	check := func(label string, args ...string) {
		err := exec.Command(args[0], args[1:]...).Run()
		fmt.Fprintf(&b, "  %s %s\n", mark(err == nil), label)
	}
	check("docker daemon reachable", "docker", "info", "--format", "{{.ServerVersion}}")
	check("docker compose v2", "docker", "compose", "version")
	check("docker buildx (update checks)", "docker", "buildx", "version")
	_, err := exec.LookPath("go")
	fmt.Fprintf(&b, "  %s go on PATH (agents use the host Go SDK)", mark(err == nil))
	return b.String()
}

// mountChecks lists every bind-mount source compose.yaml requires. They use
// create_host_path: false, so a missing one makes `docker compose up` fail.
func mountChecks(root string, v *wizardValues) string {
	repos := expandPath(root, v.ReposDir)
	kube := expandPath(root, v.Kube)
	items := []struct{ label, path string }{
		{"shared repos", repos},
		{"shared skills", expandPath(root, v.SkillsDir)},
		{"Go SDK", filepath.Join(expandPath(root, v.GoRoot), "bin/go")},
		{"GOPATH", expandPath(root, v.GoPath)},
		{"Go cache", expandPath(root, v.GoCache)},
		{"ssh", expandPath(root, v.SSH)},
		{"kube", kube},
		{"git config", expandPath(root, v.GitConfig)},
	}
	var b strings.Builder
	fmt.Fprintf(&b, "%s agents, user %s, label mode %s\n\nBind-mount sources:\n", v.Instances, v.UserName, v.DisplayMode)
	missing := 0
	for _, it := range items {
		_, err := os.Stat(it.path)
		if err != nil {
			missing++
		}
		fmt.Fprintf(&b, "  %s %-52s %s\n", mark(err == nil), it.label, dimStyle.Render(it.path))
	}
	if missing > 0 {
		fmt.Fprintf(&b, "\n%s", warnStyle.Render(fmt.Sprintf("%d source(s) missing: create them first or the stack will not start.", missing)))
	}
	return b.String()
}

// apply writes the wizard values into .env, starting from .env.example when
// no .env exists. Unrelated keys and comments are preserved.
func (w *wizard) apply(root string) error {
	path := filepath.Join(root, ".env")
	env, err := LoadEnv(path)
	if err != nil {
		if !os.IsNotExist(err) {
			return err
		}
		example, err := os.ReadFile(filepath.Join(root, ".env.example"))
		if err != nil {
			return fmt.Errorf("no .env and no .env.example: %w", err)
		}
		env = ParseEnv(path, string(example))
	}
	v := w.v
	set := map[string]string{
		agentCountKey:                  strings.TrimSpace(v.Instances),
		"DOCKER_REGISTRY":              v.Registry,
		"USER_NAME":                    v.UserName,
		"AGENT_DISPLAY_MODE":           v.DisplayMode,
		"SHARED_REPOS_DIR":             v.ReposDir,
		"SHARED_SKILLS_DIR":            v.SkillsDir,
		"GITLAB_API_URL":               v.GitlabURL,
		"GITLAB_PERSONAL_ACCESS_TOKEN": v.GitlabToken,
		"SENTRY_BASE_URL":              v.SentryURL,
		"SENTRY_AUTH_TOKEN":            v.SentryToken,
		"SENTRY_ORG_SLUG":              v.SentryOrg,
		"SONARQUBE_URL":                v.SonarURL,
		"SONARQUBE_TOKEN":              v.SonarToken,
		"HOST_GOROOT":                  v.GoRoot,
		"HOST_GOPATH":                  v.GoPath,
		"HOST_GOCACHE":                 v.GoCache,
		"HOST_SSH_PATH":                v.SSH,
		"HOST_KUBE_PATH":               v.Kube,
		"HOST_GIT_CONFIG":              v.GitConfig,
		"BROKER_BIND":                  v.BrokerBind,
		"BROKER_PORT":                  v.BrokerPort,
		"BROKER_ALLOW":                 normAllow(v.BrokerAllow),
		"HOST_UID":                     strconv.Itoa(os.Getuid()),
		"HOST_GID":                     strconv.Itoa(os.Getgid()),
	}
	for k, val := range set {
		env.Set(k, strings.TrimSpace(val))
	}
	if err := setOIDCEnv(env, v.OIDC.envValues(v)); err != nil {
		return err
	}
	if key, _ := env.Get("MCP_GATEWAY_KEY"); Validate(root, "MCP_GATEWAY_KEY", key) != "" {
		env.Set("MCP_GATEWAY_KEY", randomHex(32))
	}
	if t, _ := env.Get("BROKER_TOKEN"); t == "" || isPlaceholder(t) {
		env.Set("BROKER_TOKEN", randomHex(32))
	}
	return env.Save()
}

// normAllow writes the allowed clients as "a, b".
func normAllow(s string) string {
	nets, err := parseAllowList(s)
	if err != nil {
		return strings.TrimSpace(s)
	}
	parts := make([]string, len(nets))
	for i, n := range nets {
		if ones, bits := n.Mask.Size(); ones == bits {
			parts[i] = n.IP.String()
		} else {
			parts[i] = n.String()
		}
	}
	return strings.Join(parts, ", ")
}

func bindOf(binds []bindChoice, addr string) bindChoice {
	for _, c := range binds {
		if c.addr == addr {
			return c
		}
	}
	return bindChoice{addr: addr}
}

func allowHint(binds []bindChoice, bind string) string {
	c := bindOf(binds, bind)
	ex := "10.8.0.11 or 10.8.0.0/24"
	if c.network != nil {
		peer := make(net.IP, len(c.network.IP.To4()))
		copy(peer, c.network.IP.To4())
		if ip := net.ParseIP(c.addr).To4(); ip != nil && peer != nil {
			peer[3] = ip[3] + 9 // an example address in the same network, not the host's own
			if peer[3] == 0 || peer[3] == 255 {
				peer[3] = 11
			}
			ex = peer.String() + " or " + c.network.String() + " (all of " + c.iface + ")"
		}
	}
	return "Addresses or networks, comma separated, e.g. " + ex + ". Empty: anyone who reaches the address. This machine is always allowed."
}

// accessSummary says in plain words who will reach the inbox with these settings.
func accessSummary(binds []bindChoice, v *wizardValues) string {
	c := bindOf(binds, v.BrokerBind)
	url := "http://" + net.JoinHostPort(v.BrokerBind, firstNonEmpty(strings.TrimSpace(v.BrokerPort), "8791")) + "/"
	nets, err := parseAllowList(v.BrokerAllow)
	if err != nil {
		return errStyle.Render("Fix the allowed clients first.")
	}
	var b strings.Builder
	switch v.BrokerBind {
	case "127.0.0.1":
		b.WriteString("Only this machine, at " + url + ".")
		if len(nets) > 0 {
			b.WriteString("\n" + warnStyle.Render("Loopback is not reachable from other hosts, so the allowed clients have no effect. Pick an interface above."))
		}
		return b.String()
	case "0.0.0.0":
		b.WriteString("Every interface of this machine, port " + firstNonEmpty(v.BrokerPort, "8791") + ".")
	default:
		b.WriteString("Address " + url)
		if c.iface != "" {
			b.WriteString(" on " + c.iface)
		}
		b.WriteString(".")
	}
	if len(nets) == 0 {
		b.WriteString("\n" + warnStyle.Render("Anyone who can reach it may try the sign-in token. List the clients that need it."))
		return b.String()
	}
	b.WriteString("\nAllowed: this machine and " + normAllow(v.BrokerAllow) + ". Other addresses are refused.")
	if c.network != nil {
		for _, n := range nets {
			if !c.network.Contains(n.IP) {
				b.WriteString("\n" + dimStyle.Render(n.String()+" is outside "+c.iface+"'s network "+c.network.String()+": it reaches the inbox only if it is routed to this address."))
			}
		}
	}
	b.WriteString("\n" + dimStyle.Render("The sign-in token is still required; the list only decides who may connect at all. After saving, W shows the QR code for your phone."))
	return b.String()
}
