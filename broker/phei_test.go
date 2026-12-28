package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

// fakePhei is phei's API as far as the broker uses it: the inbox and answers.
type fakePhei struct {
	mu        sync.Mutex
	questions []map[string]any
	answers   []map[string]any // body plus "via" (X-Phei-Client) and "id"
	srv       *httptest.Server
	// Questions asked for a session (body plus "session"), by id; the
	// status POST /api/sessions/{session}/questions answers with (0: 201);
	// the ids withdrawn.
	asked     []map[string]any
	byID      map[string]map[string]any
	askStatus int
	cancelled []string
	getFails  int // GET /api/questions/{id} answers 502 this many times first
}

// dropLocked takes a question out of phei's open list (it settled).
func (f *fakePhei) dropLocked(id string) {
	for i, q := range f.questions {
		if q["id"] == id {
			f.questions = append(f.questions[:i], f.questions[i+1:]...)
			return
		}
	}
}

// settle answers a question as phei's channels would.
func (f *fakePhei) settle(id string, value any, comment string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if q, ok := f.byID[id]; ok {
		q["status"], q["answer"] = "answered", map[string]any{"value": value, "comment": comment}
	}
	f.dropLocked(id)
}

func newFakePhei(t *testing.T) *fakePhei {
	f := &fakePhei{}
	mux := http.NewServeMux()
	auth := func(h http.HandlerFunc) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			if r.Header.Get("Authorization") != "Bearer phei-tok" {
				http.Error(w, `{"error":"unknown token"}`, http.StatusUnauthorized)
				return
			}
			h(w, r)
		}
	}
	mux.HandleFunc("GET /api/inbox", auth(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		writeJSON(w, http.StatusOK, map[string]any{"questions": f.questions, "runs": []any{}})
	}))
	mux.HandleFunc("POST /api/questions/{id}/answer", auth(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		raw, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(raw, &body)
		body["via"], body["id"] = r.Header.Get("X-Phei-Client"), r.PathValue("id")
		f.mu.Lock()
		f.answers = append(f.answers, body)
		f.mu.Unlock()
		writeJSON(w, http.StatusOK, map[string]any{"id": r.PathValue("id"), "status": "answered"})
	}))
	mux.HandleFunc("POST /api/sessions/{session}/questions", auth(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		f.mu.Lock()
		defer f.mu.Unlock()
		if f.askStatus != 0 {
			http.Error(w, `{"error":"no"}`, f.askStatus)
			return
		}
		body["session"] = r.PathValue("session")
		f.asked = append(f.asked, body)
		q := map[string]any{"id": fmt.Sprintf("q_t%d", len(f.asked)), "sessionId": r.PathValue("session"), "agent": "claude-4",
			"prompt": body["prompt"], "kind": body["kind"], "source": body["source"], "status": "pending",
			"created": time.Now().Add(-time.Minute), "expires": time.Now().Add(time.Hour)}
		if f.byID == nil {
			f.byID = map[string]map[string]any{}
		}
		f.byID[q["id"].(string)] = q
		f.questions = append(f.questions, q)
		writeJSON(w, http.StatusCreated, q)
	}))
	mux.HandleFunc("GET /api/questions/{id}", auth(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		if f.getFails > 0 {
			f.getFails--
			http.Error(w, `{"error":"restarting"}`, http.StatusBadGateway)
			return
		}
		if q, ok := f.byID[r.PathValue("id")]; ok {
			writeJSON(w, http.StatusOK, q)
			return
		}
		http.Error(w, `{"error":"not found"}`, http.StatusNotFound)
	}))
	mux.HandleFunc("DELETE /api/questions/{id}", auth(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		id := r.PathValue("id")
		f.cancelled = append(f.cancelled, id)
		if q, ok := f.byID[id]; ok {
			q["status"] = "cancelled"
		}
		f.dropLocked(id)
		writeJSON(w, http.StatusOK, map[string]any{"id": id, "status": "cancelled"})
	}))
	mux.HandleFunc("GET /api/drivers", auth(func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, []map[string]any{
			{"name": "inbox", "capabilities": map[string]any{"buttons": true}},
			{"name": "matrix", "capabilities": map[string]any{"threads": true}},
		})
	}))
	mux.HandleFunc("GET /api/me", auth(func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{"id": "dev", "question_mode": "mirror"})
	}))
	f.srv = httptest.NewServer(mux)
	t.Cleanup(f.srv.Close)
	return f
}

func (f *fakePhei) set(qs ...map[string]any) {
	f.mu.Lock()
	f.questions = qs
	f.mu.Unlock()
}

func pheiQ(id, kind, prompt string, extra map[string]any) map[string]any {
	q := map[string]any{"id": id, "sessionId": "cc-1", "agent": "claude-2", "prompt": prompt, "kind": kind,
		"urgency": "normal", "status": "pending", "created": time.Now().Add(-10 * time.Second), "expires": time.Now().Add(time.Hour)}
	for k, v := range extra {
		q[k] = v
	}
	return q
}

// TestPheiQuestionsInInbox: phei's open questions show in the inbox as ask
// items of the agent that asked; an answer there goes to phei, with who
// answered; a question phei settled elsewhere leaves the inbox.
func TestPheiQuestionsInInbox(t *testing.T) {
	h := newHarness(t)
	f := newFakePhei(t)
	h.b.phei = newPheiSource(f.srv.URL, "phei-tok")
	f.set(
		pheiQ("q_1", "confirm", "Claude Code wants to run `git push` (in shop). Allow it?\nmore", nil),
		pheiQ("q_2", "form", "Where to?\nWho comes?", map[string]any{"schema": map[string]any{
			"type": "object", "required": []string{"q1"}, "properties": map[string]any{
				"q1":   map[string]any{"title": "Where to?", "type": "string", "enum": []string{"Rome", "Oslo"}},
				"q2_1": map[string]any{"title": "Who comes? Ann", "type": "boolean"},
			}}}),
	)
	ctx := context.Background()
	if err := h.b.syncPhei(ctx); err != nil {
		t.Fatal(err)
	}
	items := h.waitItems(t, 2)
	byID := map[string]Item{}
	for _, it := range items {
		byID[it.ID] = it
	}
	confirm, form := byID["phei-q_1"], byID["phei-q_2"]
	if confirm.Kind != "ask" || confirm.Source != "phei" || confirm.Agent != "claude-2" || confirm.AskKind != "confirm" ||
		confirm.Summary != "Claude Code wants to run `git push` (in shop). Allow it?" || confirm.Urgency != "normal" || confirm.Deadline == nil ||
		confirm.SessionID != "1" { // phei's cc-<id>: Claude's session, for the conversation link
		t.Fatalf("confirm item: %+v", confirm)
	}
	if form.AskKind != "form" || len(form.Fields) != 2 {
		t.Fatalf("form item: %+v", form)
	}

	// Answered in the web inbox (stackctl's token): phei gets the value and who.
	resp, out := h.post(ctx, h.ui.URL, "/api/action", "ui", action("phei-q_1", "answer", map[string]any{"value": "true"}), nil)
	if resp == nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("answer: %v %v", resp, out)
	}
	// A form sends strings; the fields give them their types.
	resp, out = h.post(ctx, h.ui.URL, "/api/action", "ui", action("phei-q_2", "answer",
		map[string]any{"value": map[string]any{"q1": "Oslo", "q2_1": "true"}}), nil)
	if resp == nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("form answer: %v %v", resp, out)
	}
	f.mu.Lock()
	got := f.answers
	f.mu.Unlock()
	if len(got) != 2 || got[0]["id"] != "q_1" || got[0]["value"] != true || got[0]["via"] != "stackctl" {
		t.Fatalf("answers: %v", got)
	}
	if v, _ := got[1]["value"].(map[string]any); v["q1"] != "Oslo" || v["q2_1"] != true {
		t.Fatalf("form value: %v", got[1])
	}
	if form.Fields[1].Group != "q2" || form.Fields[1].Choice != "Ann" {
		t.Fatalf("Who comes? is a multiple choice: %+v", form.Fields[1])
	}
	h.waitItems(t, 0)

	// phei settled a question elsewhere (its own channels, the terminal).
	f.set(pheiQ("q_3", "text", "Name?", nil))
	_ = h.b.syncPhei(ctx)
	h.waitItems(t, 1)
	f.set()
	_ = h.b.syncPhei(ctx)
	h.waitItems(t, 0)
}

// TestPheiSkipsQuestionsTheBrokerShows: phei's hooks mirror a permission
// prompt or an AskUserQuestion the broker's hooks already show; the inbox
// keeps only the broker's item, also after it is answered, and shows a fresh
// question of a session only once it has settled.
func TestPheiSkipsQuestionsTheBrokerShows(t *testing.T) {
	h := newHarness(t)
	f := newFakePhei(t)
	h.b.phei = newPheiSource(f.srv.URL, "phei-tok")
	ctx := context.Background()
	h.b.store.Add(&entry{Item: Item{ID: "own", Kind: "question", Agent: "claude-2", SessionID: "1", Status: "pending", Created: time.Now()}})
	f.set(pheiQ("q_1", "choice", "Which port?", nil), pheiQ("q_2", "text", "Name?", map[string]any{"sessionId": "cc-2"}))
	if err := h.b.syncPhei(ctx); err != nil {
		t.Fatal(err)
	}
	items := h.waitItems(t, 2)
	for _, it := range items {
		if it.ID == "phei-q_1" {
			t.Fatalf("the mirrored question shows twice: %+v", items)
		}
	}
	// The broker's item is answered; phei has not withdrawn its copy yet.
	h.b.store.Remove("own")
	_ = h.b.syncPhei(ctx)
	if items := h.waitItems(t, 1); items[0].ID != "phei-q_2" {
		t.Fatalf("items: %+v", items)
	}
	// A question only seconds old waits a sync.
	f.set(pheiQ("q_2", "text", "Name?", map[string]any{"sessionId": "cc-2"}),
		pheiQ("q_3", "confirm", "Allow it?", map[string]any{"sessionId": "cc-3", "created": time.Now()}))
	_ = h.b.syncPhei(ctx)
	h.waitItems(t, 1)
}

// TestPheiOff: without phei configured the broker works as before.
func TestPheiOff(t *testing.T) {
	h := newHarness(t)
	if err := h.b.syncPhei(context.Background()); err != nil {
		t.Fatal(err)
	}
	if items := h.inbox(t); len(items) != 0 {
		t.Fatalf("items: %v", items)
	}
	if !strings.Contains(newPheiSource("", "x").String(), "off") {
		t.Fatal("an empty URL should turn phei off")
	}
}

// TestPheiChannels: the Channels page reads the channels phei runs and the
// question mode through the broker; phei off and phei away say so.
func TestPheiChannels(t *testing.T) {
	h := newHarness(t)
	get := func() (int, map[string]any) {
		req, _ := http.NewRequest(http.MethodGet, h.ui.URL+"/api/phei/channels", nil)
		req.Header.Set("Authorization", "Bearer ui")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		var out map[string]any
		_ = json.NewDecoder(resp.Body).Decode(&out)
		return resp.StatusCode, out
	}
	if code, out := get(); code != http.StatusServiceUnavailable || !strings.Contains(fmt.Sprint(out["error"]), "PHEI_URL") {
		t.Fatalf("phei off: %d %v", code, out)
	}
	f := newFakePhei(t)
	h.b.phei = newPheiSource(f.srv.URL, "phei-tok")
	code, out := get()
	chans, _ := out["channels"].([]any)
	var names []string
	for _, c := range chans {
		names = append(names, c.(map[string]any)["name"].(string))
	}
	if code != http.StatusOK || strings.Join(names, ",") != "inbox,matrix" || out["questionMode"] != "mirror" {
		t.Fatalf("channels: %d %v", code, out)
	}
	f.srv.Close()
	if code, out := get(); code != http.StatusBadGateway || !strings.HasPrefix(fmt.Sprint(out["error"]), "phei:") {
		t.Fatalf("phei away: %d %v", code, out)
	}
}

// TestPheiTeamsForwarded: the team API reaches phei with the broker's
// (admin) token; phei's status and body come back as they are.
func TestPheiTeamsForwarded(t *testing.T) {
	h := newHarness(t)
	type call struct{ method, path, body, auth string }
	var got []call
	fake := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		got = append(got, call{r.Method, r.URL.Path, string(raw), r.Header.Get("Authorization")})
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/api/teams":
			writeJSON(w, http.StatusCreated, map[string]any{"id": "t_0123456789abcdef", "name": "shop"})
		case r.Method == http.MethodDelete:
			w.WriteHeader(http.StatusNoContent)
		case r.Method == http.MethodPatch:
			writeJSON(w, http.StatusUnprocessableEntity, map[string]any{"error": "invalid answer: you already have a team called shop"})
		default:
			writeJSON(w, http.StatusOK, []any{})
		}
	}))
	t.Cleanup(fake.Close)

	do := func(method, path, body string) (int, string) {
		req, _ := http.NewRequest(method, h.ui.URL+path, strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer ui")
		req.Header.Set("Content-Type", "application/json")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		raw, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, string(raw)
	}
	if code, _ := do(http.MethodGet, "/api/phei/teams", ""); code != http.StatusServiceUnavailable {
		t.Fatalf("phei off: %d", code)
	}
	h.b.phei = newPheiSource(fake.URL, "phei-admin")
	cases := []struct {
		method, path, body string
		code               int
		pheiPath           string
	}{
		{http.MethodGet, "/api/phei/teams", "", 200, "/api/teams"},
		{http.MethodPost, "/api/phei/teams", `{"name":"shop","agents":["claude-2"]}`, 201, "/api/teams"},
		{http.MethodPatch, "/api/phei/teams/t_0123456789abcdef", `{"name":"shop"}`, 422, "/api/teams/t_0123456789abcdef"},
		{http.MethodDelete, "/api/phei/teams/t_0123456789abcdef", "", 204, "/api/teams/t_0123456789abcdef"},
		{http.MethodPost, "/api/phei/teams/t_0123456789abcdef/members", `{"session_id":"cc-x"}`, 200, "/api/teams/t_0123456789abcdef/members"},
		{http.MethodDelete, "/api/phei/teams/t_0123456789abcdef/members/cc-x", "", 204, "/api/teams/t_0123456789abcdef/members/cc-x"},
		{http.MethodPost, "/api/phei/teams/t_0123456789abcdef/leader", `{"session_id":"cc-x","pin":true}`, 200, "/api/teams/t_0123456789abcdef/leader"},
		{http.MethodPost, "/api/phei/teams/t_0123456789abcdef/tasks", `{"title":"Login"}`, 200, "/api/teams/t_0123456789abcdef/tasks"},
		{http.MethodPost, "/api/phei/teams/tasks/k_0123456789abcdef/start", `{"agent":"claude-2"}`, 200, "/api/teams/tasks/k_0123456789abcdef/start"},
	}
	for i, c := range cases {
		code, body := do(c.method, c.path, c.body)
		if code != c.code {
			t.Fatalf("%s %s: %d %s", c.method, c.path, code, body)
		}
		last := got[len(got)-1]
		if last.method != c.method || last.path != c.pheiPath || last.body != c.body || last.auth != "Bearer phei-admin" {
			t.Fatalf("case %d forwarded as %+v", i, last)
		}
		if c.code == 422 && !strings.Contains(body, "already have a team") {
			t.Fatalf("phei's message lost: %s", body)
		}
	}
	// Escaped dot segments and slashes match a wildcard as they are: they must
	// not reach phei, which the broker calls with its admin token.
	n := len(got)
	for _, c := range []struct{ method, path string }{
		{http.MethodDelete, "/api/phei/teams/%2e%2e"},
		{http.MethodPatch, "/api/phei/teams/t_0123456789abcdef%2F..%2F..%2Ftokens"},
		{http.MethodPost, "/api/phei/teams/.%2e/members"},
		{http.MethodPost, "/api/phei/teams/workers%2Fx%2Fnext/leader"},
		{http.MethodDelete, "/api/phei/teams/t_0123456789abcdef/members/%2e%2e"},
		{http.MethodDelete, "/api/phei/teams/t_0123456789abcdef/members/..%2F..%2Fworkers%2Fx"},
		{http.MethodPost, "/api/phei/teams/tasks/k_0123456789abcdef%2F..%2Fmove/start"},
	} {
		if code, body := do(c.method, c.path, ""); code != http.StatusBadRequest {
			t.Fatalf("%s %s: %d %s", c.method, c.path, code, body)
		}
	}
	if len(got) != n {
		t.Fatalf("forwarded to phei: %+v", got[n:])
	}
	fake.Close()
	if code, _ := do(http.MethodGet, "/api/phei/teams", ""); code != http.StatusBadGateway {
		t.Fatalf("phei away: %d", code)
	}
}

// A phei 401 (stale broker token) must not sign the user out of the stack UI.
func TestPheiTeams401IsNotASignOut(t *testing.T) {
	h := newHarness(t)
	fake := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusUnauthorized, map[string]any{"error": "unknown token"})
	}))
	t.Cleanup(fake.Close)
	h.b.phei = newPheiSource(fake.URL, "stale")
	req, _ := http.NewRequest(http.MethodGet, h.ui.URL+"/api/phei/teams", nil)
	req.Header.Set("Authorization", "Bearer ui")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusBadGateway || !strings.Contains(string(raw), "phei-config") {
		t.Fatalf("phei 401: %d %s", resp.StatusCode, raw)
	}
}

// TestTeamChangesNeedAnAdmin: a signed-in user who is not an admin sees the
// teams but cannot change them; nothing reaches phei, which the broker calls
// with its admin token. The team flow (PUT /api/teamflows) is a team change too.
func TestTeamChangesNeedAnAdmin(t *testing.T) {
	h := newOIDCHarness(t, nil)
	var got []string
	fake := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = append(got, r.Method+" "+r.URL.Path)
		writeJSON(w, http.StatusOK, []any{})
	}))
	t.Cleanup(fake.Close)
	h.b.phei = newPheiSource(fake.URL, "phei-admin")
	h.b.flows = newTeamFlows("")
	user := h.b.userSessionValue(time.Now().Add(time.Hour), "grace@example.org", false)
	do := func(auth, method, path, body string) int {
		req, _ := http.NewRequest(method, h.ui.URL+path, strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+auth)
		req.Header.Set("Content-Type", "application/json")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		return resp.StatusCode
	}
	changes := []struct{ method, path, body string }{
		{http.MethodPost, "/api/phei/teams", `{"name":"shop","agents":["claude-2"]}`},
		{http.MethodPatch, "/api/phei/teams/t_0123456789abcdef", `{"name":"shop"}`},
		{http.MethodDelete, "/api/phei/teams/t_0123456789abcdef", ""},
		{http.MethodPost, "/api/phei/teams/t_0123456789abcdef/members", `{"session_id":"cc-x"}`},
		{http.MethodDelete, "/api/phei/teams/t_0123456789abcdef/members/cc-x", ""},
		{http.MethodPost, "/api/phei/teams/t_0123456789abcdef/leader", `{"session_id":"cc-x","pin":true}`},
		{http.MethodPost, "/api/phei/teams/t_0123456789abcdef/tasks", `{"title":"Login","spec":{"goal":"x","doneWhen":"y"}}`},
		{http.MethodPost, "/api/phei/teams/tasks/k_0123456789abcdef/start", `{"agent":"claude-2"}`},
		{http.MethodPost, "/api/phei/teams/playbooks", `{"name":"feature","spec":{}}`},
		{http.MethodPut, "/api/phei/teams/playbooks/pb_0123456789abcdef", `{"name":"feature","version":1,"spec":{}}`},
		{http.MethodDelete, "/api/phei/teams/playbooks/pb_0123456789abcdef", ""},
	}
	if len(changes) != len(teamChangeRoutes) {
		t.Fatalf("test %d of %d team change routes", len(changes), len(teamChangeRoutes))
	}
	for _, c := range changes {
		if code := do(user, c.method, c.path, c.body); code != http.StatusForbidden {
			t.Fatalf("user %s %s: %d", c.method, c.path, code)
		}
	}
	if code := do(user, http.MethodPut, "/api/teamflows/t_0123456789abcdef", `{"pstack":true,"goal":true}`); code != http.StatusForbidden {
		t.Fatalf("user PUT teamflows: %d", code)
	}
	if len(got) != 0 {
		t.Fatalf("forwarded to phei: %v", got)
	}
	if f := h.b.flows.get("t_0123456789abcdef"); f != (teamFlow{}) {
		t.Fatalf("team flow changed: %+v", f)
	}

	// Seeing the teams stays open to everyone signed in.
	if code := do(user, http.MethodGet, "/api/phei/teams", ""); code != http.StatusOK {
		t.Fatalf("user GET teams: %d", code)
	}
	if code := do(user, http.MethodGet, "/api/teamflows", ""); code != http.StatusOK {
		t.Fatalf("user GET teamflows: %d", code)
	}

	// An admin still changes them.
	got = nil
	for _, c := range changes {
		if code := do("ui", c.method, c.path, c.body); code != http.StatusOK {
			t.Fatalf("admin %s %s: %d", c.method, c.path, code)
		}
	}
	if len(got) != len(changes) {
		t.Fatalf("admin changes forwarded: %v", got)
	}
	if code := do("ui", http.MethodPut, "/api/teamflows/t_0123456789abcdef", `{"pstack":true,"goal":true}`); code != http.StatusOK {
		t.Fatalf("admin PUT teamflows: %d", code)
	}
}

// Playbooks go to phei's playbook API; a saved playbook's flow reaches the
// teams started from it, and a team started from one gets its flow.
func TestPheiPlaybooksForwarded(t *testing.T) {
	h := newHarness(t)
	var paths []string
	fake := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		paths = append(paths, r.Method+" "+r.URL.Path)
		pb := map[string]any{"id": "pb_0123456789abcdef", "version": 2, "spec": map[string]any{"flow": map[string]any{"pstack": true, "goal": true}}}
		switch {
		case r.URL.Path == "/api/teams" && r.Method == http.MethodGet:
			writeJSON(w, http.StatusOK, []any{
				map[string]any{"team": map[string]any{"id": "t_00000000000000a1", "playbook": map[string]any{"id": "pb_0123456789abcdef"}}},
				map[string]any{"team": map[string]any{"id": "t_00000000000000b2"}},
			})
		case r.URL.Path == "/api/teams" && r.Method == http.MethodPost:
			writeJSON(w, http.StatusCreated, map[string]any{"id": "t_00000000000000c3",
				"playbook": map[string]any{"id": "pb_0123456789abcdef", "spec": map[string]any{"flow": map[string]any{"goal": true}}}})
		case r.Method == http.MethodDelete:
			w.WriteHeader(http.StatusNoContent)
		case r.URL.Path == "/api/teams/playbooks" && r.Method == http.MethodGet:
			writeJSON(w, http.StatusOK, []any{pb})
		default:
			writeJSON(w, http.StatusOK, pb)
		}
	}))
	t.Cleanup(fake.Close)
	h.b.phei = newPheiSource(fake.URL, "phei-admin")
	h.b.flows = newTeamFlows("")
	do := func(method, path, body string) int {
		req, _ := http.NewRequest(method, h.ui.URL+path, strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer ui")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		return resp.StatusCode
	}
	for _, c := range []struct {
		method, path string
		code         int
		phei         string
	}{
		{http.MethodGet, "/api/phei/teams/playbooks", 200, "GET /api/teams/playbooks"},
		{http.MethodGet, "/api/phei/teams/playbooks/pb_0123456789abcdef", 200, "GET /api/teams/playbooks/pb_0123456789abcdef"},
		{http.MethodPut, "/api/phei/teams/playbooks/pb_0123456789abcdef", 200, "PUT /api/teams/playbooks/pb_0123456789abcdef"},
		{http.MethodDelete, "/api/phei/teams/playbooks/pb_0123456789abcdef", 204, "DELETE /api/teams/playbooks/pb_0123456789abcdef"},
		{http.MethodPost, "/api/phei/teams/playbooks", 200, "POST /api/teams/playbooks"},
	} {
		n := len(paths)
		if code := do(c.method, c.path, "{}"); code != c.code || !slices.Contains(paths[n:], c.phei) {
			t.Fatalf("%s %s: %d, phei got %v", c.method, c.path, code, paths[n:])
		}
	}
	if f := h.b.flows.get("t_00000000000000a1"); !f.Pstack || !f.Goal {
		t.Fatalf("the playbook's team did not get its flow: %+v", f)
	}
	if f := h.b.flows.get("t_00000000000000b2"); f.Pstack || f.Goal {
		t.Fatalf("another team got the playbook's flow: %+v", f)
	}
	if code := do(http.MethodPost, "/api/phei/teams", `{"name":"shop","playbook":"pb_0123456789abcdef"}`); code != http.StatusCreated {
		t.Fatalf("team from a playbook: %d", code)
	}
	if f := h.b.flows.get("t_00000000000000c3"); f.Pstack || !f.Goal {
		t.Fatalf("a team started from a playbook: %+v", f)
	}
	n := len(paths)
	for _, p := range []string{"/api/phei/teams/playbooks/%2e%2e", "/api/phei/teams/playbooks/pb_0123456789abcdef%2F..%2Ftokens", "/api/phei/teams/playbooks/t_0123456789abcdef"} {
		if code := do(http.MethodGet, p, ""); code != http.StatusBadRequest {
			t.Fatalf("%s: %d", p, code)
		}
	}
	if len(paths) != n {
		t.Fatalf("forwarded to phei: %v", paths[n:])
	}
}
