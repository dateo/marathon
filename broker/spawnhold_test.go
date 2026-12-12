package main

import (
	"strings"
	"testing"
	"time"
)

func TestSpawnHold(t *testing.T) {
	b := &Broker{spawnWindowMax: 90}
	now := time.Now()
	window := func(used float64, reset time.Duration) *UsageReport {
		return &UsageReport{updated: now, Limits: map[string]limitWindow{
			"five_hour": {Utilization: used, ResetsAt: now.Add(reset).Format(time.RFC3339)}}}
	}
	b.usage.agents = map[string]*UsageReport{
		"claude-1": window(94, 2*time.Hour),
		"claude-2": window(95, time.Hour),
		"claude-3": window(40, time.Hour),
		"claude-4": window(99, -time.Minute), // reset since its report
	}
	team := pheiTeam{Name: "shop", Agents: []string{"claude-1", "claude-2", "claude-3", "claude-local-1", "worker:box"}}
	msg := b.spawnHold("claude-1", team, now)
	if !strings.Contains(msg, "claude-1's 5-hour plan window is 94 % used (resets in 2 h)") ||
		!strings.Contains(msg, "start the session on claude-3 or claude-local-1 instead") {
		t.Fatalf("hold: %q", msg)
	}
	if msg := b.spawnHold("claude-3", team, now); msg != "" {
		t.Fatalf("room left, but held: %q", msg)
	}
	if msg := b.spawnHold("claude-4", team, now); msg != "" {
		t.Fatalf("a reset window held: %q", msg)
	}
	if msg := b.spawnHold("claude-2", pheiTeam{Name: "solo", Agents: []string{"claude-2", "claude-1"}}, now); !strings.Contains(msg, "no other agent of team solo has room") {
		t.Fatalf("no room anywhere: %q", msg)
	}
	b.usage.agents["claude-1"].updated = now.Add(-time.Hour)
	if msg := b.spawnHold("claude-1", team, now); msg != "" {
		t.Fatalf("a stale report held: %q", msg)
	}
	b.spawnWindowMax = 0
	if msg := b.spawnHold("claude-2", team, now); msg != "" {
		t.Fatalf("off, but held: %q", msg)
	}
	for v, want := range map[string]float64{"": 90, "off": 0, "80": 80, "75%": 75, "x": 90, "120": 90} {
		got, _ := spawnWindowFromEnv(func(string) string { return v })
		if got != want {
			t.Errorf("SPAWN_WINDOW_MAX=%q: %v, want %v", v, got, want)
		}
	}
}
