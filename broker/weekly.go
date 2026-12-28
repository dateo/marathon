package main

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
)

// The weekly token summary (#112): every Monday from 09:00 (the broker's
// time zone, UTC in its container) phei gets last week's figures to send the user, compared with the week
// before: cost per done team task, the done rate, escalations, budget stops,
// circuit-breaker stops, the total at API prices and the share of input read
// from the cache. A task counts in the week its sessions spent tokens in.
// WEEKLY_SUMMARY=off switches it off.

const weeklyFile = "weekly-summary.json"

type weekFigures struct {
	From, To    time.Time
	Cost        float64 // all tokens of the week, at API prices
	Input, CR   int64   // input tokens (fresh, cache writes and reads) and cache reads
	Tasks       int     // team tasks that spent tokens in the week
	Done        int
	Failed      int
	DoneCost    float64 // what the done tasks cost
	FailedCost  float64
	Escalations int // tasks that tried a failed one again a tier up
	BudgetStops int
	Breakers    int
	// Teams are the scorecards of the teams that finished work in the week
	// (teamscore.go), by name.
	Teams []teamScore
	// Tuned is what the team tuner's suggestions led to in the week
	// (suggestions.go): "applied: Use small for "docs" tasks (by the tuner)".
	Tuned []string
}

func (f weekFigures) perDone() float64 {
	if f.Done == 0 {
		return math.NaN()
	}
	return f.DoneCost / float64(f.Done)
}

func (f weekFigures) doneRate() float64 {
	if f.Done+f.Failed == 0 {
		return math.NaN()
	}
	return float64(f.Done) / float64(f.Done+f.Failed)
}

// weekFiguresOf sums reps' usage rows of [from, to) and the tasks they worked on.
func weekFiguresOf(reps []*UsageReport, tasks map[string]taskInfo, from, to time.Time) weekFigures {
	f := weekFigures{From: from, To: to}
	perTask := map[string]float64{}
	for _, rep := range reps {
		for _, row := range rep.Rows {
			at := time.Unix(row.Hour, 0)
			if at.Before(from) || !at.Before(to) {
				continue
			}
			p, _ := priceFor(row.Model)
			c := row.Tokens.cost(p)
			f.Cost += c
			f.Input += row.In + row.CW5 + row.CW1 + row.CR
			f.CR += row.CR
			if id := rep.Sessions[row.Session].task(); id != "" {
				perTask[id] += c
			}
		}
	}
	for id, c := range perTask {
		t := tasks[id]
		f.Tasks++
		switch t.Status {
		case "done":
			f.Done++
			f.DoneCost += c
		case "failed":
			f.Failed++
			f.FailedCost += c
		}
		if t.EscalatedFrom != "" {
			f.Escalations++
		}
		if t.BudgetState == "stopped" {
			f.BudgetStops++
		}
		if t.Breaker != "" {
			f.Breakers++
		}
	}
	return f
}

func usd(v float64) string {
	if v < 10 {
		return fmt.Sprintf("$%.2f", v)
	}
	return fmt.Sprintf("$%.0f", v)
}

// change: " (week before: $5.30, -23 %)", or "" without a figure to compare.
func change(now, before float64, money bool) string {
	if math.IsNaN(now) || math.IsNaN(before) || before == 0 {
		return ""
	}
	was := fmt.Sprintf("%.0f %%", before*100)
	if money {
		was = usd(before)
	}
	return fmt.Sprintf(" (week before: %s, %+.0f %%)", was, (now/before-1)*100)
}

// weeklyText is the summary phei sends; "" when the week had no usage.
func weeklyText(cur, prev weekFigures) string {
	if cur.Cost == 0 && cur.Tasks == 0 {
		return ""
	}
	var b strings.Builder
	fmt.Fprintf(&b, "%s to %s: %s at API prices%s", cur.From.Format("Jan 2"), cur.To.Add(-time.Hour).Format("Jan 2"),
		usd(cur.Cost), change(cur.Cost, prev.Cost, true))
	if cur.Input > 0 {
		fmt.Fprintf(&b, ", %.0f %% of input from the cache", float64(cur.CR)/float64(cur.Input)*100)
	}
	b.WriteString(".")
	if cur.Tasks == 0 {
		b.WriteString(" No team tasks.")
		return b.String()
	}
	fmt.Fprintf(&b, "\nTeam tasks: %d done, %d failed", cur.Done, cur.Failed)
	if open := cur.Tasks - cur.Done - cur.Failed; open > 0 {
		fmt.Fprintf(&b, ", %d open or cancelled", open)
	}
	if r := cur.doneRate(); !math.IsNaN(r) {
		fmt.Fprintf(&b, "; done rate %.0f %%%s", r*100, change(r, prev.doneRate(), false))
	}
	b.WriteString(".")
	if pd := cur.perDone(); !math.IsNaN(pd) {
		fmt.Fprintf(&b, "\nCost per done task: %s%s", usd(pd), change(pd, prev.perDone(), true))
		if cur.FailedCost > 0 {
			fmt.Fprintf(&b, "; failed tasks cost %s", usd(cur.FailedCost))
		}
		b.WriteString(".")
	}
	fmt.Fprintf(&b, "\nEscalations: %d. Budget stops: %d. Circuit breakers: %d.", cur.Escalations, cur.BudgetStops, cur.Breakers)
	before := map[string]teamScore{}
	for _, t := range prev.Teams {
		before[t.Team] = t
	}
	for _, t := range cur.Teams {
		b.WriteString("\n" + teamLine(t, before[t.Team]))
	}
	if len(cur.Tuned) > 0 {
		b.WriteString("\nTeam tuner: " + strings.Join(cur.Tuned, "; ") + ".")
	}
	return b.String()
}

// teamLine is a team's line in the weekly summary: "Team shop: 4 done, 1
// failed; $3.10 per done task with its leader (week before: ...), leader 22 %."
func teamLine(cur, prev teamScore) string {
	var b strings.Builder
	fmt.Fprintf(&b, "Team %s: %d done, %d failed", cmpOr(cur.Name, cur.Team), cur.Done, cur.Failed)
	if pd := float64(cur.PerDone); !math.IsNaN(pd) {
		fmt.Fprintf(&b, "; %s per done task with its leader%s", usd(pd), change(pd, float64(prev.PerDone), true))
	}
	if ls := float64(cur.LeaderShare); !math.IsNaN(ls) {
		fmt.Fprintf(&b, ", leader %.0f %%", ls*100)
	}
	if cur.Rework > 0 {
		fmt.Fprintf(&b, ", %d redone", cur.Rework)
	}
	if ran := cur.Checks["pass"] + cur.Checks["fail"]; ran > 0 {
		fmt.Fprintf(&b, ", %d of %d checks run again failed", cur.Checks["fail"], ran)
	}
	b.WriteString(".")
	return b.String()
}

// weekTeams scores every team that finished work in [from, to).
func (b *Broker) weekTeams(reps []*UsageReport, from, to time.Time) []teamScore {
	if b.ledger == nil {
		return nil
	}
	b.ledger.mu.Lock()
	defer b.ledger.mu.Unlock()
	var out []teamScore
	for id := range b.ledger.Teams {
		if s := b.ledger.scoreTeam(reps, id, from, to); s.Done+s.Failed > 0 {
			out = append(out, s)
		}
	}
	slices.SortFunc(out, func(a, b teamScore) int { return strings.Compare(cmpOr(a.Name, a.Team), cmpOr(b.Name, b.Team)) })
	return out
}

// weekStart is the Monday 00:00 of t's week, in t's location.
func weekStart(t time.Time) time.Time {
	d := time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, t.Location())
	return d.AddDate(0, 0, -((int(d.Weekday()) + 6) % 7))
}

type weeklyState struct {
	mu   sync.Mutex
	path string
	Sent time.Time `json:"sent"` // the week (its Monday) last sent
}

func (b *Broker) weeklyFigures(ctx context.Context, now time.Time) (cur, prev weekFigures, err error) {
	this := weekStart(now)
	var tasks map[string]taskInfo
	if b.phei.on() {
		tasks, err = b.teamTasks(ctx)
	}
	b.usage.mu.Lock()
	reps := make([]*UsageReport, 0, len(b.usage.agents))
	for _, r := range b.usage.agents {
		reps = append(reps, r)
	}
	cur = weekFiguresOf(reps, tasks, this.AddDate(0, 0, -7), this)
	prev = weekFiguresOf(reps, tasks, this.AddDate(0, 0, -14), this.AddDate(0, 0, -7))
	b.usage.mu.Unlock()
	cur.Teams = b.weekTeams(reps, cur.From, cur.To)
	prev.Teams = b.weekTeams(reps, prev.From, prev.To)
	cur.Tuned = b.suggestions.week(cur.From, cur.To)
	return cur, prev, err
}

// sendWeekly sends last week's summary once, from Monday 09:00 on.
func (b *Broker) sendWeekly(ctx context.Context, st *weeklyState, now time.Time) error {
	this := weekStart(now)
	st.mu.Lock()
	defer st.mu.Unlock()
	if now.Before(this.Add(9*time.Hour)) || !st.Sent.Before(this) || !b.phei.on() {
		return nil
	}
	cur, prev, err := b.weeklyFigures(ctx, now)
	if err != nil {
		return err // try again within the hour: the task figures need phei
	}
	if text := weeklyText(cur, prev); text != "" {
		body := map[string]string{"source": "marathon", "title": "Weekly token summary", "summary": text, "urgency": "low"}
		if err := b.phei.do(ctx, http.MethodPost, "/api/reports", body, nil, nil); err != nil {
			return err
		}
	}
	st.Sent = this
	if st.path != "" {
		raw, _ := json.Marshal(st)
		_ = os.WriteFile(st.path, raw, 0o600)
	}
	return nil
}

func (b *Broker) runWeeklySummary(stateDir string) {
	if strings.EqualFold(os.Getenv("WEEKLY_SUMMARY"), "off") {
		return
	}
	st := &weeklyState{}
	if stateDir != "" {
		st.path = filepath.Join(stateDir, weeklyFile)
		if raw, err := os.ReadFile(st.path); err == nil {
			_ = json.Unmarshal(raw, st)
		}
	}
	if st.Sent.IsZero() { // a new install starts with the coming week, not with a summary at once
		st.Sent = weekStart(time.Now())
	}
	for {
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		if err := b.sendWeekly(ctx, st, time.Now()); err != nil {
			log.Printf("weekly summary: %v", err)
		}
		cancel()
		time.Sleep(15 * time.Minute)
	}
}

// handleWeekly: GET /api/usage/weekly, the summary as it would be sent now.
func (b *Broker) handleWeekly(w http.ResponseWriter, r *http.Request) {
	cur, prev, err := b.weeklyFigures(r.Context(), time.Now())
	out := map[string]any{"from": cur.From, "to": cur.To, "text": weeklyText(cur, prev)}
	if err != nil {
		out["error"] = "phei: " + err.Error()
	}
	writeJSON(w, http.StatusOK, out)
}
