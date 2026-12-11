package main

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
)

// inboxForm is the answer form for one item: deny reason, question answers
// or the reply to an idle session (one field per open point + next prompt).
type inboxForm struct {
	itemID     string
	kind       string
	inputs     []textinput.Model
	labels     []string
	focus      int
	selections [][]bool // question: [question][option]
	question   int      // question: which question the number keys act on
}

type (
	inboxMsg struct {
		items   []InboxItem
		version int64
		err     error
		client  string // base URL the poll used
	}
	inboxActionMsg struct {
		item InboxItem
		name string
		err  error
	}
	inboxRetryMsg struct{}
)

// ---- polling -----------------------------------------------------------------------

func (m *model) pollInbox() tea.Cmd {
	if m.inboxPolling {
		return nil
	}
	c, problem := m.brokerClient()
	if c == nil {
		m.inboxErr = problem
		return nil
	}
	m.inboxPolling = true
	since := m.inboxVersion
	wait := 25
	if !m.inboxLoaded {
		since, wait = 0, 0
	}
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 35*time.Second)
		defer cancel()
		items, version, err := c.Inbox(ctx, since, wait)
		return inboxMsg{items: items, version: version, err: err, client: c.base}
	}
}

func (m *model) handleInboxMsg(msg inboxMsg) tea.Cmd {
	m.inboxPolling = false
	if msg.err != nil {
		m.inboxErr = "The session broker at " + msg.client + " does not answer (" + msg.err.Error() + "). Requests still appear in the terminals."
		m.inboxLoaded = false
		return tea.Tick(3*time.Second, func(time.Time) tea.Msg { return inboxRetryMsg{} })
	}
	prev := len(m.inbox)
	m.inboxErr, m.inboxLoaded = "", true
	m.inbox, m.inboxVersion = msg.items, msg.version
	m.inboxCur = clamp(m.inboxCur, len(m.inbox))
	if f := m.inboxForm; f != nil && m.inboxItem(f.itemID) == nil {
		m.inboxForm = nil
		m.setFlash("That request was answered in the terminal.", false)
	}
	if len(m.inbox) > prev && m.tab != tabInbox {
		m.setFlash(fmt.Sprintf("Inbox: %d waiting. Press 4 to open it.", len(m.inbox)), false)
	}
	return m.pollInbox()
}

func (m *model) inboxItem(id string) *InboxItem {
	for i := range m.inbox {
		if m.inbox[i].ID == id {
			return &m.inbox[i]
		}
	}
	return nil
}

func (m *model) currentInboxItem() *InboxItem {
	if len(m.inbox) == 0 {
		return nil
	}
	return &m.inbox[clamp(m.inboxCur, len(m.inbox))]
}

func (m *model) sendAction(it InboxItem, name string, ctx map[string]any) tea.Cmd {
	c, problem := m.brokerClient()
	if c == nil {
		m.setFlash(problem, true)
		return nil
	}
	return func() tea.Msg {
		cctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		return inboxActionMsg{item: it, name: name, err: c.Action(cctx, it, name, ctx)}
	}
}

func (m *model) handleInboxAction(msg inboxActionMsg) tea.Cmd {
	if msg.err != nil {
		m.setFlash(fmt.Sprintf("Could not send “%s”: %s.", actionLabel(msg.name), msg.err.Error()), true)
		return nil
	}
	m.inboxForm = nil
	done := map[string]string{"allow": "Allowed", "allow_always": "Allowed, and the agent remembers the rule", "deny": "Denied",
		"answer": "Answer sent", "release": "Question handed to the terminal", "reply": "Reply sent", "dismiss": "Dismissed"}[msg.name]
	m.setFlash(fmt.Sprintf("%s: %s.", firstNonEmpty(done, actionLabel(msg.name)), msg.item.Agent), false)
	return nil
}

// ---- keys -----------------------------------------------------------------------

func (m *model) keyInbox(key string) (tea.Model, tea.Cmd) {
	n := len(m.inbox)
	switch key {
	case "up", "k":
		m.inboxCur = clamp(m.inboxCur-1, n)
		return m, nil
	case "down", "j":
		m.inboxCur = clamp(m.inboxCur+1, n)
		return m, nil
	case "b":
		m.bindChoices = bindChoices()
		m.bindCur = 0
		for i, c := range m.bindChoices {
			if c.addr == firstNonEmpty(m.envValue("BROKER_BIND"), "127.0.0.1") {
				m.bindCur = i
			}
		}
		m.bindPicker = true
		return m, nil
	case "r":
		m.inboxLoaded = false
		return m, m.pollInbox()
	case "w":
		m.webPanel = true
		return m, nil
	}
	it := m.currentInboxItem()
	if it == nil {
		return m, nil
	}
	switch key {
	case "g":
		if it.Pane == "" {
			m.setFlash("This session does not run in tmux, so it cannot be opened from here.", true)
			return m, nil
		}
		return m, m.openTerm(it.Agent, "session on "+it.Agent, "compose", "exec", it.Agent, "bash", "-c", gotoPaneScript, "goto", it.Pane)
	}
	switch it.Kind {
	case "permission":
		switch key {
		case "a":
			return m, m.sendAction(*it, "allow", nil)
		case "A":
			if len(it.Suggestions) == 0 {
				m.setFlash("The agent offered no rule to remember for this request. Press a to allow it once.", true)
				return m, nil
			}
			return m, m.sendAction(*it, "allow_always", nil)
		case "d", "enter":
			return m, m.openForm(*it, key == "enter")
		case "D":
			return m, m.sendAction(*it, "deny", map[string]any{"reason": ""})
		}
	case "question":
		switch key {
		case "enter":
			return m, m.openForm(*it, false)
		case "t":
			return m, m.sendAction(*it, "release", nil)
		}
	case "dialog":
		if n, err := strconv.Atoi(key); err == nil && n >= 1 && n <= len(it.Choices) {
			return m, m.sendAction(*it, "choose", map[string]any{"choice": it.Choices[n-1]})
		}
		if key == "t" || key == "x" {
			return m, m.sendAction(*it, "dismiss", nil)
		}
	case "idle", "interrupted":
		switch key {
		case "enter", "R", "c":
			return m, m.openForm(*it, false)
		case "x":
			return m, m.sendAction(*it, "dismiss", nil)
		}
	case "ask":
		switch {
		case it.AskKind == "confirm" && (key == "y" || key == "n"):
			return m, m.sendAction(*it, "answer", map[string]any{"value": key == "y"})
		case it.AskKind != "confirm" && key == "enter":
			return m, m.openForm(*it, false)
		}
	}
	return m, nil
}

func actionLabel(name string) string {
	return map[string]string{"allow": "Allow", "allow_always": "Always allow", "deny": "Deny", "answer": "Send answer",
		"release": "Answer in the terminal", "reply": "Send to the agent", "continue": "Continue the task", "dismiss": "Dismiss"}[name]
}

func newInput(placeholder string, width int) textinput.Model {
	ti := textinput.New()
	ti.Prompt = "› "
	ti.Placeholder = placeholder
	ti.Width = width
	ti.CharLimit = 4000
	return ti
}

// openForm prepares the answer form; allowMenu: enter on a permission opens
// the deny reason only after a, A, d are not wanted (kept for symmetry).
func (m *model) openForm(it InboxItem, _ bool) tea.Cmd {
	w := max(20, m.w-24)
	f := &inboxForm{itemID: it.ID, kind: it.Kind}
	switch it.Kind {
	case "permission":
		f.inputs = []textinput.Model{newInput("Use the staging database instead…", w)}
		f.labels = []string{"Deny reason"}
	case "question":
		for _, q := range it.Questions {
			f.selections = append(f.selections, make([]bool, len(q.Options)))
			f.inputs = append(f.inputs, newInput("Your own answer…", w))
			f.labels = append(f.labels, "Other")
		}
		f.focus = -1 // number keys pick options until a text field is focused
	case "idle":
		for i, o := range it.OpenItems {
			label, ph := fmt.Sprintf("%d. %s", i+1, o), "Leave empty to skip…"
			if i < len(it.OpenPoints) && len(it.OpenPoints[i].Options) > 0 {
				p := it.OpenPoints[i]
				var opts []string
				for j, op := range p.Options {
					opts = append(opts, fmt.Sprintf("%d %s", j+1, op))
				}
				label = fmt.Sprintf("%d. %s  [%s]", i+1, p.Text, strings.Join(opts, " / "))
				ph = "A number picks an option; anything else is your answer…"
			}
			f.inputs = append(f.inputs, newInput(ph, w))
			f.labels = append(f.labels, label)
		}
		f.inputs = append(f.inputs, newInput("Continue with the migration…", w))
		f.labels = append(f.labels, "Next prompt")
	case "interrupted":
		f.inputs = []textinput.Model{newInput("Optional, e.g. skip the rollout check and just report the state…", w)}
		f.labels = []string{"Add to the instruction (enter sends: continue the task)"}
	case "ask":
		switch it.AskKind {
		case "choice":
			f.selections = [][]bool{make([]bool, len(it.Options))}
			f.focus = -1
		case "form":
			for _, fd := range it.Fields {
				label, hint := fd.Label, "…"
				switch {
				case fd.Type == "boolean":
					hint = "yes or no"
				case len(fd.Enum) > 0:
					hint = strings.Join(fd.Enum, ", ")
				case fd.Type == "number" || fd.Type == "integer":
					hint = "a number"
				}
				if fd.Required {
					label += " (required)"
				}
				f.inputs = append(f.inputs, newInput(hint, w))
				f.labels = append(f.labels, label)
			}
		default:
			f.inputs = []textinput.Model{newInput("Your answer…", w)}
			f.labels = []string{"Your answer"}
		}
	}
	m.inboxForm = f
	if f.focus >= 0 && len(f.inputs) > 0 {
		return f.inputs[0].Focus()
	}
	return nil
}

func (m *model) handleInboxFormKey(k tea.KeyMsg) (tea.Model, tea.Cmd) {
	f := m.inboxForm
	it := m.inboxItem(f.itemID)
	if it == nil {
		m.inboxForm = nil
		return m, nil
	}
	key := k.String()
	focusInput := func(i int) tea.Cmd {
		for j := range f.inputs {
			f.inputs[j].Blur()
		}
		f.focus = i
		if i >= 0 && i < len(f.inputs) {
			return f.inputs[i].Focus()
		}
		return nil
	}
	switch key {
	case "esc":
		m.inboxForm = nil
		return m, nil
	case "ctrl+s":
		return m, m.submitForm(*it)
	}

	switch f.kind {
	case "permission":
		if key == "enter" {
			return m, m.submitForm(*it)
		}
	case "question":
		if f.focus < 0 { // choosing options
			switch {
			case key == "left" || key == "shift+tab":
				f.question = clamp(f.question-1, len(f.selections))
				return m, nil
			case key == "right" || key == "tab":
				f.question = clamp(f.question+1, len(f.selections))
				return m, nil
			case key == "o":
				return m, focusInput(f.question)
			case key == "enter":
				return m, m.submitForm(*it)
			case len(key) == 1 && key[0] >= '1' && key[0] <= '9':
				q := f.question
				opt := int(key[0] - '1')
				if opt < len(f.selections[q]) {
					if !it.Questions[q].MultiSelect {
						for i := range f.selections[q] {
							f.selections[q][i] = false
						}
					}
					f.selections[q][opt] = !f.selections[q][opt]
					if !it.Questions[q].MultiSelect && q+1 < len(f.selections) {
						f.question++ // single choice made: move on
					}
				}
				return m, nil
			}
			return m, nil
		}
		if key == "enter" || key == "tab" {
			return m, focusInput(-1) // back to picking
		}
	case "ask":
		if it.AskKind == "choice" {
			switch {
			case key == "enter":
				return m, m.submitForm(*it)
			case len(key) == 1 && key[0] >= '1' && key[0] <= '9':
				if opt := int(key[0] - '1'); opt < len(f.selections[0]) {
					for i := range f.selections[0] {
						f.selections[0][i] = i == opt
					}
				}
			}
			return m, nil
		}
		switch key {
		case "tab", "down":
			return m, focusInput((f.focus + 1) % len(f.inputs))
		case "shift+tab", "up":
			return m, focusInput((f.focus - 1 + len(f.inputs)) % len(f.inputs))
		case "enter":
			if f.focus == len(f.inputs)-1 {
				return m, m.submitForm(*it)
			}
			return m, focusInput(f.focus + 1)
		}
	case "idle", "interrupted":
		switch key {
		case "tab", "down":
			return m, focusInput((f.focus + 1) % len(f.inputs))
		case "shift+tab", "up":
			return m, focusInput((f.focus - 1 + len(f.inputs)) % len(f.inputs))
		case "enter":
			if f.focus == len(f.inputs)-1 {
				return m, m.submitForm(*it)
			}
			return m, focusInput(f.focus + 1)
		}
	}
	if f.focus >= 0 && f.focus < len(f.inputs) {
		var cmd tea.Cmd
		f.inputs[f.focus], cmd = f.inputs[f.focus].Update(k)
		return m, cmd
	}
	return m, nil
}

func (m *model) submitForm(it InboxItem) tea.Cmd {
	f := m.inboxForm
	switch f.kind {
	case "permission":
		return m.sendAction(it, "deny", map[string]any{"reason": f.inputs[0].Value()})
	case "question":
		var answers []any
		var other []any
		for q, sel := range f.selections {
			var picked []any
			for i, on := range sel {
				if on {
					picked = append(picked, it.Questions[q].Options[i].Label)
				}
			}
			if len(picked) == 0 && strings.TrimSpace(f.inputs[q].Value()) == "" {
				f.question = q
				m.setFlash("Question "+fmt.Sprint(q+1)+" has no answer yet. Pick one with the number keys or press o for your own.", true)
				return nil
			}
			answers = append(answers, picked)
			other = append(other, f.inputs[q].Value())
		}
		return m.sendAction(it, "answer", map[string]any{"answers": answers, "other": other})
	case "idle":
		var open []any
		for i := range it.OpenItems {
			v := strings.TrimSpace(f.inputs[i].Value())
			// "2" picks the second option of a yes/no or choice point.
			if n, err := strconv.Atoi(v); err == nil && i < len(it.OpenPoints) && n >= 1 && n <= len(it.OpenPoints[i].Options) {
				v = it.OpenPoints[i].Options[n-1]
			}
			open = append(open, v)
		}
		return m.sendAction(it, "reply", map[string]any{"open": open, "prompt": f.inputs[len(f.inputs)-1].Value()})
	case "interrupted":
		return m.sendAction(it, "continue", map[string]any{"prompt": f.inputs[0].Value()})
	case "ask":
		switch it.AskKind {
		case "choice":
			for i, on := range f.selections[0] {
				if on {
					return m.sendAction(it, "answer", map[string]any{"value": it.Options[i].ID})
				}
			}
			m.setFlash("Pick an option with the number keys first.", true)
			return nil
		case "form":
			values := map[string]any{}
			for i, fd := range it.Fields {
				v := strings.TrimSpace(f.inputs[i].Value())
				if fd.Type == "boolean" && v != "" {
					switch strings.ToLower(v) {
					case "y", "yes", "j", "ja", "true", "1":
						v = "true"
					case "n", "no", "nein", "false", "0":
						v = "false"
					default:
						m.setFlash(fd.Label+": answer yes or no.", true)
						return nil
					}
				}
				values[fd.ID] = v
			}
			return m.sendAction(it, "answer", map[string]any{"value": values})
		default:
			if strings.TrimSpace(f.inputs[0].Value()) == "" {
				m.setFlash("Write an answer first.", true)
				return nil
			}
			return m.sendAction(it, "answer", map[string]any{"value": f.inputs[0].Value()})
		}
	}
	return nil
}

// ---- interface picker --------------------------------------------------------------

func (m *model) handleBindKey(key string) (tea.Model, tea.Cmd) {
	switch key {
	case "esc", "q":
		m.bindPicker = false
	case "up", "k":
		m.bindCur = clamp(m.bindCur-1, len(m.bindChoices))
	case "down", "j":
		m.bindCur = clamp(m.bindCur+1, len(m.bindChoices))
	case "enter":
		m.bindPicker = false
		if m.env == nil {
			m.setFlash("There is no .env yet. Run the setup guide first (tab 6).", true)
			return m, nil
		}
		choice := m.bindChoices[clamp(m.bindCur, len(m.bindChoices))]
		m.env.Set("BROKER_BIND", choice.addr)
		if m.envValue("BROKER_PORT") == "" {
			m.env.Set("BROKER_PORT", "8791")
		}
		if t := m.envValue("BROKER_TOKEN"); t == "" || isPlaceholder(t) {
			m.env.Set("BROKER_TOKEN", randomHex(32))
		}
		if err := m.env.Save(); err != nil {
			m.setFlash("Could not save .env: "+err.Error()+". The broker keeps its current address.", true)
			return m, nil
		}
		m.dirty, m.inboxLoaded = false, false
		return m, func() tea.Msg {
			return startJobMsg{title: "Publish the inbox on " + choice.addr, steps: []Step{
				step("docker", "compose", "up", "-d", "--no-deps", "--build", "session-broker"),
			}, onDone: func(m *model) tea.Cmd {
				m.showJob = false
				m.setFlash("The inbox is published on "+choice.addr+":"+firstNonEmpty(m.envValue("BROKER_PORT"), "8791")+".", false)
				return tea.Batch(m.loadSnap(), m.pollInbox())
			}}
		}
	}
	return m, nil
}

// gotoPaneScript focuses a tmux pane and attaches to its session.
const gotoPaneScript = `p=$1
s=$(tmux display-message -p -t "$p" '#{session_name}') || { echo "pane $p is gone"; sleep 3; exit 1; }
tmux select-window -t "$p" && tmux select-pane -t "$p"
exec tmux attach -t "$s"`

// ---- view -----------------------------------------------------------------------------

// kindIcon is the item's StatusBadge: a dot in the state colour and a word.
func kindIcon(it InboxItem) string {
	if it.Kind == "idle" && it.Background > 0 {
		return brandStyle.Render("◔ Background")
	}
	if it.Kind == "idle" && len(it.OpenItems) > 0 {
		return warnStyle.Render(pad(fmt.Sprintf("◆ %d open", len(it.OpenItems)), 12))
	}
	switch it.Kind {
	case "permission":
		return warnStyle.Render("● Decision  ")
	case "question", "ask":
		return brandStyle.Render("● Question  ")
	case "interrupted":
		return errStyle.Render("■ Interrupted")
	case "dialog":
		return warnStyle.Render("● Startup ? ")
	}
	return okStyle.Render("○ Idle      ")
}

func (m *model) viewInbox(height int) string {
	if m.bindPicker {
		return m.viewBindPicker()
	}
	if m.webPanel {
		return m.viewWebPanel()
	}
	var b strings.Builder
	bind := firstNonEmpty(m.envValue("BROKER_BIND"), "127.0.0.1")
	port := firstNonEmpty(m.envValue("BROKER_PORT"), "8791")
	switch {
	case m.inboxErr != "":
		b.WriteString(errStyle.Render(" ✗ "+truncate(m.inboxErr, m.w-44)) + dimStyle.Render("  Press b to publish it or r to retry.") + "\n")
	case !m.inboxLoaded:
		b.WriteString(" " + m.spin.View() + dimStyle.Render(" Connecting to the session broker…") + "\n")
	default:
		pub := okStyle.Render("● Connected") + dimStyle.Render(" · published on "+bind+":"+port+" (this machine only)")
		if bind != "127.0.0.1" {
			pub = warnStyle.Render("● Connected") + warnStyle.Render(" · published on "+bind+":"+port+", reachable from the network")
		}
		b.WriteString(" " + pub + dimStyle.Render("  Press b to change the interface.") + "\n")
	}
	if len(m.inbox) == 0 {
		b.WriteString("\n  " + boldStyle.Render("No waiting requests") + "\n  " + mutedStyle.Render(
			"Permission prompts, questions and finished sessions with their “Still open:” points from all agents appear here.\n"+
				"  They need the agent image with the inbox hooks: rebuild the agents once from the Containers tab (u)."))
		return b.String()
	}

	listW := min(72, m.w*45/100)
	if m.w < 110 {
		listW = m.w - 2
	}
	var list strings.Builder
	cur := clamp(m.inboxCur, len(m.inbox))
	listH := max(3, height-3)
	if m.w < 110 {
		listH = min(listH, len(m.inbox), 8)
	}
	start, end := window(cur, len(m.inbox), listH)
	for i := start; i < end; i++ {
		it := m.inbox[i]
		status := ""
		switch it.Status {
		case "sending":
			status = warnStyle.Render(" Sending…")
		case "failed":
			status = errStyle.Render(" ✗ Not delivered")
		}
		line := kindIcon(it) + "  " + m.agentChip(it.Agent) + "  " + dimStyle.Render(pad(dur(time.Since(it.Created)), 9)) +
			truncate(it.Summary, max(5, listW-38)) + status
		if i == cur {
			line = selStyle.Render("› " + pad(line, listW-2))
		} else {
			line = "  " + line
		}
		list.WriteString(line + "\n")
	}
	detail := m.viewInboxDetail(m.inbox[cur], max(30, m.w-listW-4))
	if m.w < 110 {
		b.WriteString(list.String() + detail)
	} else {
		b.WriteString(lipgloss.JoinHorizontal(lipgloss.Top, lipgloss.NewStyle().Width(listW).Render(list.String()), " ", detail))
	}
	return b.String()
}

func (m *model) viewInboxDetail(it InboxItem, width int) string {
	var d strings.Builder
	f := m.inboxForm
	if f != nil && f.itemID != it.ID {
		f = nil
	}
	inner := width - 4
	where := it.Cwd
	if it.Pane != "" {
		where += "  ·  tmux " + it.Pane
	}
	d.WriteString(dimStyle.Render(truncate(where, inner)) + "\n")
	switch it.Kind {
	case "permission":
		d.WriteString(boldStyle.Render(it.Agent+" wants to use "+it.Tool) + "\n" + truncate(it.Summary, inner) + "\n")
		if it.Detail != "" {
			lines := strings.Split(it.Detail, "\n")
			if len(lines) > 12 {
				lines = append(lines[:12], fmt.Sprintf("… %d more lines", len(lines)-12))
			}
			for _, l := range lines {
				style := lipgloss.NewStyle()
				if strings.HasPrefix(l, "+ ") {
					style = okStyle
				} else if strings.HasPrefix(l, "- ") {
					style = errStyle
				}
				d.WriteString(style.Render(truncate("  "+l, inner)) + "\n")
			}
		}
		if f != nil {
			d.WriteString("\n" + f.labels[0] + "\n" + f.inputs[0].View() + "\n")
			d.WriteString(help("enter", "deny", "esc", "back"))
		} else {
			keys := []string{"a", "allow"}
			if len(it.Suggestions) > 0 {
				keys = append(keys, "A", "always allow")
			}
			keys = append(keys, "d", "deny with reason", "D", "deny", "g", "go to session")
			d.WriteString("\n" + help(keys...))
		}
	case "question":
		d.WriteString(boldStyle.Render(it.Agent+" asks") + "\n")
		if it.Deadline != nil {
			d.WriteString(dimStyle.Render("The terminal asks in "+until(*it.Deadline)+" if nobody answers here.") + "\n")
		}
		for q, qu := range it.Questions {
			marker := "  "
			if f != nil && f.focus < 0 && f.question == q {
				marker = keyStyle.Render("› ")
			}
			multi := ""
			if qu.MultiSelect {
				multi = dimStyle.Render(" (several)")
			}
			d.WriteString("\n" + marker + boldStyle.Render(truncate(qu.Question, inner-14)) + multi + "\n")
			for i, o := range qu.Options {
				box := "○"
				if f != nil && f.selections[q][i] {
					box = okStyle.Render("●")
				}
				line := fmt.Sprintf("    %s %s %s", keyStyle.Render(fmt.Sprint(i+1)), box, o.Label)
				if o.Description != "" {
					line += dimStyle.Render(" · " + o.Description)
				}
				d.WriteString(truncate(line, inner) + "\n")
			}
			if f != nil && (f.focus == q || f.inputs[q].Value() != "") {
				d.WriteString("    " + f.inputs[q].View() + "\n")
			}
		}
		if f != nil {
			if f.focus >= 0 {
				d.WriteString("\n" + help("enter/tab", "back to options", "ctrl+s", "send", "esc", "cancel"))
			} else {
				d.WriteString("\n" + help("1-9", "pick", "←/→", "question", "o", "own answer", "enter", "send", "esc", "cancel"))
			}
		} else {
			d.WriteString("\n" + help("enter", "answer", "t", "answer in the terminal", "g", "go to session"))
		}
	case "ask":
		title := it.Agent + " asks"
		if it.Urgency == "high" {
			title += warnStyle.Render("  urgent")
		}
		d.WriteString(boldStyle.Render(title) + "\n")
		lines := strings.Split(strings.TrimSpace(it.Message), "\n")
		if len(lines) > 12 {
			lines = append(lines[:12], dimStyle.Render(fmt.Sprintf("… %d more lines", len(lines)-12)))
		}
		for _, l := range lines {
			d.WriteString(truncate("  "+l, inner) + "\n")
		}
		if it.Deadline != nil {
			open := "Open until " + it.Deadline.Local().Format("Mon 15:04") + " (in " + until(*it.Deadline) + ")"
			if len(it.Default) > 0 {
				open += ", then the agent takes the default: " + string(it.Default)
			}
			d.WriteString(dimStyle.Render(truncate(open+". The agent keeps working meanwhile.", inner)) + "\n")
		}
		switch {
		case it.AskKind == "confirm":
			d.WriteString("\n" + help("y", "yes", "n", "no", "g", "go to session"))
		case it.AskKind == "choice":
			d.WriteString("\n")
			for i, o := range it.Options {
				box := "○"
				if f != nil && f.selections[0][i] {
					box = okStyle.Render("●")
				}
				d.WriteString(truncate(fmt.Sprintf("  %s %s %s", keyStyle.Render(fmt.Sprint(i+1)), box, o.Label), inner) + "\n")
			}
			if f != nil {
				d.WriteString("\n" + help("1-9", "pick", "enter", "send", "esc", "cancel"))
			} else {
				d.WriteString("\n" + help("enter", "answer"))
			}
		case f != nil:
			for i, in := range f.inputs {
				label := f.labels[i]
				if i == f.focus {
					label = keyStyle.Render(label)
				}
				d.WriteString("\n" + truncate(label, inner) + "\n" + in.View())
			}
			d.WriteString("\n\n" + help("tab", "next field", "enter", "next / send", "ctrl+s", "send", "esc", "cancel"))
		default:
			d.WriteString("\n" + help("enter", "answer"))
		}
	case "dialog":
		title := it.Agent + " asks before the session starts"
		if it.DialogKind == "trust" {
			title += ": trust this folder?"
		}
		d.WriteString(warnStyle.Render("● ") + boldStyle.Render(title) + "\n")
		lines := strings.Split(strings.TrimSpace(it.Message), "\n")
		if len(lines) > 12 {
			lines = append(lines[:12], dimStyle.Render(fmt.Sprintf("… %d more lines (g shows the screen)", len(lines)-12)))
		}
		for _, l := range lines {
			d.WriteString(truncate("  "+l, inner) + "\n")
		}
		d.WriteString("\n")
		for i, c := range it.Choices {
			line := fmt.Sprintf("  %d  %s", i+1, c)
			if c == it.DefaultChoice {
				line += mutedStyle.Render("  (picked automatically if nobody answers within 30 s)")
			}
			d.WriteString(truncate(line, inner) + "\n")
		}
		if it.Status == "failed" {
			d.WriteString(errStyle.Render(truncate("✗ Not delivered: "+it.Error, inner)) + "\n")
		}
		d.WriteString("\n" + help("1-9", "answer", "t", "answer in the terminal", "g", "go to session"))
	case "interrupted":
		d.WriteString(errStyle.Render("■ ") + boldStyle.Render(it.Agent+" was interrupted: the session ended while background work was running") + "\n")
		d.WriteString(mutedStyle.Render("The agent does not continue by itself. Continue sends it what was stopped and asks it to pick the task up.") + "\n")
		if it.Message != "" {
			d.WriteString(truncate("  Last message: "+it.Message, inner) + "\n")
		}
		d.WriteString("\n" + warnStyle.Render("Stopped:") + "\n")
		for _, s := range it.Stopped {
			line := "  - " + firstNonEmpty(s.Description, "background command "+s.Task)
			d.WriteString(truncate(line, inner) + "\n")
			if s.Output != "" {
				d.WriteString(dimStyle.Render(truncate("    output: "+s.Output, inner)) + "\n")
			}
		}
		if it.Status == "failed" {
			d.WriteString(errStyle.Render(truncate("✗ Not delivered: "+it.Error+". Continue in the terminal (g) or try again.", inner)) + "\n")
		}
		if f != nil {
			d.WriteString("\n" + keyStyle.Render(truncate(f.labels[0], inner)) + "\n" + f.inputs[0].View())
			d.WriteString("\n\n" + help("enter", "continue the task", "esc", "cancel"))
		} else {
			keys := []string{}
			if it.Pane != "" {
				keys = append(keys, "enter", "continue the task")
			}
			keys = append(keys, "x", "dismiss", "g", "go to session")
			d.WriteString("\n" + help(keys...))
		}
	case "idle":
		if it.Background > 0 {
			d.WriteString(boldStyle.Render(fmt.Sprintf("%s is not done: %s in the background", it.Agent, plural(it.Background, "shell")+" still running")) + "\n")
			d.WriteString(mutedStyle.Render("The agent continues by itself when they finish; a prompt sent now starts right away.") + "\n")
		} else {
			d.WriteString(boldStyle.Render(it.Agent+" is waiting for your next prompt") + "\n")
		}
		msg := strings.Split(strings.TrimSpace(it.Message), "\n")
		maxLines := 10
		if f != nil {
			maxLines = 4
		}
		if len(msg) > maxLines {
			msg = append(msg[:maxLines], dimStyle.Render(fmt.Sprintf("… %d more lines", len(msg)-maxLines)))
		}
		for _, l := range msg {
			d.WriteString(truncate("  "+l, inner) + "\n")
		}
		if it.Status == "failed" {
			d.WriteString(errStyle.Render(truncate("✗ Not delivered: "+it.Error+". Reply in the terminal (g) or try again.", inner)) + "\n")
		}
		if f != nil {
			for i, in := range f.inputs {
				label := f.labels[i]
				if i == f.focus {
					label = keyStyle.Render(label)
				}
				d.WriteString("\n" + truncate(label, inner) + "\n" + in.View())
			}
			d.WriteString("\n\n" + help("tab", "next field", "enter", "next / send", "ctrl+s", "send", "esc", "cancel"))
		} else {
			if len(it.OpenItems) > 0 {
				d.WriteString("\n" + warnStyle.Render("Still open:") + "\n")
				for i, o := range it.OpenItems {
					d.WriteString(truncate(fmt.Sprintf("  %d. %s", i+1, o), inner) + "\n")
				}
			}
			keys := []string{}
			if it.Pane != "" {
				keys = append(keys, "enter", "reply")
			}
			keys = append(keys, "x", "dismiss", "g", "go to session")
			d.WriteString("\n" + help(keys...))
		}
	}
	return panelStyle.Width(width - 2).Render(d.String())
}

func (m *model) viewBindPicker() string {
	var b strings.Builder
	b.WriteString(boldStyle.Render("Publish the inbox on") + "\n" + mutedStyle.Render("The inbox API, and later the web inbox, listen on the address you choose.") + "\n\n")
	current := firstNonEmpty(m.envValue("BROKER_BIND"), "127.0.0.1")
	for i, c := range m.bindChoices {
		line := pad(c.addr, 18) + c.label
		if c.addr == current {
			line += okStyle.Render("  ● Current")
		}
		if i == m.bindCur {
			b.WriteString(selStyle.Render("› "+pad(line, m.w-6)) + "\n")
		} else {
			b.WriteString("  " + line + "\n")
		}
	}
	b.WriteString("\n" + dimStyle.Render(
		"Only the inbox port ("+firstNonEmpty(m.envValue("BROKER_PORT"), "8791")+") is published; hooks stay on the internal Docker network.\n"+
			"Anyone who reaches this address and has BROKER_TOKEN can approve commands in your agents:\n"+
			"prefer loopback or a VPN interface (Tailscale/WireGuard) over LAN or all interfaces.") + "\n\n")
	b.WriteString(help("↑↓", "select", "enter", "apply (saves .env, restarts only the broker)", "esc", "cancel"))
	return b.String()
}
