package main

import (
	"context"
	"encoding/json"
	"log"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Team scorecard (draft A of "Leaner agent teams"): what a team's finished
// work costs with its leader's own tokens, how long tasks and held questions
// take, and how often "done" held up. phei (#24 there) keeps the facts while
// a task, term or question is live, but drops finished tasks after 7 days and
// questions after their retention; the broker copies what it sees into a
// ledger it keeps for teamLedgerDays, and scores from that and the usage
// reports (the relay sends usageDays of rows, at an hour's resolution).

const (
	teamLedgerFile   = "team-history.json"
	teamLedgerDays   = 90
	teamObserveEvery = time.Minute
	// reworkDays: a task on the same branch, or one escalated from it, this
	// soon after a done task means the done did not hold.
	reworkDays = 7
)

type ledgerTask struct {
	ID            string    `json:"id"`
	Team          string    `json:"team"`
	Title         string    `json:"title"`
	Status        string    `json:"status"`
	Tier          string    `json:"tier,omitempty"`
	Role          string    `json:"role,omitempty"` // the playbook role it was spawned in
	EscalatedFrom string    `json:"escalatedFrom,omitempty"`
	Branch        string    `json:"branch,omitempty"`
	Created       time.Time `json:"created"`
	Updated       time.Time `json:"updated"`
	TakenAt       time.Time `json:"takenAt,omitzero"`
	FinishedAt    time.Time `json:"finishedAt,omitzero"`
	Check         string    `json:"check,omitempty"` // the state of its check run again (checks.go)
	// For the tuner (tuner.go): the spec's kind, the tier a playbook trial
	// ran it on, the agent it was spawned on, and its review.
	Kind        string `json:"kind,omitempty"`
	Trial       string `json:"trial,omitempty"`
	SpawnAgent  string `json:"spawnAgent,omitempty"`
	ReviewOf    string `json:"reviewOf,omitempty"`
	ReviewState string `json:"reviewState,omitempty"`
}

// finished is when the task ended, or zero while it runs. A phei from
// before #24 has no finishedAt: its last update stands in.
func (t ledgerTask) finished() time.Time {
	switch t.Status {
	case "done", "failed", "cancelled":
		if !t.FinishedAt.IsZero() {
			return t.FinishedAt
		}
		return t.Updated
	}
	return time.Time{}
}

type leaderTerm struct {
	SessionID string    `json:"sessionId"`
	Agent     string    `json:"agent"`
	How       string    `json:"how"`
	Start     time.Time `json:"start"`
	End       time.Time `json:"end,omitzero"`
}

type ledgerQuestion struct {
	Team  string    `json:"team"`
	By    string    `json:"by"`
	Since time.Time `json:"since"`
	Until time.Time `json:"until,omitzero"`
	How   string    `json:"how,omitempty"`
}

type ledgerTeam struct {
	Name  string       `json:"name"`
	Terms []leaderTerm `json:"terms,omitempty"`
	// Playbook is the playbook it follows, Spawn its spawn policy now.
	Playbook string     `json:"playbook,omitempty"`
	Spawn    spawnLimit `json:"spawn,omitzero"`
	Agents   []string   `json:"agents,omitempty"`
}

// spawnLimit is phei's spawn policy of a team or playbook.
type spawnLimit struct {
	Mode string `json:"mode,omitempty"`
	Max  int    `json:"max,omitempty"`
}

type teamLedger struct {
	mu        sync.Mutex
	path      string                    // "" keeps it in memory only
	Teams     map[string]*ledgerTeam    `json:"teams"`
	Tasks     map[string]ledgerTask     `json:"tasks"`
	Questions map[string]ledgerQuestion `json:"questions"`
	// History says phei reports takenAt, finishedAt, leaderTerms and holds.
	History  bool `json:"history"`
	observed time.Time
}

func newTeamLedger(stateDir string) *teamLedger {
	l := &teamLedger{Teams: map[string]*ledgerTeam{}, Tasks: map[string]ledgerTask{}, Questions: map[string]ledgerQuestion{}}
	if stateDir == "" {
		return l
	}
	l.path = filepath.Join(stateDir, teamLedgerFile)
	raw, err := os.ReadFile(l.path)
	if err != nil {
		if !os.IsNotExist(err) {
			log.Printf("team history: %v", err)
		}
		return l
	}
	if err := json.Unmarshal(raw, l); err != nil {
		log.Printf("team history: %s: %v", l.path, err)
	}
	if l.Teams == nil {
		l.Teams = map[string]*ledgerTeam{}
	}
	if l.Tasks == nil {
		l.Tasks = map[string]ledgerTask{}
	}
	if l.Questions == nil {
		l.Questions = map[string]ledgerQuestion{}
	}
	return l
}

// save writes the ledger; the caller holds l.mu.
func (l *teamLedger) save() {
	if l.path == "" {
		return
	}
	raw, _ := json.Marshal(l)
	tmp := l.path + ".tmp"
	if err := os.WriteFile(tmp, raw, 0o600); err != nil {
		log.Printf("team history: %v", err)
		return
	}
	if err := os.Rename(tmp, l.path); err != nil {
		log.Printf("team history: %v", err)
	}
}

// pheiTeamView is what the ledger reads of phei's GET /api/teams.
type pheiTeamView struct {
	Team struct {
		ID          string       `json:"id"`
		Name        string       `json:"name"`
		LeaderTerms []leaderTerm `json:"leaderTerms"`
		Agents      []string     `json:"agents"`
		Spawn       spawnLimit   `json:"spawn"`
		Playbook    *struct {
			ID string `json:"id"`
		} `json:"playbook"`
	} `json:"team"`
	Tasks []struct {
		ID            string    `json:"id"`
		Title         string    `json:"title"`
		Status        string    `json:"status"`
		Tier          string    `json:"tier"`
		Role          string    `json:"role"`
		EscalatedFrom string    `json:"escalatedFrom"`
		Created       time.Time `json:"created"`
		Updated       time.Time `json:"updated"`
		TakenAt       time.Time `json:"takenAt"`
		FinishedAt    time.Time `json:"finishedAt"`
		Report        *struct {
			Branch string `json:"branch"`
		} `json:"report"`
		Check *struct {
			State string `json:"state"`
		} `json:"check"`
		Spec *struct {
			Kind string `json:"kind"`
		} `json:"spec"`
		Trial       string `json:"trial"`
		SpawnAgent  string `json:"spawnAgent"`
		ReviewOf    string `json:"reviewOf"`
		ReviewState string `json:"reviewState"`
	} `json:"tasks"`
	Questions []heldQuestion `json:"questions"`
}

type heldQuestion struct {
	ID   string `json:"id"`
	Hold struct {
		By    string    `json:"by"`
		Since time.Time `json:"since"`
		Until time.Time `json:"until"`
		How   string    `json:"how"`
	} `json:"hold"`
}

// merge takes in one look at phei's teams; it returns the held questions
// that were open in the ledger and are no longer held, to look up.
func (l *teamLedger) merge(views []pheiTeamView, now time.Time) (gone []string) {
	held := map[string]bool{}
	for _, v := range views {
		id := v.Team.ID
		lt := l.Teams[id]
		if lt == nil {
			lt = &ledgerTeam{}
			l.Teams[id] = lt
		}
		lt.Name, lt.Spawn, lt.Agents, lt.Playbook = v.Team.Name, v.Team.Spawn, v.Team.Agents, ""
		if v.Team.Playbook != nil {
			lt.Playbook = v.Team.Playbook.ID
		}
		if len(v.Team.LeaderTerms) > 0 {
			l.History = true
			lt.Terms = mergeTerms(lt.Terms, v.Team.LeaderTerms)
		}
		for _, t := range v.Tasks {
			if !t.TakenAt.IsZero() || !t.FinishedAt.IsZero() {
				l.History = true
			}
			lt := ledgerTask{ID: t.ID, Team: id, Title: t.Title, Status: t.Status, Tier: t.Tier, Role: t.Role, EscalatedFrom: t.EscalatedFrom,
				Created: t.Created, Updated: t.Updated, TakenAt: t.TakenAt, FinishedAt: t.FinishedAt,
				Trial: t.Trial, SpawnAgent: t.SpawnAgent, ReviewOf: t.ReviewOf, ReviewState: t.ReviewState}
			if t.Spec != nil {
				lt.Kind = t.Spec.Kind
			}
			if t.Report != nil {
				lt.Branch = t.Report.Branch
			}
			if t.Check != nil {
				lt.Check = t.Check.State
			}
			l.Tasks[t.ID] = lt
		}
		for _, q := range v.Questions {
			if q.Hold.By == "" {
				continue
			}
			l.History = true
			held[q.ID] = true
			l.Questions[q.ID] = ledgerQuestion{Team: id, By: q.Hold.By, Since: q.Hold.Since, Until: q.Hold.Until, How: q.Hold.How}
		}
	}
	for id, q := range l.Questions {
		if q.Until.IsZero() && !held[id] {
			gone = append(gone, id)
		}
	}
	l.prune(now)
	return gone
}

// mergeTerms keeps the ledger's terms phei no longer lists (it keeps 50) and
// takes phei's word for the rest; terms are told apart by session and start.
func mergeTerms(have, fresh []leaderTerm) []leaderTerm {
	key := func(t leaderTerm) string { return t.SessionID + "@" + t.Start.UTC().Format(time.RFC3339Nano) }
	byKey := map[string]int{}
	out := slices.Clone(have)
	for i, t := range out {
		byKey[key(t)] = i
	}
	for _, t := range fresh {
		if i, ok := byKey[key(t)]; ok {
			out[i] = t
		} else {
			byKey[key(t)] = len(out)
			out = append(out, t)
		}
	}
	slices.SortFunc(out, func(a, b leaderTerm) int { return a.Start.Compare(b.Start) })
	return out
}

// prune drops what ended more than teamLedgerDays ago; the caller holds l.mu.
func (l *teamLedger) prune(now time.Time) {
	cut := now.AddDate(0, 0, -teamLedgerDays)
	for id, t := range l.Tasks {
		if f := t.finished(); !f.IsZero() && f.Before(cut) {
			delete(l.Tasks, id)
		}
	}
	for id, q := range l.Questions {
		if q.Since.Before(cut) {
			delete(l.Questions, id)
		}
	}
	for _, t := range l.Teams {
		t.Terms = slices.DeleteFunc(t.Terms, func(tm leaderTerm) bool { return !tm.End.IsZero() && tm.End.Before(cut) })
	}
}

// observeTeams copies phei's teams into the ledger, and the end of every
// hold it saw begin.
func (b *Broker) observeTeams(ctx context.Context) error {
	var views []pheiTeamView
	if err := b.phei.do(ctx, http.MethodGet, "/api/teams", nil, nil, &views); err != nil {
		return err
	}
	l := b.ledger
	l.mu.Lock()
	gone := l.merge(views, time.Now())
	l.mu.Unlock()
	ended := map[string]ledgerQuestion{}
	for _, id := range gone {
		var q heldQuestion
		err := b.phei.do(ctx, http.MethodGet, "/api/questions/"+id, nil, nil, &q)
		switch {
		case err == nil && !q.Hold.Until.IsZero():
			ended[id] = ledgerQuestion{Until: q.Hold.Until, How: q.Hold.How}
		case pheiStatus(err) == http.StatusNotFound:
			ended[id] = ledgerQuestion{Until: time.Now(), How: "unknown"}
		}
	}
	l.mu.Lock()
	for id, e := range ended {
		if q, ok := l.Questions[id]; ok {
			q.Until, q.How = e.Until, e.How
			l.Questions[id] = q
		}
	}
	l.observed = time.Now()
	l.save()
	l.mu.Unlock()
	return nil
}

func (b *Broker) runTeamObserver() {
	for range time.Tick(teamObserveEvery) {
		if !b.phei.on() {
			continue
		}
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		if err := b.observeTeams(ctx); err != nil {
			log.Printf("team history: phei: %v", err)
		}
		cancel()
	}
}

// teamScore is one team's scorecard over a period, as /api/teams/{id}/score
// and the weekly summary show it. Money is at API prices; NaN (null in JSON)
// where there is nothing to divide by.
type teamScore struct {
	Team    string    `json:"team"`
	Name    string    `json:"name"`
	From    time.Time `json:"from"`
	To      time.Time `json:"to"`
	History bool      `json:"history"` // phei reports the timings (#24 there)

	Done      int `json:"done"`
	Failed    int `json:"failed"`
	Cancelled int `json:"cancelled"`

	DoneCost   float64 `json:"doneCost"`
	FailedCost float64 `json:"failedCost"`
	LeaderCost float64 `json:"leaderCost"`
	// PerDone is everything the team spent on finished work, its leader
	// included, per done task.
	PerDone     jsonFloat `json:"perDone"`
	LeaderShare jsonFloat `json:"leaderShare"`
	DoneRate    jsonFloat `json:"doneRate"`

	// Medians in seconds: open to finished (LeadTime) and taken to finished
	// (WorkTime) of done tasks, and how long held questions waited.
	LeadTime     jsonFloat      `json:"leadTime"`
	WorkTime     jsonFloat      `json:"workTime"`
	QuestionWait jsonFloat      `json:"questionWait"`
	Holds        map[string]int `json:"holds"` // how held questions ended: answered, forwarded, timeout, ...

	Rework int `json:"rework"` // done tasks that did not hold
	// Checks counts done tasks by how their done_when went when it was run
	// again: pass, fail, error, not_runnable (TEAM_CHECKS=on).
	Checks map[string]int `json:"checks"`
	ByTier []tierLine     `json:"byTier"`
	// ByRole is the same by playbook role, for tasks spawned in one.
	ByRole []roleLine `json:"byRole"`
}

type roleLine struct {
	Role    string    `json:"role"`
	Tasks   int       `json:"tasks"`
	Done    int       `json:"done"`
	Failed  int       `json:"failed"`
	PerDone jsonFloat `json:"perDone"`
}

type tierLine struct {
	Tier    string    `json:"tier"`
	Tasks   int       `json:"tasks"`
	Done    int       `json:"done"`
	Failed  int       `json:"failed"`
	PerDone jsonFloat `json:"perDone"`
}

// jsonFloat is a float that is null in JSON when it is NaN.
type jsonFloat float64

func (f jsonFloat) MarshalJSON() ([]byte, error) {
	if math.IsNaN(float64(f)) || math.IsInf(float64(f), 0) {
		return []byte("null"), nil
	}
	return strconv.AppendFloat(nil, float64(f), 'f', -1, 64), nil
}

func ratio(a, b float64) jsonFloat {
	if b == 0 {
		return jsonFloat(math.NaN())
	}
	return jsonFloat(a / b)
}

func median(xs []float64) jsonFloat {
	if len(xs) == 0 {
		return jsonFloat(math.NaN())
	}
	slices.Sort(xs)
	n := len(xs)
	if n%2 == 1 {
		return jsonFloat(xs[n/2])
	}
	return jsonFloat((xs[n/2-1] + xs[n/2]) / 2)
}

// bareSession is a phei session id as the relay names it: phei calls a
// Claude Code session cc-<uuid>.
func bareSession(sid string) string { return strings.TrimPrefix(sid, "cc-") }

// scoreTeam scores team over [from, to): the tasks that finished in it, the
// tokens their sessions used (all of them, whenever), and the leader
// sessions' tokens while they led, by the hour. The caller holds l.mu.
func (l *teamLedger) scoreTeam(reps []*UsageReport, team string, from, to time.Time) teamScore {
	s := teamScore{Team: team, From: from, To: to, History: l.History, Holds: map[string]int{}, Checks: map[string]int{}}
	lt := l.Teams[team]
	if lt != nil {
		s.Name = lt.Name
	}
	finished := map[string]ledgerTask{}
	for id, t := range l.Tasks {
		if f := t.finished(); t.Team == team && !f.IsZero() && !f.Before(from) && f.Before(to) {
			finished[id] = t
		}
	}

	taskCost := map[string]float64{}
	for _, rep := range reps {
		for _, row := range rep.Rows {
			p, _ := priceFor(row.Model)
			c := row.Tokens.cost(p)
			if id := rep.Sessions[row.Session].task(); id != "" {
				if _, ok := finished[id]; ok {
					taskCost[id] += c
				}
				continue // a task's session is not leading
			}
			if lt != nil && leaderAt(lt.Terms, row.Session, time.Unix(row.Hour, 0), from, to) {
				s.LeaderCost += c
			}
		}
	}

	tiers := map[string]*tierLine{}
	tierCost := map[string]float64{}
	roles := map[string]*roleLine{}
	roleCost := map[string]float64{}
	var lead, work []float64
	for id, t := range finished {
		tier := cmpOr(t.Tier, "default")
		tl := tiers[tier]
		if tl == nil {
			tl = &tierLine{Tier: tier}
			tiers[tier] = tl
		}
		tl.Tasks++
		c := taskCost[id]
		if t.Role != "" {
			rl := roles[t.Role]
			if rl == nil {
				rl = &roleLine{Role: t.Role}
				roles[t.Role] = rl
			}
			rl.Tasks++
			switch t.Status {
			case "done":
				rl.Done++
				roleCost[t.Role] += c
			case "failed":
				rl.Failed++
				roleCost[t.Role] += c
			}
		}
		switch t.Status {
		case "done":
			s.Done++
			s.DoneCost += c
			tl.Done++
			tierCost[tier] += c
			f := t.finished()
			lead = append(lead, f.Sub(t.Created).Seconds())
			if !t.TakenAt.IsZero() {
				work = append(work, f.Sub(t.TakenAt).Seconds())
			}
			if l.reworked(t) {
				s.Rework++
			}
			if t.Check != "" {
				s.Checks[t.Check]++
			}
		case "failed":
			s.Failed++
			s.FailedCost += c
			tl.Failed++
			tierCost[tier] += c
		default:
			s.Cancelled++
		}
	}
	total := s.DoneCost + s.FailedCost + s.LeaderCost
	s.PerDone = ratio(total, float64(s.Done))
	s.LeaderShare = ratio(s.LeaderCost, total)
	s.DoneRate = ratio(float64(s.Done), float64(s.Done+s.Failed))
	s.LeadTime, s.WorkTime = median(lead), median(work)
	for _, tl := range tiers {
		tl.PerDone = ratio(tierCost[tl.Tier], float64(tl.Done))
		s.ByTier = append(s.ByTier, *tl)
	}
	slices.SortFunc(s.ByTier, func(a, b tierLine) int { return strings.Compare(tierOrder(a.Tier), tierOrder(b.Tier)) })
	s.ByRole = []roleLine{}
	for _, rl := range roles {
		rl.PerDone = ratio(roleCost[rl.Role], float64(rl.Done))
		s.ByRole = append(s.ByRole, *rl)
	}
	slices.SortFunc(s.ByRole, func(a, b roleLine) int { return strings.Compare(a.Role, b.Role) })

	var waits []float64
	for _, q := range l.Questions {
		if q.Team != team || q.Since.Before(from) || !q.Since.Before(to) {
			continue
		}
		if q.Until.IsZero() {
			s.Holds["held"]++
			continue
		}
		s.Holds[q.How]++
		waits = append(waits, q.Until.Sub(q.Since).Seconds())
	}
	s.QuestionWait = median(waits)
	return s
}

// leaderAt says whether session (as the relay names it) led the team in the
// hour at, within [from, to). Usage is by the hour: an hour a term starts
// or ends in counts whole.
func leaderAt(terms []leaderTerm, session string, at, from, to time.Time) bool {
	if at.Before(from) || !at.Before(to) {
		return false
	}
	end := at.Add(time.Hour)
	for _, t := range terms {
		if bareSession(t.SessionID) != session {
			continue
		}
		if t.Start.Before(end) && (t.End.IsZero() || t.End.After(at)) {
			return true
		}
	}
	return false
}

// reworked says whether a later task redid done task t: one escalated from
// it, or one on its branch, opened within reworkDays of its end. The caller
// holds l.mu.
func (l *teamLedger) reworked(t ledgerTask) bool {
	end := t.finished()
	until := end.AddDate(0, 0, reworkDays)
	for _, o := range l.Tasks {
		if o.ID == t.ID || o.Created.Before(end) || o.Created.After(until) {
			continue
		}
		if o.EscalatedFrom == t.ID || (t.Branch != "" && o.Branch == t.Branch) {
			return true
		}
	}
	return false
}

func tierOrder(t string) string {
	switch t {
	case "small":
		return "0"
	case "default":
		return "1"
	case "large":
		return "2"
	}
	return "3" + t
}

func cmpOr(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

// usageReports is a snapshot of every agent's last usage report.
func (b *Broker) usageReports() []*UsageReport {
	b.usage.mu.Lock()
	defer b.usage.mu.Unlock()
	reps := make([]*UsageReport, 0, len(b.usage.agents))
	for _, r := range b.usage.agents {
		reps = append(reps, r)
	}
	return reps
}

// freshLedger looks at phei again unless the observer just did.
func (b *Broker) freshLedger(ctx context.Context) error {
	b.ledger.mu.Lock()
	recent := time.Since(b.ledger.observed) < taskInfoTTL
	b.ledger.mu.Unlock()
	if recent || !b.phei.on() {
		return nil
	}
	return b.observeTeams(ctx)
}

// handleTeamScore: GET /api/teams/{team}/score?days=7 (1 to 90) is the team's
// scorecard for the last days, with the period before it to compare.
func (b *Broker) handleTeamScore(w http.ResponseWriter, r *http.Request) {
	days, err := strconv.Atoi(cmpOr(r.URL.Query().Get("days"), "7"))
	if err != nil || days < 1 || days > teamLedgerDays {
		fail(w, http.StatusBadRequest, "days must be 1 to 90")
		return
	}
	errText := ""
	if err := b.freshLedger(r.Context()); err != nil {
		errText = "phei: " + err.Error()
	}
	team := r.PathValue("team")
	to := time.Now().Truncate(time.Hour).Add(time.Hour)
	from := to.AddDate(0, 0, -days)
	reps := b.usageReports()
	b.ledger.mu.Lock()
	if _, ok := b.ledger.Teams[team]; !ok {
		b.ledger.mu.Unlock()
		fail(w, http.StatusNotFound, "no such team")
		return
	}
	cur := b.ledger.scoreTeam(reps, team, from, to)
	prev := b.ledger.scoreTeam(reps, team, from.AddDate(0, 0, -days), from)
	b.ledger.mu.Unlock()
	writeJSON(w, http.StatusOK, map[string]any{"score": cur, "previous": prev, "error": errText})
}
