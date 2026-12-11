package main

import (
	"path/filepath"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
)

const legendWidth = 36 // including border

func (m *model) legendVisible() bool { return !m.hideLegend && m.w >= 90 }

// termSize is the tmux client size: the body minus borders and the legend.
func (m *model) termSize() (rows, cols int) {
	cols = m.w - 2
	if m.legendVisible() {
		cols -= legendWidth
	}
	return max(2, m.bodyHeight()-2), max(10, cols)
}

func (m *model) openTerm(agent, title string, args ...string) tea.Cmd {
	if m.term != nil {
		return nil
	}
	rows, cols := m.termSize()
	// read .env afresh: m.env may hold edits that are not saved yet
	var links linkConfig
	if env, err := LoadEnv(filepath.Join(m.stack.Root, ".env")); err == nil {
		links = linkConfigFromEnv(env)
	}
	p, cmd, err := startTerm(m.stack.Root, agent, title, rows, cols, links, args...)
	if err != nil {
		m.setFlash("could not open terminal: "+err.Error(), true)
		return nil
	}
	m.term = p
	m.flash = ""
	return tea.Batch(cmd, tea.EnableMouseCellMotion)
}

type legendSection struct {
	title string
	keys  [][2]string
}

var tmuxLegend = []legendSection{
	{"Leave", [][2]string{
		{"F12", "back to the TUI"},
		{"^b d", "detach (same)"},
		{"F1", "hide this legend"},
	}},
	{"Windows", [][2]string{
		{"^b C", "new agent session"},
		{"^b c", "new shell window"},
		{"^b n / p", "next / previous"},
		{"^b 0…9 / w", "go to / pick"},
		{"^b , / &", "rename / close"},
	}},
	{"Panes", [][2]string{
		{"^b % / \"", "split │ / ─"},
		{"^b ←↑→↓", "move to pane"},
		{"^b z / x", "zoom / close"},
	}},
	{"Scroll, copy & paste", [][2]string{
		{"wheel / ^b [", "scroll (q ends)"},
		{"drag", "copy to clipboard"},
		{"Space … Enter", "select … copy"},
		{"Ctrl-Shift-V", "paste clipboard"},
	}},
	{"Claude Code", [][2]string{
		{"Esc", "interrupt the agent"},
		{"Esc Esc", "rewind / edit"},
		{"/", "slash commands"},
		{"Shift+Tab", "permission mode"},
		{"^c ^c", "exit claude"},
	}},
}

// viewLegend fits the legend into height lines: first with blank lines between
// sections, then without, then by dropping whole sections from the end.
func (m *model) viewLegend(height int) string {
	head := []string{titleStyle.Render("tmux shortcuts"), dimStyle.Render("^b = Ctrl-b, then the key")}
	if m.term.PrefixActive() {
		head = append(head, lipgloss.NewStyle().Background(cWarn).Foreground(lipgloss.Color("#000000")).
			Bold(true).Render(" Ctrl-b pressed: next key… "))
	} else {
		head = append(head, "")
	}
	var sections [][]string
	for _, sec := range tmuxLegend {
		lines := []string{boldStyle.Render(sec.title)}
		for _, kv := range sec.keys {
			lines = append(lines, keyStyle.Render(pad(kv[0], 14))+helpStyle.Render(kv[1]))
		}
		sections = append(sections, lines)
	}
	build := func(gap bool) []string {
		out := append([]string{}, head...)
		for i, sec := range sections {
			need := len(sec)
			if gap && i > 0 {
				need++
			}
			if len(out)+need > height {
				out = append(out[:min(len(out), height-1)], dimStyle.Render("… more with a taller window"))
				return out
			}
			if gap && i > 0 {
				out = append(out, "")
			}
			out = append(out, sec...)
		}
		return out
	}
	lines := build(true)
	if len(lines) > 0 && strings.HasPrefix(ansiStrip(lines[len(lines)-1]), "…") {
		lines = build(false)
	}
	return strings.Join(lines, "\n")
}

func (m *model) viewTerm() string {
	rows, _ := m.termSize()
	border := lipgloss.NewStyle().Border(lipgloss.RoundedBorder()).BorderForeground(cAccent)
	pane := border.Render(m.term.View())
	if !m.legendVisible() {
		return pane
	}
	legend := lipgloss.NewStyle().Border(lipgloss.RoundedBorder()).BorderForeground(cDim).
		Padding(0, 1).Width(legendWidth - 2).Height(rows).Render(m.viewLegend(rows))
	return lipgloss.JoinHorizontal(lipgloss.Top, pane, legend)
}

func ansiStrip(s string) string { return ansi.Strip(s) }
