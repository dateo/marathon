package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestEnvRoundTripAndSet(t *testing.T) {
	src := "# comment\nA=1\n\nB=\"two words\"\nC='x y' \nD=plain # note\nA=override\n"
	e := ParseEnv("x", src)
	if e.String() != src {
		t.Fatalf("round trip changed file:\n%q", e.String())
	}
	if v, _ := e.Get("A"); v != "override" {
		t.Fatalf("A=%q, want last definition", v)
	}
	if v, _ := e.Get("B"); v != "two words" {
		t.Fatalf("B=%q", v)
	}
	if v, _ := e.Get("D"); v != "plain" {
		t.Fatalf("D=%q", v)
	}
	e.Set("B", `say "hi" #1`)
	e.Set("NEW", "v")
	if v, _ := ParseEnv("x", e.String()).Get("B"); v != `say "hi" #1` {
		t.Fatalf("quoted value did not survive: %q", v)
	}
	if !strings.HasSuffix(e.String(), "NEW=v\n") || !strings.HasPrefix(e.String(), "# comment\nA=1\n") {
		t.Fatalf("unexpected layout:\n%s", e.String())
	}
}

func TestValidate(t *testing.T) {
	cases := map[[2]string]bool{
		{"SONARQUBE_URL", "https://https://sonar.example.org"}: false,
		{"SONARQUBE_URL", "https://sonar.example.org"}:         true,
		{"SENTRY_BASE_URL", "https://s.example.org/api/0/"}:    true,
		{"SENTRY_BASE_URL", "https://s.example.org/"}:          false,
		{"COMPOSE_PROFILES", "instances-3"}:                    false,
		{"AGENT_COUNT", "12"}:                                  true,
		{"AGENT_COUNT", "0"}:                                   true,
		{"AGENT_COUNT", "65"}:                                  false,
		{"LOCAL_AGENT_COUNT", "-1"}:                            false,
		{"LOCAL_AGENT_COUNT", "two"}:                           false,
		{"GITLAB_PERSONAL_ACCESS_TOKEN", "REPLACE_ME"}:         false,
		{"MCP_GATEWAY_KEY", randomHex(32)}:                     true,
	}
	for c, ok := range cases {
		if got := Validate("/", c[0], c[1]) == ""; got != ok {
			t.Errorf("Validate(%s=%s) ok=%v, want %v", c[0], c[1], got, ok)
		}
	}
}

func TestWizardApplyFromExample(t *testing.T) {
	dir := t.TempDir()
	example, err := os.ReadFile("../.env.example")
	if err != nil {
		t.Skip("no .env.example")
	}
	os.WriteFile(filepath.Join(dir, ".env.example"), example, 0o644)
	w := newWizard(dir, nil, 80)
	w.v.Instances, w.v.GitlabToken, w.v.SonarURL = "7", "glpat-secret", "https://sonar.example.org"
	if err := w.apply(dir); err != nil {
		t.Fatal(err)
	}
	info, _ := os.Stat(filepath.Join(dir, ".env"))
	if info.Mode().Perm() != 0o600 {
		t.Fatalf(".env mode %v", info.Mode().Perm())
	}
	env, _ := LoadEnv(filepath.Join(dir, ".env"))
	for k, want := range map[string]string{"AGENT_COUNT": "7", "COMPOSE_PROFILES": "agents", "GITLAB_PERSONAL_ACCESS_TOKEN": "glpat-secret"} {
		if v, _ := env.Get(k); v != want {
			t.Errorf("%s=%q want %q", k, v, want)
		}
	}
	if k, _ := env.Get("MCP_GATEWAY_KEY"); len(k) != 64 {
		t.Errorf("gateway key not generated: %q", k)
	}
	if !strings.Contains(env.String(), "# Private MCP backends") {
		t.Error("comments from .env.example lost")
	}
}

func TestBaseImages(t *testing.T) {
	p := filepath.Join(t.TempDir(), "Dockerfile")
	os.WriteFile(p, []byte("ARG DOCKER_REGISTRY=docker.io\nFROM --platform=$X ${DOCKER_REGISTRY}/golang:1 AS build\nFROM build\nFROM node:22-slim\nFROM ${BASE}\n"), 0o644)
	if got := baseImages(p, nil); strings.Join(got, ",") != "docker.io/golang:1,node:22-slim" {
		t.Fatalf("defaults: got %v", got)
	}
	if got := baseImages(p, map[string]string{"DOCKER_REGISTRY": "docker.io"}); strings.Join(got, ",") != "docker.io/golang:1,node:22-slim" {
		t.Fatalf("override: got %v", got)
	}
}
