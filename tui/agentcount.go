package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
)

// The number of agents: AGENT_COUNT (claude-1 … claude-N) and
// LOCAL_AGENT_COUNT (claude-local-1 … claude-local-M) in .env, which
// scripts/agents-config.py turns into compose.agents.yaml when the
// configuration is applied (scripts/up.sh). An install from before has
// COMPOSE_PROFILES=instances-N instead.

const (
	agentCountKey      = "AGENT_COUNT"
	localAgentCountKey = "LOCAL_AGENT_COUNT"
	maxAgents          = 64
)

var oldProfileRe = regexp.MustCompile(`^instances-(\d+)$`)

// agentCount is the configured number for key, with the defaults of
// scripts/agents-config.py.
func agentCount(env *EnvFile, key string) int {
	if env != nil {
		if v, ok := env.Get(key); ok && strings.TrimSpace(v) != "" {
			if n, err := strconv.Atoi(strings.TrimSpace(v)); err == nil {
				return n
			}
		}
		if key == agentCountKey {
			if v, _ := env.Get("COMPOSE_PROFILES"); oldProfileRe.MatchString(v) {
				n, _ := strconv.Atoi(oldProfileRe.FindStringSubmatch(v)[1])
				return n
			}
		}
	}
	if key == localAgentCountKey {
		return 1
	}
	return 2
}

// agentName is the service that adding to key creates, or removing drops, at n.
func agentName(key string, n int) string {
	if key == localAgentCountKey {
		return fmt.Sprintf("claude-local-%d", n)
	}
	return fmt.Sprintf("claude-%d", n)
}

// changeAgentCount adds delta to key in env (not saved) and says what that
// does, or why not.
func changeAgentCount(env *EnvFile, key string, delta int) (string, error) {
	if env == nil {
		return "", fmt.Errorf("there is no .env; run the setup guide first")
	}
	n := agentCount(env, key)
	next := n + delta
	switch {
	case next < 0:
		return "", fmt.Errorf("there is no %s to remove", strings.TrimSuffix(agentName(key, 1), "-1"))
	case next > maxAgents:
		return "", fmt.Errorf("at most %d agents of a kind", maxAgents)
	}
	env.Set(key, strconv.Itoa(next))
	if delta > 0 {
		return "Added " + agentName(key, next), nil
	}
	return "Removed " + agentName(key, n) + " (its login and sessions stay in its volumes)", nil
}

// agentsConfigStep writes compose.agents.yaml (scripts/agents-config.py):
// docker compose build and up need it.
func agentsConfigStep() Step {
	return Step{Label: "Writing the agent services", Args: []string{"python3", "scripts/agents-config.py"}}
}

// ensureAgentsFile writes compose.agents.yaml when an install has none yet, or
// .env does not name it in COMPOSE_FILE (an install from before the agents
// were generated): docker compose config, and so the Containers tab, needs it.
func ensureAgentsFile(root string) error {
	env, err := LoadEnv(filepath.Join(root, ".env"))
	if err != nil {
		return nil // no .env: the setup guide comes first
	}
	files, _ := env.Get("COMPOSE_FILE")
	if _, err := os.Stat(filepath.Join(root, "compose.agents.yaml")); err == nil && strings.Contains(files, "compose.agents.yaml") {
		return nil
	}
	cmd := exec.Command("python3", "scripts/agents-config.py")
	cmd.Dir = root
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("scripts/agents-config.py: %v: %s", err, strings.TrimSpace(string(out)))
	}
	return nil
}
