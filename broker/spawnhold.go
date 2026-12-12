package main

import (
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"
)

// Spawns wait while an agent's plan window is nearly spent (#108): a leader
// that spawns on an agent whose 5-hour window is at or above SPAWN_WINDOW_MAX
// percent is told no, with the team's agents that still have room (local-model
// agents have no plan window). The leader spawns there or waits.

const spawnWindowDefault = 90.0

// spawnWindowFromEnv reads SPAWN_WINDOW_MAX: a percent (default 90), or
// "off" or 0 for no hold.
func spawnWindowFromEnv(getenv func(string) string) (float64, error) {
	if getenv == nil {
		getenv = os.Getenv
	}
	v := strings.TrimSpace(getenv("SPAWN_WINDOW_MAX"))
	switch v {
	case "":
		return spawnWindowDefault, nil
	case "off":
		return 0, nil
	}
	n, err := strconv.ParseFloat(strings.TrimSuffix(v, "%"), 64)
	if err != nil || n < 0 || n > 100 {
		return spawnWindowDefault, fmt.Errorf("SPAWN_WINDOW_MAX=%q is no percent (0 to 100, or off); using %.0f", v, spawnWindowDefault)
	}
	return n, nil
}

// windowUse is how much of agent's 5-hour window is used and when it
// resets, from a fresh usage report; ok is false without one.
func (b *Broker) windowUse(agent string, now time.Time) (used float64, resets time.Time, ok bool) {
	b.usage.mu.Lock()
	defer b.usage.mu.Unlock()
	rep := b.usage.agents[agent]
	if rep == nil || now.Sub(rep.updated) > usageFresh {
		return 0, time.Time{}, false
	}
	w, found := rep.Limits["five_hour"]
	if !found {
		return 0, time.Time{}, false
	}
	at, err := time.Parse(time.RFC3339, w.ResetsAt)
	if err == nil && !at.After(now) {
		return 0, at, true // reset since the report
	}
	return w.Utilization, at, true
}

// spawnHold says why a spawn on agent must wait, or "".
func (b *Broker) spawnHold(agent string, team pheiTeam, now time.Time) string {
	max := b.spawnWindowMax
	if max <= 0 {
		return ""
	}
	used, resets, ok := b.windowUse(agent, now)
	if !ok || used < max {
		return ""
	}
	var room []string
	for _, a := range team.Agents {
		if a == agent || strings.HasPrefix(a, "worker:") {
			continue
		}
		if u, _, ok := b.windowUse(a, now); !ok || u < max {
			room = append(room, a)
		}
	}
	msg := fmt.Sprintf("%s's 5-hour plan window is %.0f %% used", agent, used)
	if !resets.IsZero() {
		msg += " (resets in " + untilLabel(resets.Sub(now)) + ")"
	}
	if len(room) == 0 {
		return msg + ", and no other agent of team " + team.Name + " has room: wait until it resets"
	}
	return msg + ": start the session on " + strings.Join(room, " or ") + " instead, or wait until it resets"
}
