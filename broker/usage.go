package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Usage: the relay in each agent reports its tokens per hour, model and session
// every minute (plus the plan limits of its account); the broker prices them and
// the web UI's usage page shows the result. Costs are what the same tokens would
// cost at Anthropic's API list prices: subscriptions are billed flat.

// PricesAsOf is when the table below was taken from
// https://platform.claude.com/docs/en/about-claude/pricing.
const PricesAsOf = "2026-11-27"

// price is USD per million tokens.
type price struct{ In, Out, CW5, CW1, CR float64 }

// prices by model id prefix; the longest matching prefix wins, so
// "claude-opus-4-5-20251101" is Opus 4.5 and "claude-opus-4-20250514" is Opus 4.
var prices = map[string]price{
	"claude-fable-5-2":      {8, 40, 10, 16, 0.20},
	"claude-mythos-5-2":     {8, 40, 10, 16, 0.20},
	"claude-fable-5-1":      {10, 50, 12.5, 20, 0.25},
	"claude-mythos-5-1":     {10, 50, 12.5, 20, 0.25},
	"claude-fable-5":        {10, 50, 12.5, 20, 1},
	"claude-mythos-5":       {10, 50, 12.5, 20, 1},
	"claude-opus-5-5":       {4, 20, 5, 8, 0.20},
	"claude-opus-5":         {5, 25, 6.25, 10, 0.50},
	"claude-opus-4-8":       {5, 25, 6.25, 10, 0.50},
	"claude-opus-4-7":       {5, 25, 6.25, 10, 0.50},
	"claude-opus-4-6":       {5, 25, 6.25, 10, 0.50},
	"claude-opus-4-5":       {5, 25, 6.25, 10, 0.50},
	"claude-opus-4-1":       {15, 75, 18.75, 30, 1.50},
	"claude-opus-4":         {15, 75, 18.75, 30, 1.50},
	"claude-sonnet-5-5":     {2, 10, 2.5, 4, 0.10},
	"claude-sonnet-5":       {2, 10, 2.5, 4, 0.20},
	"claude-sonnet-4-6":     {3, 15, 3.75, 6, 0.30},
	"claude-sonnet-4-5":     {3, 15, 3.75, 6, 0.30},
	"claude-sonnet-4":       {3, 15, 3.75, 6, 0.30},
	"claude-haiku-5-5":      {0.10, 0.50, 0.125, 0.20, 0.01},
	"claude-haiku-5-5:long": {0.50, 2.50, 0.625, 1, 0.05}, // prompts over 100K tokens
	"claude-haiku-4-5":      {1, 5, 1.25, 2, 0.10},
}

// priceFor returns the price of a reported model ("<id>", "<id>:fast" or
// "<id>:long"). Fast mode costs twice the standard rates on every model that has it.
func priceFor(model string) (price, bool) {
	id, variant, _ := strings.Cut(model, ":")
	key := prefixOf(id)
	if key == "" {
		return price{}, false
	}
	if variant == "long" {
		if p, ok := prices[key+":long"]; ok {
			return p, true
		}
	}
	p := prices[key]
	if variant == "fast" {
		p = price{p.In * 2, p.Out * 2, p.CW5 * 2, p.CW1 * 2, p.CR * 2}
	}
	return p, true
}

func prefixOf(id string) string {
	best := ""
	for k := range prices {
		if strings.Contains(k, ":") || len(k) <= len(best) {
			continue
		}
		if id == k || strings.HasPrefix(id, k+"-") {
			best = k
		}
	}
	return best
}

// modelLabel turns "claude-opus-4-5-20251101:fast" into "Opus 4.5 fast".
func modelLabel(model string) string {
	id, variant, _ := strings.Cut(model, ":")
	base := prefixOf(id)
	if base == "" {
		base = id
	}
	parts := strings.Split(strings.TrimPrefix(base, "claude-"), "-")
	if len(parts) == 0 || parts[0] == "" {
		return model
	}
	name := strings.ToUpper(parts[0][:1]) + parts[0][1:]
	if len(parts) > 1 {
		name += " " + strings.Join(parts[1:], ".")
	}
	if variant == "fast" {
		name += " fast"
	}
	return name
}

// Tokens are one row's counts: input, output, 5-minute and 1-hour cache writes,
// cache reads, and API messages.
type Tokens struct {
	In, Out, CW5, CW1, CR, N int64
}

func (t *Tokens) add(o Tokens) {
	t.In += o.In
	t.Out += o.Out
	t.CW5 += o.CW5
	t.CW1 += o.CW1
	t.CR += o.CR
	t.N += o.N
}

func (t Tokens) cost(p price) float64 {
	return (float64(t.In)*p.In + float64(t.Out)*p.Out + float64(t.CW5)*p.CW5 + float64(t.CW1)*p.CW1 + float64(t.CR)*p.CR) / 1e6
}

// usageRow is [hour, model, session, input, output, cw5m, cw1h, cacheRead, messages].
type usageRow struct {
	Hour    int64
	Model   string
	Session string
	Tokens
}

func (r *usageRow) UnmarshalJSON(b []byte) error {
	var a []json.RawMessage
	if err := json.Unmarshal(b, &a); err != nil {
		return err
	}
	if len(a) != 9 {
		return fmt.Errorf("usage row has %d fields, want 9", len(a))
	}
	nums := []*int64{&r.Hour, &r.In, &r.Out, &r.CW5, &r.CW1, &r.CR, &r.N}
	for i, j := range []int{0, 3, 4, 5, 6, 7, 8} {
		if err := json.Unmarshal(a[j], nums[i]); err != nil {
			return err
		}
	}
	if err := json.Unmarshal(a[1], &r.Model); err != nil {
		return err
	}
	return json.Unmarshal(a[2], &r.Session)
}

type limitWindow struct {
	Utilization float64 `json:"utilization"`
	ResetsAt    string  `json:"resets_at"`
}

// UsageReport is what one relay posts to /relay/usage.
type UsageReport struct {
	Agent       string                 `json:"agent"`
	Identity    map[string]string      `json:"identity"`
	Generated   int64                  `json:"generated"`
	Rows        []usageRow             `json:"rows"`
	Sessions    map[string]sessionMeta `json:"sessions"`
	Plan        map[string]string      `json:"plan"`
	Limits      map[string]limitWindow `json:"limits"`
	LimitsError string                 `json:"limitsError"`
	LimitsAt    int64                  `json:"limitsAt"`
	updated     time.Time
}

type sessionMeta struct {
	Title string `json:"title"`
	Cwd   string `json:"cwd"`
	Task  string `json:"task,omitempty"` // the phei team task it worked on (taskcost.go)
	// What phei's circuit breakers count (budget.go): the main thread's
	// compactions and the Bash command that failed most often.
	Compactions int      `json:"compactions,omitempty"`
	Failing     *failing `json:"failing,omitempty"`
}

type failing struct {
	Command string `json:"command"`
	Count   int    `json:"count"`
}

// task is the phei task the session worked on, or "". A relay from before
// tasks were reported leaves it out: a spawned session's worktree names it.
func (m sessionMeta) task() string {
	t := m.Task
	if t == "" {
		if s := spawnWorktreeRe.FindStringSubmatch(m.Cwd); s != nil {
			t = s[1]
		}
	}
	if !taskIDRe.MatchString(t) {
		return ""
	}
	return t
}

type usageStore struct {
	mu     sync.Mutex
	agents map[string]*UsageReport
}

func (b *Broker) handleRelayUsage(w http.ResponseWriter, r *http.Request) {
	var rep UsageReport
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<20)).Decode(&rep); err != nil {
		fail(w, http.StatusBadRequest, "bad usage report")
		return
	}
	var ok bool
	if rep.Agent, ok = claimedAgent(w, r, rep.Agent); !ok {
		return
	}
	rep.updated = time.Now()
	b.usage.mu.Lock()
	if b.usage.agents == nil {
		b.usage.agents = map[string]*UsageReport{}
	}
	b.usage.agents[rep.Agent] = &rep
	b.usage.mu.Unlock()
	go b.checkBudgets()
	w.WriteHeader(http.StatusNoContent)
}

const usageDays = 35

// handleUsage aggregates the reports for the browser: per local day (tz is the
// browser's offset east of UTC in minutes) and agent and model, the last 24 hours
// per agent, and every session with its days. The page filters by range itself.
func (b *Broker) handleUsage(w http.ResponseWriter, r *http.Request) {
	tz, err := strconv.Atoi(r.URL.Query().Get("tz"))
	if err != nil || tz < -14*60 || tz > 14*60 {
		tz = 0
	}
	now := time.Now()
	loc := time.FixedZone("browser", tz*60)
	today := time.Date(now.In(loc).Year(), now.In(loc).Month(), now.In(loc).Day(), 0, 0, 0, 0, loc)
	first := today.AddDate(0, 0, -(usageDays - 1))
	days := make([]string, usageDays)
	for i := range days {
		days[i] = first.AddDate(0, 0, i).Format("2006-01-02")
	}
	dayOf := func(hour int64) int {
		t := time.Unix(hour, 0).In(loc)
		d := int(time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, loc).Sub(first).Hours()/24 + 0.5)
		if d < 0 || d >= usageDays {
			return -1
		}
		return d
	}
	hourNow := now.Unix() / 3600 * 3600
	hours := make([]int64, 24)
	for i := range hours {
		hours[i] = hourNow - int64(23-i)*3600
	}

	type dayKey struct {
		day          int
		agent, label string
	}
	type cell struct {
		Tokens
		Cost float64
	}
	type sessKey struct{ agent, id string }
	type sessAgg struct {
		first, last int64
		days        map[int]*cell
		byModel     map[string]*[2]float64 // cost, output tokens
	}

	daily := map[dayKey]*cell{}
	hourly := map[string][]cell{}
	sessions := map[sessKey]*sessAgg{}
	unpriced := map[string]bool{}
	var agents []map[string]any

	b.usage.mu.Lock()
	for _, rep := range b.usage.agents {
		agents = append(agents, map[string]any{
			"agent": rep.Agent, "identity": rep.Identity, "plan": rep.Plan, "limits": rep.Limits,
			"limitsError": rep.LimitsError, "limitsAt": rep.LimitsAt, "updated": rep.updated,
			"connected": time.Since(rep.updated) < 3*time.Minute,
		})
		hourly[rep.Agent] = make([]cell, 24)
		for _, row := range rep.Rows {
			d := dayOf(row.Hour)
			if d < 0 {
				continue
			}
			p, ok := priceFor(row.Model)
			if !ok {
				unpriced[strings.SplitN(row.Model, ":", 2)[0]] = true
			}
			c := row.Tokens.cost(p)
			label := modelLabel(row.Model)
			k := dayKey{d, rep.Agent, label}
			if daily[k] == nil {
				daily[k] = &cell{}
			}
			daily[k].add(row.Tokens)
			daily[k].Cost += c
			if i := int((row.Hour - hours[0]) / 3600); row.Hour >= hours[0] && i < 24 {
				hourly[rep.Agent][i].add(row.Tokens)
				hourly[rep.Agent][i].Cost += c
			}
			sk := sessKey{rep.Agent, row.Session}
			s := sessions[sk]
			if s == nil {
				s = &sessAgg{first: row.Hour, days: map[int]*cell{}, byModel: map[string]*[2]float64{}}
				sessions[sk] = s
			}
			s.first, s.last = min(s.first, row.Hour), max(s.last, row.Hour)
			if s.days[d] == nil {
				s.days[d] = &cell{}
			}
			s.days[d].add(row.Tokens)
			s.days[d].Cost += c
			if s.byModel[label] == nil {
				s.byModel[label] = &[2]float64{}
			}
			s.byModel[label][0] += c
			s.byModel[label][1] += float64(row.Out)
		}
	}

	dailyOut := make([]map[string]any, 0, len(daily))
	for k, c := range daily {
		dailyOut = append(dailyOut, map[string]any{"d": k.day, "agent": k.agent, "model": k.label,
			"in": c.In, "out": c.Out, "cw5": c.CW5, "cw1": c.CW1, "cr": c.CR, "n": c.N, "cost": round6(c.Cost)})
	}
	sort.Slice(dailyOut, func(i, j int) bool {
		a, b := dailyOut[i], dailyOut[j]
		if a["d"] != b["d"] {
			return a["d"].(int) < b["d"].(int)
		}
		if a["agent"] != b["agent"] {
			return a["agent"].(string) < b["agent"].(string)
		}
		return a["model"].(string) < b["model"].(string)
	})

	hourlyOut := map[string][][]any{}
	for agent, cells := range hourly {
		for i, c := range cells {
			hourlyOut[agent] = append(hourlyOut[agent], []any{i, c.Out, c.In + c.CW5 + c.CW1 + c.CR, round6(c.Cost)})
		}
	}

	sessOut := make([]map[string]any, 0, len(sessions))
	taskIDs := map[string]bool{}
	for k, s := range sessions {
		var meta sessionMeta
		if rep := b.usage.agents[k.agent]; rep != nil {
			meta = rep.Sessions[k.id]
		}
		// The session's model is the one it spent most on (by output where unpriced).
		model, best := "", [2]float64{-1, -1}
		for m, v := range s.byModel {
			if v[0] > best[0] || (v[0] == best[0] && (v[1] > best[1] || (v[1] == best[1] && m < model))) {
				model, best = m, *v
			}
		}
		var perDay [][]any
		dayIdx := make([]int, 0, len(s.days))
		for d := range s.days {
			dayIdx = append(dayIdx, d)
		}
		sort.Ints(dayIdx)
		for _, d := range dayIdx {
			c := s.days[d]
			perDay = append(perDay, []any{d, round6(c.Cost), c.Out, c.In + c.CW5 + c.CW1 + c.CR, c.CR, c.N})
		}
		sess := map[string]any{"agent": k.agent, "id": k.id, "title": meta.Title, "cwd": meta.Cwd,
			"model": model, "first": s.first, "last": s.last + 3599, "days": perDay}
		if task := meta.task(); task != "" {
			sess["task"] = task
			taskIDs[task] = true
		}
		sessOut = append(sessOut, sess)
	}
	b.usage.mu.Unlock()
	sort.Slice(agents, func(i, j int) bool { return agents[i]["agent"].(string) < agents[j]["agent"].(string) })
	sort.Slice(sessOut, func(i, j int) bool { return sessOut[i]["last"].(int64) > sessOut[j]["last"].(int64) })

	tasks, tasksErr := b.usageTasks(taskIDs)

	un := make([]string, 0, len(unpriced))
	for m := range unpriced {
		un = append(un, m)
	}
	sort.Strings(un)
	writeJSON(w, http.StatusOK, map[string]any{
		"now": now, "tz": tz, "days": days, "hours": hours, "pricesAsOf": PricesAsOf,
		"agents": agents, "daily": dailyOut, "hourly": hourlyOut, "sessions": sessOut, "unpriced": un,
		"tasks": tasks, "tasksError": tasksErr,
	})
}

func round6(f float64) float64 {
	v, _ := strconv.ParseFloat(strconv.FormatFloat(f, 'f', 6, 64), 64)
	return v
}
