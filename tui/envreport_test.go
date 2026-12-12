package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

func envFixture(t *testing.T) (string, *EnvFile) {
	t.Helper()
	root := t.TempDir()
	example := "# Registry\nDOCKER_REGISTRY=docker.io\n\n# Inbox token\nBROKER_TOKEN=CHANGE_ME\n\n# Display\nAGENT_DISPLAY_MODE=email\n"
	if err := os.WriteFile(filepath.Join(root, ".env.example"), []byte(example), 0o600); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(root, ".env")
	if err := os.WriteFile(path, []byte("# mine\nDOCKER_REGISTRY=docker.io\nBROKER_TOKEN=s3cret\nEXTRA=1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	env, err := LoadEnv(path)
	if err != nil {
		t.Fatal(err)
	}
	return root, env
}

func TestEnvReportHidesSecrets(t *testing.T) {
	root, env := envFixture(t)
	r := envReport(root, env)
	raw, _ := json.Marshal(r)
	if strings.Contains(string(raw), "s3cret") || strings.Contains(string(raw), "CHANGE_ME") {
		t.Fatalf("a secret left the host: %s", raw)
	}
	keys := []string{}
	byKey := map[string]hostEnvRow{}
	for _, row := range r.Rows {
		keys = append(keys, row.Key)
		byKey[row.Key] = row
	}
	if strings.Join(keys, ",") != "DOCKER_REGISTRY,BROKER_TOKEN,EXTRA,AGENT_DISPLAY_MODE" {
		t.Fatalf("order %v", keys)
	}
	if tok := byKey["BROKER_TOKEN"]; !tok.Secret || !tok.Set || tok.Value != "" {
		t.Errorf("token row %+v", tok)
	}
	if d := byKey["AGENT_DISPLAY_MODE"]; !d.Missing || d.Default != "email" || d.Description != "Display" {
		t.Errorf("missing row %+v", d)
	}
	if reg := byKey["DOCKER_REGISTRY"]; reg.Value != "docker.io" || reg.Problem != "" {
		t.Errorf("registry row %+v", reg)
	}
	if r := envReport(root, nil); r.Error == "" {
		t.Error("no .env must be reported as such")
	}
}

func TestSaveEnvChange(t *testing.T) {
	root, env := envFixture(t)
	save := func(set map[string]string) error {
		data, _ := json.Marshal(map[string]any{"set": set})
		e, _ := LoadEnv(env.Path)
		_, err := saveEnvChange(root, e, data)
		return err
	}
	for name, set := range map[string]map[string]string{
		"unknown key":     {"NOPE": "1"},
		"line break":      {"BROKER_TOKEN": "a\nEVIL=1"},
		"dollar":          {"BROKER_TOKEN": "a$b"},
		"invalid value":   {"AGENT_DISPLAY_MODE": "everything"},
		"one bad of many": {"BROKER_TOKEN": "n3w", "AGENT_DISPLAY_MODE": "x"},
		// What the host mounts, builds or runs stays with stackctl.
		"image registry":       {"DOCKER_REGISTRY": "registry.example"},
		"key only in .env":     {"EXTRA": "1"},
		"locked among allowed": {"AGENT_DISPLAY_MODE": "localpart", "DOCKER_REGISTRY": "registry.example"},
	} {
		if err := save(set); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	before, _ := os.ReadFile(env.Path)
	if string(before) != "# mine\nDOCKER_REGISTRY=docker.io\nBROKER_TOKEN=s3cret\nEXTRA=1\n" {
		t.Fatalf("a refused change wrote .env: %q", before)
	}
	if err := save(map[string]string{"AGENT_DISPLAY_MODE": "localpart", "BROKER_TOKEN": "n3w"}); err != nil {
		t.Fatal(err)
	}
	after, _ := os.ReadFile(env.Path)
	if string(after) != "# mine\nDOCKER_REGISTRY=docker.io\nBROKER_TOKEN=n3w\nEXTRA=1\nAGENT_DISPLAY_MODE=localpart\n" {
		t.Fatalf(".env %q", after)
	}
}

func TestWebAddressOf(t *testing.T) {
	get := func(m map[string]string) func(string) string { return func(k string) string { return m[k] } }
	if a, loop := webAddressOf(get(map[string]string{})); a != "http://127.0.0.1:8791/" || !loop {
		t.Errorf("default %s %v", a, loop)
	}
	if a, loop := webAddressOf(get(map[string]string{"BROKER_BIND": "10.8.0.2", "BROKER_PORT": "9000"})); a != "http://10.8.0.2:9000/" || loop {
		t.Errorf("bound %s %v", a, loop)
	}
}

// Every key of .env.example is either editable from the web or deliberately
// TUI-only; a key that decides host mounts, builds or runs is never editable.
func TestWebEditableKeys(t *testing.T) {
	_, order := LoadMeta(filepath.Join("..", ".env.example"))
	if len(order) == 0 {
		t.Fatal("no keys in .env.example")
	}
	hostSide := regexp.MustCompile(`^(COMPOSE_.*|HOST_.*|USER_NAME|DOCKER_REGISTRY|DOCKER_FOR_AGENTS|DOCKER_HOST|IOS_DEVICE|CLAUDE_CODE_VERSION|NODE_EXTRA_CA_CERTS|PHEI_SRC|MCP_GATEWAY_KEY|LLM_TOKEN_.*|LOCAL_AGENT_ACCESS|REPOS_TARGET|.*_PATH|.*_DIR|.*_FILE)$`)
	for _, k := range order {
		if hostSide.MatchString(k) && webEditable(k) {
			t.Errorf("%s decides host mounts or runs but is editable from the web", k)
		}
	}
	for k := range webEditableKeys {
		if hostSide.MatchString(k) {
			t.Errorf("%s in webEditableKeys", k)
		}
	}
}
