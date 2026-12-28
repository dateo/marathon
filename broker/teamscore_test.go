package main

import (
	"context"
	"encoding/json"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"
)

// usd2tokens is output tokens that cost usd at the fixtures' model price.
func usd2tokens(usd float64) Tokens {
	p, _ := priceFor("claude-opus-4-1")
	return Tokens{Out: int64(math.Round(usd / p.Out * 1e6))}
}

func near(a, b float64) bool { return math.Abs(a-b) < 1e-3 } // token counts round

// scoreFixture: a team led by lead1 for ten hours, then by lead2, with a
// done, a failed and a cancelled task in the period, one done before it, a
// later task on the done one's branch, and three held questions.
func scoreFixture(h0 time.Time) (*teamLedger, []*UsageReport) {
	h := func(hours float64) time.Time { return h0.Add(time.Duration(hours * float64(time.Hour))) }
	l := newTeamLedger("")
	l.History = true
	l.Teams["t1"] = &ledgerTeam{Name: "shop", Terms: []leaderTerm{
		{SessionID: "cc-lead1", Agent: "claude-1", How: "founded", Start: h(0), End: h(10)},
		{SessionID: "cc-lead2", Agent: "claude-2", How: "elected", Start: h(10)},
	}}
	l.Tasks = map[string]ledgerTask{
		"k_00000000000000aa": {ID: "k_00000000000000aa", Team: "t1", Status: "done", Tier: "small", Role: "builder", Check: "fail", Branch: "spawn/shop/a",
			Created: h(0), TakenAt: h(1), FinishedAt: h(3), Updated: h(3)},
		"k_00000000000000bb": {ID: "k_00000000000000bb", Team: "t1", Status: "failed", Role: "builder", Created: h(0), FinishedAt: h(4), Updated: h(4)},
		"k_00000000000000cc": {ID: "k_00000000000000cc", Team: "t1", Status: "cancelled", Created: h(0), FinishedAt: h(4), Updated: h(4)},
		"k_00000000000000dd": {ID: "k_00000000000000dd", Team: "t1", Status: "done", Created: h(-50), FinishedAt: h(-40), Updated: h(-40)},
		"k_00000000000000ee": {ID: "k_00000000000000ee", Team: "t1", Status: "assigned", Branch: "spawn/shop/a", Created: h(5), Updated: h(5)},
		"k_00000000000000ff": {ID: "k_00000000000000ff", Team: "t2", Status: "done", Created: h(0), FinishedAt: h(2), Updated: h(2)},
	}
	l.Questions = map[string]ledgerQuestion{
		"q1": {Team: "t1", By: "cc-lead1", Since: h(1), Until: h(1).Add(time.Minute), How: "answered"},
		"q2": {Team: "t1", By: "cc-lead1", Since: h(2), Until: h(2).Add(5 * time.Minute), How: "timeout"},
		"q3": {Team: "t1", By: "cc-lead2", Since: h(11)},
	}
	row := func(at time.Time, sess string, usd float64) usageRow {
		return usageRow{Hour: at.Unix(), Model: "claude-opus-4-1", Session: sess, Tokens: usd2tokens(usd)}
	}
	reps := []*UsageReport{{Agent: "claude-1", Rows: []usageRow{
		row(h(1), "s-a", 2), row(h(2), "s-b", 1), row(h(-45), "s-d", 7), row(h(1), "s-f", 4),
		row(h(2), "lead1", 1),  // leading
		row(h(12), "lead1", 3), // no longer leading
		row(h(12), "lead2", 1), // leading
		row(h(3), "other", 5),  // not in the team
	}, Sessions: map[string]sessionMeta{
		"s-a": {Task: "k_00000000000000aa"}, "s-b": {Task: "k_00000000000000bb"},
		"s-d": {Task: "k_00000000000000dd"}, "s-f": {Task: "k_00000000000000ff"},
	}}}
	return l, reps
}

func TestScoreTeam(t *testing.T) {
	h0 := time.Date(2026, 12, 20, 8, 0, 0, 0, time.UTC)
	l, reps := scoreFixture(h0)
	s := l.scoreTeam(reps, "t1", h0, h0.Add(24*time.Hour))

	if s.Name != "shop" || !s.History || s.Done != 1 || s.Failed != 1 || s.Cancelled != 1 {
		t.Fatalf("counts: %+v", s)
	}
	if !near(s.DoneCost, 2) || !near(s.FailedCost, 1) || !near(s.LeaderCost, 2) {
		t.Fatalf("costs: done %v failed %v leader %v", s.DoneCost, s.FailedCost, s.LeaderCost)
	}
	// (2 done + 1 failed + 2 leader) per 1 done task; the leader is 2 of 5.
	if !near(float64(s.PerDone), 5) || !near(float64(s.LeaderShare), 0.4) || !near(float64(s.DoneRate), 0.5) {
		t.Fatalf("ratios: %v %v %v", s.PerDone, s.LeaderShare, s.DoneRate)
	}
	if !near(float64(s.LeadTime), 3*3600) || !near(float64(s.WorkTime), 2*3600) {
		t.Fatalf("times: lead %v work %v", s.LeadTime, s.WorkTime)
	}
	if !near(float64(s.QuestionWait), 180) || s.Holds["answered"] != 1 || s.Holds["timeout"] != 1 || s.Holds["held"] != 1 {
		t.Fatalf("questions: %v %v", s.QuestionWait, s.Holds)
	}
	if len(s.ByRole) != 1 || s.ByRole[0].Role != "builder" || s.ByRole[0].Tasks != 2 || s.ByRole[0].Done != 1 || s.ByRole[0].Failed != 1 {
		t.Fatalf("by role: %+v", s.ByRole)
	}
	if len(s.Checks) != 1 || s.Checks["fail"] != 1 {
		t.Fatalf("checks: %v", s.Checks)
	}
	if s.Rework != 1 {
		t.Fatalf("rework: %d", s.Rework)
	}
	if len(s.ByTier) != 2 || s.ByTier[0].Tier != "small" || s.ByTier[0].Done != 1 || !near(float64(s.ByTier[0].PerDone), 2) ||
		s.ByTier[1].Tier != "default" || s.ByTier[1].Tasks != 2 || s.ByTier[1].Failed != 1 || !math.IsNaN(float64(s.ByTier[1].PerDone)) {
		t.Fatalf("tiers: %+v", s.ByTier)
	}

	raw, err := json.Marshal(s.ByTier[1])
	if err != nil || !strings.Contains(string(raw), `"perDone":null`) {
		t.Fatalf("NaN in JSON: %s %v", raw, err)
	}

	empty := l.scoreTeam(reps, "t1", h0.Add(-24*time.Hour), h0)
	if empty.Done != 0 || !math.IsNaN(float64(empty.PerDone)) {
		t.Fatalf("a period without finished tasks: %+v", empty)
	}
}

func TestLedgerMerge(t *testing.T) {
	now := time.Date(2026, 12, 20, 8, 0, 0, 0, time.UTC)
	l := newTeamLedger("")
	old := leaderTerm{SessionID: "cc-old", Start: now.Add(-48 * time.Hour), End: now.Add(-24 * time.Hour)}
	l.Teams["t1"] = &ledgerTeam{Terms: []leaderTerm{old}}
	l.Tasks["k_stale"] = ledgerTask{ID: "k_stale", Team: "t1", Status: "done", FinishedAt: now.AddDate(0, 0, -teamLedgerDays-1)}
	l.Questions["q-out"] = ledgerQuestion{Team: "t1", By: "cc-a", Since: now.Add(-time.Hour)}

	var v pheiTeamView
	v.Team.ID, v.Team.Name = "t1", "shop"
	v.Team.LeaderTerms = []leaderTerm{{SessionID: "cc-a", How: "founded", Start: now.Add(-24 * time.Hour)}}
	v.Questions = []heldQuestion{{ID: "q-held"}}
	v.Questions[0].Hold.By, v.Questions[0].Hold.Since = "cc-a", now
	if err := json.Unmarshal([]byte(`[{"id":"k_00000000000000aa","status":"done","takenAt":"2026-12-20T07:00:00Z","finishedAt":"2026-12-20T07:30:00Z","report":{"branch":"spawn/shop/a"}}]`), &v.Tasks); err != nil {
		t.Fatal(err)
	}

	gone := l.merge([]pheiTeamView{v}, now)
	if len(gone) != 1 || gone[0] != "q-out" {
		t.Fatalf("questions to look up: %v", gone)
	}
	if terms := l.Teams["t1"].Terms; len(terms) != 2 || terms[0] != old || terms[1].SessionID != "cc-a" {
		t.Fatalf("terms: %+v", terms)
	}
	if tk := l.Tasks["k_00000000000000aa"]; tk.Team != "t1" || tk.Branch != "spawn/shop/a" || tk.TakenAt.IsZero() || !l.History {
		t.Fatalf("task: %+v history %v", tk, l.History)
	}
	if _, ok := l.Tasks["k_stale"]; ok {
		t.Fatal("a task older than the retention is kept")
	}
	if q := l.Questions["q-held"]; q.By != "cc-a" || !q.Until.IsZero() {
		t.Fatalf("held question: %+v", q)
	}

	// phei ends the current term: the ledger takes its word, adds nothing.
	v.Team.LeaderTerms[0].End = now
	l.merge([]pheiTeamView{v}, now)
	if terms := l.Teams["t1"].Terms; len(terms) != 2 || terms[1].End.IsZero() {
		t.Fatalf("terms after the end: %+v", terms)
	}
}

func TestTeamScoreEndpoint(t *testing.T) {
	now := time.Now().Truncate(time.Hour)
	team := map[string]any{
		"team": map[string]any{"id": "t_1", "name": "shop",
			"leaderTerms": []any{map[string]any{"sessionId": "cc-lead", "agent": "claude-1", "how": "founded", "start": now.Add(-3 * time.Hour)}}},
		"tasks": []any{map[string]any{"id": "k_00000000000000aa", "status": "done",
			"created": now.Add(-3 * time.Hour), "takenAt": now.Add(-2 * time.Hour), "finishedAt": now.Add(-time.Hour), "updated": now.Add(-time.Hour)}},
		"questions": []any{},
	}
	ended := map[string]any{"id": "q1", "hold": map[string]any{"by": "cc-lead", "since": now.Add(-2 * time.Hour),
		"until": now.Add(-2*time.Hour + 90*time.Second), "how": "forwarded"}}
	fake := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/teams":
			writeJSON(w, http.StatusOK, []any{team})
		case "/api/questions/q1":
			writeJSON(w, http.StatusOK, ended)
		case "/api/questions/q-gone":
			http.Error(w, `{"error":"not found"}`, http.StatusNotFound)
		}
	}))
	defer fake.Close()

	dir := t.TempDir()
	b := &Broker{phei: newPheiSource(fake.URL, "phei-admin"), ledger: newTeamLedger(dir)}
	b.ledger.Questions["q1"] = ledgerQuestion{Team: "t_1", By: "cc-lead", Since: now.Add(-2 * time.Hour)}
	b.ledger.Questions["q-gone"] = ledgerQuestion{Team: "t_1", By: "cc-lead", Since: now.Add(-2 * time.Hour)}
	b.usage.agents = map[string]*UsageReport{"claude-1": {Rows: []usageRow{
		{Hour: now.Add(-2 * time.Hour).Unix(), Model: "claude-opus-4-1", Session: "s-a", Tokens: usd2tokens(3)},
		{Hour: now.Add(-2 * time.Hour).Unix(), Model: "claude-opus-4-1", Session: "lead", Tokens: usd2tokens(1)},
	}, Sessions: map[string]sessionMeta{"s-a": {Task: "k_00000000000000aa"}}}}

	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/teams/{team}/score", b.handleTeamScore)
	get := func(path string) (*httptest.ResponseRecorder, map[string]json.RawMessage) {
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, httptest.NewRequestWithContext(context.Background(), http.MethodGet, path, nil))
		var out map[string]json.RawMessage
		_ = json.Unmarshal(rec.Body.Bytes(), &out)
		return rec, out
	}

	rec, out := get("/api/teams/t_1/score?days=7")
	if rec.Code != http.StatusOK {
		t.Fatalf("score: %d %s", rec.Code, rec.Body)
	}
	var s struct {
		Done        int            `json:"done"`
		PerDone     float64        `json:"perDone"`
		LeaderShare float64        `json:"leaderShare"`
		WorkTime    float64        `json:"workTime"`
		Holds       map[string]int `json:"holds"`
	}
	if err := json.Unmarshal(out["score"], &s); err != nil {
		t.Fatal(err)
	}
	if s.Done != 1 || !near(s.PerDone, 4) || !near(s.LeaderShare, 0.25) || !near(s.WorkTime, 3600) ||
		s.Holds["forwarded"] != 1 || s.Holds["unknown"] != 1 {
		t.Fatalf("score: %s", out["score"])
	}
	if _, err := os.Stat(dir + "/" + teamLedgerFile); err != nil {
		t.Fatalf("ledger not saved: %v", err)
	}
	if l := newTeamLedger(dir); l.Tasks["k_00000000000000aa"].Team != "t_1" || l.Questions["q1"].How != "forwarded" {
		t.Fatalf("ledger after a restart: %+v %+v", l.Tasks, l.Questions)
	}

	if rec, _ := get("/api/teams/t_nope/score"); rec.Code != http.StatusNotFound {
		t.Fatalf("unknown team: %d", rec.Code)
	}
	if rec, _ := get("/api/teams/t_1/score?days=400"); rec.Code != http.StatusBadRequest {
		t.Fatalf("days out of range: %d", rec.Code)
	}
}

func TestTeamLine(t *testing.T) {
	cur := teamScore{Name: "shop", Done: 4, Failed: 1, PerDone: 3.1, LeaderShare: 0.22, Rework: 1, Checks: map[string]int{"pass": 2, "fail": 1, "not_runnable": 1}}
	prev := teamScore{PerDone: 2.5}
	want := "Team shop: 4 done, 1 failed; $3.10 per done task with its leader (week before: $2.50, +24 %), leader 22 %, 1 redone, 1 of 3 checks run again failed."
	if got := teamLine(cur, prev); got != want {
		t.Fatalf("got  %q\nwant %q", got, want)
	}
	if got := teamLine(teamScore{Team: "t_1", Failed: 2, PerDone: jsonFloat(math.NaN()), LeaderShare: jsonFloat(math.NaN())}, teamScore{}); got != "Team t_1: 0 done, 2 failed." {
		t.Fatalf("no done task: %q", got)
	}
}
