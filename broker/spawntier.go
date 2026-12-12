package main

import (
	"fmt"
	"os"
	"regexp"
	"slices"
	"strings"
)

// Model tiers of spawned sessions (#109): phei's team_spawn names a tier
// (small, default, large) and the broker starts the session with the model and
// effort the stack set for it. SPAWN_TIER_SMALL, SPAWN_TIER_DEFAULT and
// SPAWN_TIER_LARGE are "model[:effort]" (Claude Code's --model and --effort) or
// "agent" for the agent's own settings. Local-model agents always keep the
// model chosen for them in the web UI.

var spawnTierNames = []string{"small", "default", "large"}

// spawnTierDefaults: Sonnet at low effort for mechanical work, the agent's own
// settings by default, Opus at high effort for the hard tasks.
var spawnTierDefaults = map[string]string{"small": "sonnet:low", "default": "agent", "large": "opus:high"}

// Model names and efforts as the relay accepts them (agents/inbox-relay.py start_flags).
var (
	tierModelRe  = regexp.MustCompile(`^[a-z][a-z0-9.-]{0,63}(\[1m\])?$`)
	tierEfforts  = []string{"low", "medium", "high", "xhigh", "max"}
	tierEnvNames = map[string]string{"small": "SPAWN_TIER_SMALL", "default": "SPAWN_TIER_DEFAULT", "large": "SPAWN_TIER_LARGE"}
)

// parseTier reads "model[:effort]", ":effort" or "agent".
func parseTier(v string) (StartOptions, error) {
	v = strings.TrimSpace(v)
	if v == "" || v == "agent" {
		return StartOptions{}, nil
	}
	model, effort, _ := strings.Cut(v, ":")
	if model != "" && !tierModelRe.MatchString(model) {
		return StartOptions{}, fmt.Errorf("invalid model %q", model)
	}
	if effort != "" && !slices.Contains(tierEfforts, effort) {
		return StartOptions{}, fmt.Errorf("invalid effort %q (one of %s)", effort, strings.Join(tierEfforts, ", "))
	}
	return StartOptions{Model: model, Effort: effort}, nil
}

// spawnTiersFromEnv is the tier table from the environment; a setting that
// does not parse keeps its default and is reported.
func spawnTiersFromEnv(getenv func(string) string) (map[string]StartOptions, []error) {
	if getenv == nil {
		getenv = os.Getenv
	}
	out := map[string]StartOptions{}
	var errs []error
	for _, tier := range spawnTierNames {
		v := getenv(tierEnvNames[tier])
		if v == "" {
			v = spawnTierDefaults[tier]
		}
		o, err := parseTier(v)
		if err != nil {
			errs = append(errs, fmt.Errorf("%s: %w; using %q", tierEnvNames[tier], err, spawnTierDefaults[tier]))
			o, _ = parseTier(spawnTierDefaults[tier])
		}
		out[tier] = o
	}
	return out, errs
}

// spawnOptions are the start options of a spawned session of agent on tier
// ("" is default); nil means the agent's own settings.
func (b *Broker) spawnOptions(agent, tier string) (*StartOptions, error) {
	if tier == "" {
		tier = "default"
	}
	if !slices.Contains(spawnTierNames, tier) {
		return nil, fmt.Errorf("tier is one of %s", strings.Join(spawnTierNames, ", "))
	}
	if b.llm.IsLocal(agent) {
		return nil, nil
	}
	tiers := b.spawnTiers
	if tiers == nil {
		tiers, _ = spawnTiersFromEnv(func(string) string { return "" })
	}
	o := tiers[tier]
	if o.Model == "" && o.Effort == "" {
		return nil, nil
	}
	return &o, nil
}
