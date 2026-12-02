package main

import (
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
)

func (m *model) bodyHeight() int { return max(5, m.h-5) }

func (m *model) View() string {
	var b strings.Builder
	b.WriteString(m.viewHeader() + "\n")
	var body string
	switch {
	case m.term != nil:
		body = m.viewTerm()
	case m.newSession != nil:
		body = m.viewNewSession()
	case m.showJob && m.job != nil:
		body = m.viewJob()
	case m.tab == tabContainers:
		body = m.viewContainers(m.bodyHeight())
	case m.tab == tabAccounts:
		body = m.viewAccounts(m.bodyHeight())
	case m.tab == tabSessions:
		body = m.viewSessions(m.bodyHeight())
	case m.tab == tabInbox:
		body = m.viewInbox(m.bodyHeight())
	case m.tab == tabEnv:
		body = m.viewEnv(m.bodyHeight())
	case m.tab == tabSetup:
		body = m.viewSetup()
	case m.tab == tabMCP:
		body = m.viewMCP(m.bodyHeight())
	}
	body = lipgloss.NewStyle().Height(m.bodyHeight()).MaxHeight(m.bodyHeight()).Render(body)
	b.WriteString(body + "\n")
	b.WriteString(m.viewFooter())
	return b.String()
}

func (m *model) viewHeader() string {
	title := frameTitle.Render(" marathon ")
	info := ""
	if m.snap.Project != "" {
		agents := 0
		for _, s := range m.snap.Services {
			if s.Agent && !s.Orphan {
				agents++
			}
		}
		info = frameStyle.Render(fmt.Sprintf(" %s · %s · %s ", m.snap.Project, plural(agents, "agent"), plural(len(m.snap.Services), "service")))
	}
	if m.job != nil && m.job.Running {
		info += "  " + m.spin.View() + " " + warnStyle.Render(m.job.Title)
	}
	if m.term != nil {
		info += "  " + m.agentChip(m.term.Agent) + " " + boldStyle.Render(m.term.Title)
	}
	if n := len(m.inbox); n > 0 {
		blocking := 0
		for _, it := range m.inbox {
			if it.Kind != "idle" {
				blocking++
			}
		}
		badge := badgeSuccess.Render(fmt.Sprintf("● %d waiting", n))
		if blocking > 0 {
			badge = badgeWarning.Render(fmt.Sprintf("● %d waiting · %d need a decision", n, blocking))
		}
		info += "  " + badge
	}
	var tabs []string
	for i, n := range tabNames {
		label := fmt.Sprintf("%d %s", i+1, n)
		if tabID(i) == tabInbox && len(m.inbox) > 0 {
			label += fmt.Sprintf(" (%d)", len(m.inbox))
		}
		if tabID(i) == m.tab && !m.showJob && m.term == nil {
			tabs = append(tabs, tabActive.Render(label))
		} else {
			tabs = append(tabs, tabStyle.Render(label))
		}
	}
	head := title + info
	if gap := m.w - lipgloss.Width(head); gap > 0 {
		head += frameStyle.Render(strings.Repeat(" ", gap))
	}
	return head + "\n" + strings.Join(tabs, "") + "\n" + lipgloss.NewStyle().Foreground(tBorderStrong).Render(strings.Repeat("─", max(0, m.w)))
}

func (m *model) viewFooter() string {
	var line string
	switch {
	case m.confirm != nil:
		return warnStyle.Bold(true).Render(m.confirm.prompt)
	case m.flash != "":
		if m.flashErr {
			line = errStyle.Render(m.flash)
		} else {
			line = okStyle.Render(m.flash)
		}
		line += "\n"
	default:
		line = "\n"
	}
	var h string
	switch {
	case m.newSession != nil:
		return line + truncate(help("enter", "next / start", "ctrl+o", "start and open", "tab", "switch field", "esc", "cancel"), m.w)
	case m.term != nil:
		return line + truncate(help("F12", "back to the TUI (tmux keeps running)", "F1", "show/hide shortcuts",
			"Shift+drag", "select with your terminal")+helpStyle.Render("  ·  every other key goes to tmux"), m.w)
	case m.showJob && m.job != nil:
		h = help("↑↓/pgup/pgdn", "scroll", "esc", "close", "ctrl+c", "cancel")
	case m.tab == tabContainers:
		h = help("↑↓", "select", "c", "check updates", "u", "update", "U", "update all", "A", "apply config", "+/-", "agent", ">/<", "local agent", "R", "restart", "l", "logs", "D", "down")
	case m.tab == tabAccounts:
		h = help("↑↓", "select", "enter", "sessions", "n", "new session", "l", "login", "C", "console login", "a", "attach tmux", "x", "logout", "r", "refresh")
	case m.tab == tabSessions:
		h = m.sessionsHelp()
	case m.tab == tabInbox && m.webPanel:
		h = help("o", "open", "c", "copy link", "b", "interface", "esc", "close")
	case m.tab == tabInbox && m.bindPicker:
		h = help("↑↓", "select", "enter", "apply", "esc", "cancel")
	case m.tab == tabInbox && m.inboxForm != nil:
		h = help("esc", "cancel", "ctrl+s", "send")
	case m.tab == tabInbox:
		h = help("↑↓", "select", "a/A/d/D", "permission", "enter", "answer / reply", "x", "dismiss", "g", "go to session", "w", "web inbox and QR code", "b", "interface", "r", "reconnect")
	case m.tab == tabEnv:
		h = m.envHelp()
	case m.tab == tabSetup:
		h = m.setupHelp()
	case m.tab == tabMCP:
		h = m.mcpHelp()
	}
	if m.tab != tabSetup && !(m.tab == tabInbox && (m.webPanel || m.bindPicker)) {
		h += helpStyle.Render("  ·  ") + help("1-7/tab", "switch", "o", "last output", "q", "quit")
	}
	return line + truncate(h, m.w)
}

func help(pairs ...string) string {
	var parts []string
	for i := 0; i+1 < len(pairs); i += 2 {
		parts = append(parts, keyStyle.Render(pairs[i])+" "+helpStyle.Render(pairs[i+1]))
	}
	return strings.Join(parts, helpStyle.Render(" · "))
}

// ---- containers ---------------------------------------------------------------

func (m *model) imageState(st ServiceStatus) string {
	var info UpdateInfo
	if m.updates != nil {
		info = m.updates.PerImage[st.Image]
	}
	b := imageBadge(st, info, m.checking)
	if b.Word == "Checking…" {
		return dimStyle.Render(m.spin.View() + " Checking…")
	}
	return renderBadge(b)
}

func stateCell(st ServiceStatus) string  { return renderBadge(stateBadge(st)) }
func configCell(st ServiceStatus) string { return renderBadge(configBadge(st)) }

// renderBadge draws a shared status (stackops.go) in the terminal's styles.
func renderBadge(b Badge) string {
	text := b.Word
	if b.Icon != "" {
		text = b.Icon + " " + b.Word
	}
	switch b.Tone {
	case "ok":
		return okStyle.Render(text)
	case "warn":
		return warnStyle.Render(text)
	case "err":
		return errStyle.Render(text)
	case "info":
		return brandStyle.Render(text)
	}
	return dimStyle.Render(text)
}

func (m *model) viewContainers(height int) string {
	if m.env == nil {
		return "\n  No .env found. Open " + keyStyle.Render("6 Setup") + " to run the first-time guide.\n"
	}
	if m.snap.Err != nil {
		return "\n  " + errStyle.Render(m.snap.Err.Error()) + "\n\n  " +
			dimStyle.Render("Fix .env in the Environment tab (5) or re-run the setup guide (6).")
	}
	if !m.snapLoaded {
		return "\n  " + m.spin.View() + " reading docker compose state…"
	}
	nameW, stateW, imgW, cfgW := 22, 15, 24, 18
	statusW := max(8, m.w-nameW-stateW-imgW-cfgW-4)
	var b strings.Builder
	b.WriteString(headerStyle.Render("  "+pad("Service", nameW)+pad("State", stateW)+pad("Image", imgW)+pad("Config", cfgW)+"Status") + "\n")
	svcs := m.snap.Services
	cur := clamp(m.svcCur, len(svcs))
	start, end := window(cur, len(svcs), max(3, height-10))
	for i := start; i < end; i++ {
		st := svcs[i]
		name := "  " + st.Name
		if st.Agent {
			name = m.agentChip(st.Name)
		}
		line := pad(name, nameW) + pad(stateCell(st), stateW) + pad(m.imageState(st), imgW) +
			pad(configCell(st), cfgW) + dimStyle.Render(truncate(st.Status, statusW))
		if i == cur {
			b.WriteString(selStyle.Render("› "+pad(line, m.w-4)) + "\n")
		} else {
			b.WriteString("  " + line + "\n")
		}
	}

	// Details of the selected service.
	if len(svcs) > 0 {
		st := svcs[cur]
		var d strings.Builder
		src := "pulled from registry"
		if st.Buildable {
			rel, _ := filepath.Rel(m.stack.Root, st.Dockerfile)
			src = "built from " + rel
		}
		fmt.Fprintf(&d, "%s  %s  %s", boldStyle.Render(st.Name), st.Image, dimStyle.Render(src))
		if !st.ImageCreated.IsZero() {
			d.WriteString(dimStyle.Render("  · image from " + ago(st.ImageCreated)))
		}
		if m.updates != nil {
			if info := m.updates.PerImage[st.Image]; len(info.Notes) > 0 {
				d.WriteString("\n" + warnStyle.Render("↑ "+strings.Join(info.Notes, " · ")))
			} else if info.Err != "" {
				d.WriteString("\n" + dimStyle.Render("check: "+truncate(info.Err, m.w-14)))
			}
		}
		if st.StaleContainer() {
			d.WriteString("\n" + warnStyle.Render("The container runs an older image than "+st.Image+". Press u or A to recreate it."))
		}
		if st.ConfigDrift() {
			d.WriteString("\n" + warnStyle.Render("compose.yaml or .env changed after the container was created. Press A to apply."))
		}
		b.WriteString("\n" + panelStyle.Width(m.w-4).Render(d.String()) + "\n")
	}

	// Summary line.
	var sum []string
	if u := m.updates; u != nil {
		cv := u.ConfiguredClaudeVer
		if cv == "" {
			cv = "latest"
		}
		cl := "Claude Code " + orDash(u.InstalledClaude) + dimStyle.Render(" (latest "+orDash(u.LatestClaude)+", .env: "+cv+")")
		if u.LatestClaude != "" && u.InstalledClaude != "" && u.LatestClaude != u.InstalledClaude {
			cl = warnStyle.Render("Claude Code "+u.InstalledClaude+" › "+u.LatestClaude) + dimStyle.Render(" (.env: "+cv+")")
		}
		sum = append(sum, cl)
		updates := 0
		for _, info := range u.PerImage {
			if info.Update {
				updates++
			}
		}
		if updates > 0 {
			sum = append(sum, warnStyle.Render(fmt.Sprintf("%s can be updated (U)", plural(updates, "image"))))
		} else {
			sum = append(sum, okStyle.Render("All images current"))
		}
		sum = append(sum, dimStyle.Render("Checked "+ago(u.CheckedAt)))
	}
	drift := 0
	for _, st := range svcs {
		if st.ConfigDrift() || st.StaleContainer() || st.Orphan {
			drift++
		}
	}
	if drift > 0 {
		sum = append(sum, warnStyle.Render(fmt.Sprintf("%s to recreate (A)", plural(drift, "container"))))
	}
	b.WriteString(" " + strings.Join(sum, dimStyle.Render("  ·  ")))
	return b.String()
}

// ---- accounts -----------------------------------------------------------------

func (m *model) viewAccounts(height int) string {
	if !m.snapLoaded {
		return "\n  " + m.spin.View() + " waiting for container state…"
	}
	if len(m.accounts) == 0 {
		if m.accLoading {
			return "\n  " + m.spin.View() + " Asking each agent for its account and usage…"
		}
		return "\n  " + boldStyle.Render("No agents") + "\n  " + mutedStyle.Render("No agent container is running. Start the stack from the Containers tab (A).")
	}
	var blocks []string
	for i, a := range m.accounts {
		blocks = append(blocks, m.accountBlock(a, i == clamp(m.accCur, len(m.accounts))))
	}
	// Scroll so the selected block stays visible.
	cur := clamp(m.accCur, len(blocks))
	lines := 0
	startLine := 0
	for i, bl := range blocks {
		if i == cur {
			startLine = lines
		}
		lines += strings.Count(bl, "\n") + 2
	}
	all := strings.Join(blocks, "\n\n")
	avail := height - 2
	if startLine+strings.Count(blocks[cur], "\n")+1 > avail {
		parts := strings.Split(all, "\n")
		all = strings.Join(parts[min(len(parts), startLine):], "\n")
	}
	status := ""
	if m.accLoading {
		status = m.spin.View() + dimStyle.Render(" refreshing…")
	} else if !m.accAt.IsZero() {
		status = dimStyle.Render("Updated " + ago(m.accAt) + " · plan limits from Anthropic, tokens from local transcripts")
	}
	return status + "\n" + all
}

func (m *model) accountBlock(a Account, selected bool) string {
	head := m.agentChip(a.Service)
	var who string
	switch {
	case !a.Running:
		who = errStyle.Render("■ Not running") + dimStyle.Render("  Start the container from the Containers tab (A).")
	case a.Err != "":
		who = errStyle.Render("✗ " + truncate(a.Err, m.w-20))
	case !a.Auth.LoggedIn:
		who = warnStyle.Render("○ Not logged in") + dimStyle.Render("  Press ") + keyStyle.Render("l") + dimStyle.Render(" to log in with a Claude subscription or ") + keyStyle.Render("C") + dimStyle.Render(" for the Console.")
	default:
		email := firstNonEmpty(a.Identity.Email, a.Auth.Email)
		who = okStyle.Render("● ") + boldStyle.Render(orDash(email))
		if org := firstNonEmpty(a.Identity.Organization, a.Auth.OrgName); org != "" {
			who += dimStyle.Render(" · " + org)
		}
		if plan := firstNonEmpty(a.Plan.SubscriptionType, a.Auth.SubscriptionType, a.Auth.AuthMethod); plan != "" {
			who += "  " + titleStyle.Render(plan)
		}
	}
	marker := "  "
	if selected {
		marker = keyStyle.Render("› ")
	}
	lines := []string{marker + head + "  " + who}
	if c := m.sessionCounts(a.Service); c != "" && a.Running {
		lines[0] += dimStyle.Render("   " + c)
	}
	if !a.Running || a.Err != "" {
		return strings.Join(lines, "\n")
	}

	if a.Auth.LoggedIn {
		names, limits, lerr := a.LimitList()
		for i, n := range names {
			l := limits[i]
			reset := ""
			if t, err := time.Parse(time.RFC3339Nano, l.ResetsAt); err == nil {
				reset = dimStyle.Render("  Resets in " + until(t))
			}
			lines = append(lines, fmt.Sprintf("    %-11s %s %s%s", limitName(n), bar(l.Utilization, 24), pctStyle(l.Utilization).Render(fmt.Sprintf("%3.0f%%", l.Utilization)), reset))
		}
		if lerr != "" {
			lines = append(lines, "    "+dimStyle.Render("Plan limits not available: "+lerr))
		}
	}

	w := a.Usage.Windows
	if len(w) > 0 {
		cols := []string{"5h", "24h", "7d", "30d"}
		colTitle := map[string]string{"5h": "5" + nbsp + "h", "24h": "24" + nbsp + "h", "7d": "7" + nbsp + "days", "30d": "30" + nbsp + "days"}
		row := func(label string, f func(TokenWindow) int64) string {
			out := fmt.Sprintf("    %-14s", label)
			for _, c := range cols {
				out += fmt.Sprintf(" %8s", human(f(w[c])))
			}
			return out
		}
		head := fmt.Sprintf("    %-14s", "Tokens")
		for _, c := range cols {
			head += fmt.Sprintf(" %8s", colTitle[c])
		}
		extra := []string{plural(a.Usage.Sessions7d, "session") + " in 7 days"}
		if a.Usage.LastActivity > 0 {
			extra = append(extra, "Last active "+ago(time.Unix(a.Usage.LastActivity, 0)))
		}
		lines = append(lines,
			dimStyle.Render(head+"   "+strings.Join(extra, " · ")),
			row("Output", func(t TokenWindow) int64 { return t.Output }),
			row("Input + cache", TokenWindow.In))
		var parts []string
		for model, out := range a.Usage.Models7d {
			if out > 0 && !strings.HasPrefix(model, "<") {
				parts = append(parts, fmt.Sprintf("%s %s", strings.TrimPrefix(model, "claude-"), human(out)))
			}
		}
		if len(parts) > 0 {
			lines = append(lines, dimStyle.Render("    Output by model, 7 days: "+truncate(strings.Join(sortedStrings(parts), " · "), m.w-34)))
		}
	}
	return strings.Join(lines, "\n")
}

func limitName(n string) string {
	switch n {
	case "five_hour":
		return "5-hour limit"
	case "seven_day":
		return "7-day limit"
	}
	return capitalize(strings.ReplaceAll(strings.TrimPrefix(n, "seven_day_"), "_", " ")) + ", 7 days"
}

func pctStyle(p float64) lipgloss.Style {
	switch {
	case p >= 85:
		return errStyle
	case p >= 60:
		return warnStyle
	}
	return okStyle
}

func bar(p float64, width int) string {
	filled := int(p/100*float64(width) + 0.5)
	filled = max(0, min(width, filled))
	return pctStyle(p).Render(strings.Repeat("█", filled)) + dimStyle.Render(strings.Repeat("░", width-filled))
}

// ---- setup --------------------------------------------------------------------

// ---- job ----------------------------------------------------------------------

func (m *model) viewJob() string {
	j := m.job
	status := m.spin.View() + " Running…"
	switch {
	case j.Running:
	case j.Err != nil:
		status = errStyle.Render("✗ Stopped: " + j.Err.Error())
	default:
		status = okStyle.Render("✓ Finished")
	}
	return boldStyle.Render(j.Title) + "  " + status + "\n" + m.vp.View()
}

// ---- helpers ------------------------------------------------------------------

func pad(s string, w int) string {
	s = truncate(s, w-1)
	if gap := w - lipgloss.Width(s); gap > 0 {
		s += strings.Repeat(" ", gap)
	}
	return s
}

func truncate(s string, w int) string {
	if w <= 0 {
		return ""
	}
	return ansi.Truncate(s, w, "…")
}

func window(cur, n, height int) (int, int) {
	if n <= height {
		return 0, n
	}
	start := max(0, cur-height/2)
	if start+height > n {
		start = n - height
	}
	return start, start + height
}

func joinLines(lines []string) string { return strings.Join(lines, "\n") }

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if v != "" {
			return v
		}
	}
	return ""
}

func orDash(s string) string {
	if s == "" {
		return "—"
	}
	return s
}

// nbsp joins a number and its unit (Interface rules: non-breaking spaces).
const nbsp = "\u00a0"

// human formats counts compactly as the Content rules ask: 611 k, 2.8 M.
func human(n int64) string {
	switch {
	case n >= 1_000_000_000:
		return fmt.Sprintf("%.1f"+nbsp+"B", float64(n)/1e9)
	case n >= 1_000_000:
		return fmt.Sprintf("%.1f"+nbsp+"M", float64(n)/1e6)
	case n >= 10_000:
		return fmt.Sprintf("%.0f"+nbsp+"k", float64(n)/1e3)
	}
	return thousands(n)
}

// thousands writes 8,412.
func thousands(n int64) string {
	s := fmt.Sprintf("%d", n)
	for i := len(s) - 3; i > 0 && s[i-1] != '-'; i -= 3 {
		s = s[:i] + "," + s[i:]
	}
	return s
}

func dur(d time.Duration) string {
	switch {
	case d < time.Minute:
		return fmt.Sprintf("%d"+nbsp+"s", int(d.Seconds()))
	case d < time.Hour:
		return fmt.Sprintf("%d"+nbsp+"min", int(d.Minutes()))
	case d < 48*time.Hour:
		if m := int(d.Minutes()) % 60; m > 0 && d < 10*time.Hour {
			return fmt.Sprintf("%d"+nbsp+"h %d"+nbsp+"min", int(d.Hours()), m)
		}
		return fmt.Sprintf("%d"+nbsp+"h", int(d.Hours()))
	}
	return fmt.Sprintf("%d"+nbsp+"days", int(d.Hours()/24))
}

func plural(n int, noun string) string {
	if n == 1 {
		return "1 " + noun
	}
	return thousands(int64(n)) + " " + noun + "s"
}

func capitalize(s string) string {
	if s == "" {
		return s
	}
	return strings.ToUpper(s[:1]) + s[1:]
}

func ago(t time.Time) string   { return dur(time.Since(t)) + " ago" }
func until(t time.Time) string { return dur(time.Until(t)) }

func sortedStrings(s []string) []string {
	out := append([]string(nil), s...)
	for i := 1; i < len(out); i++ {
		for j := i; j > 0 && out[j] < out[j-1]; j-- {
			out[j], out[j-1] = out[j-1], out[j]
		}
	}
	return out
}
