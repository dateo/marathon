// session-broker collects what Claude Code sessions in the agent containers are
// waiting for (permission prompts, AskUserQuestion, idle sessions with their
// "Still open:" points), describes each as an A2UI surface and turns the
// user's actions back into hook decisions or prompts for the session.
//
// Two listeners:
//   - hook listener (BROKER_HOOK_ADDR, default :8790), only on the internal
//     Docker network: Claude Code hooks and the agent-side relay talk to it,
//     each agent with its own token, derived from BROKER_HOOK_SECRET (hookauth.go).
//   - UI listener (BROKER_UI_ADDR, default :8791), published on the interface
//     chosen in stackctl: inbox and A2UI action API, authenticated with
//     BROKER_UI_TOKEN.
package main

import (
	"crypto/subtle"
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

type Config struct {
	HookAddr, UIAddr string
	// HookSecret derives each agent's token for the hook listener (hookauth.go).
	HookSecret string
	// GatewayKey is MCP_GATEWAY_KEY, the broker's key for the MCP bridges
	// (chrome-devtools, qemu-mcp); it is no credential on the hook listener.
	GatewayKey string
	UIToken    string
	// LocalShared: LOCAL_AGENT_ACCESS=shared, the local-model agents work like
	// the Claude agents (browsers included).
	LocalShared bool
	// SpawnToken is phei's for /hook/spawn (PHEI_SPAWN_TOKEN); agents don't hold it.
	SpawnToken string
	// DockerGateToken is docker-gate's for /hook/docker (DOCKER_GATE_TOKEN); agents don't hold it.
	DockerGateToken string
	QuestionWait    time.Duration
}

func env(k, def string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return def
}

func main() {
	health := flag.Bool("health", false, "check the UI listener and exit (for the container healthcheck)")
	flag.Parse()
	cfg := Config{
		HookAddr:        env("BROKER_HOOK_ADDR", ":8790"),
		UIAddr:          env("BROKER_UI_ADDR", ":8791"),
		HookSecret:      os.Getenv("BROKER_HOOK_SECRET"),
		GatewayKey:      os.Getenv("MCP_GATEWAY_KEY"),
		LocalShared:     os.Getenv("LOCAL_AGENT_ACCESS") == "shared",
		SpawnToken:      os.Getenv("PHEI_SPAWN_TOKEN"),
		DockerGateToken: os.Getenv("DOCKER_GATE_TOKEN"),
		UIToken:         os.Getenv("BROKER_UI_TOKEN"),
	}
	wait, _ := strconv.Atoi(env("BROKER_QUESTION_WAIT", "300"))
	cfg.QuestionWait = time.Duration(wait) * time.Second
	if *health {
		resp, err := http.Get("http://127.0.0.1" + cfg.UIAddr[strings.LastIndex(cfg.UIAddr, ":"):] + "/healthz")
		if err != nil || resp.StatusCode != http.StatusOK {
			os.Exit(1)
		}
		os.Exit(0)
	}
	if cfg.HookSecret == "" {
		log.Print("WARNING: BROKER_HOOK_SECRET is empty; the hook endpoint refuses every agent (run scripts/agents-config.py)")
	}
	if cfg.UIToken == "" {
		log.Print("WARNING: BROKER_UI_TOKEN is empty; the inbox API is disabled")
	}
	b := &Broker{cfg: cfg, store: NewStore()}
	tiers, tierErrs := spawnTiersFromEnv(nil)
	for _, err := range tierErrs {
		log.Printf("spawn tiers: %v", err)
	}
	b.spawnTiers = tiers
	windowMax, err := spawnWindowFromEnv(nil)
	if err != nil {
		log.Printf("spawn hold: %v", err)
	}
	b.spawnWindowMax = windowMax
	b.host.hub = &b.events
	b.oidc = newOIDCAuth(oidcConfigFromEnv())
	if b.oidc != nil {
		mode := "besides the token"
		if b.oidc.cfg.Only {
			mode = "only (token sign-in in the browser is off)"
		}
		log.Printf("web inbox: OIDC sign-in through %s, %s", b.oidc.cfg.Issuer, mode)
	}
	allow, err := parseAllow(os.Getenv("BROKER_ALLOW"))
	if err != nil {
		log.Fatalf("BROKER_ALLOW: %v", err)
	}
	b.access = accessList{nets: allow, local: defaultGateways()}
	if bind := net.ParseIP(os.Getenv("BROKER_BIND")); bind != nil && !bind.IsUnspecified() {
		b.access.local = append(b.access.local, bind)
	}
	if len(allow) > 0 {
		log.Printf("web inbox: this machine and %s only", os.Getenv("BROKER_ALLOW"))
	}
	stateDir := os.Getenv("BROKER_STATE_DIR")
	if stateDir == "" {
		log.Print("BROKER_STATE_DIR is empty: registered push devices and browsers are kept in memory only")
	}
	b.push = newPusher(apnsConfigFromEnv(), stateDir)
	b.push.web = newWebPusher(webPushConfigFromEnv(), stateDir)
	b.push.web.allowed = b.webPushAllowed
	b.looks = newAgentLooks(stateDir)
	b.briefs = newBriefStore(stateDir)
	b.flows = newTeamFlows(stateDir)
	b.ledger = newTeamLedger(stateDir)
	b.suggestions = newSuggestionStore(stateDir)
	b.checks = newCheckStore()
	b.arts = newArtifactStore(stateDir)
	b.browsers = newBrowserLive()
	b.browsers.key = cfg.GatewayKey
	b.store.onAdd = func(it Item) { b.push.itemAdded(it); b.turnAdded(it) }
	b.push.open = func(id string) bool { return b.store.Get(id) != nil }
	b.store.isLocal = b.llm.IsLocal
	go b.push.run()
	go b.push.runWithdraw(pushWithdrawEvery)
	llmState := "" // the local model choice; with no state dir it lasts until a restart
	if stateDir != "" {
		llmState = stateDir + "/llm.json"
	}
	b.llm = newLLMGateway(os.Getenv("VLLM_URL"), os.Getenv("VLLM_API_KEY"), llmState, os.Environ())
	go b.store.Janitor()
	b.phei = newPheiSource(os.Getenv("PHEI_URL"), os.Getenv("PHEI_TOKEN"))
	go b.runPhei()
	go b.runSpawnEnder()
	go b.runTeamObserver()
	go b.runChecks()
	go b.runTuner()
	go b.runWeeklySummary(stateDir)
	go b.dialogDefaults()
	if b.ports, err = parsePortMap(os.Getenv("AGENT_PORT_MAP"), addrPort(cfg.UIAddr), addrPort(cfg.HookAddr)); err != nil {
		log.Printf("AGENT_PORT_MAP: %v; no agent ports are forwarded", err)
		b.ports = nil
	}
	b.startPortProxies()
	go func() { log.Fatal(listen(cfg.HookAddr, b.hookMux())) }()
	log.Fatal(listen(cfg.UIAddr, b.uiMux()))
}

// addrPort is the port of ":8791" or "host:8791", 0 when there is none.
func addrPort(addr string) int {
	_, p, _ := net.SplitHostPort(addr)
	n, _ := strconv.Atoi(p)
	return n
}

func listen(addr string, h http.Handler) error {
	log.Printf("listening on %s", addr)
	srv := &http.Server{Addr: addr, Handler: h, ReadHeaderTimeout: 10 * time.Second}
	return srv.ListenAndServe()
}

type Broker struct {
	// turnAfter: the wait before asking phei about a finished turn
	// (turnask.go); 0 is turnAskAfter. turnLinked: the turn questions this
	// broker asked or linked, the only ones it withdraws; turnWarned: those
	// whose failure was logged.
	turnAfter   time.Duration
	turnMu      sync.Mutex
	turnLinked  map[string]bool
	turnWarned  map[string]bool
	cfg         Config
	store       *Store
	activity    activityStore
	owners      sessionOwners // which agent each Claude session belongs to (sessionowner.go)
	mcpOwners   sessionOwners // which agent each session of the stack's MCP server belongs to
	events      eventHub      // live updates for the web UI (events.go)
	usage       usageStore
	host        hostStore
	asks        askStore
	access      accessList
	term        termStore
	files       fileStore
	restore     restoreState // finished turns put back after restarts (restore.go)
	phei        *pheiSource  // phei's questions in the inbox (phei.go)
	pheiMu      sync.Mutex
	pheiSame    map[string]bool  // phei questions that repeat a broker item (phei.go)
	mcp         mcpStore         // MCP status reports of the agents (mcpadmin.go)
	oidc        *oidcAuth        // OIDC sign-in for the web UI, nil when off (oidc.go)
	push        *pusher          // APNs notifications for new items (push.go)
	llm         *llmGateway      // the local agents' model gateway (llm.go); nil: off
	turns       turnReports      // report_turn of each session's current turn (turnreport.go)
	looks       *agentLooks      // the agents' names and icons in the web UI (agentlook.go)
	briefs      *briefStore      // repository briefs for the sessions after (briefs.go)
	flows       *teamFlows       // how each team's sessions work: pstack, goal (teamflow.go)
	ledger      *teamLedger      // teams' finished work and leaders, for the scorecard (teamscore.go)
	suggestions *suggestionStore // the team tuner's suggestions (tuner.go, suggestions.go)
	checks      *checkStore      // done tasks' checks run again by the host worker (checks.go)
	browsers    *browserLive     // the agents' browser MCP sessions, for the live view (live.go)
	arts        *artifactStore   // the agents' claude.ai artifacts, copied locally (artifacts.go)

	ports          []portForward            // the agents' forwarded ports (ports.go); nil: off
	portTarget     func(portForward) string // test hook: where a forward goes; nil: the agent in Compose DNS
	spare          spareSlots               // which agent port each spare host port serves (portlink.go)
	spawnEnd       spawnEnder               // finished spawned sessions asked to end (spawnend.go)
	taskInfo       taskInfoCache            // phei's team tasks for the usage page (taskcost.go)
	budgets        budgetWatch              // token budgets of team tasks (budget.go)
	spawnWindowMax float64                  // spawns wait at this share of the 5-hour window (spawnhold.go); 0: never
	spawnTiers     map[string]StartOptions  // model and effort per spawn tier (spawntier.go); nil: the defaults
}

func bearer(r *http.Request, token string) bool {
	if token == "" {
		return false
	}
	got := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
	return subtle.ConstantTimeCompare([]byte(got), []byte(token)) == 1
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func fail(w http.ResponseWriter, code int, msg string) {
	writeJSON(w, code, map[string]string{"error": msg})
}

// ---- hook listener -------------------------------------------------------------

func (b *Broker) hookMux() http.Handler {
	mux := http.NewServeMux()
	auth := b.hookAuth
	mux.HandleFunc("POST /hook", auth(b.handleHook))
	mux.HandleFunc("GET /relay/next", auth(b.handleRelayNext))
	mux.HandleFunc("POST /relay/done", auth(b.handleRelayDone))
	mux.HandleFunc("POST /relay/activity", auth(b.handleRelayActivity))
	mux.HandleFunc("POST /relay/usage", auth(b.handleRelayUsage))
	mux.HandleFunc("POST /relay/mcp", auth(b.handleRelayMCP))
	mux.HandleFunc("POST /relay/artifacts", auth(b.handleRelayArtifacts))
	// The artifact library: not for fenced-in local agents (turn-mcp.py offers it them neither).
	mux.HandleFunc("GET /relay/artifacts", auth(b.notFenced(b.handleAgentArtifacts)))
	mux.HandleFunc("GET /relay/artifacts/{slug}", auth(b.notFenced(b.handleAgentArtifact)))
	mux.HandleFunc("GET /relay/briefs", auth(b.notFenced(b.handleRelayBriefs)))
	mux.HandleFunc("POST /relay/briefs", auth(b.notFenced(b.handleRelayBriefSave)))
	// phei starting a team leader's spawned session: its own token, not the hook token.
	mux.HandleFunc("POST /hook/spawn", b.handleSpawn)
	// docker-gate asking before Docker pulls and starts: its own token as well (docker.go).
	mux.HandleFunc("POST /hook/docker", b.handleDockerHook)
	// The local agents' model gateway: their own tokens, not the hook token (llm.go).
	mux.HandleFunc("POST /llm/v1/messages", b.handleLLM)
	mux.HandleFunc("POST /llm/v1/messages/count_tokens", b.handleLLM)
	mux.HandleFunc("/llm/", func(w http.ResponseWriter, _ *http.Request) { fail(w, http.StatusNotFound, "not a gateway path") })
	// The stack's MCP server for the agents (ask_user, notify_*), see mcp.go.
	mcpH := b.mcpHandler()
	mux.Handle("/mcp", auth(b.ownMCPSession(mcpH)))
	// The browser MCP servers, through the broker for the live view (live.go).
	mux.HandleFunc("/browser/{name}/mcp", auth(b.notFenced(b.handleBrowserMCP)))
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusOK) })
	return mux
}

var agentRe = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]{0,62}$`)
var paneRe = regexp.MustCompile(`^%\d+$`)
var procRe = regexp.MustCompile(`^\d+:\d+$`)

func str(m map[string]any, k string) string {
	if v, ok := m[k].(string); ok {
		return v
	}
	return ""
}

func (b *Broker) handleHook(w http.ResponseWriter, r *http.Request) {
	var p map[string]any
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8<<20)).Decode(&p); err != nil {
		fail(w, http.StatusBadRequest, "bad payload")
		return
	}
	agent := hookAgent(r)
	pane := r.Header.Get("X-Tmux-Pane")
	if !paneRe.MatchString(pane) {
		pane = ""
	}
	proc := r.Header.Get("X-Claude-Proc")
	if !procRe.MatchString(proc) {
		proc = ""
	}
	base := Item{ID: newID(), Agent: agent, SessionID: str(p, "session_id"), Cwd: str(p, "cwd"),
		Pane: pane, Proc: proc, Created: time.Now(), Status: "pending"}
	if !b.owners.claim(base.SessionID, agent) {
		log.Printf("%s: hook names session %s of another agent; refused", agent, base.SessionID)
		fail(w, http.StatusForbidden, "session of another agent")
		return
	}

	switch ev := str(p, "hook_event_name"); ev {
	case "PermissionRequest":
		if str(p, "tool_name") == "AskUserQuestion" {
			// Claude asks permission for a question it could not get answered
			// earlier (PreToolUse waited and handed it to the terminal): show the
			// question again, not its tool input, and answer with updatedInput.
			it := base
			it.Kind, it.Tool, it.Hook = "question", "AskUserQuestion", "PermissionRequest"
			it.Input, _ = p["tool_input"].(map[string]any)
			raw, _ := json.Marshal(it.Input["questions"])
			_ = json.Unmarshal(raw, &it.Questions)
			if len(it.Questions) == 0 {
				writeJSON(w, http.StatusOK, map[string]any{})
				return
			}
			it.Summary = it.Questions[0].Question
			b.store.RemoveSession(agent, it.SessionID, "question") // never the same question twice
			log.Printf("%s: question (%d) via permission request", agent, len(it.Questions))
			b.block(w, r, &entry{Item: it, reply: make(chan any, 1)}, 0)
			return
		}
		it := base
		it.Kind = "permission"
		it.Tool = str(p, "tool_name")
		it.Input, _ = p["tool_input"].(map[string]any)
		it.Summary, it.Detail, it.DetailFormat = describeTool(it.Tool, it.Input)
		if raw, ok := p["permission_suggestions"].([]any); ok {
			for _, s := range raw {
				if m, ok := s.(map[string]any); ok && str(m, "type") != "setMode" {
					j, _ := json.Marshal(m)
					it.Suggestions = append(it.Suggestions, j)
				}
			}
		}
		log.Printf("%s: permission request for %s", agent, it.Tool)
		b.block(w, r, &entry{Item: it, reply: make(chan any, 1)}, 0)

	case "PreToolUse":
		if str(p, "tool_name") != "AskUserQuestion" {
			writeJSON(w, http.StatusOK, map[string]any{})
			return
		}
		it := base
		it.Kind, it.Tool = "question", "AskUserQuestion"
		it.Input, _ = p["tool_input"].(map[string]any)
		raw, _ := json.Marshal(it.Input["questions"])
		_ = json.Unmarshal(raw, &it.Questions)
		if len(it.Questions) == 0 {
			writeJSON(w, http.StatusOK, map[string]any{})
			return
		}
		it.Summary = it.Questions[0].Question
		if b.cfg.QuestionWait > 0 {
			d := time.Now().Add(b.cfg.QuestionWait)
			it.Deadline = &d
		}
		log.Printf("%s: question (%d)", agent, len(it.Questions))
		b.block(w, r, &entry{Item: it, reply: make(chan any, 1)}, b.cfg.QuestionWait)

	case "PostToolUse":
		// The tool ran, so a permission prompt for exactly this call was answered
		// (possibly in the terminal, which leaves the hook waiting otherwise).
		tool := str(p, "tool_name")
		input, _ := p["tool_input"].(map[string]any)
		want, _ := json.Marshal(input)
		b.store.Release(agent, base.SessionID, func(it *Item) bool {
			got, _ := json.Marshal(it.Input)
			return it.Kind == "permission" && it.Tool == tool && string(got) == string(want)
		})
		// A tool ran, so the session works again (for example after its background
		// shells finished): an earlier "waiting for your prompt" is out of date.
		b.store.RemoveSession(agent, base.SessionID, "idle")
		b.store.SettleInterrupted(agent, base.SessionID)
		if tool == reportTurnTool {
			if rep, ok := parseTurnReport(input); ok {
				b.turns.set(agent, base.SessionID, rep)
			} else {
				log.Printf("%s: report_turn with arguments the inbox cannot show; the reply is parsed instead", agent)
			}
		}
		writeJSON(w, http.StatusOK, map[string]any{})

	case "Stop", "StopFailure":
		// The turn is over, also when an API error ended it (StopFailure):
		// nothing can still be waiting for a decision.
		b.store.Release(agent, base.SessionID, nil)
		// One idle item per session: the newest answer replaces the old one.
		b.store.RemoveSession(agent, base.SessionID, "idle")
		b.store.SettleInterrupted(agent, base.SessionID)
		bg, _ := strconv.Atoi(r.Header.Get("X-Background-Shells"))
		rep := b.turns.take(agent, base.SessionID)
		if task := r.Header.Get("X-Phei-Task"); task != "" {
			// Spawned by a team leader for a task: its turns and open points are
			// the leader's business, not the user's inbox.
			log.Printf("%s: turn of spawned session %s (task %s) ended; not in the inbox", agent, base.SessionID, task)
			writeJSON(w, http.StatusOK, map[string]any{})
			return
		}
		it := idleItem(base, str(p, "last_assistant_message"), bg, rep)
		if ev == "StopFailure" {
			it.Failure = stopFailure(str(p, "error"), str(p, "error_details"))
			it.Summary = it.Failure
		}
		b.store.Add(&entry{Item: it})
		writeJSON(w, http.StatusOK, map[string]any{})

	case "UserPromptSubmit":
		b.turns.drop(agent, base.SessionID) // a report from before belongs to the previous turn
		b.store.Release(agent, base.SessionID, nil)
		b.store.RemoveSession(agent, base.SessionID, "idle")
		b.store.SettleInterrupted(agent, base.SessionID)
		writeJSON(w, http.StatusOK, map[string]any{})

	case "SessionEnd":
		b.turns.drop(agent, base.SessionID)
		b.store.Release(agent, base.SessionID, nil)
		b.store.RemoveSession(agent, base.SessionID)
		writeJSON(w, http.StatusOK, map[string]any{})

	default:
		writeJSON(w, http.StatusOK, map[string]any{})
	}
}

// block keeps the hook request open until the user decides, the session stops
// waiting (answered in the terminal: Claude closes the connection) or maxWait
// passes. An empty response means "no decision": Claude asks in the terminal.
func (b *Broker) block(w http.ResponseWriter, r *http.Request, e *entry, maxWait time.Duration) {
	b.store.Add(e)
	defer b.store.Remove(e.ID)
	var timeout <-chan time.Time
	if maxWait > 0 {
		t := time.NewTimer(maxWait)
		defer t.Stop()
		timeout = t.C
	}
	select {
	case rep := <-e.reply:
		writeJSON(w, http.StatusOK, rep)
	case <-r.Context().Done():
		log.Printf("%s: %s answered elsewhere", e.Agent, e.Kind)
	case <-timeout:
		writeJSON(w, http.StatusOK, map[string]any{})
	}
}

func firstLine(s string) string {
	for _, l := range strings.Split(s, "\n") {
		if l = strings.TrimSpace(strings.Trim(l, "#*_ ")); l != "" {
			return l
		}
	}
	return "finished"
}

func clip(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "\n…"
}

// describeTool says what a tool call wants to do: a summary line and the
// detail, as code (commands, diffs, file contents) or as text (Markdown: a plan,
// a prompt, the arguments of other tools). Never raw JSON.
func describeTool(tool string, in map[string]any) (summary, detail, format string) {
	switch tool {
	case "Bash":
		summary = str(in, "description")
		if summary == "" {
			summary = "Run a shell command"
		}
		return summary, clip(str(in, "command"), 4000), "code"
	case "Edit", "MultiEdit":
		var b strings.Builder
		edits := []map[string]any{in}
		if raw, ok := in["edits"].([]any); ok {
			edits = nil
			for _, e := range raw {
				if m, ok := e.(map[string]any); ok {
					edits = append(edits, m)
				}
			}
		}
		for _, e := range edits {
			for _, l := range strings.Split(str(e, "old_string"), "\n") {
				b.WriteString("- " + l + "\n")
			}
			for _, l := range strings.Split(str(e, "new_string"), "\n") {
				b.WriteString("+ " + l + "\n")
			}
		}
		return "Edit " + str(in, "file_path"), clip(b.String(), 4000), "code"
	case "Write":
		return "Write " + str(in, "file_path"), clip(str(in, "content"), 3000), "code"
	case "NotebookEdit":
		return "Edit notebook " + str(in, "notebook_path"), clip(str(in, "new_source"), 3000), "code"
	case "Read":
		return "Read " + str(in, "file_path"), "", ""
	case "Glob", "Grep":
		what := "Search the code for " + str(in, "pattern")
		if tool == "Glob" {
			what = "List files matching " + str(in, "pattern")
		}
		if p := str(in, "path"); p != "" {
			what += " in " + p
		}
		return what, "", ""
	case "WebFetch":
		return "Fetch " + str(in, "url"), str(in, "prompt"), "text"
	case "WebSearch":
		return "Search the web for " + str(in, "query"), "", ""
	case "ExitPlanMode":
		return "Start working on this plan", clip(str(in, "plan"), 8000), "text"
	case "Task", "Agent":
		what := "Start an agent"
		if d := str(in, "description"); d != "" {
			what += ": " + d
		}
		if t := str(in, "subagent_type"); t != "" {
			what += " (" + t + ")"
		}
		return what, clip(str(in, "prompt"), 4000), "text"
	case "Skill":
		return "Use the skill " + firstNonEmptyStr(str(in, "skill"), str(in, "command")), str(in, "args"), "text"
	case "SlashCommand":
		return "Run " + str(in, "command"), "", ""
	case "KillShell", "KillBash":
		return "Stop a background shell", "", ""
	}
	return toolTitle(tool), argsText(in), "text"
}

// toolTitle names an MCP or unknown tool in words: mcp__gitlab__get_merge_request
// becomes "Use get merge request (gitlab)".
func toolTitle(tool string) string {
	if parts := strings.Split(tool, "__"); len(parts) >= 3 && parts[0] == "mcp" {
		return "Use " + strings.ReplaceAll(parts[len(parts)-1], "_", " ") + " (" + parts[1] + ")"
	}
	return "Use " + tool
}

// argsText lists a tool's arguments as Markdown: one line per argument, long
// text clipped, nested values as compact inline code.
func argsText(in map[string]any) string {
	keys := make([]string, 0, len(in))
	for k := range in {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var b strings.Builder
	for _, k := range keys {
		var v string
		switch x := in[k].(type) {
		case string:
			v = clip(strings.Join(strings.Fields(x), " "), 400)
		case nil:
			continue
		case bool, float64:
			v = fmt.Sprint(x)
		default:
			j, _ := json.Marshal(x)
			v = "`" + clip(string(j), 300) + "`"
		}
		b.WriteString("- **" + strings.ReplaceAll(k, "_", " ") + ":** " + v + "\n")
	}
	return clip(b.String(), 4000)
}

func firstNonEmptyStr(vals ...string) string {
	for _, v := range vals {
		if v != "" {
			return v
		}
	}
	return ""
}

// ---- relay (agent side pastes replies into tmux) ----------------------------------

func (b *Broker) handleRelayNext(w http.ResponseWriter, r *http.Request) {
	agent := hookAgent(r)
	if q := r.URL.Query(); q.Has("alive") {
		alive := map[string]bool{}
		for _, p := range strings.Split(q.Get("alive"), ",") {
			if procRe.MatchString(p) {
				alive[p] = true
			}
		}
		b.store.PruneIdle(agent, alive)
	}
	d := b.store.Next(agent, 25*time.Second, r.Context().Done())
	if d == nil {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	writeJSON(w, http.StatusOK, d)
}

// maxRelayDone bounds a relay's answer (a transcript's entries are the largest).
const maxRelayDone = 64 << 20

func (b *Broker) handleRelayDone(w http.ResponseWriter, r *http.Request) {
	var req struct {
		ID string `json:"id"`
		DeliveryResult
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxRelayDone)).Decode(&req); err != nil {
		fail(w, http.StatusBadRequest, "bad request")
		return
	}
	b.store.Done(hookAgent(r), req.ID, req.DeliveryResult)
	w.WriteHeader(http.StatusNoContent)
}

// ---- UI listener ------------------------------------------------------------------

// teamChangeRoutes change phei's teams through the broker: admins only.
var teamChangeRoutes = []string{"POST /api/phei/teams", "PATCH /api/phei/teams/{team}", "DELETE /api/phei/teams/{team}",
	"POST /api/phei/teams/{team}/members", "DELETE /api/phei/teams/{team}/members/{session}", "POST /api/phei/teams/{team}/leader",
	"POST /api/phei/teams/{team}/tasks", "POST /api/phei/teams/tasks/{id}/start", "POST /api/phei/teams/playbooks", "PUT /api/phei/teams/playbooks/{playbook}", "DELETE /api/phei/teams/playbooks/{playbook}"}

func (b *Broker) uiMux() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/inbox", b.authUI(b.handleInbox))
	mux.HandleFunc("POST /api/action", b.authUI(b.handleAction))
	mux.HandleFunc("GET /api/phei/channels", b.authUI(b.handlePheiChannels))
	mux.HandleFunc("GET /api/phei/conversation", b.authUI(b.handleConversation))
	mux.HandleFunc("POST /api/phei/conversation", b.authUI(b.handleConversationSend))
	mux.HandleFunc("POST /api/restarted/resume", b.authUI(b.handleRestarted))
	mux.HandleFunc("POST /api/restarted/dismiss", b.authUI(b.handleRestarted))
	// Everyone signed in sees the teams; only an admin changes them.
	mux.HandleFunc("GET /api/phei/teams", b.authUI(b.handlePheiTeams))
	mux.HandleFunc("GET /api/phei/teams/playbooks", b.authUI(b.handlePheiTeams))
	mux.HandleFunc("GET /api/phei/teams/playbooks/{playbook}", b.authUI(b.handlePheiTeams))
	mux.HandleFunc("GET /api/teams/{team}/score", b.authUI(b.handleTeamScore))
	mux.HandleFunc("GET /api/teams/{team}/suggestions", b.authUI(b.handleSuggestions))
	mux.HandleFunc("POST /api/teams/suggestions/{id}/{action}", b.adminUI(b.handleSuggestionAction))
	mux.HandleFunc("PUT /api/teams/{team}/tuning", b.adminUI(b.handleTuningMode))
	for _, route := range teamChangeRoutes {
		mux.HandleFunc(route, b.adminUI(b.handlePheiTeams))
	}
	mux.HandleFunc("POST /api/teams/tasks/{id}/continue", b.adminUI(b.handleTaskContinue))
	mux.HandleFunc("GET /api/session", b.authUI(b.handleSession))
	mux.HandleFunc("GET /api/new-session", b.authUI(b.handleNewSessionSurface))
	mux.HandleFunc("GET /api/new-session/folders", b.authUI(b.handleFolderChoices))
	mux.HandleFunc("GET /api/activity", b.authUI(b.handleActivity))
	mux.HandleFunc("PUT /api/agents/look", b.adminUI(b.handleAgentLook))
	mux.HandleFunc("GET /api/teamflows", b.authUI(b.handleTeamFlows))
	mux.HandleFunc("PUT /api/teamflows/{team}", b.adminUI(b.handleTeamFlows))
	mux.HandleFunc("GET /api/live/browser", b.authUI(b.handleLiveBrowser))
	mux.HandleFunc("GET /api/live/vm/{what}", b.authUI(b.handleLiveVM))
	mux.HandleFunc("GET /api/live/docker/{what}", b.authUI(b.handleLiveDocker))
	mux.HandleFunc("GET /api/live/join", b.authUI(b.handleLiveJoin))
	mux.HandleFunc("GET /api/live/join/layouts", b.authUI(b.handleJoinLayouts))
	mux.HandleFunc("POST /api/live/join/paste", b.authUI(b.handleJoinPaste))
	mux.HandleFunc("GET /api/live/join/copy", b.authUI(b.handleJoinCopy))
	mux.HandleFunc("GET /api/transcribe", b.authUI(b.handleTranscribeInfo))
	mux.HandleFunc("POST /api/transcribe", b.authUI(b.handleTranscribe))
	mux.HandleFunc("GET /api/events", b.authUI(b.handleEvents))
	mux.HandleFunc("GET /api/chat", b.authUI(b.handleChat))
	mux.HandleFunc("GET /api/chat/image", b.authUI(b.handleChatImage))
	mux.HandleFunc("POST /api/chat/send", b.authUI(b.handleChatSend))
	mux.HandleFunc("POST /api/chat/upload", b.authUI(b.handleChatUpload))
	mux.HandleFunc("POST /api/chat/interrupt", b.authUI(b.handleChatInterrupt))
	mux.HandleFunc("POST /api/session/rename", b.authUI(b.handleSessionRename))
	mux.HandleFunc("GET /api/mcp", b.authUI(b.handleMCP))
	mux.HandleFunc("POST /api/mcp/save", b.authUI(b.handleMCPSave))
	mux.HandleFunc("POST /api/mcp/check", b.authUI(b.handleMCPCheck))
	mux.HandleFunc("POST /api/mcp/remove", b.authUI(b.handleMCPRemove))
	mux.HandleFunc("GET /api/usage", b.authUI(b.handleUsage))
	mux.HandleFunc("GET /api/usage/weekly", b.authUI(b.handleWeekly))
	mux.HandleFunc("POST /api/push/register", b.authUI(b.handlePushRegister))
	mux.HandleFunc("POST /api/push/unregister", b.authUI(b.handlePushUnregister))
	mux.HandleFunc("GET /api/push/status", b.authUI(b.handlePushStatus))
	mux.HandleFunc("POST /api/push/test", b.authUI(b.handlePushTest))
	mux.HandleFunc("GET /api/webpush", b.authUI(b.handleWebPushStatus))
	mux.HandleFunc("POST /api/webpush/subscribe", b.authUI(b.handleWebPushSubscribe))
	mux.HandleFunc("POST /api/webpush/unsubscribe", b.authUI(b.handleWebPushUnsubscribe))
	mux.HandleFunc("POST /api/webpush/test", b.authUI(b.handleWebPushTest))
	mux.HandleFunc("GET /api/webpush/subscriptions", b.adminUI(b.handleWebPushList))
	mux.HandleFunc("DELETE /api/webpush/subscriptions/{id}", b.adminUI(b.handleWebPushRemove))
	mux.HandleFunc("GET /api/llm", b.authUI(b.handleLLMOverview))
	mux.HandleFunc("GET /api/llm/models", b.authUI(b.handleLLMModels))
	mux.HandleFunc("PUT /api/llm/model", b.authUI(b.handleLLMSelect))
	mux.HandleFunc("PUT /api/llm/server", b.adminUI(b.handleLLMServerSave))
	mux.HandleFunc("DELETE /api/llm/server", b.adminUI(b.handleLLMServerRemove))
	mux.HandleFunc("GET /api/containers", b.authUI(b.handleContainers))
	mux.HandleFunc("GET /api/containers/job", b.authUI(b.handleContainerJob))
	mux.HandleFunc("POST /api/containers/action", b.authUI(b.handleContainerAction))
	// The host worker (stackctl on the host) reaches the broker on this listener,
	// the only one published to the host.
	mux.HandleFunc("POST /host/report", b.bearerOnly(b.handleHostReport))
	mux.HandleFunc("GET /host/next", b.bearerOnly(b.handleHostNext))
	mux.HandleFunc("POST /host/job", b.bearerOnly(b.handleHostJob))
	mux.HandleFunc("POST /host/sessions", b.bearerOnly(b.handleHostSessions))
	mux.HandleFunc("GET /host/term-next", b.bearerOnly(b.handleHostTermNext))
	mux.HandleFunc("GET /host/term", b.bearerOnly(b.handleHostTerm))
	mux.HandleFunc("GET /host/file-next", b.bearerOnly(b.handleHostFileNext))
	mux.HandleFunc("GET /host/check-next", b.bearerOnly(b.handleHostCheckNext))
	mux.HandleFunc("POST /host/check", b.bearerOnly(b.handleHostCheck))
	mux.HandleFunc("POST /host/file", b.bearerOnly(b.handleHostFile))
	mux.HandleFunc("GET /api/term", b.authUI(b.handleTerm))
	mux.HandleFunc("GET /api/file", b.authUI(b.handleFile))
	mux.HandleFunc("POST /api/file/open", b.authUI(b.handleFileOpen))
	// No cookie: sandboxed pages fetch their files here. The signed token is the credential.
	mux.HandleFunc("GET /files/{token}/{path...}", b.handleGrantedFile)
	mux.HandleFunc("GET /api/sessions", b.authUI(b.handleSessions))
	mux.HandleFunc("GET /api/artifacts", b.authUI(b.handleArtifacts))
	mux.HandleFunc("GET /api/artifacts/{slug}", b.authUI(b.handleArtifact))
	mux.HandleFunc("DELETE /api/artifacts/{slug}", b.adminUI(b.handleArtifactForget))
	mux.HandleFunc("POST /api/artifacts/import", b.authUI(b.handleArtifactImport))
	// No cookie, like /files/: the signed token is the credential (artifacts.go).
	mux.HandleFunc("GET /artifact-view/{token}/{path...}", b.handleArtifactView)
	mux.HandleFunc("GET /api/ports", b.authUI(b.handlePorts))
	mux.HandleFunc("GET /port-link", b.authUI(b.handlePortLink))
	mux.HandleFunc("POST /api/login", b.handleLogin)
	mux.HandleFunc("GET /api/node", b.handleNode) // before sign-in: which stack this is
	mux.HandleFunc("POST /api/logout", b.handleLogout)
	mux.HandleFunc("GET /api/oidc/login", b.handleOIDCLogin)
	mux.HandleFunc("GET /api/oidc/callback", b.handleOIDCCallback)
	mux.HandleFunc("POST /api/oidc/app-session", b.handleOIDCAppSession) // the iOS app's code exchange
	mux.HandleFunc("GET /api/oidc/settings", b.adminUI(b.handleOIDCSettings))
	mux.HandleFunc("POST /api/oidc/discover", b.adminUI(b.handleOIDCDiscover))
	mux.HandleFunc("POST /api/oidc/save", b.adminUI(b.handleOIDCSave))
	mux.HandleFunc("GET /api/me", b.authUI(b.handleMe))
	mux.HandleFunc("GET /api/phone", b.adminUI(b.handlePhone))
	mux.HandleFunc("GET /api/env", b.adminUI(b.handleEnv))
	mux.HandleFunc("POST /api/env/save", b.adminUI(b.handleEnvSave))
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusOK) })
	mux.Handle("GET /", staticHandler())
	// Unknown API paths answer in JSON, like the rest of the API.
	apiNotFound := func(w http.ResponseWriter, r *http.Request) { writeError(w, r, notFoundPage(r.URL.Path)) }
	mux.HandleFunc("GET /api/", apiNotFound)
	mux.HandleFunc("POST /api/", apiNotFound)
	return b.restrict(securityHeaders(mux))
}

// handleInbox returns all items. With ?since=<version>&wait=<s> it long-polls
// until something changes.
func (b *Broker) handleInbox(w http.ResponseWriter, r *http.Request) {
	since, _ := strconv.ParseInt(r.URL.Query().Get("since"), 10, 64)
	wait, _ := strconv.Atoi(r.URL.Query().Get("wait"))
	items, version, changed := b.store.Snapshot()
	if since > 0 && since == version && wait > 0 {
		t := time.NewTimer(time.Duration(min(wait, 60)) * time.Second)
		defer t.Stop()
		select {
		case <-changed:
			items, version, _ = b.store.Snapshot()
		case <-t.C:
		case <-r.Context().Done():
			return
		}
	}
	b.titleItems(items)
	writeJSON(w, http.StatusOK, map[string]any{"version": version, "items": items})
}

// titleItems names each item's session: the title or first prompt its relay
// reports while it runs, else the host's session list (ended sessions).
func (b *Broker) titleItems(items []Item) {
	var missing bool
	b.activity.mu.Lock()
	for i := range items {
		if act := b.activity.agents[items[i].Agent]; act != nil {
			for _, s := range act.Sessions {
				if s.SessionID == items[i].SessionID && items[i].SessionID != "" {
					items[i].SessionTitle = sessionLabel(firstNonEmptyStr(s.Title, s.Prompt))
				}
			}
		}
		missing = missing || (items[i].SessionTitle == "" && items[i].SessionID != "")
	}
	b.activity.mu.Unlock()
	if !missing {
		return
	}
	b.host.mu.Lock()
	raw := b.host.sessions
	b.host.mu.Unlock()
	var rep struct{ Sessions []reportedSession }
	if len(raw) == 0 || json.Unmarshal(raw, &rep) != nil {
		return
	}
	for i := range items {
		if items[i].SessionTitle != "" || items[i].SessionID == "" {
			continue
		}
		for _, s := range rep.Sessions {
			if s.Agent == items[i].Agent && s.ID == items[i].SessionID {
				items[i].SessionTitle = sessionLabel(firstNonEmptyStr(s.Title, s.FirstPrompt))
			}
		}
	}
}

// sessionLabel is a title's first line, at most 120 characters.
func sessionLabel(s string) string {
	s, _, _ = strings.Cut(strings.TrimSpace(s), "\n")
	if r := []rune(strings.TrimSpace(s)); len(r) > 120 {
		return string(r[:119]) + "…"
	}
	return strings.TrimSpace(s)
}

// actionMessage is an A2UI renderer-to-agent message (v1.0; v0.9 has the same shape).
type actionMessage struct {
	Version string `json:"version"`
	Action  struct {
		Name              string         `json:"name"`
		SurfaceID         string         `json:"surfaceId"`
		SourceComponentID string         `json:"sourceComponentId"`
		Timestamp         string         `json:"timestamp"`
		Context           map[string]any `json:"context"`
	} `json:"action"`
}

func strList(v any) []string {
	var out []string
	if list, ok := v.([]any); ok {
		for _, x := range list {
			switch t := x.(type) {
			case string:
				out = append(out, t)
			case []any:
				var parts []string
				for _, y := range t {
					if s, ok := y.(string); ok {
						parts = append(parts, s)
					}
				}
				out = append(out, strings.Join(parts, ", "))
			default:
				out = append(out, "")
			}
		}
	}
	return out
}

func (b *Broker) handleAction(w http.ResponseWriter, r *http.Request) {
	var msg actionMessage
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&msg); err != nil {
		fail(w, http.StatusBadRequest, "expected an A2UI action message")
		return
	}
	a := msg.Action
	if a.SurfaceID == newSessionSurface {
		b.handleStartSession(w, r, a.Name, a.Context)
		return
	}
	e := b.store.Get(a.SurfaceID)
	if e == nil {
		fail(w, http.StatusGone, "this request is no longer open")
		return
	}
	name, err := actionName(a.Name, e.Kind)
	if err != nil {
		fail(w, http.StatusBadRequest, capitalizeFirst(err.Error())+".")
		return
	}
	a.Name = name
	var reply any
	switch e.Kind + "/" + a.Name {
	case "permission/allow", "permission/allow_always":
		dec := map[string]any{"behavior": "allow"}
		if a.Name == "allow_always" && len(e.Suggestions) > 0 {
			dec["updatedPermissions"] = e.Suggestions
		}
		reply = permissionReply(dec)
	case "permission/deny":
		reason, _ := a.Context["reason"].(string)
		if strings.TrimSpace(reason) == "" {
			reason = "Denied from the stackctl inbox."
		}
		reply = permissionReply(map[string]any{"behavior": "deny", "message": reason})
	case "question/answer":
		sel, other := strList(a.Context["answers"]), strList(a.Context["other"])
		answers, notes := map[string]string{}, map[string]any{}
		for i, q := range e.Questions {
			var parts []string
			if i < len(sel) && sel[i] != "" {
				parts = append(parts, sel[i])
				for _, o := range q.Options {
					if o.Label == sel[i] && o.Preview != "" && !q.MultiSelect {
						notes[q.Question] = map[string]any{"preview": o.Preview} // as the terminal reports it
					}
				}
			}
			if i < len(other) && strings.TrimSpace(other[i]) != "" {
				parts = append(parts, strings.TrimSpace(other[i]))
			}
			if len(parts) == 0 {
				fail(w, http.StatusBadRequest, "answer every question: "+q.Question)
				return
			}
			answers[q.Question] = strings.Join(parts, ", ")
		}
		input := map[string]any{}
		for k, v := range e.Input {
			input[k] = v
		}
		input["answers"] = answers
		if len(notes) > 0 {
			input["annotations"] = notes
		}
		if e.Hook == "PermissionRequest" {
			reply = permissionReply(map[string]any{"behavior": "allow", "updatedInput": input})
		} else {
			reply = map[string]any{"hookSpecificOutput": map[string]any{
				"hookEventName": "PreToolUse", "permissionDecision": "allow", "updatedInput": input}}
		}
	case "question/release":
		reply = map[string]any{}
	case "ask/answer":
		via := "web"
		if bearer(r, b.cfg.UIToken) {
			via = "stackctl"
		}
		answer := b.answerQuestion
		if e.Source == "phei" {
			answer = func(_ string, value any, comment, via string) error { return b.answerPhei(e, value, comment, via) }
		}
		comment, err := answerComment(a.Context["comment"])
		if err == nil {
			err = answer(e.ID, a.Context["value"], comment, via)
		}
		if err != nil {
			fail(w, http.StatusBadRequest, capitalizeFirst(err.Error())+".")
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true})
		return
	case "idle/reply", "interrupted/continue":
		if e.Pane == "" {
			fail(w, http.StatusConflict, "this session does not run in tmux")
			return
		}
		if !b.store.RelayConnected(e.Agent) {
			fail(w, http.StatusConflict, "no stack-inbox-relay is running in "+e.Agent+
				", so the reply cannot be pasted. Rebuild the agent image (stackctl, Containers, u) or reply in the terminal")
			return
		}
		prompt, _ := a.Context["prompt"].(string)
		if e.Kind == "interrupted" {
			b.store.Dismiss(stoppedKey(e.SessionID, e.Stopped))
			b.store.Update(e.ID, func(it *Item) { it.Status, it.Error = "sending", "" })
			b.store.Enqueue(&Delivery{ID: newID(), Kind: "reply", ItemID: e.ID, Agent: e.Agent, Pane: e.Pane, Proc: e.Proc,
				Text: ContinueText(e.Stopped, prompt)})
			writeJSON(w, http.StatusAccepted, map[string]any{"ok": true, "status": "sending"})
			return
		}
		text := ComposeReply(e.OpenItems, mergeAnswers(len(e.OpenItems), a.Context["choice"], strList(a.Context["open"])), prompt)
		if text == "" {
			fail(w, http.StatusBadRequest, "nothing to send: answer an open point or write a prompt")
			return
		}
		if !b.sendIdleReply(e.Item, text) {
			fail(w, http.StatusConflict, "this turn was answered already")
			return
		}
		writeJSON(w, http.StatusAccepted, map[string]any{"ok": true, "status": "sending"})
		return
	case "dialog/choose":
		choice, _ := a.Context["choice"].(string)
		via := "web"
		if bearer(r, b.cfg.UIToken) {
			via = "stackctl"
		}
		if err := b.chooseDialog(e.Item, choice, via); err != nil {
			fail(w, http.StatusConflict, capitalizeFirst(err.Error())+".")
			return
		}
		writeJSON(w, http.StatusAccepted, map[string]any{"ok": true, "status": "sending"})
		return
	case "dialog/dismiss":
		b.store.Dismiss(dialogKey(e.Agent, e.Proc, e.Message, e.Choices))
		b.store.Remove(e.ID)
		writeJSON(w, http.StatusOK, map[string]any{"ok": true})
		return
	case "idle/dismiss", "interrupted/dismiss":
		if e.Kind == "interrupted" {
			b.store.Dismiss(stoppedKey(e.SessionID, e.Stopped))
		} else {
			b.store.Dismiss(idleKey(e.SessionID, e.Message))
		}
		b.store.Remove(e.ID)
		writeJSON(w, http.StatusOK, map[string]any{"ok": true})
		return
	default:
		fail(w, http.StatusBadRequest, fmt.Sprintf("unknown action %q for a %s item", a.Name, e.Kind))
		return
	}
	select {
	case e.reply <- reply:
		writeJSON(w, http.StatusOK, map[string]any{"ok": true})
	default:
		fail(w, http.StatusGone, "this request was already answered")
	}
}

// idleItem is the inbox item of a finished turn: its last message, the
// "Still open:" points in it, and background shells that still run. A
// report_turn of the turn (rep, may be nil) gives the summary and the open
// points with their options; the message is then not parsed.
// stopFailure names the API error that ended a turn, in words for the inbox.
func stopFailure(code, details string) string {
	what := map[string]string{
		"rate_limit": "rate limit reached", "overloaded": "the API is overloaded", "server_error": "API server error",
		"authentication_failed": "authentication failed", "billing_error": "billing error",
		"max_output_tokens": "the reply hit the output token limit", "invalid_request": "invalid request",
		"model_not_found": "model not found",
	}[code]
	if what == "" {
		what = "API error"
	}
	if d := strings.TrimSpace(details); d != "" {
		what += ": " + firstLine(d)
	}
	return "Turn stopped, " + what
}

func idleItem(base Item, msg string, background int, rep *turnReport) Item {
	it := base
	it.Kind = "idle"
	it.Message = msg
	if rep != nil {
		it.Summary = rep.Summary
		for _, p := range rep.Points {
			it.OpenItems = append(it.OpenItems, p.Text)
			it.OpenPoints = append(it.OpenPoints, p)
		}
	} else {
		it.OpenItems = OpenItems(msg)
		for _, o := range it.OpenItems {
			it.OpenPoints = append(it.OpenPoints, classifyOpenPoint(o))
		}
		it.Summary = firstLine(msg)
	}
	if background > 0 {
		it.Background = min(background, 99)
	}
	if len(it.OpenItems) > 0 {
		noun := "open points"
		if len(it.OpenItems) == 1 {
			noun = "open point"
		}
		it.Summary = fmt.Sprintf("%d %s: %s", len(it.OpenItems), noun, it.OpenItems[0])
	}
	return it
}

func permissionReply(decision map[string]any) map[string]any {
	return map[string]any{"hookSpecificOutput": map[string]any{
		"hookEventName": "PermissionRequest", "decision": decision}}
}

// ---- new sessions ---------------------------------------------------------------------

const newSessionSurface = "new-session"

func (b *Broker) handleNewSessionSurface(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	f := newSessionForm{Agents: b.store.Agents(), Team: q.Get("team"), Tabs: q.Get("layout") == "tabs"}
	// The form starts on one agent (?agent=, else the one with the most plan
	// usage left before its reset): only its earlier sessions can be continued there.
	f.Chosen = q.Get("agent")
	if !slices.Contains(f.Agents, f.Chosen) && len(f.Agents) > 0 {
		b.usage.mu.Lock()
		f.Chosen, f.Note = suggestAgent(f.Agents, b.usage.agents, time.Now())
		b.usage.mu.Unlock()
	}
	f.Names = map[string]string{}
	for _, a := range f.Agents {
		f.Names[a] = b.agentName(a)
	}
	if f.Chosen != "" {
		f.Past = b.pastSessions([]string{f.Chosen}, 30)
		f.Teams, _ = b.pheiTeamsOf(r.Context(), f.Chosen) // phei away: the form just has no team field
		// A team carried over from another agent that this one is not in.
		f.TeamGone = f.Team != "" && q.Get("teamFrom") != "" && !slices.ContainsFunc(f.Teams, func(t pheiTeam) bool { return t.ID == f.Team })
		limit := 10 // a client without a search field gets a short list
		if f.Tabs {
			limit = 60
		}
		f.Folders = b.folderChoices(f.Chosen, limit)
		f.AddDirs = b.relayHas(f.Chosen, "start-options")
		if !b.llm.IsLocal(f.Chosen) {
			f.Options = f.AddDirs
			f.OptionsOld = !f.Options && b.relayReported(f.Chosen)
		}
	}
	if !f.Tabs && len(f.Past) > 10 {
		f.Past = f.Past[:10]
	}
	writeJSON(w, http.StatusOK, map[string]any{"agents": f.Agents, "agent": f.Chosen, "a2ui": NewSessionSurface(f)})
}

// sendIdleReply types text into the pane of finished turn it, as its reply:
// the item shows "sending" until the relay is done, and its turn is not
// restored again (restore.go). False when a reply is on its way already.
func (b *Broker) sendIdleReply(it Item, text string) bool {
	if !b.store.claimReply(it.ID) {
		return false
	}
	b.store.Dismiss(idleKey(it.SessionID, it.Message))
	b.store.Enqueue(&Delivery{ID: newID(), Kind: "reply", ItemID: it.ID, Agent: it.Agent, Pane: it.Pane, Proc: it.Proc, Text: text})
	return true
}

// agentName is agent's given name (Agents page, or AGENT_N_LABEL), "" if none.
func (b *Broker) agentName(agent string) string {
	b.activity.mu.Lock()
	var identity map[string]string
	if act := b.activity.agents[agent]; act != nil {
		identity = act.Identity
	}
	b.activity.mu.Unlock()
	return b.lookOf(agent, identity)["name"]
}

// folderChoices are the folders New session suggests for agent, at most n: the
// folders of its recent sessions (newest first), then its repositories. A
// spawned session's task worktree is no folder to start in and is left out.
// handleFolderChoices lists the folders a new session of ?agent= could
// start in, as the new-session form offers them: [{path, recent}].
func (b *Broker) handleFolderChoices(w http.ResponseWriter, r *http.Request) {
	agent := r.URL.Query().Get("agent")
	if !agentRe.MatchString(agent) {
		fail(w, http.StatusBadRequest, "agent is invalid")
		return
	}
	out := []map[string]any{}
	for _, f := range b.folderChoices(agent, 60) {
		out = append(out, map[string]any{"path": f.Path, "recent": f.Recent})
	}
	writeJSON(w, http.StatusOK, out)
}

func (b *Broker) folderChoices(agent string, n int) []folderChoice {
	var out []folderChoice
	seen := map[string]bool{}
	addFolder := func(p string, recent bool) {
		if p != "" && !seen[p] && len(out) < n {
			seen[p] = true
			out = append(out, folderChoice{Path: p, Recent: recent})
		}
	}
	for _, s := range b.agentSessions(agent) {
		if len(out) >= 8 {
			break
		}
		if spawnWorktreeRe.MatchString(s.Cwd) {
			continue
		}
		addFolder(s.Cwd, true)
	}
	b.activity.mu.Lock()
	var repos []string
	if act := b.activity.agents[agent]; act != nil {
		repos = act.Repos
	}
	b.activity.mu.Unlock()
	for _, p := range repos {
		addFolder(p, false)
	}
	return out
}

// agentSessions are agent's sessions as the host worker last reported them
// (the Sessions page's list), running ones included, newest first.
func (b *Broker) agentSessions(agent string) []pastSession {
	b.host.mu.Lock()
	raw := b.host.sessions
	b.host.mu.Unlock()
	var rep struct {
		Sessions []struct {
			Agent, ID, Title, FirstPrompt, Cwd string
			LastActivity                       int64
			Live                               json.RawMessage
		}
	}
	if len(raw) == 0 || json.Unmarshal(raw, &rep) != nil {
		return nil
	}
	var out []pastSession
	for _, s := range rep.Sessions {
		if s.Agent != agent || !sessionIDRe.MatchString(s.ID) {
			continue
		}
		title := s.Title
		if title == "" {
			title = s.FirstPrompt
		}
		running := len(s.Live) > 0 && string(s.Live) != "null"
		out = append(out, pastSession{Agent: s.Agent, ID: s.ID, Title: title, Cwd: s.Cwd, Last: time.Unix(s.LastActivity, 0), running: running})
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Last.After(out[j].Last) })
	return out
}

// pastSessions are the n most recent finished sessions of the given agents.
func (b *Broker) pastSessions(agents []string, n int) []pastSession {
	var out []pastSession
	for _, a := range agents {
		for _, s := range b.agentSessions(a) {
			if !s.running {
				out = append(out, s)
			}
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Last.After(out[j].Last) })
	if len(out) > n {
		out = out[:n]
	}
	return out
}

func (b *Broker) handleStartSession(w http.ResponseWriter, r *http.Request, name string, ctx map[string]any) {
	if n, err := actionName(name, "new_session"); err == nil && n == "start" {
		name = "start_session"
	}
	if name != "start_session" {
		fail(w, http.StatusBadRequest, "unknown action "+name)
		return
	}
	agent := ""
	if list := strList(ctx["agent"]); len(list) > 0 {
		agent = list[0]
	} else if s, ok := ctx["agent"].(string); ok {
		agent = s
	}
	if !agentRe.MatchString(agent) {
		fail(w, http.StatusBadRequest, "choose an agent")
		return
	}
	if !b.store.RelayConnected(agent) {
		fail(w, http.StatusConflict, "no stack-inbox-relay is running in "+agent+
			", so no session can be started from here. Rebuild the agent image (stackctl, Containers, u)")
		return
	}
	// The folder picked or typed in the search; "folder" is the separate field of
	// earlier forms (the app before allowCustom), which wins. Neither: the agent's
	// working folder.
	cwd, _ := ctx["folder"].(string)
	if strings.TrimSpace(cwd) == "" {
		if list := strList(ctx["folderPick"]); len(list) > 0 {
			cwd = list[0]
		}
	}
	prompt, _ := ctx["prompt"].(string)
	// mode (from the form's tabs): "new" ignores a session chosen in the other
	// tab, "resume" needs one; without it (the flat form) a chosen session wins.
	mode, _ := ctx["mode"].(string)
	if mode != "" && mode != "new" && mode != "resume" {
		fail(w, http.StatusBadRequest, "unknown mode "+mode)
		return
	}
	// Continuing an earlier session: its agent and its own folder.
	resume := ""
	if list := strList(ctx["resume"]); mode == "resume" && (len(list) == 0 || list[0] == "") {
		fail(w, http.StatusBadRequest, "choose an earlier session from the list")
		return
	}
	if list := strList(ctx["resume"]); mode != "new" && len(list) > 0 && list[0] != "" {
		a, id, _ := strings.Cut(list[0], "/")
		if !agentRe.MatchString(a) || !sessionIDRe.MatchString(id) {
			fail(w, http.StatusBadRequest, "choose an earlier session from the list")
			return
		}
		agent, resume, cwd = a, id, ""
	}
	// A team session: the team must list the agent, and the agent's relay must
	// pass PHEI_TEAM on (relays from before teams do not).
	team := ""
	if list := strList(ctx["team"]); len(list) > 0 && list[0] != "" {
		team = list[0]
		teams, err := b.pheiTeamsOf(r.Context(), agent)
		if err != nil {
			fail(w, http.StatusBadGateway, pheiErr(err))
			return
		}
		if !teamIDRe.MatchString(team) || !slices.ContainsFunc(teams, func(t pheiTeam) bool { return t.ID == team }) {
			fail(w, http.StatusBadRequest, "this team does not include "+agent+" (any more); reload the form")
			return
		}
		if !b.relayHas(agent, "team") {
			msg := agent + " cannot start team sessions yet: recreate the agent once (its relay is older than teams)"
			if !b.relayReported(agent) {
				msg = "no report from " + agent + "'s relay yet: wait a few seconds and try again"
			}
			fail(w, http.StatusConflict, msg)
			return
		}
	}
	opts, err := startOptions(ctx)
	if err != nil {
		fail(w, http.StatusBadRequest, err.Error())
		return
	}
	if opts != nil && (opts.Model != "" || opts.PermissionMode != "" || opts.Effort != "") && b.llm.IsLocal(agent) {
		fail(w, http.StatusBadRequest, agent+" runs on the local model: its model and options cannot be chosen here")
		return
	}
	if opts != nil && !b.relayHas(agent, "start-options") {
		msg := agent + " cannot start sessions with a model, permission mode, effort or more folders yet: recreate the agent once (its relay is older)"
		if !b.relayReported(agent) {
			msg = "no report from " + agent + "'s relay yet: wait a few seconds and try again"
		}
		fail(w, http.StatusConflict, msg)
		return
	}
	if resume != "" && !b.store.RelayConnected(agent) {
		fail(w, http.StatusConflict, "no stack-inbox-relay is running in "+agent+", so its session cannot be continued from here")
		return
	}
	d := &Delivery{ID: newID(), Kind: "start", Agent: agent, Cwd: strings.TrimSpace(cwd), Session: resume, Team: team,
		Text: strings.TrimSpace(prompt), Options: opts, result: make(chan DeliveryResult, 1)}
	if team != "" && resume == "" {
		d.Text = flowPrompt(b.flows.get(team), d.Text, false)
	}
	b.store.Enqueue(d)
	log.Printf("%s: new session requested", agent)
	select {
	case res := <-d.result:
		if !res.OK {
			fail(w, http.StatusBadGateway, res.Error)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "agent": agent, "pane": res.Pane, "team": team})
	case <-time.After(40 * time.Second):
		fail(w, http.StatusGatewayTimeout, "the relay in "+agent+" did not answer")
	case <-r.Context().Done():
	}
}

// startOptions are New session's model, permission mode and effort, each one
// of the form's choices; nil when all keep the agent's settings.
func startOptions(ctx map[string]any) (*StartOptions, error) {
	pick := func(key string, choices [][2]string) (string, error) {
		v := ""
		if list := strList(ctx[key]); len(list) > 0 {
			v = list[0]
		}
		if !slices.ContainsFunc(choices, func(c [2]string) bool { return c[0] == v }) {
			return "", fmt.Errorf("%q is not a choice for %s", v, key)
		}
		return v, nil
	}
	var o StartOptions
	var err error
	if o.Model, err = pick("model", startModels); err != nil {
		return nil, err
	}
	if o.PermissionMode, err = pick("permissionMode", startPermissions); err != nil {
		return nil, err
	}
	if o.Effort, err = pick("effort", startEfforts); err != nil {
		return nil, err
	}
	// More folders: the ones picked or typed; addDirsText (one per line) is the
	// separate field of earlier forms. Each once.
	text, _ := ctx["addDirsText"].(string)
	for _, d := range append(strList(ctx["addDirs"]), strings.Split(text, "\n")...) {
		d = strings.TrimSpace(d)
		if d == "" || slices.Contains(o.AddDirs, d) {
			continue
		}
		if !addDirRe.MatchString(d) || len(d) > 500 || slices.Contains(strings.Split(d, "/"), "..") {
			return nil, fmt.Errorf("%q is not an absolute folder path", d)
		}
		o.AddDirs = append(o.AddDirs, d)
	}
	if len(o.AddDirs) > 20 {
		return nil, fmt.Errorf("at most 20 more folders")
	}
	if o.Model == "" && o.PermissionMode == "" && o.Effort == "" && len(o.AddDirs) == 0 {
		return nil, nil
	}
	return &o, nil
}

// addDirRe is an absolute folder path without control characters or "..".
var addDirRe = regexp.MustCompile(`^/[^\x00-\x1f\x7f]*$`)

func capitalizeFirst(s string) string {
	if s == "" {
		return s
	}
	return strings.ToUpper(s[:1]) + s[1:]
}

// mergeAnswers puts a point's chosen option and its comment together:
// "web only — keep the build files", or just one of them.
func mergeAnswers(n int, choice any, comments []string) []string {
	picks, _ := choice.([]any)
	out := make([]string, n)
	for i := range out {
		var parts []string
		if i < len(picks) {
			var chosen []string // several when the point is multi_select
			for _, s := range strList(picks[i]) {
				if s = strings.TrimSpace(s); s != "" {
					chosen = append(chosen, s)
				}
			}
			if len(chosen) > 0 {
				parts = append(parts, strings.Join(chosen, ", "))
			}
		}
		if i < len(comments) && strings.TrimSpace(comments[i]) != "" {
			parts = append(parts, strings.TrimSpace(comments[i]))
		}
		out[i] = strings.Join(parts, " — ")
	}
	return out
}
