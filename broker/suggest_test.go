package main

import (
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"
)

func limitsIn(now time.Time, w map[string][2]float64) map[string]limitWindow {
	out := map[string]limitWindow{}
	for k, v := range w { // v: utilization in %, hours until the reset
		out[k] = limitWindow{Utilization: v[0], ResetsAt: now.Add(time.Duration(v[1] * float64(time.Hour))).Format(time.RFC3339)}
	}
	return out
}

func TestSuggestAgentTightestWindowCounts(t *testing.T) {
	now := time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)
	reports := map[string]*UsageReport{
		// claude-1: lots of 5 h headroom, but its week is nearly spent (0.52 %/h).
		"claude-1": {Limits: limitsIn(now, map[string][2]float64{"five_hour": {40, 1}, "seven_day": {50, 96}}), updated: now},
		// claude-2: 5 h almost used, but the tightest window still leaves more (0.67 %/h).
		"claude-2": {Limits: limitsIn(now, map[string][2]float64{"five_hour": {90, 4}, "seven_day": {20, 120}}), updated: now},
	}
	agent, why := suggestAgent([]string{"claude-1", "claude-2", "claude-local-1"}, reports, now)
	if agent != "claude-2" {
		t.Fatalf("suggested %q (%s)", agent, why)
	}
	if why != "suggested: most usage left before its reset (80 % of 7 d, resets in 5 d)" {
		t.Fatalf("why %q", why)
	}
}

func TestSuggestAgentWithoutUsableData(t *testing.T) {
	now := time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)
	stale := map[string]*UsageReport{
		"claude-2": {Limits: limitsIn(now, map[string][2]float64{"five_hour": {0, 1}}), updated: now.Add(-time.Hour)},
	}
	if agent, why := suggestAgent([]string{"claude-1", "claude-2"}, stale, now); agent != "claude-1" || why != "" {
		t.Fatalf("no fresh data: %q %q, want the first agent and no note", agent, why)
	}
	// A window whose reset has passed is open again.
	reset := map[string]*UsageReport{
		"claude-1": {Limits: limitsIn(now, map[string][2]float64{"five_hour": {10, 2}}), updated: now},
		"claude-2": {Limits: limitsIn(now, map[string][2]float64{"five_hour": {100, -1}}), updated: now},
	}
	if agent, _ := suggestAgent([]string{"claude-1", "claude-2"}, reset, now); agent != "claude-2" {
		t.Fatalf("a reset window: %q", agent)
	}
}

// New session starts on the suggested agent and says why; an agent in the link
// (New session on claude-1) wins without a note.
func TestNewSessionStartsOnTheSuggestion(t *testing.T) {
	h := newHarness(t)
	now := time.Now()
	h.b.store.mu.Lock()
	h.b.store.relaySeen["claude-1"], h.b.store.relaySeen["claude-2"] = now, now
	h.b.store.mu.Unlock()
	h.b.usage.agents = map[string]*UsageReport{
		"claude-1": {Limits: limitsIn(now, map[string][2]float64{"five_hour": {95, 3}}), updated: now},
		"claude-2": {Limits: limitsIn(now, map[string][2]float64{"five_hour": {10, 3}}), updated: now},
	}
	_, out := uiCall(t, h, http.MethodGet, "/api/new-session", nil)
	if out["agent"] != "claude-2" || !strings.Contains(fmt.Sprint(out["a2ui"]), "suggested: most usage left before its reset") {
		t.Fatalf("suggestion: agent %v", out["agent"])
	}
	_, out = uiCall(t, h, http.MethodGet, "/api/new-session?agent=claude-1", nil)
	if out["agent"] != "claude-1" || strings.Contains(fmt.Sprint(out["a2ui"]), "suggested:") {
		t.Fatalf("chosen in the link: agent %v", out["agent"])
	}
}
