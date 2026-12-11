package main

import (
	"context"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
)

func (m *model) loadSessions() tea.Cmd {
	if m.sessLoading || !m.snapLoaded {
		return nil
	}
	m.sessLoading = true
	st, snap := m.stack, m.snap
	return func() tea.Msg {
		list, errs := st.Sessions(context.Background(), snap)
		return sessionsMsg{list: list, errs: errs}
	}
}

func (m *model) agentNames() []string {
	var names []string
	for _, st := range m.snap.Services {
		if st.Agent && !st.Orphan {
			names = append(names, st.Name)
		}
	}
	return names
}

// visibleSessions applies the agent, live-only and text filters.
func (m *model) visibleSessions() []Session {
	q := strings.TrimSpace(m.filter.Value())
	var out []Session
	for _, s := range m.sessions {
		if m.sessAgent != "" && s.Agent != m.sessAgent {
			continue
		}
		if m.liveOnly && s.Live == nil {
			continue
		}
		if q != "" && !s.Matches(q) {
			continue
		}
		out = append(out, s)
	}
	if m.sortUsage {
		sort.SliceStable(out, func(i, j int) bool { return out[i].Usage.Output > out[j].Usage.Output })
	}
	return out
}

func (m *model) keySessions(key string) (tea.Model, tea.Cmd) {
	list := m.visibleSessions()
	n := len(list)
	var cur *Session
	if n > 0 {
		cur = &list[clamp(m.sessCur, n)]
	}
	switch key {
	case "up", "k":
		m.sessCur = clamp(m.sessCur-1, n)
	case "down", "j":
		m.sessCur = clamp(m.sessCur+1, n)
	case "pgup":
		m.sessCur = clamp(m.sessCur-10, n)
	case "pgdown":
		m.sessCur = clamp(m.sessCur+10, n)
	case "home", "g":
		m.sessCur = 0
	case "end", "G":
		m.sessCur = clamp(n-1, n)
	case "r":
		return m, m.loadSessions()
	case "/":
		m.filtering = true
		return m, m.filter.Focus()
	case "esc":
		m.filter.SetValue("")
		m.sessAgent, m.liveOnly = "", false
	case "f":
		// Cycle the agent filter: all → claude-1 → … → all.
		names := append([]string{""}, m.agentNames()...)
		for i, n := range names {
			if n == m.sessAgent {
				m.sessAgent = names[(i+1)%len(names)]
				break
			}
		}
		m.sessCur = 0
	case "L":
		m.liveOnly = !m.liveOnly
		m.sessCur = 0
	case "n":
		// New session: on the selected session's agent and folder, else the
		// filtered agent, else the first agent.
		agent, folder := m.sessAgent, ""
		if cur != nil {
			agent, folder = cur.Agent, cur.Cwd
		}
		if agent == "" {
			if names := m.agentNames(); len(names) > 0 {
				agent = names[0]
			}
		}
		return m, m.openNewSession(agent, folder)
	case "s":
		m.sortUsage = !m.sortUsage
		m.sessCur = 0
	case "enter":
		if cur == nil {
			return m, nil
		}
		pid := ""
		if cur.Live != nil {
			pid = strconv.Itoa(cur.Live.Pid)
		}
		return m, m.openTerm(cur.Agent, "“"+truncate(cur.Label(), 40)+"” on "+cur.Agent,
			"compose", "exec", cur.Agent, "bash", "-c", resumeScript, "resume", cur.Cwd, cur.ID, pid)
	case "d", "delete":
		if cur == nil {
			return m, nil
		}
		if cur.Live != nil && cur.Live.Status == "busy" {
			m.setFlash("session is working on a turn (pid "+strconv.Itoa(cur.Live.Pid)+"): interrupt it or wait until the turn has finished", true)
			return m, nil
		}
		if cur.ID == "" {
			m.setFlash("session has no transcript yet: exit it in its tmux pane", true)
			return m, nil
		}
		s := *cur
		live := s.Live != nil
		ending := ""
		if live {
			ending = "Its running agent process (pid " + strconv.Itoa(s.Live.Pid) + ") is ended and its tmux pane closed. "
		}
		m.confirm = &confirmState{
			prompt: fmt.Sprintf("Delete session “%s” on %s? %sTranscript and file history are removed for good. (y/N)",
				truncate(s.Label(), 50), s.Agent, ending),
			yes: func(m *model) tea.Cmd {
				st := m.stack
				return func() tea.Msg {
					ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
					defer cancel()
					return sessionDeletedMsg{agent: s.Agent, id: s.ID, err: st.DeleteSession(ctx, s.Agent, s.ID, live)}
				}
			},
		}
	}
	return m, nil
}

func (m *model) handleFilterKey(k tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch k.String() {
	case "esc":
		m.filter.SetValue("")
		fallthrough
	case "enter":
		m.filtering = false
		m.filter.Blur()
		m.sessCur = 0
		return m, nil
	}
	var cmd tea.Cmd
	m.filter, cmd = m.filter.Update(k)
	m.sessCur = 0
	return m, cmd
}

// stateCell is the session's state with what the inbox knows: a request that
// waits for you, open points of a finished turn, an interrupted task.
func (m *model) stateCell(s Session) string {
	if s.Live != nil && s.ID == "" {
		// No ID yet: a startup question is matched by the Claude process.
		prefix := fmt.Sprintf("%d:", s.Live.Pid)
		for _, it := range m.inbox {
			if it.Kind == "dialog" && it.Agent == s.Agent && strings.HasPrefix(it.Proc, prefix) {
				return warnStyle.Render("● Needs you")
			}
		}
	}
	if s.Live != nil && s.ID != "" {
		var idle *InboxItem
		for i := range m.inbox {
			it := &m.inbox[i]
			if it.SessionID != s.ID || it.Agent != s.Agent {
				continue
			}
			switch it.Kind {
			case "permission", "question", "ask", "dialog":
				return warnStyle.Render("● Needs you")
			case "interrupted":
				return errStyle.Render("■ Interrupted")
			case "idle":
				idle = it
			}
		}
		if idle != nil && len(idle.OpenItems) > 0 {
			return warnStyle.Render(fmt.Sprintf("◆ %d open", len(idle.OpenItems)))
		}
	}
	return liveCell(s)
}

func liveCell(s Session) string {
	if s.Live == nil {
		return dimStyle.Render("○")
	}
	if s.Pending {
		return okStyle.Render("● New")
	}
	switch s.Live.Status {
	case "busy":
		return warnStyle.Render("● Busy")
	case "idle":
		return okStyle.Render("● Idle")
	case "":
		return okStyle.Render("● Open")
	}
	return okStyle.Render("● " + capitalize(s.Live.Status))
}

func size(n int64) string {
	switch {
	case n >= 1<<20:
		return fmt.Sprintf("%.1fM", float64(n)/(1<<20))
	case n >= 1<<10:
		return fmt.Sprintf("%.0fk", float64(n)/(1<<10))
	}
	return fmt.Sprintf("%dB", n)
}

// agentChip marks an agent as a category: its chart-N square, then its name.
func (m *model) agentChip(agent string) string {
	return lipgloss.NewStyle().Foreground(agentChart(agent)).Render("■") + " " + lipgloss.NewStyle().Foreground(tFg).Render(agent)
}

// agentChart maps claude-N to chart-N, the fixed category order; the
// local-model agents claude-local-N follow the five as chart-6 … chart-8, as
// in the web UI (lib/format.js agentNumber).
func agentChart(agent string) lipgloss.AdaptiveColor {
	n, digits := 0, 0
	for i := len(agent) - 1; i >= 0 && agent[i] >= '0' && agent[i] <= '9'; i-- {
		n = int(agent[i]-'0')*pow10(len(agent)-1-i) + n
		digits++
	}
	if n >= 1 && strings.HasSuffix(agent[:len(agent)-digits], "local-") {
		return tChart[5+(n-1)%3]
	}
	if n < 1 {
		n = len(tChart)
	}
	return tChart[(n-1)%len(tChart)]
}

func pow10(e int) int {
	p := 1
	for ; e > 0; e-- {
		p *= 10
	}
	return p
}

func (m *model) viewSessions(height int) string {
	if !m.snapLoaded {
		return "\n  " + m.spin.View() + " waiting for container state…"
	}
	if !m.sessLoaded {
		return "\n  " + m.spin.View() + " Reading sessions from each agent…"
	}
	var b strings.Builder

	// Overview: per-agent counts.
	var chips []string
	for _, a := range m.agentNames() {
		total, live, busy := 0, 0, 0
		for _, s := range m.sessions {
			if s.Agent != a {
				continue
			}
			total++
			if s.Live != nil {
				live++
				if s.Live.Status == "busy" {
					busy++
				}
			}
		}
		chip := m.agentChip(a) + dimStyle.Render(" "+plural(total, "session"))
		if live > 0 {
			chip += okStyle.Render(fmt.Sprintf(" · %d live", live))
		}
		if busy > 0 {
			chip += warnStyle.Render(fmt.Sprintf(" (%d busy)", busy))
		}
		if e := m.sessErrs[a]; e != "" {
			chip += errStyle.Render(" ✗ " + truncate(e, 30))
		}
		if a == m.sessAgent {
			chip = "▸ " + chip
		}
		chips = append(chips, chip)
	}
	b.WriteString(" " + strings.Join(chips, dimStyle.Render("   │   ")))
	if m.sessLoading {
		b.WriteString("  " + m.spin.View())
	}
	b.WriteString("\n")

	// Active filters.
	var filters []string
	if m.sessAgent != "" {
		filters = append(filters, "agent "+m.sessAgent)
	}
	if m.liveOnly {
		filters = append(filters, "live only")
	}
	if q := m.filter.Value(); q != "" && !m.filtering {
		filters = append(filters, "“"+q+"”")
	}
	list := m.visibleSessions()
	switch {
	case m.filtering:
		b.WriteString(" " + m.filter.View() + "\n")
	case len(filters) > 0:
		b.WriteString(dimStyle.Render(fmt.Sprintf(" %d shown · Filter: %s · Esc clears", len(list), strings.Join(filters, ", "))) + "\n")
	default:
		order := "newest first"
		if m.sortUsage {
			order = "most output first"
		}
		b.WriteString(dimStyle.Render(truncate(fmt.Sprintf(" %s, %s · Input: fresh input and cache writes · Cached: cache reads · Context: size of the last request", plural(len(list), "session"), order), m.w-1)) + "\n")
	}

	if len(list) == 0 {
		b.WriteString("\n  " + boldStyle.Render("No sessions") + "\n  " + mutedStyle.Render("Sessions appear when an agent runs one. Open one from the Accounts tab with a."))
		return b.String()
	}

	// Columns; the optional ones disappear on narrow terminals.
	type column struct {
		title string
		width int
		right bool
		cell  func(Session) string
	}
	num := func(f func(Session) int64) func(Session) string {
		return func(s Session) string {
			if v := f(s); v > 0 {
				return human(v)
			}
			return dimStyle.Render("—")
		}
	}
	cols := []column{
		{"Agent", 12, false, func(s Session) string { return m.agentChip(s.Agent) }},
		{"State", 13, false, m.stateCell},
	}
	if m.w >= 120 {
		cols = append(cols, column{"Tmux", 10, false, func(s Session) string {
			if s.Live == nil {
				return ""
			}
			return firstNonEmpty(s.Live.Tmux, dimStyle.Render("No tmux"))
		}})
	}
	cols = append(cols, column{"Active", 11, false, func(s Session) string { return dur(time.Since(time.Unix(s.LastActivity, 0))) }})
	if m.w >= 140 {
		cols = append(cols, column{"Project", 22, false, Session.ShortCwd})
	}
	cols = append(cols, column{"Title", 0, false, Session.Label})
	cols = append(cols,
		column{"Prompts", 8, true, func(s Session) string { return fmt.Sprintf("%d", s.Prompts) }},
		column{"Output", 8, true, num(func(s Session) int64 { return s.Usage.Output })},
		column{"Input", 8, true, num(func(s Session) int64 { return s.Usage.Input + s.Usage.CacheWrite })},
	)
	if m.w >= 110 {
		cols = append(cols, column{"Cached", 8, true, num(func(s Session) int64 { return s.Usage.CacheRead })})
	}
	cols = append(cols, column{"Context", 9, true, num(func(s Session) int64 { return s.Context })})
	fixed := 0
	for _, c := range cols {
		fixed += c.width
	}
	for i := range cols {
		if cols[i].width == 0 {
			cols[i].width = max(12, m.w-fixed-6) // 2 for the cursor, spare at the edge
		}
	}
	cell := func(c column, text string) string {
		if c.right {
			text = truncate(text, c.width-1)
			return strings.Repeat(" ", max(0, c.width-1-lipgloss.Width(text))) + text + " "
		}
		return pad(text, c.width)
	}
	var head string
	for _, c := range cols {
		head += cell(c, c.title)
	}
	b.WriteString(headerStyle.Render("  "+head) + "\n")
	cur := clamp(m.sessCur, len(list))
	start, end := window(cur, len(list), max(3, height-14))
	for i := start; i < end; i++ {
		s := list[i]
		var line string
		for _, c := range cols {
			line += cell(c, c.cell(s))
		}
		if i == cur {
			b.WriteString(selStyle.Render("› "+line) + "\n")
		} else {
			b.WriteString("  " + line + "\n")
		}
	}
	// Totals over the rows shown (all filtered sessions, not just the visible page).
	var tot TokenWindow
	prompts := 0
	for _, s := range list {
		tot.Input += s.Usage.Input + s.Usage.CacheWrite
		tot.Output += s.Usage.Output
		tot.CacheRead += s.Usage.CacheRead
		prompts += s.Prompts
	}
	var totLine string
	for _, c := range cols {
		switch c.title {
		case "Title":
			totLine += cell(c, boldStyle.Render("Total, "+plural(len(list), "session")))
		case "Prompts":
			totLine += cell(c, fmt.Sprintf("%d", prompts))
		case "Output":
			totLine += cell(c, human(tot.Output))
		case "Input":
			totLine += cell(c, human(tot.Input))
		case "Cached":
			totLine += cell(c, human(tot.CacheRead))
		default:
			totLine += strings.Repeat(" ", c.width)
		}
	}
	b.WriteString(headerStyle.Render("  "+totLine) + "\n")
	if end < len(list) || start > 0 {
		b.WriteString(dimStyle.Render(fmt.Sprintf("  … %d–%d of %d", start+1, end, len(list))) + "\n")
	}

	// Details of the selected session.
	s := list[cur]
	var d strings.Builder
	d.WriteString(boldStyle.Render(truncate(s.Label(), m.w-10)) + "\n")
	meta := []string{s.Agent, orDash(s.ID)}
	if s.GitBranch != "" {
		meta = append(meta, "branch "+s.GitBranch)
	}
	d.WriteString(dimStyle.Render(strings.Join(meta, " · ")) + "\n")
	when := "Last active " + ago(time.Unix(s.LastActivity, 0))
	if s.Started > 0 {
		when = "Started " + time.Unix(s.Started, 0).Format("2006-01-02 15:04 MST") + " · " + when
	}
	d.WriteString(dimStyle.Render(truncate(s.Cwd+"  ·  "+when, m.w-8)))
	if s.Live != nil {
		where := "Not in tmux, so it cannot be opened from here"
		if s.Live.Tmux != "" {
			where = "tmux " + s.Live.Tmux
			if s.Live.Window != "" {
				where += " (" + s.Live.Window + ")"
			}
			where += " · Enter opens it"
		}
		state := orDash(s.Live.Status)
		if s.Pending {
			state = "waiting for the first prompt (or still in onboarding)"
		}
		d.WriteString("\n" + okStyle.Render(fmt.Sprintf("Running: pid %d, %s", s.Live.Pid, state)) +
			dimStyle.Render("  ·  "+where))
	}
	if s.Usage.Messages > 0 {
		u := s.Usage
		line := fmt.Sprintf("Usage: %s output · %s input · %s cache writes · %s cache reads · %d responses · context now %s",
			human(u.Output), human(u.Input), human(u.CacheWrite), human(u.CacheRead), u.Messages, human(s.Context))
		d.WriteString("\n" + truncate(line, m.w-8))
		if len(s.Models) > 0 {
			var parts []string
			for model, out := range s.Models {
				parts = append(parts, strings.TrimPrefix(model, "claude-")+" "+human(out))
			}
			d.WriteString("\n" + dimStyle.Render(truncate("Output by model: "+strings.Join(sortedStrings(parts), " · "), m.w-8)))
		}
	}
	if s.Title != "" && s.FirstPrompt != "" {
		d.WriteString("\n" + dimStyle.Render("First prompt: "+truncate(s.FirstPrompt, m.w-24)))
	}
	b.WriteString(panelStyle.Width(m.w - 4).Render(d.String()))
	return b.String()
}

func (m *model) sessionsHelp() string {
	if m.filtering {
		return help("enter", "apply filter", "esc", "clear")
	}
	return help("↑↓", "select", "enter", "resume / jump to it", "n", "new session", "d", "delete", "/", "search",
		"f", "agent filter", "L", "live only", "s", sortLabel(m.sortUsage), "r", "refresh")
}

// sessionCounts summarises an agent's sessions for the Accounts tab.
func (m *model) sessionCounts(agent string) string {
	if !m.sessLoaded {
		return ""
	}
	total, live := 0, 0
	for _, s := range m.sessions {
		if s.Agent == agent {
			total++
			if s.Live != nil {
				live++
			}
		}
	}
	out := plural(total, "session")
	if live > 0 {
		out += fmt.Sprintf(", %d live", live)
	}
	return out + " (Enter)"
}

func sortLabel(byUsage bool) string {
	if byUsage {
		return "sort: usage→recent"
	}
	return "sort: recent→usage"
}
