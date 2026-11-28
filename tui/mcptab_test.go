package main

import (
	"encoding/json"
	"regexp"
	"strings"
	"testing"
)

var ansiRe = regexp.MustCompile(`\x1b\[[0-9;]*m`)

func TestMCPTabView(t *testing.T) {
	m := newModel("..")
	m.w, m.h = 150, 40
	m.tab = tabMCP
	c, hash, err := loadMCPConfig("..")
	if err != nil {
		t.Fatal(err)
	}
	m.mcpCfg, m.mcpHash = c, hash
	var st mcpStatusResp
	_ = json.Unmarshal([]byte(`{"agents":[
	 {"agent":"claude-1","checkedAt":1,"managed":true,"servers":[
	  {"name":"gitlab","status":"connected","source":"stack"},
	  {"name":"sonarqube","status":"failed","detail":"Failed to connect","source":"stack"},
	  {"name":"jira","target":"https://jira.example.org/mcp","transport":"http","status":"needs_auth","source":"agent"}]},
	 {"agent":"claude-2","checkedAt":1,"managed":false,"servers":[{"name":"gitlab","status":"connected","source":"stack"}]}],
	 "olderRelays":["claude-3"]}`), &st)
	m.mcpStatus = &st
	for i, s := range c.Servers {
		if s.Name == "sonarqube" {
			m.mcpCur = i
		}
	}
	out := ansiRe.ReplaceAllString(m.viewMCP(30), "")
	t.Log("\n" + out)
	for _, want := range []string{"Server", "claude-1", "claude-2", "phei", "gitlab", "sonarqube", "Added inside agents", "jira",
		"Failed to connect", "does not see the stack list", "claude-3: relay too old"} {
		if !strings.Contains(out, want) {
			t.Errorf("view lacks %q", want)
		}
	}
	rows := m.mcpRows()
	if len(rows) != len(c.Servers)+1 || rows[len(rows)-1].agent != "claude-1" || rows[len(rows)-1].stack != -1 {
		t.Fatalf("rows %+v", rows)
	}
}

func TestMCPFormValues(t *testing.T) {
	v := &mcpFormValues{Name: "docs", Type: "http", URL: " http://docs:9000/mcp ", Headers: "Authorization: Bearer ${K}", Enabled: true}
	s, err := v.server()
	if err != nil || s.Config["url"] != "http://docs:9000/mcp" || s.Config["headers"].(map[string]any)["Authorization"] != "Bearer ${K}" {
		t.Fatalf("%+v %v", s, err)
	}
	v = &mcpFormValues{Name: "local", Type: "stdio", Command: "my-mcp", Args: "--a --b", Env: "API=http://x:1/y"}
	s, err = v.server()
	if err != nil || len(s.Config["args"].([]any)) != 2 || s.Config["env"].(map[string]any)["API"] != "http://x:1/y" {
		t.Fatalf("%+v %v", s, err)
	}
	if _, err := (&mcpFormValues{Name: "x", Type: "http"}).server(); err == nil {
		t.Fatal("http without URL accepted")
	}
}
