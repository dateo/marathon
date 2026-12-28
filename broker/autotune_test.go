package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func autoBroker(t *testing.T, fp *fakePlaybookPhei) *Broker {
	t.Helper()
	srv := httptest.NewServer(fp)
	t.Cleanup(srv.Close)
	b := &Broker{phei: newPheiSource(srv.URL, "phei-admin"), ledger: newTeamLedger(""), suggestions: newSuggestionStore("")}
	b.ledger.Teams["t_000000000000000a"] = &ledgerTeam{Name: "shop", Playbook: tunePB}
	b.ledger.Teams["t_000000000000000b"] = &ledgerTeam{Name: "docs", Playbook: tunePB}
	return b
}

func (b *Broker) openTier(kind, tier string) {
	before := baseRules
	after := withKindRule(baseRules, kind, tier, nil)
	b.suggestions.refresh([]draft{{Key: "pb:" + tunePB + ":kind:" + kind + ":tier", Type: "tier", Playbook: tunePB, Kind: kind, Tier: tier,
		Title: fmt.Sprintf("Use %s for %q tasks", tier, kind), Why: "it held up.", Before: tuneChange{Rules: &before}, After: tuneChange{Rules: &after}}}, time.Now())
}

func (b *Broker) items(state string) []suggestion {
	var out []suggestion
	for _, it := range b.suggestions.Items {
		if it.State == state {
			out = append(out, *it)
		}
	}
	return out
}

func TestAutoTuneAppliesOncePerDay(t *testing.T) {
	fp := &fakePlaybookPhei{rules: baseRules, ver: 3}
	b := autoBroker(t, fp)
	b.openTier("docs", "small")
	b.ledger.mu.Lock()
	scopes := b.ledger.playbookTeams()
	b.ledger.mu.Unlock()
	in := tuneInput{Now: time.Now()}

	// Only one team of the playbook is in auto: nothing happens.
	b.suggestions.Modes["t_000000000000000a"] = tuneAuto
	b.autoTune(t.Context(), scopes, in)
	if fp.puts != 0 {
		t.Fatalf("applied with a team in suggest: %d", fp.puts)
	}
	b.suggestions.Modes["t_000000000000000b"] = tuneAuto
	b.autoTune(t.Context(), scopes, in)
	ap := b.items(sugApplied)
	if fp.puts != 1 || len(ap) != 1 || !ap[0].Auto || ap[0].By != "tuner" || ap[0].Watch != watching || ap[0].Version != 4 {
		t.Fatalf("applied: %d %+v", fp.puts, ap)
	}
	if !strings.Contains(fp.notes[0], "automatic mode") || len(fp.reports) != 1 || !strings.Contains(fp.reports[0], "Team tuner applied a change") {
		t.Fatalf("leaders and user told: %q %q", fp.notes, fp.reports)
	}
	// A second suggestion on the same playbook waits a day.
	fp.rules = baseRules
	b.openTier("bug", "small")
	b.autoTune(t.Context(), scopes, in)
	if fp.puts != 1 {
		t.Fatalf("a second change the same day: %d", fp.puts)
	}
	b.autoTune(t.Context(), scopes, tuneInput{Now: time.Now().Add(25 * time.Hour)})
	if fp.puts != 2 {
		t.Fatalf("the next day: %d", fp.puts)
	}
}

func TestAutoTuneWatchesWhatItApplied(t *testing.T) {
	for _, c := range []struct {
		held      int
		watch     string
		state     string
		reportHas string
	}{{5, watchUndone, sugUndone, "held up on 5 of 8 docs tasks since (62 %)"}, {7, watchHeld, sugApplied, ""}} {
		after := withKindRule(baseRules, "docs", "small", nil)
		fp := &fakePlaybookPhei{rules: after, ver: 4}
		b := autoBroker(t, fp)
		b.openTier("docs", "small")
		var id string
		for k, it := range b.suggestions.Items {
			id = k
			it.State, it.Auto, it.Watch, it.By, it.Decided = sugApplied, true, watching, "tuner", time.Now().Add(-48*time.Hour)
		}
		for i := range 8 {
			status := "done"
			if i >= c.held {
				status = "failed"
			}
			k := fmt.Sprintf("k_%016x", i+1)
			b.ledger.Tasks[k] = ledgerTask{ID: k, Team: "t_000000000000000a", Kind: "docs", Tier: "small", SpawnAgent: "claude-2", Status: status,
				Created: time.Now().Add(-time.Hour), FinishedAt: time.Now().Add(-time.Duration(i) * time.Minute)}
		}
		b.ledger.mu.Lock()
		scopes := b.ledger.playbookTeams()
		b.ledger.mu.Unlock()
		b.autoTune(t.Context(), scopes, tuneInput{Now: time.Now()})
		it := b.suggestions.Items[id]
		if it.Watch != c.watch || it.State != c.state {
			t.Fatalf("held %d: %+v", c.held, it)
		}
		if c.reportHas != "" && (len(fp.reports) != 1 || !strings.Contains(fp.reports[0], c.reportHas) || !sameJSON(fp.rules, baseRules)) {
			t.Fatalf("undo: %q %s", fp.reports, rulesJSON(&fp.rules))
		}
		if c.reportHas == "" && fp.puts != 0 {
			t.Fatalf("held: saved %d", fp.puts)
		}
	}
}

func TestTuningMode(t *testing.T) {
	fp := &fakePlaybookPhei{rules: baseRules, ver: 3}
	b := autoBroker(t, fp)
	b.openTier("docs", "small")
	b.suggestions.tuned = time.Now()
	put := func(team, body string) int {
		req := httptest.NewRequest(http.MethodPut, "/", strings.NewReader(body))
		req.SetPathValue("team", team)
		w := httptest.NewRecorder()
		b.handleTuningMode(w, req)
		return w.Code
	}
	if put("t_000000000000000a", `{"mode":"fast"}`) != http.StatusBadRequest || put("t_00000000000000ff", `{"mode":"off"}`) != http.StatusNotFound {
		t.Fatal("bad mode or team accepted")
	}
	list := func(team string) (mode string, open int) {
		b.suggestions.tuned = time.Now()
		req := httptest.NewRequest(http.MethodGet, "/", nil)
		req.SetPathValue("team", team)
		w := httptest.NewRecorder()
		b.handleSuggestions(w, req)
		var out struct {
			Mode string
			Open []suggestion
		}
		_ = json.Unmarshal(w.Body.Bytes(), &out)
		return out.Mode, len(out.Open)
	}
	if m, n := list("t_000000000000000a"); m != tuneSuggest || n != 1 {
		t.Fatalf("default: %s %d", m, n)
	}
	if put("t_000000000000000a", `{"mode":"off"}`) != http.StatusOK {
		t.Fatal("off refused")
	}
	if m, n := list("t_000000000000000a"); m != tuneOff || n != 0 {
		t.Fatalf("off hides: %s %d", m, n)
	}
	if _, n := list("t_000000000000000b"); n != 1 {
		t.Fatalf("the other team still sees it: %d", n)
	}
	// Drafts of a playbook whose teams are all off are dropped.
	b.suggestions.Modes["t_000000000000000b"] = tuneOff
	ds := b.suggestions.withoutOff([]draft{{Playbook: tunePB}, {Team: "t_000000000000000c"}}, map[string][]string{tunePB: {"t_000000000000000a", "t_000000000000000b"}})
	if len(ds) != 1 || ds[0].Team != "t_000000000000000c" {
		t.Fatalf("withoutOff: %+v", ds)
	}
	if put("t_000000000000000a", `{"mode":"suggest"}`) != http.StatusOK || b.suggestions.Modes["t_000000000000000a"] != "" {
		t.Fatalf("suggest is the default and not stored: %v", b.suggestions.Modes)
	}
}

func TestWeeklyTunerLine(t *testing.T) {
	s := newSuggestionStore("")
	from := time.Date(2026, 12, 21, 0, 0, 0, 0, time.UTC)
	s.Items["a"] = &suggestion{Title: `Use small for "docs" tasks`, State: sugApplied, By: "tuner", Decided: from.Add(24 * time.Hour)}
	s.Items["b"] = &suggestion{Title: "Raise spawn seats of team shop from 3 to 4", State: sugUndone, By: "ada@example.org", Decided: from.Add(48 * time.Hour)}
	s.Items["c"] = &suggestion{Title: "Dismissed", State: sugDismissed, Decided: from.Add(time.Hour)}
	s.Items["d"] = &suggestion{Title: "Last week", State: sugApplied, Decided: from.Add(-time.Hour)}
	got := s.week(from, from.AddDate(0, 0, 7))
	if strings.Join(got, "; ") != `applied Use small for "docs" tasks (by the tuner); undone Raise spawn seats of team shop from 3 to 4 (by ada@example.org)` {
		t.Fatalf("week: %q", got)
	}
	text := weeklyText(weekFigures{From: from, To: from.AddDate(0, 0, 7), Tasks: 1, Done: 1, Tuned: got}, weekFigures{})
	if !strings.Contains(text, "\nTeam tuner: applied Use small") {
		t.Fatalf("text: %s", text)
	}
}
