package main

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"time"

	"github.com/charmbracelet/bubbles/spinner"
	"github.com/charmbracelet/bubbles/textinput"
	"github.com/charmbracelet/bubbles/viewport"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/huh"
)

type tabID int

const (
	tabContainers tabID = iota
	tabAccounts
	tabSessions
	tabInbox
	tabEnv
	tabSetup
	tabMCP
)

var tabNames = []string{"Containers", "Accounts", "Sessions", "Inbox", "Environment", "Setup", "MCP"}

const tabCount = 7

type confirmState struct {
	prompt string
	yes    func(m *model) tea.Cmd
}

type model struct {
	stack *Stack
	w, h  int
	tab   tabID
	spin  spinner.Model

	snap        Snapshot
	snapLoaded  bool
	snapLoading bool
	svcCur      int
	updates     *UpdateReport
	checking    bool

	accounts   []Account
	accLoaded  bool
	accLoading bool
	accCur     int
	accAt      time.Time

	sessions    []Session
	sessErrs    map[string]string
	sessLoaded  bool
	sessLoading bool
	sessAt      time.Time
	sessCur     int
	sessAgent   string // "" = all agents
	liveOnly    bool
	sortUsage   bool // Sessions tab: sort by output tokens instead of recency
	filter      textinput.Model
	filtering   bool

	env       *EnvFile
	meta      map[string]KeyMeta
	metaOrder []string
	envCur    int
	editing   bool
	input     textinput.Model
	reveal    bool
	dirty     bool

	wiz *wizard

	inbox        []InboxItem
	inboxVersion int64
	inboxLoaded  bool
	inboxPolling bool
	inboxErr     string
	inboxCur     int
	inboxForm    *inboxForm
	bindPicker   bool
	setupStep    int // Setup tab: current wizard step
	setupAgent   int // Setup tab, Accounts step: selected agent
	newSession   *newSessionForm
	webPanel     bool
	bindChoices  []bindChoice
	bindCur      int

	mcpCfg       MCPConfig // MCP tab: the stack list (mcptab.go)
	mcpHash      string
	mcpErr       string
	mcpStatus    *mcpStatusResp
	mcpStatusErr string
	mcpCur       int
	mcpForm      *huh.Form
	mcpEdit      *mcpFormValues
	mcpLoaded    bool
	mcpAt        time.Time

	term       *termPane // embedded tmux, nil when closed
	hideLegend bool

	job     *Job
	showJob bool
	vp      viewport.Model

	confirm  *confirmState
	flash    string
	flashErr bool
}

type (
	snapMsg     Snapshot
	updatesMsg  UpdateReport
	accountsMsg []Account
	tickMsg     time.Time
	execDoneMsg struct {
		what string
		err  error
	}
	sessionsMsg struct {
		list []Session
		errs map[string]string
	}
	sessionDeletedMsg struct {
		agent, id string
		err       error
	}
	startJobMsg struct {
		title  string
		steps  []Step
		onDone func(*model) tea.Cmd
		inline bool // progress stays in the Setup step
	}
)

func newModel(root string) *model {
	if abs, err := filepath.Abs(root); err == nil {
		root = abs
	}
	m := &model{stack: &Stack{Root: root}, w: 100, h: 30}
	m.spin = spinner.New(spinner.WithSpinner(spinner.MiniDot), spinner.WithStyle(titleStyle))
	m.input = textinput.New()
	m.input.Prompt = "› "
	m.vp = viewport.New(80, 20)
	m.filter = textinput.New()
	m.filter.Prompt = "/ "
	m.filter.Placeholder = "title, project, branch, id"
	m.meta, m.metaOrder = LoadMeta(filepath.Join(root, ".env.example"))
	m.reloadEnv()
	if m.env == nil {
		m.tab = tabSetup
		m.wiz = newWizard(root, nil, 80)
	}
	return m
}

func (m *model) reloadEnv() {
	env, err := LoadEnv(filepath.Join(m.stack.Root, ".env"))
	if err != nil {
		m.env = nil
		return
	}
	m.env, m.dirty = env, false
}

func (m *model) envValue(key string) string {
	if m.env == nil {
		return ""
	}
	v, _ := m.env.Get(key)
	return v
}

func (m *model) Init() tea.Cmd {
	cmds := []tea.Cmd{m.spin.Tick, tick()}
	if m.env != nil {
		cmds = append(cmds, m.loadSnap())
	}
	if m.wiz != nil {
		cmds = append(cmds, m.wiz.form.Init())
	}
	return tea.Batch(cmds...)
}

func tick() tea.Cmd {
	return tea.Tick(5*time.Second, func(t time.Time) tea.Msg { return tickMsg(t) })
}

func (m *model) setFlash(s string, isErr bool) { m.flash, m.flashErr = s, isErr }

// ---- commands ---------------------------------------------------------------

func (m *model) loadSnap() tea.Cmd {
	if m.snapLoading {
		return nil
	}
	m.snapLoading = true
	st := m.stack
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		return snapMsg(st.Snapshot(ctx))
	}
}

func (m *model) checkUpdates() tea.Cmd {
	if m.checking || !m.snapLoaded {
		return nil
	}
	m.checking = true
	st, snap, cv := m.stack, m.snap, m.envValue("CLAUDE_CODE_VERSION")
	registry := firstNonEmpty(m.envValue("DOCKER_REGISTRY"), "docker.io")
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
		defer cancel()
		return updatesMsg(st.CheckUpdates(ctx, snap, cv, registry))
	}
}

func (m *model) loadAccounts() tea.Cmd {
	if m.accLoading || !m.snapLoaded {
		return nil
	}
	m.accLoading = true
	st, snap := m.stack, m.snap
	return func() tea.Msg {
		return accountsMsg(st.Accounts(context.Background(), snap, true))
	}
}

// jobWithClaude builds a job's steps with CLAUDE_CODE_VERSION resolved (claudeEnv).
func (m *model) jobWithClaude(title string, mk func(env []string) []Step, onDone func(*model) tea.Cmd, inline ...bool) tea.Cmd {
	in := len(inline) > 0 && inline[0]
	cv := m.envValue("CLAUDE_CODE_VERSION")
	return func() tea.Msg {
		return startJobMsg{title: title, steps: mk(claudeEnv(cv)), onDone: onDone, inline: in}
	}
}

// refreshAfter reloads everything once an operation changed the stack; the
// snapshot handler then re-checks updates and accounts against the new state.
func refreshAfter(m *model) tea.Cmd {
	m.updates, m.accLoaded = nil, false
	return m.loadSnap()
}

func (m *model) updateService(st ServiceStatus) tea.Cmd {
	snap := m.snap
	return m.jobWithClaude("Update "+st.Name, func(env []string) []Step { return updateServiceSteps(snap, st, env) }, refreshAfter)
}

func (m *model) updateAll() tea.Cmd {
	return m.jobWithClaude("Update all images and recreate", updateAllSteps, refreshAfter)
}

// changeAgents adds or removes the last agent (+ and -) or local agent (> and <)
// in .env and applies the configuration, which writes and starts the agents.
func (m *model) changeAgents(key string, delta int) tea.Cmd {
	if m.dirty {
		m.setFlash("The Env tab has unsaved changes: save (s) or discard (x) them first.", true)
		return nil
	}
	which := agentCountKey
	if key == ">" || key == "<" {
		which = localAgentCountKey
	}
	env, err := LoadEnv(filepath.Join(m.stack.Root, ".env"))
	if err != nil {
		m.setFlash("Reading .env: "+err.Error(), true)
		return nil
	}
	what, err := changeAgentCount(env, which, delta)
	if err == nil {
		err = env.Save()
	}
	if err != nil {
		m.setFlash(err.Error(), true)
		return nil
	}
	m.reloadEnv()
	m.setFlash(what+"; applying the configuration.", false)
	return m.applyConfig()
}

func (m *model) applyConfig() tea.Cmd {
	return m.jobWithClaude("Apply configuration (scripts/up.sh)", applySteps, refreshAfter)
}

func (m *model) execInteractive(what string, args ...string) tea.Cmd {
	c := exec.Command("docker", args...)
	c.Dir = m.stack.Root
	return tea.ExecProcess(c, func(err error) tea.Msg { return execDoneMsg{what: what, err: err} })
}

func (m *model) startJob(msg startJobMsg) tea.Cmd {
	if m.job != nil && m.job.Running {
		m.setFlash("Another operation is still running. Press o to see its output.", true)
		return nil
	}
	j, cmd := startJob(m.stack.Root, msg.title, msg.steps)
	j.OnDone, j.Inline = msg.onDone, msg.inline
	m.job, m.showJob = j, !msg.inline
	m.vp.SetContent("")
	return cmd
}

// ---- update -----------------------------------------------------------------

func (m *model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.w, m.h = msg.Width, msg.Height
		m.vp.Width, m.vp.Height = m.w-2, max(3, m.bodyHeight()-2)
		m.input.Width = max(20, m.w-40)
		if m.wiz != nil {
			m.wiz.form = m.wiz.form.WithWidth(min(m.w-4, 110)).WithHeight(m.bodyHeight())
		}
		if m.term != nil {
			m.term.Resize(m.termSize())
		}
		return m, nil

	case termOutputMsg:
		if msg.p == m.term {
			if c := m.term.TakeCopied(); c != "" {
				m.setFlash(fmt.Sprintf("copied %d characters to the clipboard", len([]rune(c))), false)
			}
			if n := m.term.TakeHeld(); n > 0 {
				m.setFlash(fmt.Sprintf("the agent wanted to set the clipboard (%d characters) without a key or click of yours: F2 copies it", n), true)
			}
			return m, m.term.wait()
		}
		return m, nil

	case tea.MouseMsg:
		if m.term != nil {
			// Body starts below the 3 header lines; +1 row/col for the pane border.
			m.term.SendMouse(tea.MouseEvent(msg), msg.X-1, msg.Y-4)
		}
		return m, nil

	case termExitMsg:
		if msg.p != m.term {
			return m, nil
		}
		p := m.term
		m.term = nil
		if msg.err != nil && time.Since(p.started) < 5*time.Second {
			m.setFlash("Could not open "+p.Title+": "+firstNonEmpty(p.LastLine(), msg.err.Error()), true)
		} else {
			m.setFlash("Left "+p.Title+". The tmux session keeps running in "+p.Agent+".", false)
		}
		m.sessLoaded = false
		return m, tea.Batch(tea.DisableMouse, m.loadSessions(), m.loadAccounts())

	case spinner.TickMsg:
		var cmd tea.Cmd
		m.spin, cmd = m.spin.Update(msg)
		return m, cmd

	case tickMsg:
		cmds := []tea.Cmd{tick()}
		if m.env != nil && (m.job == nil || !m.job.Running) {
			cmds = append(cmds, m.loadSnap())
		}
		if m.accLoaded && time.Since(m.accAt) > 2*time.Minute {
			cmds = append(cmds, m.loadAccounts())
		}
		if m.tab == tabSessions && m.sessLoaded && time.Since(m.sessAt) > 15*time.Second {
			cmds = append(cmds, m.loadSessions())
		}
		if m.tab == tabMCP && m.mcpForm == nil && time.Since(m.mcpAt) > 15*time.Second {
			m.mcpAt = time.Now()
			cmds = append(cmds, m.loadMCP()) // picks up web edits and new status reports
		}
		return m, tea.Batch(cmds...)

	case snapMsg:
		m.snapLoading = false
		m.snap, m.snapLoaded = Snapshot(msg), msg.Err == nil
		m.svcCur = clamp(m.svcCur, len(m.snap.Services))
		var cmds []tea.Cmd
		if m.snapLoaded && m.updates == nil {
			cmds = append(cmds, m.checkUpdates())
		}
		if m.snapLoaded && !m.accLoaded {
			cmds = append(cmds, m.loadAccounts())
		}
		if m.snapLoaded && !m.sessLoaded {
			cmds = append(cmds, m.loadSessions())
		}
		if m.snapLoaded && !m.inboxLoaded {
			cmds = append(cmds, m.pollInbox())
		}
		return m, tea.Batch(cmds...)

	case updatesMsg:
		m.checking = false
		r := UpdateReport(msg)
		m.updates = &r
		return m, nil

	case accountsMsg:
		m.accLoading, m.accLoaded, m.accAt = false, true, time.Now()
		m.accounts = msg
		m.accCur = clamp(m.accCur, len(m.accounts))
		return m, nil

	case execDoneMsg:
		if msg.err != nil {
			m.setFlash(fmt.Sprintf("%s: %v", msg.what, msg.err), true)
		}
		return m, tea.Batch(m.loadSnap(), m.loadAccounts(), m.loadSessions())

	case newSessionMsg:
		return m, m.handleNewSessionMsg(msg)

	case inboxMsg:
		return m, m.handleInboxMsg(msg)

	case inboxRetryMsg:
		return m, m.pollInbox()

	case inboxActionMsg:
		return m, m.handleInboxAction(msg)

	case sessionsMsg:
		m.sessLoading, m.sessLoaded, m.sessAt = false, true, time.Now()
		m.sessions, m.sessErrs = msg.list, msg.errs
		m.sessCur = clamp(m.sessCur, len(m.visibleSessions()))
		return m, nil

	case sessionDeletedMsg:
		if msg.err != nil {
			m.setFlash("Could not delete the session: "+msg.err.Error()+". Nothing was removed.", true)
		} else {
			m.setFlash(fmt.Sprintf("Deleted session %s on %s.", msg.id[:8], msg.agent), false)
		}
		return m, m.loadSessions()

	case startJobMsg:
		return m, m.startJob(msg)

	case jobStepMsg:
		if m.job != nil {
			m.job.Index = int(msg)
			return m, m.job.wait()
		}
		return m, nil

	case jobLineMsg:
		if m.job != nil {
			m.job.Lines = append(m.job.Lines, string(msg))
			if len(m.job.Lines) > maxJobLines {
				m.job.Lines = m.job.Lines[len(m.job.Lines)-maxJobLines:]
			}
			atBottom := m.vp.AtBottom() || m.vp.TotalLineCount() <= m.vp.Height
			m.vp.SetContent(joinLines(m.job.Lines))
			if atBottom {
				m.vp.GotoBottom()
			}
			return m, m.job.wait()
		}
		return m, nil

	case jobDoneMsg:
		if m.job == nil {
			return m, nil
		}
		m.job.Running, m.job.Err = false, msg.err
		if msg.err != nil {
			m.setFlash(m.job.Title+" stopped: "+msg.err.Error()+". Press o to see the output.", true)
		} else {
			m.setFlash(m.job.Title+": finished.", false)
		}
		m.vp.GotoBottom()
		if m.job.Inline && msg.err == nil {
			m.flash = ""
		}
		if m.job.OnDone != nil && msg.err == nil {
			return m, m.job.OnDone(m)
		}
		return m, m.loadSnap()

	case mcpStatusMsg:
		if msg.err != nil {
			m.mcpStatusErr = msg.err.Error()
		} else {
			m.mcpStatus, m.mcpStatusErr = msg.resp, ""
		}
		return m, nil

	case tea.KeyMsg:
		return m.handleKey(msg)
	}

	if m.wiz != nil && m.tab == tabSetup {
		return m.updateWizard(msg)
	}
	if m.mcpForm != nil && m.tab == tabMCP {
		return m.updateMCPForm(msg)
	}
	if m.editing {
		var cmd tea.Cmd
		m.input, cmd = m.input.Update(msg)
		return m, cmd
	}
	return m, nil
}

func (m *model) updateWizard(msg tea.Msg) (tea.Model, tea.Cmd) {
	f, cmd := m.wiz.form.Update(msg)
	if form, ok := f.(*huh.Form); ok {
		m.wiz.form = form
	}
	switch m.wiz.form.State {
	case huh.StateAborted:
		m.wiz = nil
		m.setFlash("setup guide cancelled", false)
	case huh.StateCompleted:
		w := m.wiz
		m.wiz = nil
		if !w.v.Write {
			m.setFlash("Nothing was written.", false)
			return m, nil
		}
		before := m.brokerAccess()
		if err := w.apply(m.stack.Root); err != nil {
			m.setFlash("Could not write .env: "+err.Error()+". The previous file is unchanged.", true)
			return m, nil
		}
		m.reloadEnv()
		m.setFlash(".env written. Next: build and pull the images.", false)
		m.setupStep = stepImages
		if !m.setupDone(stepConfig) {
			m.setupStep = stepConfig
		}
		if cmd := m.applyBrokerAccess(before, true); cmd != nil {
			return m, tea.Batch(m.loadSnap(), cmd)
		}
		return m, m.loadSnap()
	}
	return m, cmd
}

func (m *model) handleKey(k tea.KeyMsg) (tea.Model, tea.Cmd) {
	key := k.String()
	if m.term != nil {
		// Everything goes to tmux except the two keys the TUI reserves.
		switch key {
		case "f12":
			m.term.Detach()
		case "f1":
			m.hideLegend = !m.hideLegend
			m.term.Resize(m.termSize())
		case "f2":
			// Reserved only while a held clipboard write waits.
			if n := m.term.CopyHeld(); n > 0 {
				m.setFlash(fmt.Sprintf("copied %d characters to the clipboard", n), false)
			} else {
				m.term.Send(k)
			}
		default:
			m.term.Send(k)
		}
		return m, nil
	}
	if key == "ctrl+c" {
		if m.job != nil && m.job.Running && m.showJob {
			m.job.cancel()
			m.setFlash("cancelling…", true)
			return m, nil
		}
		return m, tea.Quit
	}

	if m.confirm != nil {
		c := m.confirm
		m.confirm = nil
		if key == "y" || key == "Y" {
			return m, c.yes(m)
		}
		m.setFlash("cancelled", false)
		return m, nil
	}

	if m.showJob && m.job != nil {
		switch key {
		case "esc", "q":
			if m.job.Running {
				m.setFlash("still running: o shows it again, ctrl+c in this view cancels", false)
			}
			m.showJob = false
			return m, nil
		}
		var cmd tea.Cmd
		m.vp, cmd = m.vp.Update(k)
		return m, cmd
	}

	if m.tab == tabSetup && m.wiz != nil {
		if key == "esc" {
			m.wiz = nil
			m.setFlash("setup guide closed", false)
			return m, nil
		}
		return m.updateWizard(k)
	}

	if m.mcpForm != nil && m.tab == tabMCP {
		return m.updateMCPForm(k)
	}
	if m.editing {
		return m.handleEditKey(k)
	}
	if m.filtering {
		return m.handleFilterKey(k)
	}
	if m.newSession != nil {
		return m.handleNewSessionKey(k)
	}
	if m.bindPicker {
		return m.handleBindKey(key)
	}
	if m.webPanel && m.tab == tabInbox {
		if key == "b" {
			m.webPanel = false
			return m.keyInbox("b")
		}
		return m.handleWebKey(key)
	}
	if m.inboxForm != nil && m.tab == tabInbox {
		return m.handleInboxFormKey(k)
	}

	m.flash = ""
	switch key {
	case "q":
		if m.dirty {
			m.confirm = &confirmState{prompt: "Unsaved .env changes. Quit anyway? (y/N)", yes: func(*model) tea.Cmd { return tea.Quit }}
			return m, nil
		}
		return m, tea.Quit
	case "1", "2", "3", "4", "5", "6", "7":
		m.tab = tabID(key[0] - '1')
		return m, m.onTabEnter()
	case "tab", "right":
		m.tab = (m.tab + 1) % tabCount
		return m, m.onTabEnter()
	case "shift+tab", "left":
		m.tab = (m.tab + tabCount - 1) % tabCount
		return m, m.onTabEnter()
	case "o":
		if m.job != nil {
			m.showJob = true
		}
		return m, nil
	case "W":
		// From any tab: the web inbox's address, sign-in link and the QR code for a phone.
		m.tab = tabInbox
		cmd := m.onTabEnter()
		_, open := m.keyInbox("w")
		return m, tea.Batch(cmd, open)
	}

	switch m.tab {
	case tabContainers:
		return m.keyContainers(key)
	case tabAccounts:
		return m.keyAccounts(key)
	case tabSessions:
		return m.keySessions(key)
	case tabInbox:
		return m.keyInbox(key)
	case tabEnv:
		return m.keyEnv(key)
	case tabSetup:
		return m.keySetup(key)
	case tabMCP:
		return m.keyMCP(key)
	}
	return m, nil
}

func (m *model) onTabEnter() tea.Cmd {
	if m.tab == tabAccounts && !m.accLoaded {
		return m.loadAccounts()
	}
	if m.tab == tabSessions && !m.sessLoaded {
		return m.loadSessions()
	}
	if m.tab == tabMCP {
		m.mcpLoaded = true
		return m.loadMCP()
	}
	if m.tab == tabSetup && m.wiz == nil && !m.setupJobRunning() {
		m.setupStep = m.setupFirstOpen()
		if !m.accLoaded {
			return m.loadAccounts()
		}
	}
	return nil
}

func (m *model) keyContainers(key string) (tea.Model, tea.Cmd) {
	n := len(m.snap.Services)
	var cur *ServiceStatus
	if n > 0 {
		cur = &m.snap.Services[clamp(m.svcCur, n)]
	}
	switch key {
	case "up", "k":
		m.svcCur = clamp(m.svcCur-1, n)
	case "down", "j":
		m.svcCur = clamp(m.svcCur+1, n)
	case "r":
		return m, m.loadSnap()
	case "c":
		m.updates = nil
		return m, m.checkUpdates()
	case "u":
		if cur != nil && !cur.Orphan {
			return m, m.updateService(*cur)
		}
	case "U":
		m.confirm = &confirmState{
			prompt: "Pull + rebuild all images and recreate changed containers? (y/N)",
			yes:    func(m *model) tea.Cmd { return m.updateAll() },
		}
	case "A":
		return m, m.applyConfig()
	case "+", ">":
		return m, m.changeAgents(key, 1)
	case "-", "<":
		key2, n := agentCountKey, agentCount(m.env, agentCountKey)
		if key == "<" {
			key2, n = localAgentCountKey, agentCount(m.env, localAgentCountKey)
		}
		if n == 0 {
			m.setFlash("There is no such agent to remove.", true)
			return m, nil
		}
		m.confirm = &confirmState{
			prompt: "Remove " + agentName(key2, n) + "? Its login and sessions stay in its volumes. (y/N)",
			yes:    func(m *model) tea.Cmd { return m.changeAgents(key, -1) },
		}
	case "R":
		if cur != nil {
			name := cur.Name
			return m, func() tea.Msg {
				return startJobMsg{title: "Restart " + name, steps: restartSteps(name)}
			}
		}
	case "l", "enter":
		if cur != nil {
			name := cur.Name
			return m, func() tea.Msg {
				return startJobMsg{title: "Logs " + name, steps: logsSteps(name)}
			}
		}
	case "D":
		m.confirm = &confirmState{
			prompt: "Stop and remove ALL containers? Login volumes are kept. (y/N)",
			yes: func(m *model) tea.Cmd {
				return func() tea.Msg {
					return startJobMsg{title: "Stop stack", steps: []Step{step("docker", "compose", "down", "--remove-orphans")}, onDone: refreshAfter}
				}
			},
		}
	}
	return m, nil
}

func (m *model) keyAccounts(key string) (tea.Model, tea.Cmd) {
	n := len(m.accounts)
	var cur *Account
	if n > 0 {
		cur = &m.accounts[clamp(m.accCur, n)]
	}
	switch key {
	case "up", "k":
		m.accCur = clamp(m.accCur-1, n)
	case "down", "j":
		m.accCur = clamp(m.accCur+1, n)
	case "r":
		return m, m.loadAccounts()
	case "l":
		if cur != nil && cur.Running {
			return m, m.execInteractive("login "+cur.Service, "compose", "exec", cur.Service, "claude", "auth", "login")
		}
		m.setFlash("container is not running", true)
	case "C":
		if cur != nil && cur.Running {
			return m, m.execInteractive("login "+cur.Service, "compose", "exec", cur.Service, "claude", "auth", "login", "--console")
		}
	case "enter", "s":
		if cur != nil {
			m.tab, m.sessAgent, m.sessCur = tabSessions, cur.Service, 0
			return m, m.loadSessions()
		}
	case "n":
		if cur != nil {
			return m, m.openNewSession(cur.Service, "")
		}
	case "a":
		if cur != nil && cur.Running {
			return m, m.openTerm(cur.Service, "tmux on "+cur.Service,
				"compose", "exec", cur.Service, "bash", "-c", attachScript)
		}
		m.setFlash("container is not running", true)
	case "x":
		if cur != nil && cur.Running && cur.Auth.LoggedIn {
			name := cur.Service
			m.confirm = &confirmState{
				prompt: "Log " + name + " out of Claude? (y/N)",
				yes: func(m *model) tea.Cmd {
					return func() tea.Msg {
						return startJobMsg{title: "Logout " + name, steps: []Step{step("docker", "compose", "exec", "-T", name, "claude", "auth", "logout")}, onDone: func(m *model) tea.Cmd {
							m.showJob = false
							return m.loadAccounts()
						}}
					}
				},
			}
		}
	}
	return m, nil
}

func clamp(i, n int) int {
	if n <= 0 || i < 0 {
		return 0
	}
	if i >= n {
		return n - 1
	}
	return i
}

func fileExists(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}

// brokerAccess is the .env state the web inbox's address and access depend on.
func (m *model) brokerAccess() string {
	return m.envValue("BROKER_BIND") + "|" + m.envValue("BROKER_PORT") + "|" + m.envValue("BROKER_ALLOW") + "|" + m.envValue("BROKER_TOKEN")
}

// applyBrokerAccess restarts a running broker when its address or access
// settings changed since before, so a saved .env takes effect at once (the
// broker reads them only at start).
func (m *model) applyBrokerAccess(before string, inline bool) tea.Cmd {
	if m.brokerAccess() == before || !m.agentRunning("session-broker") {
		return nil
	}
	bind, port := m.envValue("BROKER_BIND"), firstNonEmpty(m.envValue("BROKER_PORT"), "8791")
	allow := firstNonEmpty(m.envValue("BROKER_ALLOW"), "anyone who reaches it")
	return func() tea.Msg {
		return startJobMsg{title: "Apply web inbox access", inline: inline, steps: []Step{
			{Label: "Restarting the session broker", Args: []string{"docker", "compose", "up", "-d", "--no-deps", "session-broker"}},
		}, onDone: func(m *model) tea.Cmd {
			m.showJob = false
			m.setFlash("The web inbox now listens on "+bind+":"+port+" for this machine and "+allow+". W shows the QR code for your phone.", false)
			m.inboxLoaded = false
			return tea.Batch(m.loadSnap(), m.pollInbox())
		}}
	}
}
