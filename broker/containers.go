package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Containers for the web UI. The broker has no Docker access: a host worker
// (`stackctl serve`, or the TUI while open) reports the stack's status and
// long-polls here for operations, which it runs with the same code as the TUI's
// Containers tab. The worker authenticates with the UI token as a Bearer token
// only; a browser session cannot pose as a worker.

const (
	maxJobLines   = 5000
	keepJobs      = 20
	workerTimeout = time.Minute // no poll for this long: the worker is gone

)

// hostOps are the operations the web may ask for; the worker maps each to fixed
// steps. service: whether the operation needs a service from the report.
// unclaimedAfter: an operation no worker picked up by then fails (a var for tests).
var unclaimedAfter = 30 * time.Second

var hostOps = map[string]struct {
	title   string
	service bool
}{
	"check":      {"Check for updates", false},
	"update":     {"Update %s", true},
	"update_all": {"Update all images and recreate", false},
	"apply":      {"Apply configuration", false},
	"restart":    {"Restart %s", true},
	"logs":       {"Logs of %s", true},
	// Sessions page: service is the agent, session the session ID.
	"session_resume": {"Resume “%s” on %s", true},
	"session_delete": {"Delete “%s” on %s", true},
	// MCP page: the new stack MCP list travels in the job's data (mcpadmin.go).
	"mcp_save": {"Save the MCP server list", false},
	// Settings page: the OIDC settings travel in the job's data (oidcadmin.go).
	"oidc_save": {"Save the sign-in settings (OIDC)", false},
	// Settings page: the changed .env values travel in the job's data (envadmin.go).
	"env_save": {"Save .env", false},
}

var sessionIDRe = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)

type hostJob struct {
	ID      string          `json:"id"`
	Action  string          `json:"action"`
	Service string          `json:"service,omitempty"`
	Session string          `json:"session,omitempty"`
	Data    json.RawMessage `json:"-"` // operation input, e.g. the MCP list for mcp_save
	Title   string          `json:"title"`
	State   string          `json:"state"` // queued | running | done | failed
	Labels  []string        `json:"labels,omitempty"`
	Step    int             `json:"step"`
	Error   string          `json:"error,omitempty"`
	Created time.Time       `json:"created"`
	Started time.Time       `json:"started,omitempty"`
	Ended   time.Time       `json:"ended,omitempty"`
	Lines   []string        `json:"-"`
	Dropped int             `json:"dropped,omitempty"` // lines dropped at the start (maxJobLines)
}

func (j *hostJob) active() bool { return j.State == "queued" || j.State == "running" }

type hostStore struct {
	mu       sync.Mutex
	report   json.RawMessage
	reportAt time.Time
	polledAt time.Time
	mode     string
	jobs     []*hostJob      // newest last
	sessions json.RawMessage // the Sessions tab's list, from the worker
	// From the report, kept apart because only admins see them (envadmin.go,
	// phone.go): .env without its secrets, and the web inbox's address.
	env        json.RawMessage
	web        json.RawMessage
	sessionsAt time.Time
	wake       chan struct{}
	hub        *eventHub // tells the web UI about new operations (nil in some tests)
}

func (h *hostStore) signal() {
	if h.wake == nil {
		h.wake = make(chan struct{})
	}
	close(h.wake)
	h.wake = make(chan struct{})
}

func (h *hostStore) waitChan() chan struct{} {
	if h.wake == nil {
		h.wake = make(chan struct{})
	}
	return h.wake
}

func (h *hostStore) job(id string) *hostJob {
	for _, j := range h.jobs {
		if j.ID == id {
			return j
		}
	}
	return nil
}

// expire fails operations no worker picked up in time. Call with mu held.
func (h *hostStore) expire() {
	for _, j := range h.jobs {
		if j.State == "queued" && time.Since(j.Created) > unclaimedAfter {
			j.State, j.Ended = "failed", time.Now()
			j.Error = "No host worker picked it up. Start stackctl (or stackctl serve) on the host and try again."
		}
	}
}

func (h *hostStore) workerConnected() bool { return time.Since(h.polledAt) < workerTimeout }

// bearerOnly guards the worker endpoints: the UI token as Bearer, never a cookie.
func (b *Broker) bearerOnly(h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		if b.cfg.UIToken == "" || !bearer(r, b.cfg.UIToken) {
			fail(w, http.StatusUnauthorized, "host worker token required")
			return
		}
		h(w, r)
	}
}

func (b *Broker) handleHostReport(w http.ResponseWriter, r *http.Request) {
	var raw json.RawMessage
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 2<<20)).Decode(&raw); err != nil || len(raw) == 0 || raw[0] != '{' {
		fail(w, http.StatusBadRequest, "bad report")
		return
	}
	// .env and the address are for admins only: out of the report everyone sees.
	var fields map[string]json.RawMessage
	_ = json.Unmarshal(raw, &fields)
	env, web := fields["env"], fields["web"]
	if env != nil || web != nil {
		delete(fields, "env")
		delete(fields, "web")
		raw, _ = json.Marshal(fields)
	}
	b.host.mu.Lock()
	b.host.report, b.host.reportAt = raw, time.Now()
	b.host.env, b.host.web = env, web
	b.host.signal()
	b.events.publish("host", "report")
	b.host.mu.Unlock()
	w.WriteHeader(http.StatusNoContent)
}

// handleHostNext hands the oldest queued operation to the polling worker.
func (b *Broker) handleHostNext(w http.ResponseWriter, r *http.Request) {
	wait, _ := strconv.Atoi(r.URL.Query().Get("wait"))
	deadline := time.After(time.Duration(min(max(wait, 0), 30)) * time.Second)
	for {
		b.host.mu.Lock()
		b.host.polledAt = time.Now()
		if m := r.URL.Query().Get("mode"); m == "serve" || m == "tui" {
			b.host.mode = m
		}
		b.host.expire()
		for _, j := range b.host.jobs {
			if j.State == "queued" {
				j.State, j.Started = "running", time.Now()
				data := j.Data
				if j.Action == "oidc_save" || j.Action == "env_save" {
					j.Data = nil // it may hold secrets: hand it over once, keep nothing
				}
				b.host.signal()
				b.host.mu.Unlock()
				b.events.publish("host", j.ID)
				writeJSON(w, http.StatusOK, map[string]any{"id": j.ID, "action": j.Action, "service": j.Service, "session": j.Session, "data": data})
				return
			}
		}
		ch := b.host.waitChan()
		b.host.mu.Unlock()
		select {
		case <-ch:
		case <-deadline:
			w.WriteHeader(http.StatusNoContent)
			return
		case <-r.Context().Done():
			return
		}
	}
}

func (b *Broker) handleHostJob(w http.ResponseWriter, r *http.Request) {
	var u struct {
		ID     string   `json:"id"`
		State  string   `json:"state"`
		Labels []string `json:"labels"`
		Step   int      `json:"step"`
		Lines  []string `json:"lines"`
		Error  string   `json:"error"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<20)).Decode(&u); err != nil {
		fail(w, http.StatusBadRequest, "bad job update")
		return
	}
	b.host.mu.Lock()
	defer b.host.mu.Unlock()
	j := b.host.job(u.ID)
	if j == nil {
		fail(w, http.StatusNotFound, "unknown job")
		return
	}
	if j.State == "done" || j.State == "failed" {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	if u.Labels != nil {
		j.Labels = u.Labels
	}
	j.Step = u.Step
	j.Lines = append(j.Lines, u.Lines...)
	if over := len(j.Lines) - maxJobLines; over > 0 {
		j.Lines, j.Dropped = append([]string(nil), j.Lines[over:]...), j.Dropped+over
	}
	switch u.State {
	case "done", "failed":
		j.State, j.Error, j.Ended = u.State, clip(u.Error, 2000), time.Now()
	}
	b.host.signal()
	b.events.publish("host", j.ID)
	w.WriteHeader(http.StatusNoContent)
}

// handleContainers is the page's state: worker, last report, recent operations.
func (b *Broker) handleContainers(w http.ResponseWriter, r *http.Request) {
	b.host.mu.Lock()
	defer b.host.mu.Unlock()
	b.host.expire()
	jobs := make([]map[string]any, 0, len(b.host.jobs))
	for i := len(b.host.jobs) - 1; i >= 0; i-- {
		j := b.host.jobs[i]
		jobs = append(jobs, map[string]any{"job": j, "lines": len(j.Lines) + j.Dropped})
	}
	var report any
	if len(b.host.report) > 0 {
		report = b.host.report
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"worker":   map[string]any{"connected": b.host.workerConnected(), "mode": b.host.mode, "polled": b.host.polledAt},
		"report":   report,
		"reportAt": b.host.reportAt,
		"jobs":     jobs,
		"now":      time.Now(),
	})
}

// handleContainerJob returns one operation with its output from line `from` on.
func (b *Broker) handleContainerJob(w http.ResponseWriter, r *http.Request) {
	from, _ := strconv.Atoi(r.URL.Query().Get("from"))
	b.host.mu.Lock()
	defer b.host.mu.Unlock()
	b.host.expire()
	j := b.host.job(r.URL.Query().Get("id"))
	if j == nil {
		fail(w, http.StatusNotFound, "This operation is no longer kept; the broker keeps the last 20.")
		return
	}
	start := max(from-j.Dropped, 0)
	lines := []string{}
	if start < len(j.Lines) {
		lines = append(lines, j.Lines[start:]...)
	}
	writeJSON(w, http.StatusOK, map[string]any{"job": j, "from": start + j.Dropped, "lines": lines, "total": len(j.Lines) + j.Dropped})
}

// handleContainerAction queues an operation for the host worker.
func (b *Broker) handleContainerAction(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Action  string `json:"action"`
		Service string `json:"service"`
		Session string `json:"session"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&req); err != nil {
		fail(w, http.StatusBadRequest, "bad request")
		return
	}
	op, ok := hostOps[req.Action]
	if !ok {
		fail(w, http.StatusBadRequest, "unknown operation")
		return
	}
	b.host.mu.Lock()
	defer b.host.mu.Unlock()
	b.host.expire()
	if !b.host.workerConnected() {
		fail(w, http.StatusConflict, "No host worker is connected, so nothing can run on the host. Start stackctl, or stackctl serve, on the host.")
		return
	}
	title := op.title
	if strings.HasPrefix(req.Action, "session_") {
		s, ok := findSession(b.host.sessions, req.Service, req.Session)
		if !ok {
			fail(w, http.StatusBadRequest, fmt.Sprintf("%s has no session %s (any more).", req.Service, req.Session))
			return
		}
		switch {
		case req.Action == "session_delete" && s.busy():
			fail(w, http.StatusConflict, "The session is working on a turn. Interrupt it or wait until the turn has finished; then Delete ends it.")
			return
		case req.Action == "session_resume" && s.Live != nil:
			fail(w, http.StatusConflict, "The session is running. Answer it from the inbox or open it on the Agents page.")
			return
		}
		title = fmt.Sprintf(op.title, clip(s.label(), 60), req.Service)
	} else if op.service {
		if !reportHasService(b.host.report, req.Service) {
			fail(w, http.StatusBadRequest, fmt.Sprintf("The stack has no service %q.", req.Service))
			return
		}
		title = fmt.Sprintf(op.title, req.Service)
	} else {
		req.Service = ""
	}
	if !strings.HasPrefix(req.Action, "session_") {
		req.Session = ""
	}
	if req.Action == "mcp_save" || req.Action == "oidc_save" || req.Action == "env_save" {
		fail(w, http.StatusBadRequest, "use /api/mcp/save, /api/oidc/save or /api/env/save")
		return
	}
	j, err := b.host.queue(&hostJob{Action: req.Action, Service: req.Service, Session: req.Session, Title: title})
	if err != nil {
		fail(w, http.StatusConflict, err.Error())
		return
	}
	writeJSON(w, http.StatusAccepted, j)
}

// queue adds a job for the host worker; one runs at a time. mu held.
func (h *hostStore) queue(j *hostJob) (*hostJob, error) {
	for _, x := range h.jobs {
		if x.active() {
			return nil, fmt.Errorf("“%s” is still running. Wait until it has finished.", x.Title)
		}
	}
	j.ID, j.State, j.Created = newID(), "queued", time.Now()
	h.jobs = append(h.jobs, j)
	if len(h.jobs) > keepJobs {
		h.jobs = h.jobs[len(h.jobs)-keepJobs:]
	}
	h.signal()
	if h.hub != nil {
		h.hub.publish("host", j.ID)
	}
	return j, nil
}

// workerSupports says whether the connected host worker runs op. Workers list
// their operations in the report since oidc_save; an older stackctl does not
// know it and would fail the job with "unknown operation". mu held.
func (h *hostStore) workerSupports(op string) bool {
	var rep struct {
		Ops []string `json:"ops"`
	}
	if json.Unmarshal(h.report, &rep) != nil {
		return false
	}
	return slices.Contains(rep.Ops, op)
}

// outdatedWorker is what the user does about a host worker that is too old.
const outdatedWorker = "The host worker (stackctl on the host) is older than the broker and cannot save these settings. " + rebuildWorker

// rebuildWorker is the fix for a worker that is too old, whatever it cannot do.
const rebuildWorker = "Rebuild it with make tui-build, then restart it: systemctl --user restart stackctl-serve, or quit and start stackctl again"

func reportHasService(raw json.RawMessage, name string) bool {
	var rep struct {
		Services []struct {
			Name string `json:"name"`
		} `json:"services"`
	}
	if name == "" || json.Unmarshal(raw, &rep) != nil {
		return false
	}
	for _, s := range rep.Services {
		if s.Name == name {
			return true
		}
	}
	return false
}

type reportedSession struct {
	Agent       string          `json:"agent"`
	ID          string          `json:"id"`
	Title       string          `json:"title"`
	FirstPrompt string          `json:"firstPrompt"`
	Live        json.RawMessage `json:"live"`
}

// busy says whether the session is running and working on a turn.
func (s reportedSession) busy() bool {
	var l struct {
		Status string `json:"status"`
	}
	return s.Live != nil && json.Unmarshal(s.Live, &l) == nil && l.Status == "busy"
}

func (s reportedSession) label() string {
	switch {
	case s.Title != "":
		return s.Title
	case s.FirstPrompt != "":
		return s.FirstPrompt
	}
	return s.ID[:8]
}

func findSession(raw json.RawMessage, agent, id string) (reportedSession, bool) {
	if !sessionIDRe.MatchString(id) {
		return reportedSession{}, false
	}
	var rep struct {
		Sessions []reportedSession `json:"sessions"`
	}
	if json.Unmarshal(raw, &rep) != nil {
		return reportedSession{}, false
	}
	for _, s := range rep.Sessions {
		if s.Agent == agent && s.ID == id {
			if string(s.Live) == "null" {
				s.Live = nil
			}
			return s, true
		}
	}
	return reportedSession{}, false
}

func (b *Broker) handleHostSessions(w http.ResponseWriter, r *http.Request) {
	var raw json.RawMessage
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<20)).Decode(&raw); err != nil || len(raw) == 0 || raw[0] != '{' {
		fail(w, http.StatusBadRequest, "bad sessions report")
		return
	}
	b.host.mu.Lock()
	b.host.sessions, b.host.sessionsAt = raw, time.Now()
	b.host.mu.Unlock()
	b.events.publish("sessions", "")
	w.WriteHeader(http.StatusNoContent)
}

// handleSessions is the Sessions page: every agent's sessions as the worker last
// reported them (with usage), and whether the worker is there to act on them.
func (b *Broker) handleSessions(w http.ResponseWriter, r *http.Request) {
	b.host.mu.Lock()
	defer b.host.mu.Unlock()
	var rep any
	if len(b.host.sessions) > 0 {
		rep = b.host.sessions
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"worker": map[string]any{"connected": b.host.workerConnected(), "mode": b.host.mode},
		"report": rep, "reportAt": b.host.sessionsAt, "now": time.Now(),
	})
}
