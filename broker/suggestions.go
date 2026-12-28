package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"sync"
	"time"
)

// Suggestions of the team tuner (tuner.go), as the team board shows them.
// An open suggestion is applied, dismissed or left; an applied one can be
// undone while the playbook or team still looks as it left it. The store
// keeps decided ones for the log. After a decision the tuner stays quiet on
// the same thing for dismissDays, so a raised seat count is not raised again
// on last week's numbers.

const (
	suggestionsFile = "team-suggestions.json"
	dismissDays     = 14
	suggestionDays  = 90 // decided suggestions are kept this long
	// tuneEvery: tiers and seats change slowly, usage pressure does not.
	tuneEvery = 10 * time.Minute
)

var suggestionIDRe = regexp.MustCompile(`^s_[0-9a-f]{16}$`)

// Suggestion states.
const (
	sugOpen      = "open"
	sugApplied   = "applied"
	sugDismissed = "dismissed"
	sugUndone    = "undone"
)

type suggestion struct {
	ID       string     `json:"id"`
	Key      string     `json:"key"`
	Type     string     `json:"type"`
	Playbook string     `json:"playbook,omitempty"`
	Team     string     `json:"team,omitempty"`
	Title    string     `json:"title"`
	Why      string     `json:"why"`
	Saving   jsonFloat  `json:"saving,omitempty"`
	Before   tuneChange `json:"before"`
	After    tuneChange `json:"after"`
	State    string     `json:"state"`
	Created  time.Time  `json:"created"`
	Updated  time.Time  `json:"updated"`
	Decided  time.Time  `json:"decided,omitzero"`
	By       string     `json:"by,omitempty"`
	// Version is the playbook version an apply or undo saved.
	Version int `json:"version,omitempty"`
	// Kind and Tier: what a tier suggestion gives which kind of task.
	Kind string `json:"kind,omitempty"`
	Tier string `json:"tier,omitempty"`
	// Auto: the tuner applied it by itself (autotune.go); Watch is how its
	// next tasks went: watching, held or undone.
	Auto  bool   `json:"auto,omitempty"`
	Watch string `json:"watch,omitempty"`
}

type suggestionStore struct {
	mu    sync.Mutex
	path  string
	Items map[string]*suggestion `json:"items"`
	// Modes is each team's tuning mode (autotune.go); a team not in it suggests.
	Modes map[string]string `json:"modes,omitempty"`
	tuned time.Time
}

func newSuggestionStore(stateDir string) *suggestionStore {
	s := &suggestionStore{Items: map[string]*suggestion{}, Modes: map[string]string{}}
	if stateDir == "" {
		return s
	}
	s.path = filepath.Join(stateDir, suggestionsFile)
	raw, err := os.ReadFile(s.path)
	switch {
	case os.IsNotExist(err):
	case err != nil:
		log.Printf("suggestions: %v", err)
	default:
		if err := json.Unmarshal(raw, s); err != nil {
			log.Printf("suggestions: %s: %v", s.path, err)
		}
	}
	if s.Items == nil {
		s.Items = map[string]*suggestion{}
	}
	if s.Modes == nil {
		s.Modes = map[string]string{}
	}
	return s
}

// save writes the store; the caller holds s.mu.
func (s *suggestionStore) save() {
	if s.path == "" {
		return
	}
	raw, _ := json.Marshal(s)
	tmp := s.path + ".tmp"
	if err := os.WriteFile(tmp, raw, 0o600); err != nil {
		log.Printf("suggestions: %v", err)
		return
	}
	if err := os.Rename(tmp, s.path); err != nil {
		log.Printf("suggestions: %v", err)
	}
}

func newSuggestionID() string {
	var b [8]byte
	_, _ = rand.Read(b[:])
	return "s_" + hex.EncodeToString(b[:])
}

// refresh takes in one tuner run: open suggestions follow the numbers or
// go when their condition is gone; a dismissed one stays quiet for
// dismissDays. The caller holds s.mu.
func (s *suggestionStore) refresh(drafts []draft, now time.Time) {
	seen := map[string]bool{}
	byKey := map[string][]*suggestion{}
	for _, it := range s.Items {
		byKey[it.Key] = append(byKey[it.Key], it)
	}
	for _, d := range drafts {
		seen[d.Key] = true
		var open *suggestion
		quiet := false
		for _, it := range byKey[d.Key] {
			switch {
			case it.State == sugOpen:
				open = it
			case now.Sub(it.Decided) < dismissDays*24*time.Hour:
				quiet = true // dismissed, applied or undone lately
			}
		}
		switch {
		case open != nil:
			open.Type, open.Playbook, open.Team, open.Title, open.Why, open.Kind, open.Tier = d.Type, d.Playbook, d.Team, d.Title, d.Why, d.Kind, d.Tier
			open.Saving, open.Before, open.After, open.Updated = jsonFloat(d.Saving), d.Before, d.After, now
		case quiet:
		default:
			it := &suggestion{ID: newSuggestionID(), Key: d.Key, Type: d.Type, Playbook: d.Playbook, Team: d.Team, Title: d.Title, Why: d.Why, Kind: d.Kind, Tier: d.Tier,
				Saving: jsonFloat(d.Saving), Before: d.Before, After: d.After, State: sugOpen, Created: now, Updated: now}
			s.Items[it.ID] = it
		}
	}
	for id, it := range s.Items {
		switch {
		case it.State == sugOpen && !seen[it.Key]:
			delete(s.Items, id)
		case it.State != sugOpen && now.Sub(it.Decided) > suggestionDays*24*time.Hour:
			delete(s.Items, id)
		}
	}
	s.tuned = now
}

// tune runs the tuner once: phei's playbooks, the ledger and the usage.
func (b *Broker) tune(ctx context.Context) error {
	if err := b.freshLedger(ctx); err != nil {
		return err
	}
	var pbs []tunePlaybook
	if err := b.phei.do(ctx, http.MethodGet, "/api/teams/playbooks", nil, nil, &pbs); err != nil {
		return err
	}
	now := time.Now()
	in := tuneInput{Playbooks: pbs, Reports: b.usageReports(), Room: b.windowRoom, Now: now,
		Use: func(agent string) (float64, bool) {
			u, _, ok := b.windowUse(agent, now)
			return u, ok
		}}
	b.ledger.mu.Lock()
	drafts := b.ledger.drafts(in)
	scopes := b.ledger.playbookTeams()
	b.ledger.mu.Unlock()
	s := b.suggestions
	s.mu.Lock()
	s.refresh(s.withoutOff(drafts, scopes), in.Now)
	s.save()
	s.mu.Unlock()
	b.autoTune(ctx, scopes, in)
	return nil
}

// windowRoom is the mean 5-hour window use of the agents that report one.
func (b *Broker) windowRoom(agents []string) float64 {
	sum, n := 0.0, 0
	now := time.Now()
	for _, a := range agents {
		if u, _, ok := b.windowUse(a, now); ok {
			sum += u
			n++
		}
	}
	if n == 0 {
		return math.NaN()
	}
	return sum / float64(n)
}

func (b *Broker) runTuner() {
	for range time.Tick(tuneEvery) {
		if !b.phei.on() {
			continue
		}
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		if err := b.tune(ctx); err != nil {
			log.Printf("tuner: %v", err)
		}
		cancel()
	}
}

// handleSuggestions: GET /api/teams/{team}/suggestions is the open
// suggestions for the team and its playbook, and the decided ones of the
// last 30 days, newest first. It runs the tuner when it has not run for an
// hour.
func (b *Broker) handleSuggestions(w http.ResponseWriter, r *http.Request) {
	team := r.PathValue("team")
	s := b.suggestions
	s.mu.Lock()
	stale := time.Since(s.tuned) > tuneEvery
	s.mu.Unlock()
	errText := ""
	if stale && b.phei.on() {
		if err := b.tune(r.Context()); err != nil {
			errText = "phei: " + err.Error()
		}
	}
	b.ledger.mu.Lock()
	lt := b.ledger.Teams[team]
	pb := ""
	if lt != nil {
		pb = lt.Playbook
	}
	b.ledger.mu.Unlock()
	if lt == nil {
		fail(w, http.StatusNotFound, "no such team")
		return
	}
	open, decided := []suggestion{}, []suggestion{}
	cut := time.Now().AddDate(0, 0, -30)
	s.mu.Lock()
	mode := s.mode(team)
	for _, it := range s.Items {
		if it.Team != team && (pb == "" || it.Playbook != pb) {
			continue
		}
		switch {
		case it.State == sugOpen && mode == tuneOff:
		case it.State == sugOpen:
			open = append(open, *it)
		case it.Decided.After(cut):
			decided = append(decided, *it)
		}
	}
	tuned := s.tuned
	s.mu.Unlock()
	slices.SortFunc(open, func(a, b suggestion) int { return b.Created.Compare(a.Created) })
	slices.SortFunc(decided, func(a, b suggestion) int { return b.Decided.Compare(a.Decided) })
	writeJSON(w, http.StatusOK, map[string]any{"open": open, "decided": decided, "tuned": tuned, "playbook": pb, "mode": mode, "error": errText})
}

// errChanged: the playbook or team no longer looks as the suggestion saw it.
var errChanged = errors.New("changed since")

// handleSuggestionAction: POST /api/teams/suggestions/{id}/{action}, with
// action apply, dismiss or undo (admins).
func (b *Broker) handleSuggestionAction(w http.ResponseWriter, r *http.Request) {
	id, action := r.PathValue("id"), r.PathValue("action")
	if !suggestionIDRe.MatchString(id) {
		fail(w, http.StatusBadRequest, "bad suggestion id")
		return
	}
	who, _, _ := b.sessionPrincipal(r)
	s := b.suggestions
	s.mu.Lock()
	it, ok := s.Items[id]
	var cur suggestion
	if ok {
		cur = *it
	}
	s.mu.Unlock()
	if !ok {
		fail(w, http.StatusNotFound, "no such suggestion")
		return
	}
	var next string
	version := cur.Version
	var err error
	switch {
	case action == "dismiss" && cur.State == sugOpen:
		next = sugDismissed
	case action == "apply" && cur.State == sugOpen:
		next = sugApplied
		version, err = b.applyChange(r.Context(), cur, cur.Before, cur.After, fmt.Sprintf("%s (applied by %s). %s", cur.Title, cmpOr(who, "an admin"), cur.Why))
	case action == "undo" && cur.After.Move != nil:
		fail(w, http.StatusConflict, "a moved task cannot be moved back by undo: its first session handed over and ended")
		return
	case action == "undo" && cur.State == sugApplied:
		next = sugUndone
		version, err = b.applyChange(r.Context(), cur, cur.After, cur.Before, fmt.Sprintf("%s was undone by %s.", cur.Title, cmpOr(who, "an admin")))
	case action != "apply" && action != "dismiss" && action != "undo":
		fail(w, http.StatusNotFound, "action is apply, dismiss or undo")
		return
	default:
		fail(w, http.StatusConflict, fmt.Sprintf("the suggestion is %s", cur.State))
		return
	}
	switch {
	case errors.Is(err, errChanged):
		fail(w, http.StatusConflict, err.Error())
		return
	case err != nil:
		fail(w, http.StatusBadGateway, "phei: "+err.Error())
		return
	}
	s.mu.Lock()
	if it, ok := s.Items[id]; ok {
		it.State, it.Decided, it.By, it.Version = next, time.Now(), cmpOr(who, "admin"), version
		if next == sugUndone && it.Watch == watching {
			it.Watch = ""
		}
		cur = *it
		s.save()
	}
	s.mu.Unlock()
	writeJSON(w, http.StatusOK, cur)
}

// applyChange changes the suggestion's playbook or team from want to to.
// It answers errChanged when the part is no longer want: someone changed
// it, or the change was made or undone already.
// note tells the leaders of a playbook's teams why it changed (phei).
func (b *Broker) applyChange(ctx context.Context, sg suggestion, want, to tuneChange, note string) (int, error) {
	if mv := to.Move; mv != nil {
		if !taskIDRe.MatchString(mv.Task) {
			return 0, fmt.Errorf("bad task id %q", mv.Task)
		}
		why := fmt.Sprintf("%s is near its 5-hour limit", mv.From)
		err := b.phei.do(ctx, http.MethodPost, "/api/teams/tasks/"+mv.Task+"/move", map[string]string{"agent": mv.To, "why": why}, nil, nil)
		switch pheiStatus(err) {
		case http.StatusNotFound:
			return 0, fmt.Errorf("%w: the task ended or moved meanwhile", errChanged)
		case http.StatusUnprocessableEntity, http.StatusBadRequest:
			return 0, fmt.Errorf("%w: %v", errChanged, err)
		}
		return 0, err
	}
	if sg.Playbook != "" {
		path := "/api/teams/playbooks/" + sg.Playbook
		if !playbookIDRe.MatchString(sg.Playbook) {
			return 0, fmt.Errorf("bad playbook id %q", sg.Playbook)
		}
		var pb struct {
			Name    string                     `json:"name"`
			Version int                        `json:"version"`
			Spec    map[string]json.RawMessage `json:"spec"`
		}
		if err := b.phei.do(ctx, http.MethodGet, path, nil, nil, &pb); err != nil {
			return 0, err
		}
		if pb.Spec == nil {
			pb.Spec = map[string]json.RawMessage{}
		}
		if want.Rules != nil {
			var have []pbRule
			_ = json.Unmarshal(pb.Spec["rules"], &have)
			if !sameJSON(have, *want.Rules) {
				return 0, fmt.Errorf("%w: the playbook's rules %s; the tuner looks again within the hour", errChanged, changedSince(sg))
			}
			raw, _ := json.Marshal(*to.Rules)
			pb.Spec["rules"] = raw
		}
		if want.Spawn != nil {
			var have spawnLimit
			_ = json.Unmarshal(pb.Spec["spawn"], &have)
			if have.Max != 0 && have != *want.Spawn {
				return 0, fmt.Errorf("%w: the playbook's spawn seats %s", errChanged, changedSince(sg))
			}
			raw, _ := json.Marshal(*to.Spawn)
			pb.Spec["spawn"] = raw
		}
		var saved struct {
			Version int `json:"version"`
		}
		err := b.phei.do(ctx, http.MethodPut, path, map[string]any{"name": pb.Name, "version": pb.Version, "spec": pb.Spec, "note": note}, nil, &saved)
		if pheiStatus(err) == http.StatusConflict {
			return 0, fmt.Errorf("%w: someone saved the playbook meanwhile; try again", errChanged)
		}
		return saved.Version, err
	}
	if !teamIDRe.MatchString(sg.Team) || to.Spawn == nil || want.Spawn == nil {
		return 0, fmt.Errorf("the suggestion names no team change")
	}
	var teams []struct {
		Team struct {
			ID    string     `json:"id"`
			Spawn spawnLimit `json:"spawn"`
		} `json:"team"`
	}
	if err := b.phei.do(ctx, http.MethodGet, "/api/teams", nil, nil, &teams); err != nil {
		return 0, err
	}
	i := slices.IndexFunc(teams, func(t struct {
		Team struct {
			ID    string     `json:"id"`
			Spawn spawnLimit `json:"spawn"`
		} `json:"team"`
	}) bool {
		return t.Team.ID == sg.Team
	})
	if i < 0 {
		return 0, fmt.Errorf("%w: the team is gone", errChanged)
	}
	if teams[i].Team.Spawn != *want.Spawn {
		return 0, fmt.Errorf("%w: the team's spawn seats %s", errChanged, changedSince(sg))
	}
	return 0, b.phei.do(ctx, http.MethodPatch, "/api/teams/"+sg.Team, map[string]any{"spawn": to.Spawn}, nil, nil)
}

func changedSince(sg suggestion) string {
	if sg.State == sugApplied {
		return "changed after the suggestion was applied, so undo would overwrite that"
	}
	return "changed since the suggestion was made"
}

// sameJSON compares two values as JSON, so nil and empty lists match.
func sameJSON(a, b any) bool {
	ra, _ := json.Marshal(a)
	rb, _ := json.Marshal(b)
	var va, vb any
	_ = json.Unmarshal(ra, &va)
	_ = json.Unmarshal(rb, &vb)
	if va == nil {
		va = []any{}
	}
	if vb == nil {
		vb = []any{}
	}
	return reflect.DeepEqual(va, vb)
}
