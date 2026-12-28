package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"slices"
	"time"
)

// Tuning modes (draft C step 4). Each team is off (no suggestions for it),
// suggest (the default: an admin decides) or auto. In auto the tuner applies
// tier, trial and seat suggestions by itself, at most one a day for a
// playbook (or a team without one), when every team on the playbook is in
// auto; moves stay suggestions. It tells the leaders (phei's playbook note)
// and the user (a phei report), and undoes a tier it chose when that tier
// holds up on less than tuneFloor of its next tuneMinTasks tasks. Only an
// admin sets a mode (decided 28 Dec 2026).

const (
	tuneOff     = "off"
	tuneSuggest = "suggest"
	tuneAuto    = "auto"

	autoEvery = 24 * time.Hour // one automatic change per playbook or team

	watching    = "watching"
	watchHeld   = "held"
	watchUndone = "undone"
)

var autoTypes = []string{"tier", "trial", "end_trial", "seats"}

// mode is a team's tuning mode; the caller holds s.mu.
func (s *suggestionStore) mode(team string) string {
	if m := s.Modes[team]; m != "" {
		return m
	}
	return tuneSuggest
}

// scope is the teams a suggestion changes: those on its playbook, or its team.
func scope(sg suggestion, byPlaybook map[string][]string) []string {
	if sg.Playbook != "" {
		return byPlaybook[sg.Playbook]
	}
	return []string{sg.Team}
}

// all says whether every team of the scope is in mode m; the caller holds s.mu.
func (s *suggestionStore) all(teams []string, m string) bool {
	if len(teams) == 0 {
		return false
	}
	for _, t := range teams {
		if s.mode(t) != m {
			return false
		}
	}
	return true
}

// withoutOff drops drafts whose teams are all off; the caller holds s.mu.
func (s *suggestionStore) withoutOff(drafts []draft, byPlaybook map[string][]string) []draft {
	return slices.DeleteFunc(slices.Clone(drafts), func(d draft) bool {
		return s.all(scope(suggestion{Playbook: d.Playbook, Team: d.Team}, byPlaybook), tuneOff)
	})
}

// playbookTeams is the teams on each playbook; the caller holds l.mu.
func (l *teamLedger) playbookTeams() map[string][]string {
	out := map[string][]string{}
	for id, t := range l.Teams {
		if t.Playbook != "" {
			out[t.Playbook] = append(out[t.Playbook], id)
		}
	}
	for _, ids := range out {
		slices.Sort(ids)
	}
	return out
}

func scopeKey(sg suggestion) string {
	if sg.Playbook != "" {
		return "pb:" + sg.Playbook
	}
	return "team:" + sg.Team
}

// autoTune applies what auto mode may apply and watches what it applied.
func (b *Broker) autoTune(ctx context.Context, byPlaybook map[string][]string, in tuneInput) {
	s := b.suggestions
	s.mu.Lock()
	recent := map[string]bool{}
	for _, it := range s.Items {
		if it.Auto && in.Now.Sub(it.Decided) < autoEvery {
			recent[scopeKey(*it)] = true
		}
	}
	var apply, watch []suggestion
	ids := make([]string, 0, len(s.Items))
	for id := range s.Items {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	for _, id := range ids {
		it := s.Items[id]
		switch {
		case it.State == sugOpen && slices.Contains(autoTypes, it.Type) && !recent[scopeKey(*it)] && s.all(scope(*it, byPlaybook), tuneAuto):
			recent[scopeKey(*it)] = true
			apply = append(apply, *it)
		case it.State == sugApplied && it.Auto && it.Watch == watching:
			watch = append(watch, *it)
		}
	}
	s.mu.Unlock()

	for _, sg := range apply {
		version, err := b.applyChange(ctx, sg, sg.Before, sg.After, fmt.Sprintf("the team tuner (automatic mode): %s. %s", sg.Title, sg.Why))
		if err != nil {
			log.Printf("tuner: automatic %s: %v", sg.Title, err)
			continue
		}
		b.decide(sg.ID, sugApplied, version, func(it *suggestion) {
			it.Auto = true
			if it.Type == "tier" {
				it.Watch = watching
			}
		})
		b.tunerReport(ctx, "Team tuner applied a change", fmt.Sprintf("%s: %s. %s Undo it on the team board.", scopeName(b, sg), sg.Title, sg.Why))
	}

	for _, sg := range watch {
		b.ledger.mu.Lock()
		st := b.ledger.since(byPlaybook[sg.Playbook], sg.Kind, sg.Tier, sg.Decided)
		b.ledger.mu.Unlock()
		if st.Tasks < tuneMinTasks {
			continue
		}
		if st.rate() >= tuneFloor {
			b.decide(sg.ID, "", 0, func(it *suggestion) { it.Watch = watchHeld })
			continue
		}
		note := fmt.Sprintf("the team tuner undid %q: %s held up on %d of %d %s tasks since (%s), under the %s floor.",
			sg.Title, sg.Tier, st.Held, st.Tasks, sg.Kind, pct(st.rate()), pct(tuneFloor))
		version, err := b.applyChange(ctx, sg, sg.After, sg.Before, note)
		if errors.Is(err, errChanged) {
			// Someone changed the playbook since: leave it to them, but say so.
			b.decide(sg.ID, "", 0, func(it *suggestion) { it.Watch = "" })
			b.tunerReport(ctx, "Team tuner could not undo a change", fmt.Sprintf("%s: %s", scopeName(b, sg), note+" The playbook changed since, so it was left as it is."))
			continue
		}
		if err != nil {
			log.Printf("tuner: undo %s: %v", sg.Title, err)
			continue
		}
		b.decide(sg.ID, sugUndone, version, func(it *suggestion) { it.Watch = watchUndone })
		b.tunerReport(ctx, "Team tuner undid a change", fmt.Sprintf("%s: %s", scopeName(b, sg), note))
	}
}

// decide records an automatic decision; state "" keeps the state.
func (b *Broker) decide(id, state string, version int, edit func(*suggestion)) {
	s := b.suggestions
	s.mu.Lock()
	defer s.mu.Unlock()
	it, ok := s.Items[id]
	if !ok {
		return
	}
	if state != "" {
		it.State, it.Decided, it.By, it.Version = state, time.Now(), "tuner", version
	}
	edit(it)
	s.save()
}

// since sums how kind did on tier in the given teams after t; the caller
// holds l.mu.
func (l *teamLedger) since(teams []string, kind, tier string, t time.Time) tierStat {
	st := tierStat{}
	for _, k := range l.Tasks {
		f := k.finished()
		if k.Kind != kind || cmpOr(k.Tier, "default") != tier || k.SpawnAgent == "" || k.ReviewOf != "" || f.IsZero() || !f.After(t) ||
			(k.Status != "done" && k.Status != "failed") || !slices.Contains(teams, k.Team) {
			continue
		}
		st.Tasks++
		if l.heldUp(k) {
			st.Held++
		}
	}
	return st
}

func scopeName(b *Broker, sg suggestion) string {
	b.ledger.mu.Lock()
	defer b.ledger.mu.Unlock()
	if sg.Playbook != "" {
		for _, t := range b.ledger.Teams {
			if t.Playbook == sg.Playbook {
				return "Playbook of team " + t.Name
			}
		}
		return "Playbook " + sg.Playbook
	}
	if t := b.ledger.Teams[sg.Team]; t != nil {
		return "Team " + t.Name
	}
	return "Team " + sg.Team
}

// tunerReport tells the user through phei, like the weekly summary.
func (b *Broker) tunerReport(ctx context.Context, title, text string) {
	body := map[string]string{"source": "marathon", "title": title, "summary": text, "urgency": "low"}
	if err := b.phei.do(ctx, http.MethodPost, "/api/reports", body, nil, nil); err != nil {
		log.Printf("tuner: report: %v", err)
	}
}

// handleTuningMode: PUT /api/teams/{team}/tuning {mode: off|suggest|auto}
// (admins).
func (b *Broker) handleTuningMode(w http.ResponseWriter, r *http.Request) {
	team := r.PathValue("team")
	if !teamIDRe.MatchString(team) {
		fail(w, http.StatusBadRequest, "bad team id")
		return
	}
	var in struct {
		Mode string `json:"mode"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<10)).Decode(&in); err != nil || !slices.Contains([]string{tuneOff, tuneSuggest, tuneAuto}, in.Mode) {
		fail(w, http.StatusBadRequest, `send {"mode": "off" | "suggest" | "auto"}`)
		return
	}
	b.ledger.mu.Lock()
	_, known := b.ledger.Teams[team]
	b.ledger.mu.Unlock()
	if !known {
		fail(w, http.StatusNotFound, "no such team")
		return
	}
	s := b.suggestions
	s.mu.Lock()
	if in.Mode == tuneSuggest {
		delete(s.Modes, team)
	} else {
		s.Modes[team] = in.Mode
	}
	s.tuned = time.Time{} // look again with the new mode on the next read
	s.save()
	s.mu.Unlock()
	who, _, _ := b.sessionPrincipal(r)
	log.Printf("tuner: team %s set to %s by %s", team, in.Mode, cmpOr(who, "admin"))
	writeJSON(w, http.StatusOK, map[string]string{"mode": in.Mode})
}

// week lists the suggestions applied or undone in [from, to), oldest first,
// for the weekly summary.
func (s *suggestionStore) week(from, to time.Time) []string {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	var its []*suggestion
	for _, it := range s.Items {
		if (it.State == sugApplied || it.State == sugUndone) && !it.Decided.Before(from) && it.Decided.Before(to) {
			its = append(its, it)
		}
	}
	slices.SortFunc(its, func(a, b *suggestion) int { return a.Decided.Compare(b.Decided) })
	out := make([]string, 0, len(its))
	for _, it := range its {
		by := it.By
		if by == "tuner" {
			by = "the tuner"
		}
		out = append(out, fmt.Sprintf("%s %s (by %s)", it.State, it.Title, by))
	}
	return out
}
