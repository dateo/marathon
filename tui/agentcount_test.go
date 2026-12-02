package main

import (
	"strings"
	"testing"
)

func TestAgentCountDefaultsAndOldProfile(t *testing.T) {
	if n := agentCount(nil, agentCountKey); n != 2 {
		t.Fatalf("default agents %d", n)
	}
	if n := agentCount(nil, localAgentCountKey); n != 1 {
		t.Fatalf("default local agents %d", n)
	}
	old := ParseEnv("/x/.env", "COMPOSE_PROFILES=instances-4\n")
	if n := agentCount(old, agentCountKey); n != 4 {
		t.Fatalf("from COMPOSE_PROFILES: %d", n)
	}
	env := ParseEnv("/x/.env", "COMPOSE_PROFILES=agents\nAGENT_COUNT=9\nLOCAL_AGENT_COUNT=0\n")
	if agentCount(env, agentCountKey) != 9 || agentCount(env, localAgentCountKey) != 0 {
		t.Fatal("counts from .env")
	}
}

func TestChangeAgentCount(t *testing.T) {
	env := ParseEnv("/x/.env", "# agents\nAGENT_COUNT=5\nLOCAL_AGENT_COUNT=0\n")
	what, err := changeAgentCount(env, agentCountKey, 1)
	if err != nil || what != "Added claude-6" {
		t.Fatalf("%q %v", what, err)
	}
	if v, _ := env.Get(agentCountKey); v != "6" {
		t.Fatalf("AGENT_COUNT=%s", v)
	}
	what, err = changeAgentCount(env, agentCountKey, -1)
	if err != nil || !strings.HasPrefix(what, "Removed claude-6") {
		t.Fatalf("%q %v", what, err)
	}
	if _, err := changeAgentCount(env, localAgentCountKey, -1); err == nil {
		t.Fatal("removed a local agent below zero")
	}
	what, _ = changeAgentCount(env, localAgentCountKey, 1)
	if what != "Added claude-local-1" || !strings.HasPrefix(env.String(), "# agents\nAGENT_COUNT=5\n") {
		t.Fatalf("%q\n%s", what, env.String())
	}
	full := ParseEnv("/x/.env", "AGENT_COUNT=64\n")
	if _, err := changeAgentCount(full, agentCountKey, 1); err == nil {
		t.Fatal("went past the maximum")
	}
}
