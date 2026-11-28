package main

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/huh"
)

// The MCP tab: the stack MCP list (config/mcp-servers.json) with every agent's
// status for each server, plus servers agents added themselves. stackctl edits
// the file directly; the agents' relays apply it within seconds.

type mcpAgentStatus struct {
	Agent     string `json:"agent"`
	CheckedAt int64  `json:"checkedAt"`
	Managed   bool   `json:"managed"`
	SyncError string `json:"syncError"`
	Error     string `json:"error"`
	Servers   []struct {
		Name      string `json:"name"`
		Target    string `json:"target"`
		Transport string `json:"transport"`
		Status    string `json:"status"`
		Detail    string `json:"detail"`
		Source    string `json:"source"`
	} `json:"servers"`
}

type mcpStatusResp struct {
	Agents      []mcpAgentStatus `json:"agents"`
	OlderRelays []string         `json:"olderRelays"`
}

type mcpStatusMsg struct {
	resp *mcpStatusResp
	err  error
}

// mcpRow is one line of the tab: a server of the stack list, or one an agent added.
type mcpRow struct {
	stack  int // index into the stack list, -1 for an agent's own server
	name   string
	agent  string // agent's own server: which agent
	source string
	target string
	typ    string
}

type mcpFormValues struct {
	index                            int // -1: new
	Name, Description, Type          string
	URL, Headers, Command, Args, Env string
	Enabled                          bool
}

func (m *model) loadMCP() tea.Cmd {
	c, hash, err := loadMCPConfig(m.stack.Root)
	m.mcpCfg, m.mcpHash, m.mcpErr = c, hash, ""
	if err != nil {
		m.mcpErr = err.Error()
	}
	return m.fetchMCPStatus(0)
}

func (m *model) fetchMCPStatus(after time.Duration) tea.Cmd {
	c, why := newBrokerClient(m.env)
	return func() tea.Msg {
		if after > 0 {
			time.Sleep(after)
		}
		if c == nil {
			return mcpStatusMsg{err: errors.New(why)}
		}
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		var out mcpStatusResp
		err := c.do(ctx, "GET", "/api/mcp", nil, &out)
		return mcpStatusMsg{resp: &out, err: err}
	}
}

func (m *model) mcpRows() []mcpRow {
	var rows []mcpRow
	for i, s := range m.mcpCfg.Servers {
		typ, _ := s.Config["type"].(string)
		rows = append(rows, mcpRow{stack: i, name: s.Name, source: "stack", target: mcpTarget(s.Config), typ: typ})
	}
	if m.mcpStatus != nil {
		for _, a := range m.mcpStatus.Agents {
			for _, s := range a.Servers {
				if s.Source != "stack" {
					rows = append(rows, mcpRow{stack: -1, name: s.Name, agent: a.Agent, source: s.Source, target: s.Target, typ: s.Transport})
				}
			}
		}
	}
	return rows
}

// mcpCell is one agent's status of a server as a short symbol.
func (m *model) mcpCell(agent, name string, enabled bool) string {
	if m.mcpStatus == nil {
		return dimStyle.Render("·")
	}
	for _, a := range m.mcpStatus.Agents {
		if a.Agent != agent {
			continue
		}
		for _, s := range a.Servers {
			if s.Name == name {
				return mcpSymbol(s.Status)
			}
		}
		if !enabled {
			return dimStyle.Render("off")
		}
		return dimStyle.Render("–")
	}
	return dimStyle.Render("·")
}

func mcpSymbol(status string) string {
	switch status {
	case "connected":
		return okStyle.Render("●")
	case "needs_auth":
		return warnStyle.Render("!")
	case "failed":
		return errStyle.Render("✗")
	case "pending":
		return dimStyle.Render("⏸")
	case "disabled":
		return dimStyle.Render("off")
	}
	return dimStyle.Render("?")
}

func mcpWord(status string) string {
	return map[string]string{"connected": "Connected", "needs_auth": "Needs authentication", "failed": "Failed",
		"pending": "Pending approval", "disabled": "Disabled", "unknown": "Unknown"}[status]
}

func (m *model) mcpAgents() []string {
	var out []string
	if m.mcpStatus != nil {
		for _, a := range m.mcpStatus.Agents {
			out = append(out, a.Agent)
		}
	}
	sort.Strings(out)
	return out
}

func (m *model) viewMCP(height int) string {
	if m.mcpForm != nil {
		return m.mcpForm.View()
	}
	var b strings.Builder
	agents := m.mcpAgents()
	rows := m.mcpRows()
	cur := clamp(m.mcpCur, len(rows))
	nameW, typW, onW, agW := 24, 7, 5, 10
	tgtW := max(12, m.w-nameW-typW-onW-agW*len(agents)-6)

	head := "  " + pad("Server", nameW) + pad("Type", typW) + pad("On", onW)
	for _, a := range agents {
		head += pad(a, agW)
	}
	b.WriteString(headerStyle.Render(head+"Target") + "\n")
	if m.mcpErr != "" {
		b.WriteString(errStyle.Render("  "+truncate(m.mcpErr, m.w-4)) + "\n")
	}
	listH := max(3, height-10)
	start, end := window(cur, len(rows), listH)
	shownOwn := false
	for i := start; i < end; i++ {
		r := rows[i]
		var line string
		if r.stack >= 0 {
			s := m.mcpCfg.Servers[r.stack]
			on := okStyle.Render("yes")
			if !s.Enabled {
				on = dimStyle.Render("no")
			}
			line = pad(r.name, nameW) + pad(r.typ, typW) + pad(on, onW)
			for _, a := range agents {
				line += pad(m.mcpCell(a, r.name, s.Enabled), agW)
			}
		} else {
			if !shownOwn {
				b.WriteString(headerStyle.Render("  Added inside agents") + "\n")
				shownOwn = true
			}
			line = pad(r.name, nameW) + pad(r.typ, typW) + pad(dimStyle.Render("own"), onW)
			for _, a := range agents {
				cell := dimStyle.Render("")
				if a == r.agent {
					cell = m.mcpCell(a, r.name, true)
				}
				line += pad(cell, agW)
			}
		}
		line += truncate(r.target, tgtW)
		if i == cur {
			line = selStyle.Render("› " + pad(line, m.w-4))
		} else {
			line = "  " + line
		}
		b.WriteString(line + "\n")
	}
	if len(rows) == 0 {
		b.WriteString(mutedStyle.Render("  No MCP servers in "+mcpConfigRel+" yet. Press a to add one.") + "\n")
	}

	// Details of the selected server: description and each agent's status text.
	if len(rows) > 0 {
		r := rows[cur]
		b.WriteString("\n")
		if r.stack >= 0 {
			s := m.mcpCfg.Servers[r.stack]
			b.WriteString(boldStyle.Render(r.name) + "  " + mutedStyle.Render(s.Description) + "\n")
		} else {
			b.WriteString(boldStyle.Render(r.name) + "  " + mutedStyle.Render("added in "+r.agent+" ("+r.source+"); not part of the stack list") + "\n")
		}
		if m.mcpStatus != nil {
			for _, a := range m.mcpStatus.Agents {
				for _, s := range a.Servers {
					if s.Name == r.name && (r.stack >= 0 || a.Agent == r.agent) {
						b.WriteString("  " + pad(a.Agent, 12) + mcpSymbol(s.Status) + " " + truncate(firstNonEmpty(s.Detail, mcpWord(s.Status)), m.w-20) + "\n")
					}
				}
			}
		}
	}

	// Where the status comes from.
	var notes []string
	switch {
	case m.mcpStatusErr != "":
		notes = append(notes, "Status unavailable: "+m.mcpStatusErr)
	case m.mcpStatus != nil:
		for _, a := range m.mcpStatus.Agents {
			when := "never"
			if a.CheckedAt > 0 {
				when = dur(time.Since(time.Unix(a.CheckedAt, 0))) + " ago"
			}
			n := a.Agent + " checked " + when
			if a.SyncError != "" {
				n += " · " + errStyle.Render("not applied: "+a.SyncError)
			}
			if !a.Managed {
				n += " · " + warnStyle.Render("does not see the stack list yet (recreate the agent)")
			}
			notes = append(notes, n)
		}
		if len(m.mcpStatus.OlderRelays) > 0 {
			notes = append(notes, warnStyle.Render(strings.Join(m.mcpStatus.OlderRelays, ", ")+": relay too old for MCP status; rebuild the agent image"))
		}
	}
	if len(notes) > 0 {
		b.WriteString("\n")
		for _, n := range notes {
			b.WriteString(mutedStyle.Render("  "+truncate(n, m.w-4)) + "\n")
		}
	}
	return b.String()
}

func (m *model) mcpHelp() string {
	if m.mcpForm != nil {
		return help("tab", "next field", "enter", "next / save", "esc", "cancel")
	}
	return help("↑↓", "select", "a", "add", "enter", "edit", "space", "on/off", "d", "delete", "x", "remove from agent", "c", "check now", "r", "reload")
}

func (m *model) keyMCP(key string) (tea.Model, tea.Cmd) {
	rows := m.mcpRows()
	n := len(rows)
	var cur *mcpRow
	if n > 0 {
		cur = &rows[clamp(m.mcpCur, n)]
	}
	switch key {
	case "up", "k":
		m.mcpCur = clamp(m.mcpCur-1, n)
	case "down", "j":
		m.mcpCur = clamp(m.mcpCur+1, n)
	case "r":
		return m, m.loadMCP()
	case "a":
		return m, m.openMCPForm(-1)
	case "enter", "e":
		if cur != nil && cur.stack >= 0 {
			return m, m.openMCPForm(cur.stack)
		}
		if cur != nil {
			m.setFlash(cur.name+" was added inside "+cur.agent+"; it is not part of the stack list. x removes it there.", false)
		}
	case " ":
		if cur != nil && cur.stack >= 0 {
			c := m.mcpCfg
			c.Servers = append([]MCPServer(nil), c.Servers...)
			c.Servers[cur.stack].Enabled = !c.Servers[cur.stack].Enabled
			return m, m.saveMCP(c)
		}
	case "d":
		if cur != nil && cur.stack >= 0 {
			idx, name := cur.stack, cur.name
			m.confirm = &confirmState{prompt: fmt.Sprintf("Remove %s from the stack MCP list (all agents)? (y/N)", name), yes: func(m *model) tea.Cmd {
				c := m.mcpCfg
				c.Servers = append(append([]MCPServer(nil), c.Servers[:idx]...), c.Servers[idx+1:]...)
				return m.saveMCP(c)
			}}
		}
	case "x":
		if cur != nil && cur.stack < 0 {
			agent, name := cur.agent, cur.name
			m.confirm = &confirmState{prompt: fmt.Sprintf("Remove %s from %s? (y/N)", name, agent), yes: func(m *model) tea.Cmd {
				return m.removeAgentMCP(agent, name)
			}}
		}
	case "c":
		c, why := newBrokerClient(m.env)
		if c == nil {
			m.setFlash("Cannot ask the agents: "+why, true)
			return m, nil
		}
		m.setFlash("Checking every agent's MCP servers…", false)
		return m, tea.Batch(func() tea.Msg {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			_ = c.do(ctx, "POST", "/api/mcp/check", map[string]any{}, nil)
			return nil
		}, m.fetchMCPStatus(12*time.Second))
	}
	return m, nil
}

// saveMCP writes the list; the agents pick it up within seconds.
func (m *model) saveMCP(c MCPConfig) tea.Cmd {
	hash, err := saveMCPConfig(m.stack.Root, c, m.mcpHash)
	if err != nil {
		m.setFlash("Not saved: "+err.Error(), true)
		return m.loadMCP()
	}
	m.mcpCfg, m.mcpHash = c, hash
	m.setFlash("Saved "+mcpConfigRel+". The agents apply it within seconds; the status follows.", false)
	return m.fetchMCPStatus(12 * time.Second)
}

func (m *model) removeAgentMCP(agent, name string) tea.Cmd {
	c, why := newBrokerClient(m.env)
	if c == nil {
		m.setFlash("Cannot reach the broker: "+why, true)
		return nil
	}
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 70*time.Second)
		defer cancel()
		if err := c.do(ctx, "POST", "/api/mcp/remove", map[string]any{"agent": agent, "name": name}, nil); err != nil {
			return mcpStatusMsg{err: fmt.Errorf("removing %s from %s: %v", name, agent, err)}
		}
		time.Sleep(6 * time.Second)
		var out mcpStatusResp
		err := c.do(ctx, "GET", "/api/mcp", nil, &out)
		return mcpStatusMsg{resp: &out, err: err}
	}
}

func (m *model) openMCPForm(index int) tea.Cmd {
	v := &mcpFormValues{index: index, Type: "http", Enabled: true}
	if index >= 0 {
		s := m.mcpCfg.Servers[index]
		v.Name, v.Description, v.Enabled = s.Name, s.Description, s.Enabled
		v.Type, _ = s.Config["type"].(string)
		v.URL, _ = s.Config["url"].(string)
		v.Command, _ = s.Config["command"].(string)
		if a, ok := s.Config["args"].([]any); ok {
			var parts []string
			for _, x := range a {
				parts = append(parts, fmt.Sprint(x))
			}
			v.Args = strings.Join(parts, " ")
		}
		v.Headers = formatPairs(s.Config["headers"], ": ")
		v.Env = formatPairs(s.Config["env"], "=")
	}
	taken := map[string]bool{}
	for i, s := range m.mcpCfg.Servers {
		if i != index {
			taken[s.Name] = true
		}
	}
	isStdio := func() bool { return v.Type == "stdio" }
	title := "Add an MCP server for all agents"
	if index >= 0 {
		title = "Edit " + v.Name + " (all agents)"
	}
	m.mcpEdit = v
	m.mcpForm = huh.NewForm(
		huh.NewGroup(
			huh.NewNote().Title(title).Description("Saved to "+mcpConfigRel+"; every agent applies it within seconds.\n${VAR} is filled from the agent's environment (keep secrets in .env), {{agent}} with the agent's name."),
			huh.NewInput().Title("Name").Value(&v.Name).Validate(func(s string) error {
				if !mcpNameRe.MatchString(s) {
					return errors.New("letters, digits, '-', '_' and '.', up to 64 characters")
				}
				if taken[s] {
					return errors.New("another server already has this name")
				}
				return nil
			}),
			huh.NewInput().Title("Description").Value(&v.Description),
			huh.NewSelect[string]().Title("Type").Options(
				huh.NewOption("HTTP (streamable)", "http"), huh.NewOption("SSE", "sse"), huh.NewOption("stdio (a command in each agent)", "stdio")).Value(&v.Type),
			huh.NewConfirm().Title("Enabled").Value(&v.Enabled),
		),
		huh.NewGroup(
			huh.NewInput().Title("URL").Placeholder("http://service:8000/mcp or ${SOME_URL}").Value(&v.URL).Validate(func(s string) error {
				if strings.TrimSpace(s) == "" {
					return errors.New("a URL is required")
				}
				return nil
			}),
			huh.NewInput().Title("Headers").Placeholder("Authorization: Bearer ${MCP_GATEWAY_KEY}; X-Agent: {{agent}}").Value(&v.Headers).Validate(func(s string) error {
				_, err := parsePairs(s)
				return err
			}),
		).WithHideFunc(isStdio),
		huh.NewGroup(
			huh.NewInput().Title("Command").Placeholder("chrome-devtools-mcp").Value(&v.Command).Validate(func(s string) error {
				if strings.TrimSpace(s) == "" {
					return errors.New("a command is required")
				}
				return nil
			}),
			huh.NewInput().Title("Arguments (separated by spaces)").Value(&v.Args),
			huh.NewInput().Title("Environment").Placeholder("NAME=value; OTHER=${FROM_ENV}").Value(&v.Env).Validate(func(s string) error {
				_, err := parseEnvPairs(s)
				return err
			}),
		).WithHideFunc(func() bool { return !isStdio() }),
	).WithWidth(min(m.w-4, 110)).WithShowHelp(false)
	return m.mcpForm.Init()
}

func (m *model) updateMCPForm(msg tea.Msg) (tea.Model, tea.Cmd) {
	f, cmd := m.mcpForm.Update(msg)
	if form, ok := f.(*huh.Form); ok {
		m.mcpForm = form
	}
	switch m.mcpForm.State {
	case huh.StateAborted:
		m.mcpForm, m.mcpEdit = nil, nil
		m.setFlash("Nothing changed.", false)
	case huh.StateCompleted:
		v := m.mcpEdit
		m.mcpForm, m.mcpEdit = nil, nil
		s, err := v.server()
		if err != nil {
			m.setFlash("Not saved: "+err.Error(), true)
			return m, nil
		}
		c := m.mcpCfg
		c.Servers = append([]MCPServer(nil), c.Servers...)
		if v.index >= 0 && v.index < len(c.Servers) {
			c.Servers[v.index] = s
		} else {
			c.Servers = append(c.Servers, s)
			m.mcpCur = len(c.Servers) - 1
		}
		return m, m.saveMCP(c)
	}
	return m, cmd
}

func (v *mcpFormValues) server() (MCPServer, error) {
	s := MCPServer{Name: strings.TrimSpace(v.Name), Description: strings.TrimSpace(v.Description), Enabled: v.Enabled,
		Config: map[string]any{"type": v.Type}}
	if v.Type == "stdio" {
		s.Config["command"] = strings.TrimSpace(v.Command)
		if args := strings.Fields(v.Args); len(args) > 0 {
			list := make([]any, len(args))
			for i, a := range args {
				list[i] = a
			}
			s.Config["args"] = list
		}
		env, err := parseEnvPairs(v.Env)
		if err != nil {
			return s, err
		}
		if env != nil {
			s.Config["env"] = env
		}
	} else {
		s.Config["url"] = strings.TrimSpace(v.URL)
		h, err := parsePairs(v.Headers)
		if err != nil {
			return s, err
		}
		if h != nil {
			s.Config["headers"] = h
		}
	}
	return s, validateMCPEntry(s.Config)
}
