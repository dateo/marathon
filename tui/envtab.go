package main

import (
	"fmt"
	"strings"

	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
)

type envRow struct {
	key     string
	present bool
}

// envRows lists .env keys in file order, then documented keys from
// .env.example that are missing from .env.
func (m *model) envRows() []envRow {
	var rows []envRow
	have := map[string]bool{}
	if m.env != nil {
		for _, k := range m.env.Keys() {
			have[k] = true
			rows = append(rows, envRow{key: k, present: true})
		}
	}
	for _, k := range m.metaOrder {
		if !have[k] {
			rows = append(rows, envRow{key: k})
		}
	}
	return rows
}

func (m *model) envProblems() int {
	n := 0
	for _, r := range m.envRows() {
		v, _ := m.env.Get(r.key)
		if !r.present || Validate(m.stack.Root, r.key, v) != "" {
			n++
		}
	}
	return n
}

func (m *model) keyEnv(key string) (tea.Model, tea.Cmd) {
	rows := m.envRows()
	n := len(rows)
	if m.env == nil {
		if key == "w" || key == "enter" {
			m.tab = tabSetup
			return m.keySetup("w")
		}
		return m, nil
	}
	var cur envRow
	if n > 0 {
		cur = rows[clamp(m.envCur, n)]
	}
	switch key {
	case "up", "k":
		m.envCur = clamp(m.envCur-1, n)
	case "down", "j":
		m.envCur = clamp(m.envCur+1, n)
	case "pgup":
		m.envCur = clamp(m.envCur-10, n)
	case "pgdown":
		m.envCur = clamp(m.envCur+10, n)
	case "enter", "e":
		v, ok := m.env.Get(cur.key)
		if !ok {
			v = m.meta[cur.key].Default
		}
		m.editing = true
		m.input.SetValue(v)
		m.input.CursorEnd()
		m.input.EchoMode = textinput.EchoNormal
		if isSecret(cur.key) && !m.reveal {
			m.input.EchoMode = textinput.EchoPassword
		}
		return m, m.input.Focus()
	case "g":
		if cur.key == "MCP_GATEWAY_KEY" {
			m.env.Set(cur.key, randomHex(32))
			m.dirty = true
			m.setFlash("new gateway key generated (s to save, then A to apply)", false)
		}
	case "v":
		m.reveal = !m.reveal
	case "s":
		// What the running broker was started with: the file as it is on disk.
		before := ""
		if disk, err := LoadEnv(m.env.Path); err == nil {
			old := m.env
			m.env = disk
			before = m.brokerAccess()
			m.env = old
		}
		if err := m.env.Save(); err != nil {
			m.setFlash("Could not save .env: "+err.Error()+". The file on disk is unchanged.", true)
			return m, nil
		}
		m.dirty = false
		m.setFlash(".env saved. Containers marked “≠ drift” need A (apply) to pick it up.", false)
		if cmd := m.applyBrokerAccess(before, false); cmd != nil {
			return m, tea.Batch(m.loadSnap(), cmd)
		}
		return m, m.loadSnap()
	case "x":
		m.reloadEnv()
		m.setFlash("reloaded .env from disk", false)
	case "A":
		if m.dirty {
			m.setFlash("save first (s)", true)
			return m, nil
		}
		return m, m.applyConfig()
	}
	return m, nil
}

func (m *model) handleEditKey(k tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch k.String() {
	case "esc":
		m.editing = false
		m.input.Blur()
		return m, nil
	case "enter":
		rows := m.envRows()
		if len(rows) > 0 {
			key := rows[clamp(m.envCur, len(rows))].key
			old, _ := m.env.Get(key)
			val := strings.TrimSpace(m.input.Value())
			if val != old {
				m.env.Set(key, val)
				m.dirty = true
			}
			if p := Validate(m.stack.Root, key, val); p != "" {
				m.setFlash(key+": "+p, true)
			}
		}
		m.editing = false
		m.input.Blur()
		return m, nil
	}
	var cmd tea.Cmd
	m.input, cmd = m.input.Update(k)
	return m, cmd
}

func (m *model) viewEnv(height int) string {
	if m.env == nil {
		return "\n  No .env yet. Press " + keyStyle.Render("w") + " to start the setup guide.\n"
	}
	rows := m.envRows()
	cur := clamp(m.envCur, len(rows))
	keyW := 32
	statusW := 24
	valW := max(10, m.w-keyW-statusW-6)

	var b strings.Builder
	b.WriteString(headerStyle.Render("  "+pad("Key", keyW)+pad("Value", valW)+"Status") + "\n")
	listH := max(3, height-6)
	start, end := window(cur, len(rows), listH)
	for i := start; i < end; i++ {
		r := rows[i]
		v, _ := m.env.Get(r.key)
		shown := v
		if isSecret(r.key) && !m.reveal {
			shown = mask(v)
		}
		var status string
		switch p := Validate(m.stack.Root, r.key, v); {
		case !r.present:
			status = warnStyle.Render("+ Missing (default " + truncate(m.meta[r.key].Default, 10) + ")")
			shown = dimStyle.Render("—")
		case p != "":
			status = errStyle.Render("✗ " + capitalize(p))
		default:
			status = okStyle.Render("✓")
		}
		line := pad(r.key, keyW) + pad(shown, valW) + status
		if i == cur {
			line = selStyle.Render("› " + pad(line, m.w-4))
		} else {
			line = "  " + line
		}
		b.WriteString(line + "\n")
	}

	// Detail / editor for the selected key.
	if len(rows) > 0 {
		r := rows[cur]
		meta := m.meta[r.key]
		desc := meta.Description
		if desc == "" {
			desc = "No description in .env.example."
		}
		var box strings.Builder
		box.WriteString(boldStyle.Render(r.key))
		if isSecret(r.key) {
			box.WriteString(dimStyle.Render("  (secret)"))
		}
		box.WriteString("\n" + dimStyle.Render(truncate(desc, m.w-8)))
		if m.editing {
			box.WriteString("\n" + m.input.View())
		}
		b.WriteString(panelStyle.Width(m.w - 4).Render(box.String()))
	}
	if m.dirty {
		b.WriteString("\n" + warnStyle.Render("  ● unsaved changes"))
	}
	return b.String()
}

func (m *model) envHelp() string {
	if m.editing {
		return help("enter", "set", "esc", "cancel")
	}
	return help("↑↓", "select", "enter", "edit", "s", "save", "v", fmt.Sprintf("reveal secrets (%s)", onOff(m.reveal)),
		"g", "generate gateway key", "x", "discard", "A", "apply")
}

func onOff(b bool) string {
	if b {
		return "on"
	}
	return "off"
}
