package main

import (
	"context"
	"time"
)

// The container operations and their status words, shared by the Containers tab
// and the host worker (stackctl serve) that runs the same operations for the web
// UI. One definition, so the terminal and the browser always agree.

// claudeEnv resolves CLAUDE_CODE_VERSION=latest to the concrete version before a
// build: the npm install layer is cached by its build-arg value, so building with
// the literal "latest" would silently reuse the old version.
func claudeEnv(configured string) []string {
	if configured != "" && configured != "latest" {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	if v, err := LatestClaudeVersion(ctx); err == nil {
		return []string{"CLAUDE_CODE_VERSION=" + v}
	}
	return nil
}

// updateServiceSteps rebuilds (or pulls) the service's image and recreates every
// container that uses it.
func updateServiceSteps(snap Snapshot, st ServiceStatus, env []string) []Step {
	var group []string
	for _, s := range snap.Services {
		if s.Image == st.Image && !s.Orphan {
			group = append(group, s.Name)
		}
	}
	var steps []Step
	if st.Buildable {
		steps = append(steps, Step{Label: "Building " + st.Name, Args: []string{"docker", "compose", "build", "--pull", st.Name}, Env: env})
	} else {
		steps = append(steps, Step{Label: "Pulling " + st.Image, Args: append([]string{"docker", "compose", "pull"}, group...)})
	}
	return append(steps, Step{Label: "Recreating containers", Args: append([]string{"docker", "compose", "up", "-d"}, group...), Env: env})
}

func updateAllSteps(env []string) []Step {
	return []Step{
		agentsConfigStep(),
		{Label: "Pulling images", Args: []string{"docker", "compose", "pull", "--ignore-buildable"}},
		{Label: "Building images", Args: []string{"docker", "compose", "build", "--pull"}, Env: env},
		{Label: "Starting containers", Args: []string{"./scripts/up.sh"}, Env: env},
	}
}

func applySteps(env []string) []Step {
	return []Step{{Label: "Applying the configuration", Args: []string{"./scripts/up.sh"}, Env: env}}
}

func restartSteps(name string) []Step {
	return []Step{{Label: "Restarting " + name, Args: []string{"docker", "compose", "restart", name}}}
}

func logsSteps(name string) []Step {
	return []Step{{Label: "Reading logs", Args: []string{"docker", "compose", "logs", "--tail", "300", "--no-color", name}}}
}

// Badge is a status in words: tone (ok, warn, err, dim, info), a symbol for the
// terminal and the word itself. Never colour alone.
type Badge struct {
	Tone string `json:"tone"`
	Icon string `json:"icon"`
	Word string `json:"word"`
}

func imageBadge(st ServiceStatus, info UpdateInfo, checking bool) Badge {
	switch {
	case st.Orphan:
		return Badge{"warn", "", "Orphan: profile off"}
	case st.LocalImageID == "" && st.Buildable:
		return Badge{"err", "✗", "Not built"}
	case st.LocalImageID == "":
		return Badge{"err", "✗", "Not pulled"}
	case st.StaleContainer():
		return Badge{"warn", "↻", "Old image: recreate"}
	case info.Update:
		return Badge{"warn", "↑", "Update available"}
	case info.Err != "":
		return Badge{"dim", "?", "Not checked"}
	case info.Checked:
		return Badge{"ok", "✓", "Up to date"}
	case checking:
		return Badge{"dim", "", "Checking…"}
	default:
		return Badge{"dim", "·", "Not checked"}
	}
}

func stateBadge(st ServiceStatus) Badge {
	switch st.State {
	case "running":
		return Badge{"ok", "●", "Running"}
	case "":
		return Badge{"dim", "○", "Not created"}
	case "exited", "dead":
		return Badge{"err", "■", capitalize(st.State)}
	default:
		return Badge{"warn", "◐", capitalize(st.State)}
	}
}

func configBadge(st ServiceStatus) Badge {
	switch {
	case st.State == "":
		return Badge{"dim", "", "—"}
	case st.Orphan:
		return Badge{"warn", "", "Remove: apply"}
	case st.ConfigDrift():
		return Badge{"warn", "≠", "Changed: apply"}
	default:
		return Badge{"ok", "✓", "In sync"}
	}
}
