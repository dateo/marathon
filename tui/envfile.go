package main

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
)

// EnvFile is a line-preserving view of a dotenv file: comments, blank lines
// and key order survive a load/save round trip.
type EnvFile struct {
	Path  string
	Lines []EnvLine
}

type EnvLine struct {
	Raw   string // original text for comments/blank lines
	Key   string // empty for comments/blank lines
	Value string // unquoted value
}

var envKeyRe = regexp.MustCompile(`^\s*(?:export\s+)?([A-Za-z_][A-Za-z0-9_]*)=(.*)$`)

func ParseEnv(path, text string) *EnvFile {
	e := &EnvFile{Path: path}
	text = strings.ReplaceAll(text, "\r\n", "\n")
	text = strings.TrimSuffix(text, "\n")
	if text == "" {
		return e
	}
	for _, raw := range strings.Split(text, "\n") {
		if m := envKeyRe.FindStringSubmatch(raw); m != nil {
			e.Lines = append(e.Lines, EnvLine{Raw: raw, Key: m[1], Value: unquote(m[2])})
		} else {
			e.Lines = append(e.Lines, EnvLine{Raw: raw})
		}
	}
	return e
}

func LoadEnv(path string) (*EnvFile, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	return ParseEnv(path, string(b)), nil
}

func unquote(v string) string {
	v = strings.TrimSpace(v)
	if len(v) >= 2 {
		switch {
		case v[0] == '"' && v[len(v)-1] == '"':
			s := v[1 : len(v)-1]
			s = strings.ReplaceAll(s, `\"`, `"`)
			return strings.ReplaceAll(s, `\\`, `\`)
		case v[0] == '\'' && v[len(v)-1] == '\'':
			return v[1 : len(v)-1]
		}
	}
	// Unquoted: Compose treats " #" as the start of an inline comment.
	if i := strings.Index(v, " #"); i >= 0 {
		v = strings.TrimSpace(v[:i])
	}
	return v
}

func quote(v string) string {
	if v == "" || !strings.ContainsAny(v, " \t#\"'\\") {
		return v
	}
	v = strings.ReplaceAll(v, `\`, `\\`)
	return `"` + strings.ReplaceAll(v, `"`, `\"`) + `"`
}

// Get returns the last definition of key, like Compose does.
func (e *EnvFile) Get(key string) (string, bool) {
	for i := len(e.Lines) - 1; i >= 0; i-- {
		if e.Lines[i].Key == key {
			return e.Lines[i].Value, true
		}
	}
	return "", false
}

func (e *EnvFile) Set(key, value string) {
	for i := len(e.Lines) - 1; i >= 0; i-- {
		if e.Lines[i].Key == key {
			e.Lines[i].Value = value
			e.Lines[i].Raw = key + "=" + quote(value)
			return
		}
	}
	e.Lines = append(e.Lines, EnvLine{Key: key, Value: value, Raw: key + "=" + quote(value)})
}

func (e *EnvFile) Keys() []string {
	seen := map[string]bool{}
	var keys []string
	for _, l := range e.Lines {
		if l.Key != "" && !seen[l.Key] {
			seen[l.Key] = true
			keys = append(keys, l.Key)
		}
	}
	return keys
}

func (e *EnvFile) String() string {
	var b strings.Builder
	for _, l := range e.Lines {
		b.WriteString(l.Raw)
		b.WriteByte('\n')
	}
	return b.String()
}

// Save writes atomically with mode 0600: the file holds service tokens.
func (e *EnvFile) Save() error {
	tmp, err := os.CreateTemp(filepath.Dir(e.Path), ".env.tmp-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if err := tmp.Chmod(0o600); err != nil {
		tmp.Close()
		return err
	}
	if _, err := tmp.WriteString(e.String()); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), e.Path)
}

// KeyMeta is documentation for a key, taken from the comment block above it
// in .env.example.
type KeyMeta struct {
	Group       string
	Description string
	Default     string
}

func LoadMeta(examplePath string) (map[string]KeyMeta, []string) {
	meta := map[string]KeyMeta{}
	var order []string
	b, err := os.ReadFile(examplePath)
	if err != nil {
		return meta, nil
	}
	var block []string
	lastWasKey := false
	for _, raw := range strings.Split(string(b), "\n") {
		t := strings.TrimSpace(raw)
		switch {
		case t == "":
			block, lastWasKey = nil, false
		case strings.HasPrefix(t, "#"):
			if lastWasKey {
				block = nil
			}
			block = append(block, strings.TrimSpace(strings.TrimPrefix(t, "#")))
			lastWasKey = false
		default:
			m := envKeyRe.FindStringSubmatch(raw)
			if m == nil {
				continue
			}
			km := KeyMeta{Description: strings.Join(block, " "), Default: unquote(m[2])}
			if len(block) > 0 {
				km.Group = block[0]
			}
			if _, dup := meta[m[1]]; !dup {
				order = append(order, m[1])
			}
			meta[m[1]] = km
			lastWasKey = true
		}
	}
	return meta, order
}

var secretKeyRe = regexp.MustCompile(`(?i)(TOKEN|SECRET|PASSWORD|_KEY$)`)

func isSecret(key string) bool { return secretKeyRe.MatchString(key) }

func mask(v string) string {
	if v == "" {
		return ""
	}
	if len(v) <= 8 {
		return "••••••"
	}
	return v[:3] + "••••••" + v[len(v)-2:]
}

func isPlaceholder(v string) bool {
	u := strings.ToUpper(v)
	return strings.Contains(u, "REPLACE_ME") || strings.Contains(u, "CHANGE_ME") ||
		strings.Contains(v, ".example.internal") || v == "my-org"
}

// pathKeys are bind-mount sources that must exist on the host.
var pathKeys = map[string]bool{
	"SHARED_REPOS_DIR": true, "SHARED_SKILLS_DIR": true,
	"HOST_GOROOT": true, "HOST_GOPATH": true,
	"HOST_SSH_PATH": true, "HOST_KUBE_PATH": true, "HOST_GIT_CONFIG": true,
}

func expandPath(root, v string) string {
	v = os.ExpandEnv(v)
	if strings.HasPrefix(v, "~/") {
		if h, err := os.UserHomeDir(); err == nil {
			v = filepath.Join(h, v[2:])
		}
	}
	if v != "" && !filepath.IsAbs(v) {
		v = filepath.Join(root, v)
	}
	return v
}

// Validate returns "" when the value looks fine, otherwise a short problem.
func Validate(root, key, value string) string {
	switch {
	case key == "DOCKER_REGISTRY", key == "DIND_REGISTRY" && value != "":
		if !registryRe.MatchString(value) {
			return "a registry host, e.g. docker.io"
		}
	case key == agentCountKey || key == localAgentCountKey:
		if n, err := strconv.Atoi(value); err != nil || n < 0 || n > maxAgents || !regexp.MustCompile(`^\d+$`).MatchString(value) {
			return fmt.Sprintf("must be a number from 0 to %d", maxAgents)
		}
	case key == "COMPOSE_PROFILES":
		if value != "agents" {
			return "must be agents (scripts/agents-config.py sets it)"
		}
	case key == "AGENT_DISPLAY_MODE":
		switch value {
		case "email", "localpart", "organization", "manual":
		default:
			return "email | localpart | organization | manual"
		}
	case key == "HOST_UID" || key == "HOST_GID":
		if !regexp.MustCompile(`^\d+$`).MatchString(value) {
			return "must be numeric"
		}
	case key == "SENTRY_BASE_URL":
		if p := checkURL(value); p != "" {
			return p
		}
		if !strings.HasSuffix(value, "/api/0/") {
			return "must end with /api/0/"
		}
	case key == "BROKER_BIND":
		if ip := net.ParseIP(value); ip == nil || ip.To4() == nil {
			return "an IPv4 address of this machine, 127.0.0.1 or 0.0.0.0"
		} else if !ip.IsLoopback() && !ip.IsUnspecified() && !hostHasIP(ip) {
			return "no interface of this machine has this address"
		}
	case key == "BROKER_PORT":
		if n, err := strconv.Atoi(value); err != nil || n < 1 || n > 65535 {
			return "a port number, 1-65535"
		}
	case key == "BROKER_ALLOW":
		if _, err := parseAllowList(value); err != nil {
			return err.Error()
		}
	case key == "BROKER_OIDC_ISSUER" && value != "":
		if p := checkURL(normalizeIssuer(value)); p != "" {
			return p
		}
	case key == "MCP_GATEWAY_KEY":
		if len(value) < 32 {
			return "too short (press g to generate)"
		}
	case pathKeys[key]:
		if value == "" {
			return "not set"
		}
		if _, err := os.Stat(expandPath(root, value)); err != nil {
			return "path does not exist"
		}
	case strings.HasSuffix(key, "_URL") && value != "":
		if p := checkURL(value); p != "" {
			return p
		}
	}
	if value != "" {
		if p := choiceProblem(key, value); p != "" {
			return p
		}
	}
	if isPlaceholder(value) {
		return "placeholder value"
	}
	return ""
}

func checkURL(v string) string {
	u, err := url.Parse(v)
	switch {
	case err != nil:
		return "not a valid URL"
	case u.Scheme != "http" && u.Scheme != "https":
		return "must start with http(s)://"
	case u.Host == "" || strings.Contains(u.Host, ":/") || strings.HasSuffix(u.Host, ":") ||
		strings.Contains(u.Path, "://"):
		return "malformed host (doubled scheme?)"
	}
	return ""
}

func randomHex(n int) string {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		panic(fmt.Sprintf("crypto/rand: %v", err))
	}
	return hex.EncodeToString(b)
}

// parseAllowList checks BROKER_ALLOW the way the broker reads it: IP addresses
// and CIDR networks, separated by commas or spaces.
func parseAllowList(s string) ([]*net.IPNet, error) {
	var out []*net.IPNet
	for _, f := range strings.FieldsFunc(s, func(r rune) bool { return r == ',' || r == ' ' || r == ';' || r == '\t' }) {
		if !strings.Contains(f, "/") {
			ip := net.ParseIP(f)
			if ip == nil {
				return nil, fmt.Errorf("%s is neither an address nor a network like 10.0.0.0/24", f)
			}
			if ip.To4() != nil {
				f += "/32"
			} else {
				f += "/128"
			}
		}
		_, n, err := net.ParseCIDR(f)
		if err != nil {
			return nil, fmt.Errorf("%s is neither an address nor a network like 10.0.0.0/24", f)
		}
		out = append(out, n)
	}
	return out, nil
}

func hostHasIP(ip net.IP) bool {
	addrs, _ := net.InterfaceAddrs()
	for _, a := range addrs {
		if n, ok := a.(*net.IPNet); ok && n.IP.Equal(ip) {
			return true
		}
	}
	return false
}
