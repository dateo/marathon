package main

import (
	"context"
	"encoding/json"
	"math"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestWeekStart(t *testing.T) {
	loc := time.FixedZone("x", 3600)
	for _, c := range []struct{ in, want string }{
		{"2026-12-14T00:00:00", "2026-12-14"}, // a Monday
		{"2026-12-13T23:59:00", "2026-12-07"}, // a Sunday
		{"2026-12-16T12:00:00", "2026-12-14"},
	} {
		in, _ := time.ParseInLocation("2006-01-02T15:04:05", c.in, loc)
		if got := weekStart(in).Format("2006-01-02"); got != c.want || weekStart(in).Hour() != 0 {
			t.Errorf("%s: %s, want %s", c.in, got, c.want)
		}
	}
}

// weekReps: claude-1's rows; task a done ($2 + $1, the second in the week
// before), task b failed ($3), task c done ($1, escalated from b), an
// untasked session ($0.5). Opus output is $25 per million tokens here.
func weekReps(from time.Time) []*UsageReport {
	h := func(d time.Duration) int64 { return from.Add(d).Unix() }
	out := func(usd float64) Tokens { return Tokens{Out: int64(usd / 25 * 1e6), In: 1000, CR: 9000, N: 1} }
	row := func(at int64, sess string, usd float64) usageRow {
		return usageRow{Hour: at, Model: "claude-opus-4-1", Session: sess, Tokens: out(usd)}
	}
	return []*UsageReport{{Agent: "claude-1", Rows: []usageRow{
		row(h(2*time.Hour), "s-a", 2), row(h(-24*time.Hour), "s-a", 1),
		row(h(26*time.Hour), "s-b", 3), row(h(50*time.Hour), "s-c", 1), row(h(51*time.Hour), "s-x", 0.5),
		row(h(8*24*time.Hour), "s-c", 9), // next week: not counted
	}, Sessions: map[string]sessionMeta{
		"s-a": {Task: "k_00000000000000aa"}, "s-b": {Task: "k_00000000000000bb"}, "s-c": {Task: "k_00000000000000cc"},
	}}}
}

func weekTasks() map[string]taskInfo {
	return map[string]taskInfo{
		"k_00000000000000aa": {Status: "done"},
		"k_00000000000000bb": {Status: "failed", BudgetState: "stopped", Breaker: "its context was compacted 3 times"},
		"k_00000000000000cc": {Status: "done", EscalatedFrom: "k_00000000000000bb"},
	}
}

func TestWeekFigures(t *testing.T) {
	from := time.Date(2026, 12, 7, 0, 0, 0, 0, time.UTC)
	p, ok := priceFor("claude-opus-4-1")
	if !ok || p.Out != 75 && p.Out != 25 {
		t.Skipf("price table changed: %+v", p)
	}
	scale := p.Out / 25 // the rows above assume $25 per million output tokens
	f := weekFiguresOf(weekReps(from), weekTasks(), from, from.AddDate(0, 0, 7))
	near := func(a, b float64) bool { return math.Abs(a-b) < 0.05*scale }
	if f.Tasks != 3 || f.Done != 2 || f.Failed != 1 || f.Escalations != 1 || f.BudgetStops != 1 || f.Breakers != 1 {
		t.Fatalf("counts: %+v", f)
	}
	if !near(f.DoneCost, 3*scale) || !near(f.FailedCost, 3*scale) || !near(f.perDone(), 1.5*scale) || f.doneRate() != 2.0/3 {
		t.Fatalf("costs: %+v", f)
	}
	if f.CR == 0 || f.Input != 4*(1000+9000) { // the 4 rows of the week
		t.Fatalf("cache: %+v", f)
	}
	prev := weekFiguresOf(weekReps(from), weekTasks(), from.AddDate(0, 0, -7), from)
	text := weeklyText(f, prev)
	for _, want := range []string{"Dec 7 to Dec 13", "90 % of input from the cache", "2 done, 1 failed; done rate 67 % (week before: 100 %, -33 %)",
		"Cost per done task:", "Escalations: 1. Budget stops: 1. Circuit breakers: 1."} {
		if !strings.Contains(text, want) {
			t.Errorf("summary lacks %q:\n%s", want, text)
		}
	}
	if weeklyText(weekFigures{}, prev) != "" {
		t.Fatal("a week without usage should send nothing")
	}
}

func TestSendWeeklyOncePerWeekFromMonday9(t *testing.T) {
	var mu sync.Mutex
	var got []map[string]string
	fail := true
	fake := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/teams":
			writeJSON(w, http.StatusOK, []any{})
		case "/api/reports":
			mu.Lock()
			defer mu.Unlock()
			if fail {
				fail = false
				http.Error(w, `{"error":"down"}`, http.StatusBadGateway)
				return
			}
			var body map[string]string
			_ = json.NewDecoder(r.Body).Decode(&body)
			got = append(got, body)
			w.WriteHeader(http.StatusCreated)
		}
	}))
	defer fake.Close()
	monday := time.Date(2026, 12, 14, 0, 0, 0, 0, time.Local)
	b := &Broker{phei: newPheiSource(fake.URL, "phei-admin")}
	b.usage.agents = map[string]*UsageReport{"claude-1": weekReps(monday.AddDate(0, 0, -7))[0]}
	st := &weeklyState{path: t.TempDir() + "/w.json", Sent: monday.AddDate(0, 0, -7)}
	ctx := context.Background()
	if err := b.sendWeekly(ctx, st, monday.Add(8*time.Hour)); err != nil || len(got) != 0 {
		t.Fatalf("before 09:00: %v %d", err, len(got))
	}
	if err := b.sendWeekly(ctx, st, monday.Add(9*time.Hour)); err == nil || !st.Sent.Before(monday) {
		t.Fatalf("a phei error should leave it to the next try: %v %v", err, st.Sent)
	}
	if err := b.sendWeekly(ctx, st, monday.Add(9*time.Hour+15*time.Minute)); err != nil || len(got) != 1 || !st.Sent.Equal(monday) {
		t.Fatalf("send: %v %d %v", err, len(got), st.Sent)
	}
	if got[0]["source"] != "marathon" || got[0]["title"] != "Weekly token summary" || !strings.Contains(got[0]["summary"], "Team tasks:") {
		t.Fatalf("report: %v", got[0])
	}
	if err := b.sendWeekly(ctx, st, monday.Add(30*time.Hour)); err != nil || len(got) != 1 {
		t.Fatalf("sent twice in a week: %d", len(got))
	}
}
