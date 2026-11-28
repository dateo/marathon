package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

// The stack MCP list: config/mcp-servers.json on the host, mounted read-only
// into every agent at /etc/claude-stack. Each agent's relay applies it to the
// agent's own ~/.claude.json (user scope) within seconds of a change; servers an
// agent added itself are left alone. stackctl edits the file directly, the web
// UI through the host worker (operation mcp_save).
//
// config is exactly a Claude Code mcpServers entry. ${VAR} is expanded by
// Claude Code from the agent's environment (keep secrets out of the file);
// {{agent}} is replaced by the relay with the agent's name.

const (
	mcpConfigRel  = "config/mcp-servers.json"         // this install's list (ignored by Git)
	mcpDefaultRel = "config/mcp-servers.default.json" // the list marathon ships with
)

type MCPServer struct {
	Name        string         `json:"name"`
	Description string         `json:"description,omitempty"`
	Enabled     bool           `json:"enabled"`
	Config      map[string]any `json:"config"`
}

type MCPConfig struct {
	Servers []MCPServer `json:"servers"`
}

var mcpNameRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,63}$`)

func mcpConfigPath(root string) string { return filepath.Join(root, mcpConfigRel) }

// loadMCPConfig reads the list and returns it with the hash of the file's bytes.
// Without a list of its own, an install uses the default list (hash ""); the
// first save writes config/mcp-servers.json.
func loadMCPConfig(root string) (MCPConfig, string, error) {
	var c MCPConfig
	raw, err := os.ReadFile(mcpConfigPath(root))
	if errors.Is(err, os.ErrNotExist) {
		def, derr := os.ReadFile(filepath.Join(root, mcpDefaultRel))
		if derr != nil {
			return c, "", nil
		}
		if err := json.Unmarshal(def, &c); err != nil {
			return c, "", fmt.Errorf("%s is not valid JSON: %v", mcpDefaultRel, err)
		}
		return c, "", nil
	}
	if err != nil {
		return c, "", err
	}
	if err := json.Unmarshal(raw, &c); err != nil {
		return c, mcpHash(raw), fmt.Errorf("%s is not valid JSON: %v", mcpConfigRel, err)
	}
	return c, mcpHash(raw), nil
}

func mcpHash(raw []byte) string {
	h := sha256.Sum256(raw)
	return hex.EncodeToString(h[:8])
}

// saveMCPConfig validates and writes the list atomically. expectHash, when
// not empty, must match the file on disk: two editors do not overwrite each
// other unnoticed.
func saveMCPConfig(root string, c MCPConfig, expectHash string) (string, error) {
	if err := c.Validate(); err != nil {
		return "", err
	}
	if expectHash != "" {
		if _, cur, _ := loadMCPConfig(root); cur != expectHash {
			return "", errors.New("the MCP list was changed elsewhere in the meantime; reload it and make your change again")
		}
	}
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetIndent("", "  ")
	enc.SetEscapeHTML(false)
	if err := enc.Encode(c); err != nil {
		return "", err
	}
	path := mcpConfigPath(root)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return "", err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".mcp-servers-*.json")
	if err != nil {
		return "", err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(buf.Bytes()); err != nil {
		tmp.Close()
		return "", err
	}
	if err := tmp.Chmod(0o644); err != nil {
		tmp.Close()
		return "", err
	}
	if err := tmp.Close(); err != nil {
		return "", err
	}
	// Rename within the mounted folder: the agents see the new file at once.
	if err := os.Rename(tmp.Name(), path); err != nil {
		return "", err
	}
	return mcpHash(buf.Bytes()), nil
}

// Validate checks what Claude Code needs to accept an entry.
func (c MCPConfig) Validate() error {
	seen := map[string]bool{}
	for i, s := range c.Servers {
		where := fmt.Sprintf("server %d", i+1)
		if s.Name != "" {
			where = fmt.Sprintf("server %q", s.Name)
		}
		if !mcpNameRe.MatchString(s.Name) {
			return fmt.Errorf("%s: the name may use letters, digits, '-', '_' and '.', up to 64 characters", where)
		}
		if seen[s.Name] {
			return fmt.Errorf("%s: the name is used twice", where)
		}
		seen[s.Name] = true
		if err := validateMCPEntry(s.Config); err != nil {
			return fmt.Errorf("%s: %v", where, err)
		}
	}
	return nil
}

func validateMCPEntry(cfg map[string]any) error {
	typ, _ := cfg["type"].(string)
	switch typ {
	case "http", "sse":
		u, _ := cfg["url"].(string)
		if u == "" {
			return errors.New("a URL is required")
		}
		if !strings.HasPrefix(u, "${") {
			p, err := url.Parse(u)
			if err != nil || (p.Scheme != "http" && p.Scheme != "https") || p.Host == "" {
				return fmt.Errorf("%q is not an http(s) URL", u)
			}
		}
		if err := stringMap(cfg["headers"], "headers"); err != nil {
			return err
		}
	case "stdio":
		if c, _ := cfg["command"].(string); strings.TrimSpace(c) == "" {
			return errors.New("a command is required")
		}
		if a, ok := cfg["args"]; ok {
			list, ok := a.([]any)
			if !ok {
				return errors.New("args must be a list of strings")
			}
			for _, x := range list {
				if _, ok := x.(string); !ok {
					return errors.New("args must be a list of strings")
				}
			}
		}
		if err := stringMap(cfg["env"], "env"); err != nil {
			return err
		}
	default:
		return fmt.Errorf("type must be http, sse or stdio, not %q", typ)
	}
	return nil
}

func stringMap(v any, what string) error {
	if v == nil {
		return nil
	}
	m, ok := v.(map[string]any)
	if !ok {
		return fmt.Errorf("%s must map names to text", what)
	}
	for k, x := range m {
		if _, ok := x.(string); !ok || k == "" {
			return fmt.Errorf("%s must map names to text", what)
		}
	}
	return nil
}

// mcpTarget is the URL or the command line of an entry, for lists.
func mcpTarget(cfg map[string]any) string {
	if u, _ := cfg["url"].(string); u != "" {
		return u
	}
	parts := []string{fmt.Sprint(cfg["command"])}
	if a, ok := cfg["args"].([]any); ok {
		for _, x := range a {
			parts = append(parts, fmt.Sprint(x))
		}
	}
	return strings.Join(parts, " ")
}

// parsePairs reads "Key: value" pairs, one per line or separated by ";".
func parsePairs(s string) (map[string]any, error) {
	out := map[string]any{}
	for _, part := range strings.FieldsFunc(s, func(r rune) bool { return r == '\n' || r == ';' }) {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		k, v, ok := strings.Cut(part, ":")
		if !ok {
			k, v, ok = strings.Cut(part, "=")
		}
		if !ok || strings.TrimSpace(k) == "" {
			return nil, fmt.Errorf("%q is not \"Name: value\"", part)
		}
		out[strings.TrimSpace(k)] = strings.TrimSpace(v)
	}
	if len(out) == 0 {
		return nil, nil
	}
	return out, nil
}

// parseEnvPairs reads "NAME=value" pairs (a value may contain ':', as URLs do).
func parseEnvPairs(s string) (map[string]any, error) {
	out := map[string]any{}
	for _, part := range strings.FieldsFunc(s, func(r rune) bool { return r == '\n' || r == ';' }) {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		k, v, ok := strings.Cut(part, "=")
		if !ok || strings.TrimSpace(k) == "" {
			return nil, fmt.Errorf("%q is not NAME=value", part)
		}
		out[strings.TrimSpace(k)] = strings.TrimSpace(v)
	}
	if len(out) == 0 {
		return nil, nil
	}
	return out, nil
}

func formatPairs(v any, sep string) string {
	m, _ := v.(map[string]any)
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var parts []string
	for _, k := range keys {
		parts = append(parts, fmt.Sprintf("%s%s%v", k, sep, m[k]))
	}
	return strings.Join(parts, "; ")
}
