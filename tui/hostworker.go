package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
)

// The host worker gives the web UI the Containers tab: it reports the stack's
// container and update status to the session broker and runs the operations the
// web asks for. Docker stays on the host: the worker only runs the fixed
// operations in stackops.go, for services that exist in its own snapshot.
// It runs as `stackctl serve` (for example as a systemd user service) and inside
// the TUI while that is open; the broker hands each operation to one worker.

const (
	reportEvery = 20 * time.Second
	checkEvery  = 6 * time.Hour
)

type hostService struct {
	Name         string    `json:"name"`
	Image        string    `json:"image"`
	Agent        bool      `json:"agent"`
	Buildable    bool      `json:"buildable"`
	Orphan       bool      `json:"orphan"`
	Running      bool      `json:"running"`
	Status       string    `json:"status"`
	State        Badge     `json:"state"`
	ImageState   Badge     `json:"imageState"`
	Config       Badge     `json:"config"`
	Notes        []string  `json:"notes,omitempty"`
	CheckError   string    `json:"checkError,omitempty"`
	ImageCreated time.Time `json:"imageCreated"`
}

type hostReport struct {
	Host      string        `json:"host"`
	Mode      string        `json:"mode"` // serve | tui
	Project   string        `json:"project"`
	Error     string        `json:"error,omitempty"`
	Checking  bool          `json:"checking"`
	CheckedAt *time.Time    `json:"checkedAt,omitempty"`
	Claude    hostClaude    `json:"claude"`
	Services  []hostService `json:"services"`
	MCP       hostMCP       `json:"mcp"` // the stack MCP list (config/mcp-servers.json)
	// Ops are the operations with data this worker runs, so a newer broker can
	// tell an outdated stackctl apart instead of queueing a job it rejects.
	Ops []string `json:"ops"`
	// For admins only (the broker keeps them out of what others see): .env
	// without secret values, and the web inbox's address (envreport.go).
	Env *hostEnvReport  `json:"env,omitempty"`
	Web *hostWebAddress `json:"web,omitempty"`
}

// workerOps: operations added after the first host worker; the broker checks
// this list before it queues one of them (broker/containers.go, workerSupports).
var workerOps = []string{"mcp_save", "oidc_save", "env_save", "file_read", "file_open", "check_run"}

type hostMCP struct {
	Path    string      `json:"path"`
	Hash    string      `json:"hash"`
	Error   string      `json:"error,omitempty"`
	Servers []MCPServer `json:"servers"`
}

type hostClaude struct {
	Installed  string `json:"installed"`
	Latest     string `json:"latest"`
	Configured string `json:"configured"`
}

type hostAction struct {
	ID      string          `json:"id"`
	Action  string          `json:"action"`
	Service string          `json:"service"`
	Session string          `json:"session,omitempty"` // session operations: the session ID on Service
	Data    json.RawMessage `json:"data,omitempty"`    // mcp_save: {servers, hash}; oidc_save, env_save: {set}
}

// webSession is a Sessions-tab row with its agent, as the web page gets it.
type webSession struct {
	Agent string `json:"agent"`
	Session
}

var sessionIDRe = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)

// resumeDetachedScript runs in the agent (bash -c, args: cwd id): like the TUI's
// resume, but without attaching, in a new window of the "code" tmux session.
const resumeDetachedScript = `cwd=$1 id=$2
[ -d "$cwd" ] || cwd=$HOME
cmd="claude --resume $id; exec bash -l"
fmt='#{session_name}:#{window_index}.#{pane_index}'
if tmux has-session -t code 2>/dev/null; then
  tmux new-window -d -P -F "$fmt" -t code: -c "$cwd" -n claude "$cmd"
else
  tmux new-session -d -P -F "$fmt" -s code -c "$cwd" -n claude "$cmd"
fi
` + claudeKeyBinding

type hostWorker struct {
	root  string
	mode  string
	stack *Stack
	logf  func(format string, args ...any)

	mu       sync.Mutex
	snap     Snapshot
	updates  *UpdateReport
	checking bool
	kick     chan struct{}
	sessions []webSession
	sessKick chan struct{}
}

func newHostWorker(root, mode string, logf func(string, ...any)) *hostWorker {
	if logf == nil {
		logf = func(string, ...any) {}
	}
	return &hostWorker{root: root, mode: mode, stack: &Stack{Root: root}, logf: logf, kick: make(chan struct{}, 1), sessKick: make(chan struct{}, 1)}
}

func (w *hostWorker) env() *EnvFile {
	e, err := LoadEnv(filepath.Join(w.root, ".env"))
	if err != nil {
		return nil
	}
	return e
}

func (w *hostWorker) envValue(k string) string {
	if e := w.env(); e != nil {
		v, _ := e.Get(k)
		return v
	}
	return ""
}

// Run reports and serves operations until ctx ends. Without a configured broker
// (first run) it waits and tries again.
func (w *hostWorker) Run(ctx context.Context) {
	go w.reportLoop(ctx)
	go w.sessionsLoop(ctx)
	go w.termLoop(ctx)
	go w.fileLoop(ctx)
	go w.checkLoop(ctx)
	lost := false // the last poll failed (broker restarted?): report as soon as it answers again
	for ctx.Err() == nil {
		c, problem := newBrokerClient(w.env())
		if c == nil {
			w.logf("waiting for the broker configuration: %s", problem)
			sleepCtx(ctx, 30*time.Second)
			continue
		}
		var a hostAction
		pctx, cancel := context.WithTimeout(ctx, 35*time.Second)
		err := c.do(pctx, http.MethodGet, "/host/next?wait=25&mode="+w.mode, nil, &a)
		cancel()
		if err != nil {
			lost = true
			if ctx.Err() == nil && !strings.Contains(err.Error(), "EOF") {
				w.logf("broker: %v", err)
				sleepCtx(ctx, 5*time.Second)
			}
			continue
		}
		if lost {
			lost = false
			w.poke()
			w.pokeSessions()
		}
		if a.ID != "" {
			w.run(ctx, c, a)
		}
	}
}

func sleepCtx(ctx context.Context, d time.Duration) {
	select {
	case <-ctx.Done():
	case <-time.After(d):
	}
}

func (w *hostWorker) reportLoop(ctx context.Context) {
	t := time.NewTicker(reportEvery)
	defer t.Stop()
	var lastCheck time.Time
	for ctx.Err() == nil {
		w.refresh(ctx)
		if time.Since(lastCheck) > checkEvery {
			lastCheck = time.Now()
			go w.check(ctx)
		}
		w.report(ctx)
		select {
		case <-ctx.Done():
		case <-t.C:
		case <-w.kick:
		}
	}
}

func (w *hostWorker) refresh(ctx context.Context) {
	sctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	snap := w.stack.Snapshot(sctx)
	w.mu.Lock()
	w.snap = snap
	w.mu.Unlock()
}

func (w *hostWorker) check(ctx context.Context) error {
	w.mu.Lock()
	if w.checking {
		w.mu.Unlock()
		return fmt.Errorf("a check is already running")
	}
	w.checking = true
	snap := w.snap
	w.mu.Unlock()
	w.poke()
	cctx, cancel := context.WithTimeout(ctx, 90*time.Second)
	defer cancel()
	rep := w.stack.CheckUpdates(cctx, snap, w.envValue("CLAUDE_CODE_VERSION"), firstNonEmpty(w.envValue("DOCKER_REGISTRY"), "docker.io"))
	w.mu.Lock()
	w.updates, w.checking = &rep, false
	w.mu.Unlock()
	w.poke()
	return nil
}

func (w *hostWorker) poke() {
	select {
	case w.kick <- struct{}{}:
	default:
	}
}

func (w *hostWorker) buildReport() hostReport {
	w.mu.Lock()
	defer w.mu.Unlock()
	host, _ := os.Hostname()
	r := hostReport{Host: host, Mode: w.mode, Project: w.snap.Project, Checking: w.checking, Services: []hostService{}, Ops: workerOps}
	if w.snap.Err != nil {
		r.Error = w.snap.Err.Error()
	}
	if u := w.updates; u != nil {
		at := u.CheckedAt
		r.CheckedAt = &at
		r.Claude = hostClaude{Installed: u.InstalledClaude, Latest: u.LatestClaude, Configured: firstNonEmpty(u.ConfiguredClaudeVer, "latest")}
	}
	for _, st := range w.snap.Services {
		var info UpdateInfo
		if w.updates != nil {
			info = w.updates.PerImage[st.Image]
		}
		r.Services = append(r.Services, hostService{
			Name: st.Name, Image: st.Image, Agent: st.Agent, Buildable: st.Buildable, Orphan: st.Orphan,
			Running: st.Running(), Status: st.Status, State: stateBadge(st), ImageState: imageBadge(st, info, w.checking),
			Config: configBadge(st), Notes: info.Notes, CheckError: info.Err, ImageCreated: st.ImageCreated,
		})
	}
	sort.SliceStable(r.Services, func(i, j int) bool { return r.Services[i].Agent && !r.Services[j].Agent })
	c, hash, err := loadMCPConfig(w.root)
	r.MCP = hostMCP{Path: mcpConfigRel, Hash: hash, Servers: c.Servers}
	if r.MCP.Servers == nil {
		r.MCP.Servers = []MCPServer{}
	}
	if err != nil {
		r.MCP.Error = err.Error()
	}
	env := w.env()
	er := envReport(w.root, env)
	r.Env = &er
	if env != nil {
		get := func(k string) string { v, _ := env.Get(k); return v }
		addr, loop := webAddressOf(get)
		r.Web = &hostWebAddress{Address: addr, Loopback: loop, Allow: get("BROKER_ALLOW")}
	}
	return r
}

func (w *hostWorker) report(ctx context.Context) {
	c, _ := newBrokerClient(w.env())
	if c == nil {
		return
	}
	rctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	if err := c.do(rctx, http.MethodPost, "/host/report", w.buildReport(), nil); err != nil {
		w.logf("report: %v", err)
	}
}

const sessionsEvery = 30 * time.Second

// sessionsLoop reports every agent's sessions (the Sessions tab's list) for the
// web UI's Sessions page.
func (w *hostWorker) sessionsLoop(ctx context.Context) {
	t := time.NewTicker(sessionsEvery)
	defer t.Stop()
	for ctx.Err() == nil {
		w.reportSessions(ctx)
		select {
		case <-ctx.Done():
		case <-t.C:
		case <-w.sessKick:
		}
	}
}

func (w *hostWorker) pokeSessions() {
	select {
	case w.sessKick <- struct{}{}:
	default:
	}
}

func (w *hostWorker) reportSessions(ctx context.Context) {
	c, _ := newBrokerClient(w.env())
	if c == nil {
		return
	}
	w.mu.Lock()
	snap := w.snap
	w.mu.Unlock()
	if len(snap.Services) == 0 {
		w.refresh(ctx)
		w.mu.Lock()
		snap = w.snap
		w.mu.Unlock()
	}
	list, errs := w.stack.Sessions(ctx, snap)
	out := make([]webSession, 0, len(list))
	for _, s := range list {
		out = append(out, webSession{Agent: s.Agent, Session: s})
	}
	w.mu.Lock()
	w.sessions = out
	w.mu.Unlock()
	rctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	if err := c.do(rctx, http.MethodPost, "/host/sessions", map[string]any{"sessions": out, "errors": errs}, nil); err != nil {
		w.logf("sessions: %v", err)
	}
}

// sessionOp resumes or deletes a session: the TUI's operations, without a terminal.
func (w *hostWorker) sessionOp(ctx context.Context, a hostAction) (string, error) {
	if !sessionIDRe.MatchString(a.Session) {
		return "", fmt.Errorf("%q is not a session ID", a.Session)
	}
	w.mu.Lock()
	var s *webSession
	for i := range w.sessions {
		if w.sessions[i].Agent == a.Service && w.sessions[i].ID == a.Session {
			s = &w.sessions[i]
		}
	}
	w.mu.Unlock()
	if s == nil {
		return "", fmt.Errorf("%s has no session %s (any more)", a.Service, a.Session)
	}
	octx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	switch a.Action {
	case "session_delete":
		if s.Live != nil && s.Live.Status == "busy" {
			return "", fmt.Errorf("the session is working on a turn (pid %d); interrupt it or wait until the turn has finished", s.Live.Pid)
		}
		if err := w.stack.DeleteSession(octx, a.Service, a.Session, s.Live != nil); err != nil {
			return "", err
		}
		if s.Live != nil {
			return fmt.Sprintf("Ended and deleted “%s” on %s.", truncate(s.Label(), 60), a.Service), nil
		}
		return fmt.Sprintf("Deleted “%s” on %s.", truncate(s.Label(), 60), a.Service), nil
	case "session_resume":
		if s.Live != nil {
			where := "outside tmux"
			if s.Live.Tmux != "" {
				where = "in tmux " + s.Live.Tmux
			}
			return "", fmt.Errorf("the session is already running %s", where)
		}
		out, err := w.stack.output(octx, "docker", "compose", "exec", "-T", a.Service, "bash", "-c", resumeDetachedScript, "resume", s.Cwd, a.Session)
		if err != nil {
			return "", err
		}
		return fmt.Sprintf("Resumed “%s” on %s, tmux %s. Answer it from the inbox or the Agents page.", truncate(s.Label(), 60), a.Service, lastLine(out)), nil
	}
	return "", fmt.Errorf("unknown operation %q", a.Action)
}

// jobUpdate is what the worker posts about a running operation; lines are appended.
type jobUpdate struct {
	ID     string   `json:"id"`
	State  string   `json:"state"` // running | done | failed
	Labels []string `json:"labels,omitempty"`
	Step   int      `json:"step"`
	Lines  []string `json:"lines,omitempty"`
	Error  string   `json:"error,omitempty"`
}

func (w *hostWorker) run(ctx context.Context, c *brokerClient, a hostAction) {
	post := func(u jobUpdate) {
		u.ID = a.ID
		pctx, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		if err := c.do(pctx, http.MethodPost, "/host/job", u, nil); err != nil {
			w.logf("job %s: %v", a.ID, err)
		}
	}
	w.logf("%s %s", a.Action, a.Service)
	w.refresh(ctx)

	if a.Action == "check" {
		post(jobUpdate{State: "running", Labels: []string{"Checking images and Claude Code"}, Lines: []string{"Checking every image against its registry and the latest Claude Code release…"}})
		if err := w.check(ctx); err != nil {
			post(jobUpdate{State: "failed", Error: err.Error()})
			return
		}
		var lines []string
		w.mu.Lock()
		for img, info := range w.updates.PerImage {
			switch {
			case info.Update:
				lines = append(lines, img+": update available ("+strings.Join(info.Notes, "; ")+")")
			case info.Err != "":
				lines = append(lines, img+": not checked ("+info.Err+")")
			default:
				lines = append(lines, img+": up to date")
			}
		}
		w.mu.Unlock()
		sort.Strings(lines)
		post(jobUpdate{State: "done", Lines: lines})
		return
	}

	if a.Action == "mcp_save" {
		var req struct {
			Servers []MCPServer `json:"servers"`
			Hash    string      `json:"hash"`
		}
		post(jobUpdate{State: "running"})
		if err := json.Unmarshal(a.Data, &req); err != nil || req.Servers == nil {
			post(jobUpdate{State: "failed", Error: "the operation carried no MCP list"})
			return
		}
		if _, err := saveMCPConfig(w.root, MCPConfig{Servers: req.Servers}, req.Hash); err != nil {
			post(jobUpdate{State: "failed", Error: err.Error()})
			return
		}
		post(jobUpdate{State: "done", Lines: []string{fmt.Sprintf("Saved %d MCP servers to %s; the agents apply the list within seconds.", len(req.Servers), mcpConfigRel)}})
		w.poke()
		return
	}

	if a.Action == "oidc_save" {
		post(jobUpdate{State: "running"})
		msg, err := w.saveOIDC(a.Data)
		if err != nil {
			post(jobUpdate{State: "failed", Error: err.Error()})
			return
		}
		// Report first: recreating the broker ends this job's connection.
		post(jobUpdate{State: "done", Lines: []string{msg, "Recreating the session-broker so the settings apply; the page reconnects in a few seconds."}})
		rctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
		defer cancel()
		c := exec.CommandContext(rctx, "docker", "compose", "up", "-d", "--no-deps", "session-broker")
		c.Dir = w.root
		if out, err := c.CombinedOutput(); err != nil {
			w.logf("oidc_save: recreating the session-broker failed: %v: %s", err, strings.TrimSpace(string(out)))
		}
		return
	}

	if a.Action == "env_save" {
		post(jobUpdate{State: "running"})
		msg, err := saveEnvChange(w.root, w.env(), a.Data)
		if err != nil {
			post(jobUpdate{State: "failed", Error: err.Error()})
			return
		}
		post(jobUpdate{State: "done", Lines: []string{msg, "Apply the configuration (Containers page) so the containers pick it up."}})
		w.poke()
		return
	}

	if strings.HasPrefix(a.Action, "session_") {
		post(jobUpdate{State: "running"})
		msg, err := w.sessionOp(ctx, a)
		if err != nil {
			post(jobUpdate{State: "failed", Error: err.Error()})
		} else {
			post(jobUpdate{State: "done", Lines: []string{msg}})
		}
		w.pokeSessions()
		return
	}

	steps, err := w.steps(a)
	if err != nil {
		post(jobUpdate{State: "failed", Error: err.Error()})
		return
	}
	j, _ := startJob(w.root, a.Action, steps)
	post(jobUpdate{State: "running", Labels: j.Labels})
	var buf []string
	step := 0
	flush := time.NewTicker(500 * time.Millisecond)
	defer flush.Stop()
	for {
		select {
		case msg, ok := <-j.ch:
			if !ok {
				return
			}
			switch m := msg.(type) {
			case jobStepMsg:
				step = int(m)
				post(jobUpdate{State: "running", Step: step, Lines: buf})
				buf = nil
			case jobLineMsg:
				buf = append(buf, string(m))
				if len(buf) >= 200 {
					post(jobUpdate{State: "running", Step: step, Lines: buf})
					buf = nil
				}
			case jobDoneMsg:
				u := jobUpdate{State: "done", Step: step, Lines: buf}
				if m.err != nil {
					u.State, u.Error = "failed", m.err.Error()
				}
				post(u)
				w.refresh(ctx)
				if a.Action == "update" || a.Action == "update_all" {
					go w.check(ctx) // images changed: the old verdicts no longer hold
				}
				w.poke()
				return
			}
		case <-flush.C:
			if len(buf) > 0 {
				post(jobUpdate{State: "running", Step: step, Lines: buf})
				buf = nil
			}
		}
	}
}

// steps maps an operation from the web to the same steps the Containers tab runs.
func (w *hostWorker) steps(a hostAction) ([]Step, error) {
	w.mu.Lock()
	snap := w.snap
	w.mu.Unlock()
	var st *ServiceStatus
	for i := range snap.Services {
		if snap.Services[i].Name == a.Service {
			st = &snap.Services[i]
		}
	}
	needService := func() error {
		if st == nil {
			return fmt.Errorf("the stack has no service %q", a.Service)
		}
		return nil
	}
	switch a.Action {
	case "update":
		if err := needService(); err != nil {
			return nil, err
		}
		if st.Orphan {
			return nil, fmt.Errorf("%s is not part of the selected profile; apply the configuration to remove it", st.Name)
		}
		return updateServiceSteps(snap, *st, claudeEnv(w.envValue("CLAUDE_CODE_VERSION"))), nil
	case "restart":
		if err := needService(); err != nil {
			return nil, err
		}
		return restartSteps(st.Name), nil
	case "logs":
		if err := needService(); err != nil {
			return nil, err
		}
		return logsSteps(st.Name), nil
	case "update_all":
		return updateAllSteps(claudeEnv(w.envValue("CLAUDE_CODE_VERSION"))), nil
	case "apply":
		return applySteps(claudeEnv(w.envValue("CLAUDE_CODE_VERSION"))), nil
	}
	return nil, fmt.Errorf("unknown operation %q", a.Action)
}

// saveOIDC writes the web UI's OIDC settings (operation oidc_save) into .env:
// BROKER_OIDC_* keys only (setOIDCEnv), everything else in .env stays.
func (w *hostWorker) saveOIDC(data json.RawMessage) (string, error) {
	var req struct {
		Set map[string]string `json:"set"`
	}
	if err := json.Unmarshal(data, &req); err != nil || len(req.Set) == 0 {
		return "", errors.New("the operation carried no settings")
	}
	env := w.env()
	if env == nil {
		return "", errors.New("there is no .env; run the setup guide first")
	}
	if err := setOIDCEnv(env, req.Set); err != nil {
		return "", err
	}
	if err := env.Save(); err != nil {
		return "", fmt.Errorf("saving .env: %w", err)
	}
	if req.Set["BROKER_OIDC_ISSUER"] == "" {
		return "OIDC sign-in switched off in .env.", nil
	}
	return "Saved the OIDC sign-in settings to .env.", nil
}
