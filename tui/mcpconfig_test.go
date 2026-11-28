package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestMCPConfigRoundTripAndConflicts(t *testing.T) {
	root := t.TempDir()
	c, hash, err := loadMCPConfig(root)
	if err != nil || hash != "" || len(c.Servers) != 0 {
		t.Fatalf("missing file: %v %q %v", c, hash, err)
	}
	c.Servers = []MCPServer{
		{Name: "gitlab", Enabled: true, Config: map[string]any{"type": "http", "url": "http://gitlab-mcp:8000/mcp",
			"headers": map[string]any{"Authorization": "Bearer ${MCP_GATEWAY_KEY}"}}},
		{Name: "cgc-mcp", Enabled: false, Config: map[string]any{"type": "sse", "url": "${CGC_MCP_URL}"}},
		{Name: "local", Enabled: true, Config: map[string]any{"type": "stdio", "command": "chrome-devtools-mcp", "args": []any{"--headless"}}},
	}
	h1, err := saveMCPConfig(root, c, "")
	if err != nil {
		t.Fatal(err)
	}
	got, h2, err := loadMCPConfig(root)
	if err != nil || h1 != h2 || len(got.Servers) != 3 || got.Servers[1].Enabled {
		t.Fatalf("reload: %+v %s %s %v", got, h1, h2, err)
	}
	raw, _ := os.ReadFile(filepath.Join(root, mcpConfigRel))
	if strings.Contains(string(raw), `&`) || !strings.Contains(string(raw), "${MCP_GATEWAY_KEY}") {
		t.Fatalf("file content: %s", raw)
	}
	// A stale hash is refused: someone else saved in between.
	if _, err := saveMCPConfig(root, c, "0000"); err == nil {
		t.Fatal("stale hash accepted")
	}
	if _, err := saveMCPConfig(root, c, h2); err != nil {
		t.Fatalf("current hash refused: %v", err)
	}
}

func TestMCPConfigValidate(t *testing.T) {
	bad := []MCPServer{
		{Name: "", Config: map[string]any{"type": "http", "url": "http://x"}},
		{Name: "a b", Config: map[string]any{"type": "http", "url": "http://x"}},
		{Name: "x", Config: map[string]any{"type": "http"}},
		{Name: "x", Config: map[string]any{"type": "http", "url": "ftp://x"}},
		{Name: "x", Config: map[string]any{"type": "stdio"}},
		{Name: "x", Config: map[string]any{"type": "stdio", "command": "c", "args": "nope"}},
		{Name: "x", Config: map[string]any{"type": "http", "url": "http://x", "headers": map[string]any{"A": 1.0}}},
		{Name: "x", Config: map[string]any{"type": "carrier-pigeon"}},
	}
	for i, s := range bad {
		if err := (MCPConfig{Servers: []MCPServer{s}}).Validate(); err == nil {
			t.Errorf("case %d accepted: %+v", i, s)
		}
	}
	dup := MCPConfig{Servers: []MCPServer{
		{Name: "x", Config: map[string]any{"type": "sse", "url": "https://x/sse"}},
		{Name: "x", Config: map[string]any{"type": "sse", "url": "https://y/sse"}},
	}}
	if err := dup.Validate(); err == nil || !strings.Contains(err.Error(), "twice") {
		t.Fatalf("duplicate: %v", err)
	}
	// The list shipped with the stack is valid.
	shipped, _, err := loadMCPConfig("..")
	if err != nil || len(shipped.Servers) == 0 {
		t.Fatalf("config/mcp-servers.json: %v", err)
	}
	if err := shipped.Validate(); err != nil {
		t.Fatalf("config/mcp-servers.json: %v", err)
	}
}

func TestParsePairs(t *testing.T) {
	m, err := parsePairs("Authorization: Bearer ${MCP_GATEWAY_KEY}; X-Agent: {{agent}}")
	if err != nil || m["Authorization"] != "Bearer ${MCP_GATEWAY_KEY}" || m["X-Agent"] != "{{agent}}" {
		t.Fatalf("%v %v", m, err)
	}
	if got := formatPairs(m, ": "); got != "Authorization: Bearer ${MCP_GATEWAY_KEY}; X-Agent: {{agent}}" {
		t.Fatalf("format: %q", got)
	}
	if _, err := parsePairs("no separator"); err == nil {
		t.Fatal("accepted a pair without separator")
	}
	if m, err := parseEnvPairs("API_URL=http://x:1/a?b=c; TOKEN=${T}"); err != nil || m["API_URL"] != "http://x:1/a?b=c" || m["TOKEN"] != "${T}" {
		t.Fatalf("env: %v %v", m, err)
	}
	if m, err := parsePairs("  "); err != nil || m != nil {
		t.Fatalf("empty: %v %v", m, err)
	}
}
