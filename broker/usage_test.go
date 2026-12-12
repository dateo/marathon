package main

import (
	"context"
	"encoding/json"
	"math"
	"net/http"
	"testing"
	"time"
)

func TestPriceFor(t *testing.T) {
	cases := map[string]price{
		"claude-opus-5-5":            {4, 20, 5, 8, 0.20},
		"claude-opus-5":              {5, 25, 6.25, 10, 0.50},
		"claude-opus-4-5-20251101":   {5, 25, 6.25, 10, 0.50},
		"claude-opus-4-20250514":     {15, 75, 18.75, 30, 1.50},
		"claude-opus-4-1-20250805":   {15, 75, 18.75, 30, 1.50},
		"claude-sonnet-4-5-20250929": {3, 15, 3.75, 6, 0.30},
		"claude-fable-5-2":           {8, 40, 10, 16, 0.20},
		"claude-fable-5":             {10, 50, 12.5, 20, 1},
		"claude-haiku-5-5":           {0.10, 0.50, 0.125, 0.20, 0.01},
		"claude-haiku-5-5:long":      {0.50, 2.50, 0.625, 1, 0.05},
		"claude-haiku-4-5-20251001":  {1, 5, 1.25, 2, 0.10},
		"claude-opus-5-5:fast":       {8, 40, 10, 16, 0.40},
		"claude-sonnet-5-5:long":     {2, 10, 2.5, 4, 0.10}, // only Haiku 5.5 has long-prompt rates
	}
	for model, want := range cases {
		got, ok := priceFor(model)
		if !ok || got != want {
			t.Errorf("priceFor(%q) = %v %v, want %v", model, got, ok, want)
		}
	}
	for _, model := range []string{"claude-opus-55", "gpt-4", "claude-"} {
		if _, ok := priceFor(model); ok {
			t.Errorf("priceFor(%q) should be unknown", model)
		}
	}
}

func TestModelLabel(t *testing.T) {
	cases := map[string]string{
		"claude-opus-4-5-20251101": "Opus 4.5",
		"claude-opus-5-5:fast":     "Opus 5.5 fast",
		"claude-haiku-5-5:long":    "Haiku 5.5",
		"claude-opus-4-20250514":   "Opus 4",
		"claude-sonnet-5":          "Sonnet 5",
		"claude-new-9":             "New 9",
	}
	for in, want := range cases {
		if got := modelLabel(in); got != want {
			t.Errorf("modelLabel(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestUsageReportAndAggregate(t *testing.T) {
	h := newHarness(t)
	hour := time.Now().Unix() / 3600 * 3600
	report := map[string]any{
		"agent": "claude-1", "identity": map[string]string{"email": "a@example.com"},
		"rows": [][]any{
			{hour, "claude-opus-5-5", "s1", 1000, 2_000_000, 1_000_000, 0, 10_000_000, 7},
			{hour - 3600, "claude-haiku-5-5:long", "s1", 200_000, 0, 0, 0, 0, 1},
			{hour - 40*86400, "claude-opus-5-5", "old", 1, 1, 0, 0, 0, 1}, // outside the window
			{hour, "claude-unknown-1", "s2", 0, 500, 0, 0, 0, 1},
		},
		"sessions": map[string]any{"s1": map[string]string{"title": "Fix the login", "cwd": "/w/app"}},
		"plan":     map[string]string{"subscriptionType": "max"},
		"limits":   map[string]any{"five_hour": map[string]any{"utilization": 42.0, "resets_at": "2026-11-27T18:00:00Z"}},
	}
	if resp, _ := h.post(context.Background(), h.hook.URL, "/relay/usage", "ui", report, nil); resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("UI token on the hook listener: %d", resp.StatusCode)
	}
	if resp, _ := h.post(context.Background(), h.hook.URL, "/relay/usage", "hook", map[string]any{"agent": "claude-9"}, hdr); resp.StatusCode != http.StatusForbidden {
		t.Fatalf("another agent's report: %d", resp.StatusCode)
	}
	if resp, _ := h.post(context.Background(), h.hook.URL, "/relay/usage", "hook", report, nil); resp.StatusCode != http.StatusNoContent {
		t.Fatalf("report: %d", resp.StatusCode)
	}

	req, _ := http.NewRequest(http.MethodGet, h.ui.URL+"/api/usage?tz=60", nil)
	req.Header.Set("Authorization", "Bearer ui")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var out struct {
		Days   []string
		Agents []struct {
			Agent     string
			Connected bool
			Limits    map[string]limitWindow
		}
		Daily []struct {
			D     int
			Agent string
			Model string
			In    int64
			Out   int64
			Cost  float64
		}
		Hourly   map[string][][]float64
		Sessions []struct {
			ID, Title, Model string
			Days             [][]float64
		}
		Unpriced []string
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		t.Fatal(err)
	}
	if len(out.Days) != usageDays || len(out.Agents) != 1 || !out.Agents[0].Connected || out.Agents[0].Limits["five_hour"].Utilization != 42 {
		t.Fatalf("agents/days: %+v %d", out.Agents, len(out.Days))
	}
	costs := map[string]float64{}
	for _, d := range out.Daily {
		costs[d.Model] += d.Cost
	}
	// Opus 5.5: 1000×$4 + 2M×$20 + 1M×$5 (5m write) + 10M×$0.20 per MTok = 0.004 + 40 + 5 + 2.
	if math.Abs(costs["Opus 5.5"]-47.004) > 1e-6 {
		t.Errorf("Opus 5.5 cost %v", costs["Opus 5.5"])
	}
	// Haiku 5.5 over 100K tokens: 200K × $0.50 per MTok.
	if math.Abs(costs["Haiku 5.5"]-0.1) > 1e-6 {
		t.Errorf("Haiku 5.5 cost %v", costs["Haiku 5.5"])
	}
	if len(out.Unpriced) != 1 || out.Unpriced[0] != "claude-unknown-1" {
		t.Errorf("unpriced %v", out.Unpriced)
	}
	last := out.Hourly["claude-1"][23]
	if last[1] != 2_000_500 || math.Abs(last[3]-47.004) > 1e-6 {
		t.Errorf("last hour %v", last)
	}
	var s1 *struct {
		ID, Title, Model string
		Days             [][]float64
	}
	for i := range out.Sessions {
		if out.Sessions[i].ID == "s1" {
			s1 = &out.Sessions[i]
		}
		if out.Sessions[i].ID == "old" {
			t.Error("a session older than the window is listed")
		}
	}
	if s1 == nil || s1.Title != "Fix the login" || s1.Model != "Opus 5.5" {
		t.Fatalf("session s1: %+v", s1)
	}
}
