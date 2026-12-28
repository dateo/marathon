package main

// phei (github.com/dateo/phei) runs beside the broker in the
// compose stack. Its open questions (an agent's ask_user, permission prompts
// and Claude's own questions through phei's hooks) show in the inbox as ask
// items of the agent that asked, and an answer there goes to phei. phei keeps
// them: what it settles elsewhere (its channels, the terminal) leaves the
// inbox with the next sync. See docs/developer/phei-adoption.md.

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

const pheiPrefix = "phei-" // inbox ids of phei's questions: phei-<phei's id>

type pheiSource struct {
	url, token string
	client     *http.Client
}

// newPheiSource reaches phei at url with the broker's token; an empty url or
// token turns phei off.
func newPheiSource(url, token string) *pheiSource {
	return &pheiSource{url: strings.TrimSuffix(url, "/"), token: token, client: &http.Client{Timeout: 10 * time.Second}}
}

func (p *pheiSource) on() bool { return p != nil && p.url != "" && p.token != "" }

func (p *pheiSource) String() string {
	if !p.on() {
		return "phei off"
	}
	return "phei at " + p.url
}

// pheiError is phei's answer with an HTTP error status.
type pheiError struct {
	Code int
	Msg  string
}

func (e *pheiError) Error() string { return "phei: " + e.Msg }

// pheiStatus is the HTTP status of phei's error answer, 0 for other errors.
func pheiStatus(err error) int {
	var e *pheiError
	if errors.As(err, &e) {
		return e.Code
	}
	return 0
}

func (p *pheiSource) do(ctx context.Context, method, path string, body any, hdr map[string]string, out any) error {
	var rd io.Reader
	if body != nil {
		raw, _ := json.Marshal(body)
		rd = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(ctx, method, p.url+path, rd)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+p.token)
	req.Header.Set("Content-Type", "application/json")
	for k, v := range hdr {
		req.Header.Set(k, v)
	}
	resp, err := p.client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if resp.StatusCode >= 300 {
		var e struct {
			Error string `json:"error"`
		}
		_ = json.Unmarshal(raw, &e)
		if e.Error == "" {
			e.Error = strings.TrimSpace(string(raw))
		}
		return &pheiError{Code: resp.StatusCode, Msg: e.Error}
	}
	if out != nil {
		return json.Unmarshal(raw, out)
	}
	return nil
}

// pheiQuestion is the part of phei's question the inbox shows.
type pheiQuestion struct {
	ID string `json:"id"`
	// Source: "turn" for the broker's own question about a finished turn
	// (turnask.go), "" for an agent's.
	Source string `json:"source"`
	// Answer of a settled question (GET /api/questions/{id}).
	Answer *struct {
		Value   json.RawMessage `json:"value"`
		Comment string          `json:"comment"`
	} `json:"answer"`
	Session string          `json:"sessionId"` // cc-<Claude's session id> from phei's hooks
	Agent   string          `json:"agent"`
	Prompt  string          `json:"prompt"`
	Kind    string          `json:"kind"`
	Options []AskOption     `json:"options"`
	Schema  json.RawMessage `json:"schema"`
	Surface json.RawMessage `json:"surface"`
	Default json.RawMessage `json:"default"`
	Urgency string          `json:"urgency"`
	Created time.Time       `json:"created"`
	Expires time.Time       `json:"expires"`
	Status  string          `json:"status"`
	// HeldBy: the team leader phei shows the question to first; it is the
	// person's only once phei hands it on (then heldBy is empty).
	HeldBy string `json:"heldBy"`
}

func (q pheiQuestion) item() Item {
	exp := q.Expires
	it := Item{ID: pheiPrefix + q.ID, Kind: "ask", Source: "phei", Agent: q.Agent, Created: q.Created,
		Summary: firstLine(q.Prompt), Message: q.Prompt, AskKind: q.Kind, Options: q.Options,
		Urgency: q.Urgency, Default: q.Default, Status: "pending", HeldBy: q.HeldBy}
	if sid, ok := strings.CutPrefix(q.Session, "cc-"); ok {
		it.SessionID = sid // links the question to its conversation
	}
	if !exp.IsZero() {
		it.Deadline = &exp
	}
	if q.Kind == "form" && len(q.Surface) > 0 {
		// Kept only if the inbox can draw it; otherwise the plain form shows.
		if s, err := readAgentSurface(q.Surface); err == nil {
			if _, _, _, err := s.draw(&comps{}); err == nil {
				it.AgentSurface = q.Surface
			}
		}
	}
	if len(q.Schema) > 0 {
		var schema any
		if json.Unmarshal(q.Schema, &schema) == nil {
			it.Fields, _ = schemaFields(schema)
			groupChecks(it.Fields, q.Prompt)
		}
	}
	return it
}

// pheiCheckRe: phei's form for a multiSelect AskUserQuestion has one boolean
// field per option, q<question>_<option>, titled "<question> <option>"; the
// prompt holds the questions, one per line.
var pheiCheckRe = regexp.MustCompile(`^q(\d+)_\d+$`)

// groupChecks marks such fields as one group, so the inbox shows the question
// once with its options to tick instead of a yes/no per option.
func groupChecks(fields []AskField, prompt string) {
	lines := strings.Split(prompt, "\n")
	for i := range fields {
		f := &fields[i]
		m := pheiCheckRe.FindStringSubmatch(f.ID)
		if m == nil || f.Type != "boolean" {
			continue
		}
		n, _ := strconv.Atoi(m[1])
		if n < 1 || n > len(lines) {
			continue
		}
		question := strings.TrimSpace(lines[n-1])
		if choice, ok := strings.CutPrefix(f.Label, question+" "); ok && question != "" && strings.TrimSpace(choice) != "" {
			f.Group, f.Choice = "q"+m[1], strings.TrimSpace(choice)
		}
	}
}

// syncPhei makes the inbox's phei items match phei's open questions.
func (b *Broker) syncPhei(ctx context.Context) error {
	if !b.phei.on() {
		return nil
	}
	var inbox struct {
		Questions []pheiQuestion `json:"questions"`
	}
	if err := b.phei.do(ctx, http.MethodGet, "/api/inbox", nil, nil, &inbox); err != nil {
		return err
	}
	open, turns := map[string]pheiQuestion{}, map[string]pheiQuestion{}
	for _, q := range inbox.Questions {
		switch {
		case q.Status != "pending":
		case q.Source == "turn":
			turns[q.ID] = q // the broker's own, shown on the finished turn (turnask.go)
		default:
			open[pheiPrefix+q.ID] = q
		}
	}
	items, _, _ := b.store.Snapshot()
	b.followTurns(ctx, turns, items)
	// phei's hooks put each permission prompt and AskUserQuestion to phei too
	// (its default question mode, mirror), while the broker's own hooks already
	// show them. A phei question of a session that has such an item of the
	// broker's is the same question: it stays out of the inbox, also after the
	// broker's item is answered and before phei withdraws its copy.
	asking := map[string]bool{}
	for _, it := range items {
		if it.Source != "phei" && it.SessionID != "" && (it.Kind == "permission" || it.Kind == "question") {
			asking[it.SessionID] = true
		}
	}
	now := time.Now()
	b.pheiMu.Lock()
	defer b.pheiMu.Unlock()
	if b.pheiSame == nil {
		b.pheiSame = map[string]bool{}
	}
	for id := range b.pheiSame {
		if _, ok := open[id]; !ok {
			delete(b.pheiSame, id) // phei closed it
		}
	}
	for id, q := range open {
		if it := q.item(); it.SessionID != "" && asking[it.SessionID] && (it.AskKind == "confirm" || it.AskKind == "choice" || it.AskKind == "form") {
			b.pheiSame[id] = true
		}
	}
	for _, it := range items {
		if it.Source != "phei" {
			continue
		}
		if q, ok := open[it.ID]; ok && !b.pheiSame[it.ID] && !(it.HeldBy != "" && q.HeldBy == "") {
			delete(open, it.ID) // already shown
		} else {
			// Settled, the same as a broker item, or handed on by the team
			// leader to the person: then it comes back below, with a push.
			b.store.Remove(it.ID)
		}
	}
	for id, q := range open {
		if b.pheiSame[id] {
			continue
		}
		// Both hooks run at once: a question of a session that is only seconds
		// old waits for the next sync, so the broker's item can show it is the
		// same before it pops up (and pushes) twice.
		if it := q.item(); it.SessionID != "" && now.Sub(q.Created) < pheiSettle {
			continue
		}
		// One held by a team leader is the leader's to answer first: shown, no push.
		b.store.Add(&entry{Item: q.item(), quiet: q.HeldBy != ""})
	}
	return nil
}

// pheiSettle: how long a fresh phei question of a session waits before it
// shows, so a broker item for the same prompt arrives first.
const pheiSettle = 2 * time.Second

// runPhei syncs every second; phei being away only logs, once per change.
func (b *Broker) runPhei() {
	if !b.phei.on() {
		return
	}
	log.Printf("inbox: questions from %s", b.phei)
	last := ""
	for {
		err := b.syncPhei(context.Background())
		if msg := fmt.Sprint(err); err != nil && msg != last {
			log.Printf("inbox: %v", err)
			last = msg
		} else if err == nil && last != "" {
			log.Printf("inbox: phei reachable again")
			last = ""
		}
		time.Sleep(time.Second)
	}
}

// answerPhei sends an inbox answer to phei's question, typed as the
// question's kind and fields want it, with the comment if there is one (a
// phei without comments ignores it).
func (b *Broker) answerPhei(e *entry, value any, comment, via string) error {
	var raw json.RawMessage
	var err error
	if len(e.AgentSurface) > 0 {
		raw, err = agentAnswer(e.AgentSurface, value)
	} else {
		q := &question{Kind: e.AskKind, Options: e.Options, Fields: e.Fields}
		raw, err = q.coerce(value)
		if err == nil {
			err = q.validate(raw)
		}
	}
	if err != nil {
		return err
	}
	body := map[string]any{"value": raw}
	if comment != "" {
		body["comment"] = comment
	}
	id := url.PathEscape(strings.TrimPrefix(e.ID, pheiPrefix))
	if err := b.phei.do(context.Background(), http.MethodPost, "/api/questions/"+id+"/answer",
		body, map[string]string{"X-Phei-Client": via}, nil); err != nil {
		return err
	}
	b.store.Remove(e.ID)
	log.Printf("%s: phei question answered via %s", e.Agent, via)
	return nil
}

// handlePheiChannels is the Channels page: the channels phei runs (with what
// each can do) and the user's question mode.
func (b *Broker) handlePheiChannels(w http.ResponseWriter, r *http.Request) {
	if !b.phei.on() {
		fail(w, http.StatusServiceUnavailable, "phei is not configured for the broker (PHEI_URL, PHEI_TOKEN)")
		return
	}
	var channels []map[string]any
	var me struct {
		QuestionMode string `json:"question_mode"`
	}
	if err := b.phei.do(r.Context(), http.MethodGet, "/api/drivers", nil, nil, &channels); err != nil {
		fail(w, http.StatusBadGateway, pheiErr(err))
		return
	}
	if err := b.phei.do(r.Context(), http.MethodGet, "/api/me", nil, nil, &me); err != nil {
		fail(w, http.StatusBadGateway, pheiErr(err))
		return
	}
	if channels == nil {
		channels = []map[string]any{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"channels": channels, "questionMode": me.QuestionMode})
}

// pheiErr names phei in an error that does not already.
func pheiErr(err error) string {
	if msg := err.Error(); strings.HasPrefix(msg, "phei:") {
		return msg
	}
	return "phei: " + err.Error()
}

// handlePheiTeams forwards the Teams page's calls to phei's team API
// (/api/phei/teams… → /api/teams…) with the broker's token, phei's admin
// token in the stack: phei's status and body come back as they are. Only the
// routes uiMux lists get here, and phei's path is built from their checked
// parts (pheiTeamsPath), never copied from the request.
func (b *Broker) handlePheiTeams(w http.ResponseWriter, r *http.Request) {
	if !b.phei.on() {
		fail(w, http.StatusServiceUnavailable, "phei is not configured for the broker (PHEI_URL, PHEI_TOKEN)")
		return
	}
	path, ok := pheiTeamsPath(r)
	if !ok {
		fail(w, http.StatusBadRequest, "not a team or session id")
		return
	}
	body, _ := io.ReadAll(io.LimitReader(r.Body, 64<<10))
	req, err := http.NewRequestWithContext(r.Context(), r.Method, b.phei.url+path, bytes.NewReader(body))
	if err != nil {
		fail(w, http.StatusBadRequest, err.Error())
		return
	}
	req.Header.Set("Authorization", "Bearer "+b.phei.token)
	if len(body) > 0 {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := b.phei.client.Do(req)
	if err != nil {
		fail(w, http.StatusBadGateway, pheiErr(err))
		return
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusUnauthorized {
		// phei does not know the broker's token: not the user's sign-in.
		fail(w, http.StatusBadGateway, "phei: it does not accept the broker's token; run ./scripts/phei-config.py and recreate phei")
		return
	}
	out, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if resp.StatusCode < 300 && r.Method != http.MethodGet && r.Method != http.MethodDelete {
		b.followPlaybookFlow(r.Context(), r.Pattern, out)
	}
	if ct := resp.Header.Get("Content-Type"); ct != "" {
		w.Header().Set("Content-Type", ct)
	}
	w.WriteHeader(resp.StatusCode)
	_, _ = w.Write(out)
}

// followPlaybookFlow keeps the flow (pstack, goal) of teams started from a
// playbook at the playbook's latest version: phei keeps the playbook and has
// its teams follow it, the flow lives here. It acts on what phei answered to
// a saved playbook (its teams are looked up) or to a team started from one.
func (b *Broker) followPlaybookFlow(ctx context.Context, pattern string, body []byte) {
	type playbookFlow struct {
		Flow teamFlow `json:"flow"`
	}
	switch {
	case strings.HasPrefix(pattern, "POST /api/phei/teams/playbooks"), strings.HasPrefix(pattern, "PUT /api/phei/teams/playbooks/"):
		var pb struct {
			ID   string       `json:"id"`
			Spec playbookFlow `json:"spec"`
		}
		if json.Unmarshal(body, &pb) != nil || pb.ID == "" {
			return
		}
		var views []struct {
			Team struct {
				ID       string `json:"id"`
				Playbook *struct {
					ID string `json:"id"`
				} `json:"playbook"`
			} `json:"team"`
		}
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
		defer cancel()
		if err := b.phei.do(ctx, http.MethodGet, "/api/teams", nil, nil, &views); err != nil {
			log.Printf("playbook flow: phei: %v", err)
			return
		}
		for _, v := range views {
			if v.Team.Playbook != nil && v.Team.Playbook.ID == pb.ID {
				b.setFlow(v.Team.ID, pb.Spec.Flow)
			}
		}
	case pattern == "POST /api/phei/teams":
		var t struct {
			ID       string `json:"id"`
			Playbook *struct {
				Spec playbookFlow `json:"spec"`
			} `json:"playbook"`
		}
		if json.Unmarshal(body, &t) == nil && t.Playbook != nil && teamIDRe.MatchString(t.ID) {
			b.setFlow(t.ID, t.Playbook.Spec.Flow)
		}
	}
}

func (b *Broker) setFlow(team string, flow teamFlow) {
	if err := b.flows.set(team, flow); err != nil {
		log.Printf("playbook flow: team %s: %v", team, err)
	}
}

// pheiTeam is the part of a phei team New session needs.
type pheiTeam struct {
	ID     string   `json:"id"`
	Name   string   `json:"name"`
	Agents []string `json:"agents"`
}

var (
	teamIDRe     = regexp.MustCompile(`^t_[0-9a-f]{16}$`)
	playbookIDRe = regexp.MustCompile(`^pb_[0-9a-f]{16}$`)
)

// pheiSessionRe is a phei session id in a path: one plain segment, never
// "." or ".." and no escapes ("cc-<uuid>", a worker's id).
var pheiSessionRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.:-]{0,127}$`)

// pheiTeamsPath is phei's path for a Teams page call, from the matched route
// and its checked wildcards. The ServeMux matches escaped segments as they
// are, so {team} could hold "%2e%2e" or "a%2Fb"; copying the request's path
// would send those to phei with the admin token.
func pheiTeamsPath(r *http.Request) (string, bool) {
	path := "/api/teams"
	if strings.HasSuffix(r.Pattern, "/tasks/{id}/start") {
		id := r.PathValue("id")
		return path + "/tasks/" + id + "/start", taskIDRe.MatchString(id)
	}
	if strings.Contains(r.Pattern, "/playbooks") {
		path += "/playbooks"
		if strings.Contains(r.Pattern, "{playbook}") {
			id := r.PathValue("playbook")
			if !playbookIDRe.MatchString(id) {
				return "", false
			}
			path += "/" + id
		}
		return path, true
	}
	if strings.Contains(r.Pattern, "{team}") {
		team := r.PathValue("team")
		if !teamIDRe.MatchString(team) {
			return "", false
		}
		path += "/" + team
	}
	switch {
	case strings.HasSuffix(r.Pattern, "/members/{session}"):
		session := r.PathValue("session")
		if !pheiSessionRe.MatchString(session) {
			return "", false
		}
		path += "/members/" + session
	case strings.HasSuffix(r.Pattern, "/members"):
		path += "/members"
	case strings.HasSuffix(r.Pattern, "/leader"):
		path += "/leader"
	case strings.HasSuffix(r.Pattern, "/tasks"):
		path += "/tasks"
	}
	return path, true
}

// pheiTeamsOf are the standing teams that list agent (none when phei is
// off; with an error when it is away).
func (b *Broker) pheiTeamsOf(ctx context.Context, agent string) ([]pheiTeam, error) {
	if !b.phei.on() {
		return nil, nil
	}
	var views []struct {
		Team pheiTeam `json:"team"`
	}
	if err := b.phei.do(ctx, http.MethodGet, "/api/teams", nil, nil, &views); err != nil {
		return nil, err
	}
	var out []pheiTeam
	for _, v := range views {
		if slices.Contains(v.Team.Agents, agent) {
			out = append(out, v.Team)
		}
	}
	return out, nil
}
