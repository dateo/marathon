package main

import (
	"fmt"
	"math"
	"slices"
	"strings"
	"time"
)

// Team tuner (draft C of "Leaner agent teams"): it reads the team ledger
// and the usage reports and suggests changes to a playbook or a team, which
// an admin applies, dismisses or later undoes (suggestions.go). It suggests:
//
//   - a cheaper tier for a kind of task, when that tier held up often
//     enough on 8 or more tasks and costs at least 20 % less per task that
//     held up;
//   - a trial of the next cheaper tier on real tasks (phei: every n-th task
//     the rule matches), when the kind runs often and that tier has too
//     little data; and the end of a trial whose tier falls under the floor;
//   - more spawn seats when a team's seats were all busy for hours, fewer
//     when a week never used two of them;
//   - moving a task off an agent near its 5-hour limit to a teammate of the
//     same role with room (phei's move; a session already on it is told to
//     hand over, and the broker ends it, spawnend.go).
//
// Numbers are pooled by playbook: every team on it counts (decided
// 28 Dec 2026). Tasks count by the tier they ran on; review tasks and
// cancelled ones do not count.

const (
	tuneDays         = 30  // tiers are judged on the last 30 days
	tuneMinTasks     = 8   // tasks a tier needs before it is judged
	tuneFloor        = 0.8 // the share that must hold up
	tuneMinSaving    = 0.2 // a cheaper tier must save at least this much
	tuneTrialFrom    = 4   // tasks of a kind before a trial is worth it
	tuneTrialEvery   = 3   // a suggested trial runs every 3rd task
	seatDays         = 7   // seats are judged on the last week
	seatFullMinutes  = 240 // all seats busy this long → one more
	seatStep         = 10 * time.Minute
	seatRoomFraction = 0.5  // agents' mean 5-hour window use under this
	movePressure     = 0.75 // an agent this far into its 5-hour window gives work away
	moveRoom         = 0.5  // to a teammate under this
)

var tunerTiers = []string{"small", "default", "large"}

// pbRule is a phei playbook rule (phei internal/teams/playbook.go).
type pbRule struct {
	When      pbWhen   `json:"when,omitzero"`
	Otherwise bool     `json:"otherwise,omitempty"`
	Tier      string   `json:"tier"`
	Trial     *pbTrial `json:"trial,omitempty"`
}

type pbWhen struct {
	Kind    string `json:"kind,omitempty"`
	FilesLt int    `json:"filesLt,omitempty"`
	Risk    string `json:"risk,omitempty"`
}

type pbTrial struct {
	Tier  string `json:"tier"`
	Every int    `json:"every"`
}

// tunePlaybook is what the tuner reads of a phei playbook.
type tunePlaybook struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Version int    `json:"version"`
	Spec    struct {
		Spawn spawnLimit `json:"spawn"`
		Rules []pbRule   `json:"rules"`
		Roles []struct {
			Name   string   `json:"name"`
			Agents []string `json:"agents"`
		} `json:"roles"`
	} `json:"spec"`
}

// tierStat is how one tier did on one kind of task.
type tierStat struct {
	Tasks int     `json:"tasks"` // done or failed
	Held  int     `json:"held"`  // done, and nothing said otherwise
	Cost  float64 `json:"cost"`  // of all its tasks, done or failed
}

func (s tierStat) rate() float64 { return float64(s.Held) / float64(max(s.Tasks, 1)) }

// perHeld is what one task that held up cost, failures included.
func (s tierStat) perHeld() float64 {
	if s.Held == 0 {
		return math.Inf(1)
	}
	return s.Cost / float64(s.Held)
}

// heldUp says whether a finished task's done stood: done, its check not
// failed, its review not rejected, and not redone soon after. The caller
// holds l.mu.
func (l *teamLedger) heldUp(t ledgerTask) bool {
	return t.Status == "done" && t.Check != "fail" && t.ReviewState != "rejected" && !l.reworked(t)
}

// kindStats sums, per playbook, kind and tier, the spawned tasks of the
// playbook's teams that finished in [from, to). The caller holds l.mu.
func (l *teamLedger) kindStats(reps []*UsageReport, from, to time.Time) map[string]map[string]map[string]*tierStat {
	ids := map[string]bool{}
	for id, t := range l.Tasks {
		if f := t.finished(); t.Kind != "" && t.SpawnAgent != "" && t.ReviewOf == "" && (t.Status == "done" || t.Status == "failed") &&
			!f.Before(from) && f.Before(to) && l.Teams[t.Team] != nil && l.Teams[t.Team].Playbook != "" {
			ids[id] = true
		}
	}
	cost := taskCosts(reps, ids)
	out := map[string]map[string]map[string]*tierStat{}
	for id := range ids {
		t := l.Tasks[id]
		pb := l.Teams[t.Team].Playbook
		if out[pb] == nil {
			out[pb] = map[string]map[string]*tierStat{}
		}
		if out[pb][t.Kind] == nil {
			out[pb][t.Kind] = map[string]*tierStat{}
		}
		tier := cmpOr(t.Tier, "default")
		s := out[pb][t.Kind][tier]
		if s == nil {
			s = &tierStat{}
			out[pb][t.Kind][tier] = s
		}
		s.Tasks++
		s.Cost += cost[id]
		if l.heldUp(t) {
			s.Held++
		}
	}
	return out
}

// taskCosts is what the sessions of the given tasks cost at API prices.
func taskCosts(reps []*UsageReport, ids map[string]bool) map[string]float64 {
	out := map[string]float64{}
	for _, rep := range reps {
		for _, row := range rep.Rows {
			if id := rep.Sessions[row.Session].task(); ids[id] {
				p, _ := priceFor(row.Model)
				out[id] += row.Tokens.cost(p)
			}
		}
	}
	return out
}

// ruleFor is the index of the rule a task of kind with no risk and no
// scope matches (phei's matchRule), or -1, and the tier it gets.
func ruleFor(rules []pbRule, kind string) (int, string) {
	for i, r := range rules {
		w := r.When
		if r.Otherwise || (w.Kind == "" || w.Kind == kind) && w.Risk == "" && w.FilesLt == 0 && w != (pbWhen{}) {
			return i, cmpOr(r.Tier, "default")
		}
	}
	return -1, "default"
}

// kindRule is the index of the rule on kind alone, or -1.
func kindRule(rules []pbRule, kind string) int {
	return slices.IndexFunc(rules, func(r pbRule) bool { return !r.Otherwise && r.When == pbWhen{Kind: kind} })
}

// withKindRule returns rules changed so that kind gets tier and trial: the
// rule on kind alone is changed, or one is put in before the rule that
// matches kind now, so rules above it (a risk, a size) still win.
func withKindRule(rules []pbRule, kind, tier string, trial *pbTrial) []pbRule {
	out := slices.Clone(rules)
	if j := kindRule(out, kind); j >= 0 {
		out[j].Tier, out[j].Trial = tier, trial
		return out
	}
	at, _ := ruleFor(out, kind)
	if at < 0 {
		at = len(out)
		if n := len(out); n > 0 && out[n-1].Otherwise {
			at = n - 1
		}
	}
	return slices.Insert(out, at, pbRule{When: pbWhen{Kind: kind}, Tier: tier, Trial: trial})
}

func cheaper(tier string) []string {
	i := slices.Index(tunerTiers, tier)
	if i <= 0 {
		return nil
	}
	return tunerTiers[:i]
}

// tuneChange is what a suggestion does to a playbook or a team: Before is the
// part as the tuner saw it, After as it would be.
type tuneChange struct {
	Rules *[]pbRule   `json:"rules,omitempty"`
	Spawn *spawnLimit `json:"spawn,omitempty"`
	Move  *tuneMove   `json:"move,omitempty"`
}

// tuneMove moves a spawned task from one agent to another (phei's move).
type tuneMove struct {
	Task  string `json:"task"`
	Title string `json:"title"`
	From  string `json:"from"`
	To    string `json:"to"`
}

// draft is a suggestion before the store gives it an id and a state.
type draft struct {
	Key      string
	Type     string // tier, trial, end_trial, seats
	Playbook string
	Team     string
	Title    string
	Why      string
	Saving   float64 // the share of cost it saves, when it can say
	Kind     string  // a tier suggestion's kind of task and the tier it gives
	Tier     string
	Before   tuneChange
	After    tuneChange
}

func usd2(v float64) string { return fmt.Sprintf("$%.2f", v) }

func pct(v float64) string { return fmt.Sprintf("%.0f %%", v*100) }

// tierDrafts are the tier, trial and end-of-trial suggestions for pb.
func tierDrafts(pb tunePlaybook, stats map[string]map[string]*tierStat) []draft {
	var out []draft
	rules := pb.Spec.Rules
	kinds := make([]string, 0, len(stats))
	for k := range stats {
		kinds = append(kinds, k)
	}
	slices.Sort(kinds)
	for _, kind := range kinds {
		st := stats[kind]
		get := func(t string) tierStat {
			if s := st[t]; s != nil {
				return *s
			}
			return tierStat{}
		}
		_, cur := ruleFor(rules, kind)
		now := get(cur)
		before := slices.Clone(rules)
		key := "pb:" + pb.ID + ":kind:" + kind
		var trial *pbTrial
		if j := kindRule(rules, kind); j >= 0 {
			trial = rules[j].Trial
		}

		// A cheaper tier that held up as well and costs less per task held.
		suggested := false
		for _, c := range cheaper(cur) {
			s := get(c)
			if s.Tasks < tuneMinTasks || s.rate() < tuneFloor || now.Held == 0 || s.perHeld() > (1-tuneMinSaving)*now.perHeld() {
				continue
			}
			after := withKindRule(rules, kind, c, nil)
			saving := 1 - s.perHeld()/now.perHeld()
			out = append(out, draft{Key: key + ":tier", Type: "tier", Playbook: pb.ID, Saving: saving, Kind: kind, Tier: c,
				Title: fmt.Sprintf("Use %s for %q tasks", c, kind),
				Why: fmt.Sprintf("%s held up on %d of %d %s tasks (%s) at %s per task that held; %s costs %s for %s (%d of %d).",
					c, s.Held, s.Tasks, kind, pct(s.rate()), usd2(s.perHeld()), cur, usd2(now.perHeld()), pct(now.rate()), now.Held, now.Tasks),
				Before: tuneChange{Rules: &before}, After: tuneChange{Rules: &after}})
			suggested = true
			break
		}
		if suggested {
			continue
		}
		switch {
		case trial != nil && get(trial.Tier).Tasks >= tuneMinTasks && get(trial.Tier).rate() < tuneFloor:
			// The trial has its data, and the tier did not hold up.
			s := get(trial.Tier)
			after := withKindRule(rules, kind, cur, nil)
			out = append(out, draft{Key: key + ":end_trial", Type: "end_trial", Playbook: pb.ID,
				Title: fmt.Sprintf("End the %s trial on %q tasks", trial.Tier, kind),
				Why: fmt.Sprintf("%s held up on %d of %d %s tasks (%s), under the %s floor; %s stays.",
					trial.Tier, s.Held, s.Tasks, kind, pct(s.rate()), pct(tuneFloor), cur),
				Before: tuneChange{Rules: &before}, After: tuneChange{Rules: &after}})
		case trial == nil && now.Tasks >= tuneTrialFrom:
			cs := cheaper(cur)
			if len(cs) == 0 {
				continue
			}
			c := cs[len(cs)-1] // one step down
			if get(c).Tasks >= tuneMinTasks {
				continue // judged above: it did not pay
			}
			after := withKindRule(rules, kind, cur, &pbTrial{Tier: c, Every: tuneTrialEvery})
			out = append(out, draft{Key: key + ":trial", Type: "trial", Playbook: pb.ID,
				Title: fmt.Sprintf("Try %s on %q tasks", c, kind),
				Why: fmt.Sprintf("%d %s tasks ran on %s in %d days (%s held up, %s each); %s has %d. A trial runs every %s %s task on %s; a failure is tried again one tier up.",
					now.Tasks, kind, cur, tuneDays, pct(now.rate()), usd2(now.perHeld()), c, get(c).Tasks, ordinal(tuneTrialEvery), kind, c),
				Before: tuneChange{Rules: &before}, After: tuneChange{Rules: &after}})
		}
	}
	return out
}

func ordinal(n int) string {
	switch n {
	case 2:
		return "2nd"
	case 3:
		return "3rd"
	}
	return fmt.Sprintf("%dth", n)
}

// seatUse is how a team used its spawn seats over a window: the minutes all
// were busy and the most busy at once.
type seatUse struct {
	FullMinutes int
	Peak        int
	Since       time.Time // the first spawned task seen, to tell a new team
}

// seatUse samples the team's unfinished spawned tasks every seatStep over
// [from, to). The caller holds l.mu.
func (l *teamLedger) seatUse(team string, limit int, from, to time.Time) seatUse {
	var spans [][2]time.Time
	u := seatUse{}
	for _, t := range l.Tasks {
		if t.Team != team || t.SpawnAgent == "" {
			continue
		}
		end := t.finished()
		if end.IsZero() {
			end = to
		}
		if u.Since.IsZero() || t.Created.Before(u.Since) {
			u.Since = t.Created
		}
		if end.After(from) && t.Created.Before(to) {
			spans = append(spans, [2]time.Time{t.Created, end})
		}
	}
	for at := from; at.Before(to); at = at.Add(seatStep) {
		n := 0
		for _, s := range spans {
			if !at.Before(s[0]) && at.Before(s[1]) {
				n++
			}
		}
		u.Peak = max(u.Peak, n)
		if limit > 0 && n >= limit {
			u.FullMinutes += int(seatStep / time.Minute)
		}
	}
	return u
}

// seatTarget is a team or a playbook whose spawn seats the tuner judges.
type seatTarget struct {
	Key, Playbook, Team, Name string
	Spawn                     spawnLimit
	Uses                      []seatUse
	Room                      float64 // agents' mean 5-hour window use; NaN when unknown
}

// seatDraft suggests one seat more or less, or nothing.
func seatDraft(t seatTarget, now time.Time) (draft, bool) {
	if t.Spawn.Max <= 0 || len(t.Uses) == 0 {
		return draft{}, false
	}
	full, peak := 0, 0
	old := true
	for _, u := range t.Uses {
		full, peak = max(full, u.FullMinutes), max(peak, u.Peak)
		if u.Since.IsZero() || u.Since.After(now.AddDate(0, 0, -seatDays)) {
			old = false
		}
	}
	before := t.Spawn
	d := draft{Key: t.Key, Type: "seats", Playbook: t.Playbook, Team: t.Team, Before: tuneChange{Spawn: &before}}
	switch {
	case full >= seatFullMinutes && (math.IsNaN(t.Room) || t.Room < seatRoomFraction):
		after := spawnLimit{Mode: t.Spawn.Mode, Max: t.Spawn.Max + 1}
		d.After = tuneChange{Spawn: &after}
		d.Title = fmt.Sprintf("Raise spawn seats of %s from %d to %d", t.Name, t.Spawn.Max, after.Max)
		d.Why = fmt.Sprintf("All %d seats were busy for %s in the last %d days", t.Spawn.Max, hoursText(full), seatDays)
		if !math.IsNaN(t.Room) {
			d.Why += fmt.Sprintf(", while its agents used %s of their 5-hour windows on average", pct(t.Room))
		}
		d.Why += "."
	case old && t.Spawn.Max > 1 && peak <= t.Spawn.Max-2:
		after := spawnLimit{Mode: t.Spawn.Mode, Max: t.Spawn.Max - 1}
		d.After = tuneChange{Spawn: &after}
		d.Title = fmt.Sprintf("Lower spawn seats of %s from %d to %d", t.Name, t.Spawn.Max, after.Max)
		d.Why = fmt.Sprintf("At most %d of %d seats were busy at once in the last %d days.", peak, t.Spawn.Max, seatDays)
	default:
		return draft{}, false
	}
	return d, true
}

func hoursText(min int) string {
	if min < 120 {
		return fmt.Sprintf("%d minutes", min)
	}
	return fmt.Sprintf("%.0f hours", float64(min)/60)
}

// tuneInput is a snapshot for one tuner run.
type tuneInput struct {
	Playbooks []tunePlaybook
	Reports   []*UsageReport
	Room      func(agents []string) float64
	Use       func(agent string) (float64, bool) // an agent's 5-hour window use, when known
	Now       time.Time
}

// drafts runs the tuner over the ledger. The caller holds l.mu.
func (l *teamLedger) drafts(in tuneInput) []draft {
	stats := l.kindStats(in.Reports, in.Now.AddDate(0, 0, -tuneDays), in.Now)
	var out []draft
	byID := map[string]tunePlaybook{}
	for _, pb := range in.Playbooks {
		byID[pb.ID] = pb
		out = append(out, tierDrafts(pb, stats[pb.ID])...)
	}
	// Seats: per playbook (its teams together), else per team.
	targets := map[string]*seatTarget{}
	from := in.Now.AddDate(0, 0, -seatDays)
	teamIDs := make([]string, 0, len(l.Teams))
	for id := range l.Teams {
		teamIDs = append(teamIDs, id)
	}
	slices.Sort(teamIDs)
	for _, id := range teamIDs {
		lt := l.Teams[id]
		if lt.Spawn.Max <= 0 || len(lt.Agents) == 0 {
			continue
		}
		key, t := "team:"+id+":seats", &seatTarget{Team: id, Name: "team " + lt.Name, Spawn: lt.Spawn}
		if pb, ok := byID[lt.Playbook]; ok {
			key, t = "pb:"+pb.ID+":seats", &seatTarget{Playbook: pb.ID, Name: "playbook " + pb.Name, Spawn: lt.Spawn}
		} else if lt.Playbook != "" {
			continue // a playbook this phei no longer lists
		}
		if have := targets[key]; have != nil {
			t = have
		} else {
			t.Key = key
			targets[key] = t
		}
		t.Uses = append(t.Uses, l.seatUse(id, lt.Spawn.Max, from, in.Now))
		agents := slices.DeleteFunc(slices.Clone(lt.Agents), func(a string) bool { return strings.HasPrefix(a, "claude-local-") })
		if in.Room != nil {
			r := in.Room(agents)
			if math.IsNaN(t.Room) || t.Room == 0 {
				t.Room = r
			} else if !math.IsNaN(r) {
				t.Room = (t.Room + r) / 2
			}
		} else {
			t.Room = math.NaN()
		}
	}
	keys := make([]string, 0, len(targets))
	for k := range targets {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	for _, k := range keys {
		if d, ok := seatDraft(*targets[k], in.Now); ok {
			out = append(out, d)
		}
	}
	return append(out, l.moveDrafts(in, byID)...)
}

func localAgent(a string) bool { return strings.HasPrefix(a, "claude-local-") }

// moveDrafts suggests, per team and agent near its 5-hour limit, moving one
// of its unfinished spawned tasks to the teammate of the same role with the
// most room: a task that has not started first, else the one started last,
// which has the least work to hand over. Local agents keep their work: it
// may be data that must not leave them. The caller holds l.mu.
func (l *teamLedger) moveDrafts(in tuneInput, byID map[string]tunePlaybook) []draft {
	if in.Use == nil {
		return nil
	}
	teamIDs := make([]string, 0, len(l.Teams))
	for id := range l.Teams {
		teamIDs = append(teamIDs, id)
	}
	slices.Sort(teamIDs)
	var out []draft
	for _, id := range teamIDs {
		lt := l.Teams[id]
		held := map[string][]ledgerTask{}
		for _, t := range l.Tasks {
			if t.Team == id && t.SpawnAgent != "" && (t.Status == "approval" || t.Status == "spawning" || t.Status == "assigned") {
				held[t.SpawnAgent] = append(held[t.SpawnAgent], t)
			}
		}
		agents := make([]string, 0, len(held))
		for a := range held {
			agents = append(agents, a)
		}
		slices.Sort(agents)
		for _, from := range agents {
			use, ok := in.Use(from)
			if localAgent(from) || !ok || use < movePressure {
				continue
			}
			tasks := held[from]
			slices.SortFunc(tasks, func(a, b ledgerTask) int {
				as, bs := a.Status == "assigned", b.Status == "assigned"
				switch {
				case as != bs && !as:
					return -1
				case as != bs:
					return 1
				}
				return b.TakenAt.Compare(a.TakenAt)
			})
			t := tasks[0]
			pool := lt.Agents
			if pb, ok := byID[lt.Playbook]; ok && t.Role != "" {
				for _, r := range pb.Spec.Roles {
					if r.Name == t.Role {
						pool = r.Agents
					}
				}
			}
			to, room := "", 1.0
			for _, a := range pool {
				if a == from || localAgent(a) || strings.HasPrefix(a, "worker:") || !slices.Contains(lt.Agents, a) {
					continue
				}
				if u, ok := in.Use(a); ok && u < moveRoom && u < room {
					to, room = a, u
				}
			}
			if to == "" {
				continue
			}
			state := "It has not started yet."
			if t.Status == "assigned" {
				state = "Its session started on it; it is told to push what it has and hand over to the leader, and then ends."
				if !t.TakenAt.IsZero() {
					state = fmt.Sprintf("Its session started on it %s ago; it is told to push what it has and hand over to the leader, and then ends.",
						hoursText(int(in.Now.Sub(t.TakenAt)/time.Minute)))
				}
			}
			title := cmpOr(t.Title, t.ID)
			out = append(out, draft{Key: "team:" + id + ":move:" + t.ID, Type: "move", Team: id,
				Title: fmt.Sprintf("Move %q from %s to %s", title, from, to),
				Why: fmt.Sprintf("%s is at %s of its 5-hour window with %d unfinished %s; %s is at %s. %s",
					from, pct(use), len(tasks), plural(len(tasks), "task"), to, pct(room), state),
				After: tuneChange{Move: &tuneMove{Task: t.ID, Title: title, From: from, To: to}}})
		}
	}
	return out
}

func plural(n int, noun string) string {
	if n == 1 {
		return noun
	}
	return noun + "s"
}
