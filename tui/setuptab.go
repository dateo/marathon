package main

import (
	"fmt"
	"path/filepath"
	"sort"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
)

// The Setup tab is a Wizard (dateo Design System): four steps named by noun, a
// Stepper on top (done green with a check, current bold, later subtle), one
// question per step, the step's own primary action run in place with named
// progress, and an end state that says what is now true.

const (
	stepConfig = iota
	stepImages
	stepContainers
	stepAccounts
	stepDone
)

var setupStepNames = []string{"Configuration", "Images", "Containers", "Accounts"}

func (m *model) setupDone(step int) bool {
	switch step {
	case stepConfig:
		return m.env != nil && m.envProblems() == 0
	case stepImages:
		if !m.snapLoaded {
			return false
		}
		for _, st := range m.snap.Services {
			if !st.Orphan && st.LocalImageID == "" {
				return false
			}
		}
		return len(m.snap.Services) > 0
	case stepContainers:
		if !m.snapLoaded {
			return false
		}
		for _, st := range m.snap.Services {
			if !st.Orphan && !st.Running() {
				return false
			}
		}
		return len(m.snap.Services) > 0
	case stepAccounts:
		if !m.accLoaded || len(m.accounts) == 0 {
			return false
		}
		for _, a := range m.accounts {
			if !a.Auth.LoggedIn {
				return false
			}
		}
		return true
	}
	return false
}

// setupFirstOpen is the first step that is not done (stepDone when all are).
func (m *model) setupFirstOpen() int {
	for s := stepConfig; s < stepDone; s++ {
		if !m.setupDone(s) {
			return s
		}
	}
	return stepDone
}

func (m *model) setupJobRunning() bool {
	return m.job != nil && m.job.Running && m.job.Inline
}

func (m *model) keySetup(key string) (tea.Model, tea.Cmd) {
	reach := m.setupFirstOpen() // later steps are not reachable yet
	switch key {
	case "b":
		if m.setupStep > stepConfig {
			m.setupStep--
		}
		return m, nil
	case "n":
		if m.setupStep < reach && m.setupStep < stepDone {
			m.setupStep++
		} else if !m.setupDone(m.setupStep) {
			m.setFlash("Finish this step first: "+setupStepNames[m.setupStep]+".", true)
		}
		return m, nil
	case "w":
		return m, m.openConfigGuide()
	case "m":
		if m.setupJobRunning() {
			return m, nil
		}
		return m, func() tea.Msg {
			return startJobMsg{title: "Smoke test", inline: true,
				steps: []Step{{Label: "Checking MCP servers, tools and skills", Args: []string{"./scripts/smoke.sh"}}}}
		}
	case "o":
		if m.job != nil {
			m.showJob = true
		}
		return m, nil
	}

	switch m.setupStep {
	case stepConfig:
		if key == "enter" {
			return m, m.openConfigGuide()
		}
		if key == "e" {
			m.tab = tabEnv
		}
	case stepImages:
		if key == "enter" && !m.setupJobRunning() {
			return m, m.jobWithClaude("Build and pull images", func(env []string) []Step {
				return []Step{
					agentsConfigStep(),
					{Label: "Pulling images", Args: []string{"docker", "compose", "pull", "--ignore-buildable"}},
					{Label: "Building images", Args: []string{"docker", "compose", "build"}, Env: env},
				}
			}, func(m *model) tea.Cmd { return refreshAfter(m) }, true)
		}
	case stepContainers:
		if key == "enter" && !m.setupJobRunning() {
			return m, m.jobWithClaude("Start the stack", func(env []string) []Step {
				return []Step{{Label: "Starting containers", Args: []string{"./scripts/up.sh"}, Env: env}}
			}, func(m *model) tea.Cmd { return refreshAfter(m) }, true)
		}
	case stepAccounts:
		n := len(m.accounts)
		switch key {
		case "up", "k":
			m.setupAgent = clamp(m.setupAgent-1, n)
		case "down", "j":
			m.setupAgent = clamp(m.setupAgent+1, n)
		case "enter", "C":
			if n == 0 {
				return m, nil
			}
			a := m.accounts[clamp(m.setupAgent, n)]
			if !a.Running {
				m.setFlash(a.Service+" is not running. Go back to Containers (b) and start the stack.", true)
				return m, nil
			}
			args := []string{"compose", "exec", a.Service, "claude", "auth", "login"}
			if key == "C" {
				args = append(args, "--console")
			}
			return m, m.execInteractive("login "+a.Service, args...)
		case "r":
			return m, m.loadAccounts()
		}
	case stepDone:
		if key == "4" {
			m.tab = tabInbox
		}
	}
	return m, nil
}

func (m *model) openConfigGuide() tea.Cmd {
	m.wiz = newWizard(m.stack.Root, m.env, min(m.w-4, 110))
	m.wiz.form = m.wiz.form.WithHeight(m.bodyHeight())
	return m.wiz.form.Init()
}

// ---- view ---------------------------------------------------------------------------------------

func (m *model) viewStepper() string {
	var parts []string
	for i, name := range setupStepNames {
		label := fmt.Sprintf("%d %s", i+1, name)
		switch {
		case i == m.setupStep:
			parts = append(parts, boldStyle.Underline(true).Render(label))
		case m.setupDone(i):
			parts = append(parts, okStyle.Render("✓ "+label))
		default:
			parts = append(parts, dimStyle.Render(label))
		}
	}
	return strings.Join(parts, dimStyle.Render("  ·  "))
}

// primary renders the step's one primary action: its key and what it does.
func primary(key, label string) string {
	return badgeInfo.Bold(true).Render(key) + " " + boldStyle.Render(label)
}

// actions: while a step is open its own action is primary; once it is done,
// Next is primary and the action stays available to run again.
func actions(done bool, action, next string, extra ...string) string {
	if done {
		keys := append([]string{"enter", strings.ToLower(action[:1]) + action[1:] + " again"}, extra...)
		return primary("n", next) + "   " + help(keys...) + "\n"
	}
	return primary("enter", action) + "   " + help(extra...) + "\n"
}

func (m *model) viewSetup() string {
	if m.wiz != nil {
		return m.wiz.form.View()
	}
	var b strings.Builder
	b.WriteString(titleStyle.Render("Set up the stack") + "\n")
	b.WriteString(m.viewStepper() + "\n")
	b.WriteString(lipglossRule(m.w) + "\n")

	switch m.setupStep {
	case stepConfig:
		m.viewSetupConfig(&b)
	case stepImages:
		m.viewSetupImages(&b)
	case stepContainers:
		m.viewSetupContainers(&b)
	case stepAccounts:
		m.viewSetupAccounts(&b)
	default:
		m.viewSetupDone(&b)
	}
	b.WriteString(m.viewSetupJob())
	return b.String()
}

func question(b *strings.Builder, q, answer string, done bool) {
	b.WriteString(boldStyle.Render(q) + "\n")
	if done {
		b.WriteString(okStyle.Render("✓ "+answer) + "\n\n")
	} else {
		b.WriteString(mutedStyle.Render(answer) + "\n\n")
	}
}

func fact(b *strings.Builder, label, value string) {
	b.WriteString("  " + mutedStyle.Render(pad(label, 24)) + value + "\n")
}

func (m *model) viewSetupConfig(b *strings.Builder) {
	if m.env == nil {
		question(b, "Is the stack configured?", "Not yet: there is no .env. The guide asks for each value and writes it.", false)
		b.WriteString(primary("enter", "Run the configuration guide") + "\n")
		return
	}
	problems := m.envProblems()
	done := problems == 0
	answer := "Yes. Every value in .env is set and every path exists."
	if !done {
		answer = fmt.Sprintf("Not yet: %s %s attention.", plural(problems, "value"), map[bool]string{true: "needs", false: "need"}[problems == 1])
	}
	question(b, "Is the stack configured?", answer, done)
	fact(b, "Registry for Docker Hub", firstNonEmpty(m.envValue("DOCKER_REGISTRY"), "docker.io (default)"))
	fact(b, "Agents", fmt.Sprintf("%d, and %d on the local model", agentCount(m.env, agentCountKey), agentCount(m.env, localAgentCountKey)))
	fact(b, "Shared repositories", m.envValue("SHARED_REPOS_DIR"))
	fact(b, "GitLab", m.envValue("GITLAB_API_URL"))
	fact(b, "Sentry", m.envValue("SENTRY_BASE_URL"))
	fact(b, "SonarQube", m.envValue("SONARQUBE_URL"))
	if !done {
		b.WriteString("\n")
		shown := 0
		for _, r := range m.envRows() {
			v, _ := m.env.Get(r.key)
			p := Validate(m.stack.Root, r.key, v)
			if !r.present {
				p = "missing"
			}
			if p == "" || shown >= 6 {
				continue
			}
			shown++
			b.WriteString("  " + errStyle.Render("✗ "+pad(r.key, 30)) + mutedStyle.Render(capitalize(p)) + "\n")
		}
	}
	b.WriteString("\n" + actions(done, "Run the configuration guide", "Next: Images", "e", "edit single values"))
}

func (m *model) viewSetupImages(b *strings.Builder) {
	done := m.setupDone(stepImages)
	reg := firstNonEmpty(m.envValue("DOCKER_REGISTRY"), "docker.io")
	answer := "Yes. Every image is on this machine."
	if !done {
		answer = "Not yet. Pulling and building takes a few minutes the first time. Docker Hub images come through " + reg + "."
	}
	question(b, "Are all images built and pulled?", answer, done)
	type row struct{ ref, src, state string }
	seen := map[string]bool{}
	var rows []row
	for _, st := range m.snap.Services {
		if st.Orphan || seen[st.Image] {
			continue
		}
		seen[st.Image] = true
		src := "Pulled"
		if st.Buildable {
			rel, _ := filepath.Rel(m.stack.Root, st.Dockerfile)
			src = "Built from " + rel
		}
		state := okStyle.Render("✓ Present")
		if st.LocalImageID == "" {
			state = errStyle.Render("✗ Missing")
		} else if m.updates != nil && m.updates.PerImage[st.Image].Update {
			state = warnStyle.Render("↑ Update available")
		}
		rows = append(rows, row{st.Image, src, state})
	}
	sort.Slice(rows, func(i, j int) bool { return rows[i].ref < rows[j].ref })
	b.WriteString("  " + headerStyle.Render(pad("Image", 50)+pad("Source", 34)+"State") + "\n")
	for _, r := range rows {
		b.WriteString("  " + pad(r.ref, 50) + mutedStyle.Render(pad(r.src, 34)) + r.state + "\n")
	}
	b.WriteString("\n" + actions(done, "Build and pull images", "Next: Containers", "b", "back"))
}

func (m *model) viewSetupContainers(b *strings.Builder) {
	done := m.setupDone(stepContainers)
	running, total := 0, 0
	for _, st := range m.snap.Services {
		if !st.Orphan {
			total++
			if st.Running() {
				running++
			}
		}
	}
	answer := fmt.Sprintf("Yes. All %d containers are running.", total)
	if !done {
		answer = fmt.Sprintf("Not yet: %d of %d are running. Starting keeps every agent's login.", running, total)
	}
	question(b, "Are all containers running?", answer, done)
	b.WriteString("  " + headerStyle.Render(pad("Service", 24)+pad("State", 16)+"Status") + "\n")
	for _, st := range m.snap.Services {
		if st.Orphan {
			continue
		}
		name := "  " + st.Name
		if st.Agent {
			name = m.agentChip(st.Name)
		}
		b.WriteString("  " + pad(name, 24) + pad(stateCell(st), 16) + dimStyle.Render(st.Status) + "\n")
	}
	b.WriteString("\n" + actions(done, "Start the stack", "Next: Accounts", "b", "back"))
}

func (m *model) viewSetupAccounts(b *strings.Builder) {
	done := m.setupDone(stepAccounts)
	logged := 0
	for _, a := range m.accounts {
		if a.Auth.LoggedIn {
			logged++
		}
	}
	answer := "Yes. Every agent has its own Claude login."
	if !done {
		answer = fmt.Sprintf("Not yet: %d of %d logged in. Each agent keeps its own login in its volume; the login opens a URL to confirm in your browser.", logged, len(m.accounts))
	}
	question(b, "Is every agent logged in to Claude?", answer, done)
	if !m.accLoaded {
		b.WriteString("  " + m.spin.View() + mutedStyle.Render(" Asking each agent for its account…") + "\n")
		return
	}
	cur := clamp(m.setupAgent, len(m.accounts))
	for i, a := range m.accounts {
		var state string
		switch {
		case !a.Running:
			state = errStyle.Render("■ Not running")
		case a.Auth.LoggedIn:
			state = okStyle.Render("● Logged in") + mutedStyle.Render(" as "+firstNonEmpty(a.Identity.Email, a.Auth.Email))
		default:
			state = warnStyle.Render("○ Not logged in")
		}
		line := m.agentChip(a.Service) + "   " + state
		if i == cur {
			b.WriteString(selStyle.Render("› "+pad(line, m.w-6)) + "\n")
		} else {
			b.WriteString("  " + line + "\n")
		}
	}
	name := ""
	if len(m.accounts) > 0 {
		name = m.accounts[cur].Service
	}
	if done {
		b.WriteString("\n" + primary("n", "Finish") + "   " + help("enter", "log in "+name+" again", "↑↓", "agent", "r", "refresh", "b", "back") + "\n")
	} else {
		b.WriteString("\n" + primary("enter", "Log in "+name) + "   " + help("C", "with the Console", "↑↓", "agent", "r", "refresh", "b", "back") + "\n")
	}
}

func (m *model) viewSetupDone(b *strings.Builder) {
	running := 0
	for _, st := range m.snap.Services {
		if st.Running() {
			running++
		}
	}
	b.WriteString(okStyle.Render("✓ The stack is ready") + "\n\n")
	fact(b, "Agents logged in", fmt.Sprint(len(m.accounts)))
	fact(b, "Containers running", fmt.Sprint(running))
	fact(b, "Images from", firstNonEmpty(m.envValue("DOCKER_REGISTRY"), "docker.io"))
	fact(b, "Inbox", "published on "+firstNonEmpty(m.envValue("BROKER_BIND"), "127.0.0.1")+":"+firstNonEmpty(m.envValue("BROKER_PORT"), "8791"))
	if allow := m.envValue("BROKER_ALLOW"); allow != "" {
		fact(b, "Allowed devices", "this machine and "+allow)
	}
	b.WriteString("\n" + primary("m", "Check MCP servers and skills") + "   " + help("W", "QR code for your phone", "4", "open the inbox", "w", "configuration guide", "b", "back") + "\n")
}

// viewSetupJob shows the running or last inline operation: named steps and the
// latest output, in place (LoadingStates: progress with named steps).
func (m *model) viewSetupJob() string {
	j := m.job
	if j == nil || !j.Inline {
		return ""
	}
	var b strings.Builder
	b.WriteString("\n")
	label := j.Title
	if j.Index < len(j.Labels) && j.Labels[j.Index] != "" {
		label = j.Labels[j.Index]
	}
	stepOf := ""
	if len(j.Labels) > 1 {
		stepOf = fmt.Sprintf("Step %d of %d: ", j.Index+1, len(j.Labels))
	}
	switch {
	case j.Running:
		b.WriteString(m.spin.View() + " " + boldStyle.Render(stepOf+label+"…") + dimStyle.Render("  o shows the full output") + "\n")
	case j.Err != nil:
		b.WriteString(errStyle.Render("✗ "+stepOf+label+" stopped: "+j.Err.Error()+".") + mutedStyle.Render(" Fix the cause shown below, then press enter to try again.") + "\n")
	default:
		b.WriteString(okStyle.Render("✓ "+j.Title+" finished.") + "\n")
		return b.String()
	}
	lines := j.Lines
	if len(lines) > 6 {
		lines = lines[len(lines)-6:]
	}
	var out strings.Builder
	for i, l := range lines {
		if i > 0 {
			out.WriteString("\n")
		}
		out.WriteString(dimStyle.Render(truncate(l, m.w-8)))
	}
	b.WriteString(panelStyle.BorderForeground(tBorder).Width(m.w - 4).Render(out.String()))
	return b.String()
}

func (m *model) setupHelp() string {
	if m.wiz != nil {
		return help("enter", "next", "shift+tab", "back", "esc", "leave the guide")
	}
	step := ""
	if m.setupStep < stepDone {
		step = mutedStyle.Render(fmt.Sprintf("Step %d of %d", m.setupStep+1, len(setupStepNames))) + helpStyle.Render("  ·  ")
	}
	return step + help("b", "back", "n", "next", "o", "full output") + helpStyle.Render("  ·  ") + help("1-6", "tabs", "q", "quit")
}

func lipglossRule(w int) string {
	return lipgloss.NewStyle().Foreground(tBorder).Render(strings.Repeat("─", max(0, w)))
}
