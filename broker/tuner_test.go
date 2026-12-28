package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

const tunePB = "pb_0123456789abcdef"

// tuneFixture is a ledger with team t1 on playbook tunePB and a usage
// report; add puts finished tasks in it.
type tuneFixture struct {
	l    *teamLedger
	rep  *UsageReport
	now  time.Time
	next int
}

func newTuneFixture() *tuneFixture {
	f := &tuneFixture{l: newTeamLedger(""), now: time.Date(2026, 12, 28, 12, 0, 0, 0, time.UTC),
		rep: &UsageReport{Agent: "claude-2", Sessions: map[string]sessionMeta{}}}
	f.l.Teams["t1"] = &ledgerTeam{Name: "shop", Playbook: tunePB, Spawn: spawnLimit{Mode: "ask", Max: 3}, Agents: []string{"claude-1", "claude-2"}}
	return f
}

// add puts n tasks of kind on tier in, held of them done and the rest
// failed, each costing usd, finished days ago.
func (f *tuneFixture) add(kind, tier string, n, held int, usd float64, days int, mod func(*ledgerTask)) {
	for i := range n {
		f.next++
		id := fmt.Sprintf("k_%016x", f.next)
		end := f.now.AddDate(0, 0, -days).Add(-time.Duration(i) * time.Minute)
		t := ledgerTask{ID: id, Team: "t1", Status: "done", Tier: tier, Kind: kind, SpawnAgent: "claude-2", Created: end.Add(-time.Hour), FinishedAt: end}
		if i >= held {
			t.Status = "failed"
		}
		if mod != nil {
			mod(&t)
		}
		f.l.Tasks[id] = t
		sess := "s" + id
		f.rep.Sessions[sess] = sessionMeta{Task: id}
		f.rep.Rows = append(f.rep.Rows, usageRow{Hour: end.Truncate(time.Hour).Unix(), Model: "claude-opus-4-1", Session: sess, Tokens: usd2tokens(usd)})
	}
}

func (f *tuneFixture) drafts(rules []pbRule) []draft {
	pb := tunePlaybook{ID: tunePB, Name: "feature", Version: 3}
	pb.Spec.Rules = rules
	return f.l.drafts(tuneInput{Playbooks: []tunePlaybook{pb}, Reports: []*UsageReport{f.rep}, Now: f.now})
}

func onlyType(ds []draft, typ string) []draft {
	var out []draft
	for _, d := range ds {
		if d.Type == typ {
			out = append(out, d)
		}
	}
	return out
}

func rulesJSON(r *[]pbRule) string {
	raw, _ := json.Marshal(r)
	return string(raw)
}

var baseRules = []pbRule{{When: pbWhen{Risk: "high"}, Tier: "large"}, {Otherwise: true, Tier: "default"}}

func TestTunerCheaperTier(t *testing.T) {
	f := newTuneFixture()
	f.add("docs", "small", 9, 8, 1, 3, nil)
	f.add("docs", "", 10, 10, 2, 4, nil)
	f.add("docs", "small", 5, 5, 1, 40, nil) // before the window
	ds := onlyType(f.drafts(baseRules), "tier")
	if len(ds) != 1 {
		t.Fatalf("want one tier suggestion: %+v", f.drafts(baseRules))
	}
	d := ds[0]
	if d.Title != `Use small for "docs" tasks` || !near(d.Saving, 1-1.125/2) || !strings.Contains(d.Why, "8 of 9 docs tasks (89 %)") {
		t.Fatalf("suggestion: %+v", d)
	}
	want := `[{"when":{"risk":"high"},"tier":"large"},{"when":{"kind":"docs"},"tier":"small"},{"otherwise":true,"tier":"default"}]`
	if got := rulesJSON(d.After.Rules); got != want {
		t.Fatalf("the rule goes in before the one docs match now, below the risk rule:\n%s", got)
	}
	if !sameJSON(*d.Before.Rules, baseRules) {
		t.Fatalf("before: %s", rulesJSON(d.Before.Rules))
	}

	// A rule on the kind alone is changed in place, and its trial ends.
	rules := []pbRule{{When: pbWhen{Kind: "docs"}, Tier: "default", Trial: &pbTrial{Tier: "small", Every: 3}}, {Otherwise: true, Tier: "default"}}
	if got := rulesJSON(onlyType(f.drafts(rules), "tier")[0].After.Rules); got != `[{"when":{"kind":"docs"},"tier":"small"},{"otherwise":true,"tier":"default"}]` {
		t.Fatalf("in place: %s", got)
	}
}

func TestTunerHoldsBack(t *testing.T) {
	for name, c := range map[string]func(*tuneFixture){
		"too few":          func(f *tuneFixture) { f.add("docs", "small", 7, 7, 1, 3, nil) },
		"below the floor":  func(f *tuneFixture) { f.add("docs", "small", 10, 7, 1, 3, nil) },
		"saves too little": func(f *tuneFixture) { f.add("docs", "small", 9, 9, 1.7, 3, nil) },
		"checks failed": func(f *tuneFixture) {
			n := 0
			f.add("docs", "small", 10, 10, 1, 3, func(t *ledgerTask) {
				if n++; n <= 3 {
					t.Check = "fail"
				}
			})
		},
		"reviews rejected": func(f *tuneFixture) {
			n := 0
			f.add("docs", "small", 10, 10, 1, 3, func(t *ledgerTask) {
				if n++; n <= 3 {
					t.ReviewState = "rejected"
				}
			})
		},
	} {
		f := newTuneFixture()
		f.add("docs", "", 10, 10, 2, 4, nil)
		c(f)
		if ds := onlyType(f.drafts(baseRules), "tier"); len(ds) != 0 {
			t.Errorf("%s: %+v", name, ds)
		}
	}
}

func TestTunerTrial(t *testing.T) {
	f := newTuneFixture()
	f.add("bug", "", 5, 5, 2, 3, nil)
	f.add("bug", "small", 1, 1, 1, 3, nil)
	f.add("research", "", 3, 3, 2, 3, nil) // too rare for a trial
	ds := onlyType(f.drafts(baseRules), "trial")
	if len(ds) != 1 || ds[0].Title != `Try small on "bug" tasks` || !strings.Contains(ds[0].Why, "every 3rd bug task on small") {
		t.Fatalf("trial: %+v", ds)
	}
	if got := rulesJSON(ds[0].After.Rules); got != `[{"when":{"risk":"high"},"tier":"large"},{"when":{"kind":"bug"},"tier":"default","trial":{"tier":"small","every":3}},{"otherwise":true,"tier":"default"}]` {
		t.Fatalf("trial rule: %s", got)
	}
	// A running trial is left alone until it has its tasks.
	rules := []pbRule{{When: pbWhen{Kind: "bug"}, Tier: "default", Trial: &pbTrial{Tier: "small", Every: 3}}, {Otherwise: true, Tier: "default"}}
	if ds := f.drafts(rules); len(onlyType(ds, "trial"))+len(onlyType(ds, "end_trial")) != 0 {
		t.Fatalf("running trial: %+v", ds)
	}
	// With its tasks and under the floor, it ends.
	f.add("bug", "small", 8, 5, 1, 2, nil)
	ds = onlyType(f.drafts(rules), "end_trial")
	if len(ds) != 1 || rulesJSON(ds[0].After.Rules) != `[{"when":{"kind":"bug"},"tier":"default"},{"otherwise":true,"tier":"default"}]` ||
		!strings.Contains(ds[0].Why, "6 of 9 bug tasks (67 %)") {
		t.Fatalf("end trial: %+v", ds)
	}
	// The large tier has no cheaper trial than default... a kind on small has none at all.
	g := newTuneFixture()
	g.add("docs", "small", 6, 6, 1, 3, nil)
	if ds := g.drafts([]pbRule{{When: pbWhen{Kind: "docs"}, Tier: "small"}}); len(ds) != 0 {
		t.Fatalf("nothing is cheaper than small: %+v", ds)
	}
}

func TestTunerSeats(t *testing.T) {
	f := newTuneFixture()
	// Three seats busy together for five hours two days ago.
	for i := range 3 {
		id := fmt.Sprintf("k_%016x", 100+i)
		start := f.now.AddDate(0, 0, -2)
		f.l.Tasks[id] = ledgerTask{ID: id, Team: "t1", Status: "done", SpawnAgent: "claude-2", Created: start, FinishedAt: start.Add(5 * time.Hour)}
	}
	ds := onlyType(f.drafts(baseRules), "seats")
	if len(ds) != 1 || ds[0].After.Spawn.Max != 4 || ds[0].After.Spawn.Mode != "ask" || ds[0].Playbook != tunePB || ds[0].Key != "pb:"+tunePB+":seats" ||
		!strings.Contains(ds[0].Why, "All 3 seats were busy for 5 hours") {
		t.Fatalf("raise: %+v", ds)
	}
	// Agents near their windows: no more seats.
	pb := tunePlaybook{ID: tunePB, Name: "feature"}
	ds = f.l.drafts(tuneInput{Playbooks: []tunePlaybook{pb}, Reports: []*UsageReport{f.rep}, Now: f.now, Room: func([]string) float64 { return 0.7 }})
	if len(onlyType(ds, "seats")) != 0 {
		t.Fatalf("no room: %+v", ds)
	}

	// A team without a playbook, with four seats and one used in ten days.
	g := newTuneFixture()
	g.l.Teams["t1"].Playbook, g.l.Teams["t1"].Spawn.Max = "", 4
	g.add("", "", 1, 1, 1, 10, nil)
	g.add("", "", 1, 1, 1, 1, nil)
	ds = onlyType(g.drafts(nil), "seats")
	if len(ds) != 1 || ds[0].Team != "t1" || ds[0].After.Spawn.Max != 3 || ds[0].Key != "team:t1:seats" {
		t.Fatalf("lower: %+v", ds)
	}
	// A new team is not judged on a week it did not have.
	h := newTuneFixture()
	h.l.Teams["t1"].Spawn.Max = 4
	h.add("", "", 1, 1, 1, 1, nil)
	if ds := onlyType(h.drafts(nil), "seats"); len(ds) != 0 {
		t.Fatalf("new team: %+v", ds)
	}
}

func TestSuggestionRefresh(t *testing.T) {
	s := newSuggestionStore("")
	now := time.Date(2026, 12, 28, 12, 0, 0, 0, time.UTC)
	d := draft{Key: "k1", Type: "tier", Playbook: tunePB, Title: "Use small", Why: "first"}
	s.refresh([]draft{d}, now)
	if len(s.Items) != 1 {
		t.Fatalf("new: %+v", s.Items)
	}
	var it *suggestion
	for _, x := range s.Items {
		it = x
	}
	if !suggestionIDRe.MatchString(it.ID) || it.State != sugOpen {
		t.Fatalf("item: %+v", it)
	}
	d.Why = "second"
	s.refresh([]draft{d}, now.Add(time.Hour))
	if len(s.Items) != 1 || it.Why != "second" {
		t.Fatalf("follows the numbers: %+v", s.Items)
	}
	it.State, it.Decided = sugDismissed, now.Add(time.Hour)
	s.refresh([]draft{d}, now.Add(2*time.Hour))
	if len(s.Items) != 1 {
		t.Fatalf("dismissed stays quiet: %+v", s.Items)
	}
	s.refresh([]draft{d}, now.AddDate(0, 0, 15))
	if len(s.Items) != 2 {
		t.Fatalf("back after %d days: %+v", dismissDays, s.Items)
	}
	s.refresh(nil, now.AddDate(0, 0, 15))
	if len(s.Items) != 1 || s.Items[it.ID] == nil {
		t.Fatalf("an open one goes with its condition, a decided one stays: %+v", s.Items)
	}
}

// fakePlaybookPhei serves a playbook and records what the broker saves.
type fakePlaybookPhei struct {
	mu      sync.Mutex
	rules   []pbRule
	ver     int
	puts    int
	notes   []string
	reports []string
}

func (f *fakePlaybookPhei) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	switch r.Method + " " + r.URL.Path {
	case "GET /api/teams/playbooks/" + tunePB:
		writeJSON(w, http.StatusOK, map[string]any{"id": tunePB, "name": "feature", "version": f.ver,
			"spec": map[string]any{"rules": f.rules, "roles": []any{map[string]any{"name": "lead"}}}})
	case "PUT /api/teams/playbooks/" + tunePB:
		var in struct {
			Note    string `json:"note"`
			Version int    `json:"version"`
			Spec    struct {
				Rules []pbRule `json:"rules"`
				Roles []any    `json:"roles"`
			} `json:"spec"`
		}
		_ = json.NewDecoder(r.Body).Decode(&in)
		if in.Version != f.ver || len(in.Spec.Roles) != 1 {
			writeJSON(w, http.StatusConflict, map[string]string{"error": "stale"})
			return
		}
		f.rules, f.ver, f.puts, f.notes = in.Spec.Rules, f.ver+1, f.puts+1, append(f.notes, in.Note)
		writeJSON(w, http.StatusOK, map[string]any{"version": f.ver})
	case "POST /api/reports":
		var in map[string]string
		_ = json.NewDecoder(r.Body).Decode(&in)
		f.reports = append(f.reports, in["title"]+": "+in["summary"])
		writeJSON(w, http.StatusOK, map[string]any{})
	default:
		http.NotFound(w, r)
	}
}

func TestSuggestionApplyAndUndo(t *testing.T) {
	fp := &fakePlaybookPhei{rules: baseRules, ver: 3}
	srv := httptest.NewServer(fp)
	t.Cleanup(srv.Close)
	b := &Broker{phei: newPheiSource(srv.URL, "phei-admin"), ledger: newTeamLedger(""), suggestions: newSuggestionStore("")}
	b.ledger.Teams["t1"] = &ledgerTeam{Name: "shop", Playbook: tunePB}
	after := withKindRule(baseRules, "docs", "small", nil)
	before := baseRules
	b.suggestions.refresh([]draft{{Key: "k", Type: "tier", Playbook: tunePB, Title: "Use small", Before: tuneChange{Rules: &before}, After: tuneChange{Rules: &after}}}, time.Now())
	b.suggestions.tuned = time.Now()
	var id string
	for k := range b.suggestions.Items {
		id = k
	}
	act := func(action string) (int, map[string]any) {
		req := httptest.NewRequest(http.MethodPost, "/api/teams/suggestions/"+id+"/"+action, nil)
		req.SetPathValue("id", id)
		req.SetPathValue("action", action)
		w := httptest.NewRecorder()
		b.handleSuggestionAction(w, req)
		var out map[string]any
		_ = json.Unmarshal(w.Body.Bytes(), &out)
		return w.Code, out
	}
	if code, out := act("undo"); code != http.StatusConflict {
		t.Fatalf("undo before apply: %d %v", code, out)
	}
	code, out := act("apply")
	if code != http.StatusOK || out["state"] != sugApplied || out["version"] != float64(4) || !sameJSON(fp.rules, after) {
		t.Fatalf("apply: %d %v %s", code, out, rulesJSON(&fp.rules))
	}
	// Someone changes the rules after: undo would overwrite that.
	fp.rules = append(withKindRule(baseRules, "docs", "small", nil), pbRule{When: pbWhen{Kind: "bug"}, Tier: "small"})
	if code, out := act("undo"); code != http.StatusConflict || !strings.Contains(fmt.Sprint(out["error"]), "after the suggestion was applied") {
		t.Fatalf("undo over a later change: %d %v", code, out)
	}
	fp.rules = after
	if code, out := act("undo"); code != http.StatusOK || out["state"] != sugUndone || !sameJSON(fp.rules, baseRules) || fp.puts != 2 {
		t.Fatalf("undo: %d %v", code, out)
	}

	// GET lists it in the log of the team on that playbook.
	req := httptest.NewRequest(http.MethodGet, "/api/teams/t1/suggestions", nil)
	req.SetPathValue("team", "t1")
	w := httptest.NewRecorder()
	b.handleSuggestions(w, req)
	var list struct {
		Open, Decided []suggestion
	}
	_ = json.Unmarshal(w.Body.Bytes(), &list)
	if w.Code != http.StatusOK || len(list.Open) != 0 || len(list.Decided) != 1 || list.Decided[0].State != sugUndone {
		t.Fatalf("list: %d %s", w.Code, w.Body.String())
	}
}

// TestLedgerKeepsWhatTheTunerNeeds: kind, trial, spawn agent, review,
// playbook and spawn seats come from phei's team view.
func TestLedgerKeepsWhatTheTunerNeeds(t *testing.T) {
	var views []pheiTeamView
	raw := `[{"team":{"id":"t1","name":"shop","agents":["claude-2"],"spawn":{"mode":"ask","max":3},"playbook":{"id":"` + tunePB + `"}},
	  "tasks":[{"id":"k_0000000000000001","status":"done","tier":"small","spec":{"kind":"docs"},"trial":"small","spawnAgent":"claude-2",
	  "reviewOf":"k_0000000000000002","reviewState":"passed","created":"2026-12-28T08:00:00Z","updated":"2026-12-28T09:00:00Z"}]}]`
	if err := json.Unmarshal([]byte(raw), &views); err != nil {
		t.Fatal(err)
	}
	l := newTeamLedger("")
	l.merge(views, time.Date(2026, 12, 28, 10, 0, 0, 0, time.UTC))
	k := l.Tasks["k_0000000000000001"]
	if k.Kind != "docs" || k.Trial != "small" || k.SpawnAgent != "claude-2" || k.ReviewOf != "k_0000000000000002" || k.ReviewState != "passed" {
		t.Fatalf("task: %+v", k)
	}
	if tm := l.Teams["t1"]; tm.Playbook != tunePB || tm.Spawn != (spawnLimit{Mode: "ask", Max: 3}) || len(tm.Agents) != 1 {
		t.Fatalf("team: %+v", tm)
	}
}

// TestSuggestionActionsNeedAnAdmin: everyone signed in reads suggestions;
// only an admin acts on them.
func TestSuggestionActionsNeedAnAdmin(t *testing.T) {
	h := newOIDCHarness(t, nil)
	h.b.suggestions = newSuggestionStore("")
	user := h.b.userSessionValue(time.Now().Add(time.Hour), "grace@example.org", false)
	req, _ := http.NewRequest(http.MethodPost, h.ui.URL+"/api/teams/suggestions/s_0123456789abcdef/apply", nil)
	req.Header.Set("Authorization", "Bearer "+user)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("a user applied a suggestion: %d", resp.StatusCode)
	}
}

// open puts an unfinished spawned task of role on agent in.
func (f *tuneFixture) open(id, agent, role, status string, takenAgo time.Duration) {
	t := ledgerTask{ID: id, Team: "t1", Title: "Task " + id[len(id)-2:], Status: status, Role: role, SpawnAgent: agent, Created: f.now.Add(-2 * time.Hour)}
	if status == "assigned" {
		t.TakenAt = f.now.Add(-takenAgo)
	}
	f.l.Tasks[id] = t
}

func TestTunerMoves(t *testing.T) {
	f := newTuneFixture()
	f.l.Teams["t1"].Agents = []string{"claude-1", "claude-2", "claude-3", "claude-4", "claude-local-1"}
	f.open("k_00000000000000a1", "claude-2", "builder", "assigned", 90*time.Minute)
	f.open("k_00000000000000a2", "claude-2", "builder", "assigned", 20*time.Minute)
	f.open("k_00000000000000a3", "claude-local-1", "builder", "assigned", time.Hour)
	use := map[string]float64{"claude-2": 0.86, "claude-3": 0.22, "claude-4": 0.1, "claude-local-1": 0.95}
	pb := tunePlaybook{ID: tunePB, Name: "feature"}
	pb.Spec.Roles = append(pb.Spec.Roles, struct {
		Name   string   `json:"name"`
		Agents []string `json:"agents"`
	}{"builder", []string{"claude-2", "claude-3", "claude-local-1"}})
	in := tuneInput{Playbooks: []tunePlaybook{pb}, Reports: []*UsageReport{f.rep}, Now: f.now,
		Use: func(a string) (float64, bool) { u, ok := use[a]; return u, ok }}
	ds := onlyType(f.l.drafts(in), "move")
	if len(ds) != 1 {
		t.Fatalf("one move, none for the local agent: %+v", ds)
	}
	d := ds[0]
	// claude-4 has more room but is not a builder; the task started last moves.
	if m := d.After.Move; m == nil || m.Task != "k_00000000000000a2" || m.From != "claude-2" || m.To != "claude-3" || d.Team != "t1" ||
		d.Key != "team:t1:move:k_00000000000000a2" {
		t.Fatalf("move: %+v %+v", d, d.After.Move)
	}
	if !strings.Contains(d.Why, "claude-2 is at 86 % of its 5-hour window with 2 unfinished tasks; claude-3 is at 22 %") ||
		!strings.Contains(d.Why, "started on it 20 minutes ago") {
		t.Fatalf("why: %q", d.Why)
	}
	// A task not started yet goes first.
	f.open("k_00000000000000a4", "claude-2", "builder", "approval", 0)
	if ds := onlyType(f.l.drafts(in), "move"); len(ds) != 1 || ds[0].After.Move.Task != "k_00000000000000a4" || !strings.Contains(ds[0].Why, "has not started") {
		t.Fatalf("not started first: %+v", ds)
	}
	// Nobody in the role has room, or the agent is not under pressure: no move.
	use["claude-3"] = 0.6
	if ds := onlyType(f.l.drafts(in), "move"); len(ds) != 0 {
		t.Fatalf("no room: %+v", ds)
	}
	use["claude-3"], use["claude-2"] = 0.2, 0.7
	if ds := onlyType(f.l.drafts(in), "move"); len(ds) != 0 {
		t.Fatalf("no pressure: %+v", ds)
	}
}

func TestSuggestionMoveApply(t *testing.T) {
	var got []string
	status := http.StatusOK
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var in map[string]string
		_ = json.NewDecoder(r.Body).Decode(&in)
		got = append(got, r.Method+" "+r.URL.Path+" "+in["agent"]+" "+in["why"])
		if status != http.StatusOK {
			writeJSON(w, status, map[string]string{"error": "no unfinished spawned task"})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"id": "k_00000000000000b1"})
	}))
	t.Cleanup(srv.Close)
	b := &Broker{phei: newPheiSource(srv.URL, "phei-admin"), ledger: newTeamLedger(""), suggestions: newSuggestionStore("")}
	mv := tuneChange{Move: &tuneMove{Task: "k_00000000000000a2", Title: "Task a2", From: "claude-2", To: "claude-3"}}
	b.suggestions.refresh([]draft{{Key: "m1", Type: "move", Team: "t1", Title: "Move", After: mv}, {Key: "m2", Type: "move", Team: "t1", Title: "Move", After: mv}}, time.Now())
	ids := map[string]string{}
	for k, it := range b.suggestions.Items {
		ids[it.Key] = k
	}
	act := func(id, action string) (int, string) {
		req := httptest.NewRequest(http.MethodPost, "/", nil)
		req.SetPathValue("id", id)
		req.SetPathValue("action", action)
		w := httptest.NewRecorder()
		b.handleSuggestionAction(w, req)
		return w.Code, w.Body.String()
	}
	if code, body := act(ids["m1"], "apply"); code != http.StatusOK || !strings.Contains(body, `"applied"`) {
		t.Fatalf("apply: %d %s", code, body)
	}
	if len(got) != 1 || got[0] != "POST /api/teams/tasks/k_00000000000000a2/move claude-3 claude-2 is near its 5-hour limit" {
		t.Fatalf("phei got %v", got)
	}
	if code, body := act(ids["m1"], "undo"); code != http.StatusConflict || !strings.Contains(body, "cannot be moved back") {
		t.Fatalf("undo: %d %s", code, body)
	}
	status = http.StatusNotFound
	if code, body := act(ids["m2"], "apply"); code != http.StatusConflict || !strings.Contains(body, "ended or moved meanwhile") {
		t.Fatalf("a task that moved meanwhile: %d %s", code, body)
	}
}
