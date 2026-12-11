package main

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
)

// Starting further Claude sessions on an agent (one account, many sessions):
// each runs in its own window of the agent's "code" tmux session, like Ctrl-b C.

// newSessionScript runs in the agent (bash -c, args: folder prompt). It prints
// "<session>:<window>.<pane> <pane id>" of the new window.
const newSessionScript = `dir=${1:-$PWD} prompt=$2
[ -d "$dir" ] || { echo "The folder $dir does not exist in this agent." >&2; exit 2; }
cmd="claude; exec bash -l"
if [ -n "$prompt" ]; then
  # Through a file: a tmux command has a size limit, and "--" keeps a prompt
  # that starts with "-" from being read as an option.
  f=$(mktemp /tmp/stack-prompt-XXXXXX) && printf %s "$prompt" > "$f"
  cmd="p=\$(cat $f); rm -f $f; claude -- \"\$p\"; exec bash -l"
fi
fmt='#{session_name}:#{window_index}.#{pane_index} #{pane_id}'
if tmux has-session -t code 2>/dev/null; then
  tmux new-window -d -P -F "$fmt" -t code: -c "$dir" -n claude "$cmd"
else
  tmux new-session -d -P -F "$fmt" -s code -c "$dir" -n claude "$cmd"
fi
` + claudeKeyBinding

type newSessionForm struct {
	agent       string
	inputs      []textinput.Model // 0 folder, 1 first prompt
	focus       int
	suggestions []string
	sug         int
	busy        bool
	err         string
}

type newSessionMsg struct {
	agent, target, pane string
	open                bool
	err                 error
}

// folderSuggestions lists the agent's session folders, most recent first.
func (m *model) folderSuggestions(agent string) []string {
	latest := map[string]int64{}
	for _, s := range m.sessions {
		if s.Agent == agent && s.Cwd != "" && s.LastActivity > latest[s.Cwd] {
			latest[s.Cwd] = s.LastActivity
		}
	}
	out := make([]string, 0, len(latest))
	for d := range latest {
		out = append(out, d)
	}
	sort.Slice(out, func(i, j int) bool { return latest[out[i]] > latest[out[j]] })
	if len(out) > 6 {
		out = out[:6]
	}
	return out
}

func (m *model) agentRunning(agent string) bool {
	for _, st := range m.snap.Services {
		if st.Name == agent && st.Running() {
			return true
		}
	}
	return false
}

// openNewSession shows the form; folder pre-fills the folder field.
func (m *model) openNewSession(agent, folder string) tea.Cmd {
	if agent == "" {
		m.setFlash("Select an agent first.", true)
		return nil
	}
	if !m.agentRunning(agent) {
		m.setFlash(agent+" is not running. Start it from the Containers tab (A).", true)
		return nil
	}
	w := max(30, min(100, m.w-20))
	dir := newInput("Default: the agent's working folder…", w)
	dir.SetValue(folder)
	prompt := newInput("Review the open merge requests…", w)
	prompt.CharLimit = 0 // no limit: a first prompt can be a whole brief (it travels through a file)
	m.newSession = &newSessionForm{agent: agent, inputs: []textinput.Model{dir, prompt},
		suggestions: m.folderSuggestions(agent), sug: -1}
	return m.newSession.inputs[0].Focus()
}

func (m *model) startNewSession(open bool) tea.Cmd {
	f := m.newSession
	f.busy, f.err = true, ""
	agent := f.agent
	dir := strings.TrimSpace(f.inputs[0].Value())
	prompt := strings.TrimSpace(f.inputs[1].Value())
	st := m.stack
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		out, err := st.output(ctx, "docker", "compose", "exec", "-T", agent, "bash", "-c", newSessionScript, "new-session", dir, prompt)
		if err != nil {
			return newSessionMsg{agent: agent, err: err}
		}
		fields := strings.Fields(lastLine(out))
		msg := newSessionMsg{agent: agent, open: open}
		if len(fields) == 2 {
			msg.target, msg.pane = fields[0], fields[1]
		}
		return msg
	}
}

func (m *model) handleNewSessionMsg(msg newSessionMsg) tea.Cmd {
	f := m.newSession
	if msg.err != nil {
		if f != nil {
			f.busy, f.err = false, "Could not start the session: "+strings.TrimSuffix(msg.err.Error(), ".")+"."
		}
		return nil
	}
	m.newSession = nil
	m.setFlash(fmt.Sprintf("Started a new session on %s (tmux %s).", msg.agent, msg.target), false)
	m.sessLoaded = false
	cmds := []tea.Cmd{m.loadSessions()}
	if msg.open && msg.pane != "" {
		cmds = append(cmds, m.openTerm(msg.agent, "new session on "+msg.agent,
			"compose", "exec", msg.agent, "bash", "-c", gotoPaneScript, "goto", msg.pane))
	}
	return tea.Batch(cmds...)
}

func (m *model) handleNewSessionKey(k tea.KeyMsg) (tea.Model, tea.Cmd) {
	f := m.newSession
	if f.busy {
		return m, nil
	}
	focus := func(i int) tea.Cmd {
		for j := range f.inputs {
			f.inputs[j].Blur()
		}
		f.focus = i
		return f.inputs[i].Focus()
	}
	switch k.String() {
	case "esc":
		m.newSession = nil
		return m, nil
	case "ctrl+o":
		return m, m.startNewSession(true)
	case "ctrl+s":
		return m, m.startNewSession(false)
	case "tab", "shift+tab":
		return m, focus(1 - f.focus)
	case "enter":
		if f.focus == 0 {
			return m, focus(1)
		}
		return m, m.startNewSession(false)
	case "up", "down":
		if f.focus == 0 && len(f.suggestions) > 0 {
			if k.String() == "down" {
				f.sug = (f.sug + 1) % len(f.suggestions)
			} else {
				f.sug = (f.sug - 1 + len(f.suggestions)) % len(f.suggestions)
			}
			f.inputs[0].SetValue(f.suggestions[f.sug])
			f.inputs[0].CursorEnd()
			return m, nil
		}
	}
	var cmd tea.Cmd
	f.inputs[f.focus], cmd = f.inputs[f.focus].Update(k)
	return m, cmd
}

func (m *model) viewNewSession() string {
	f := m.newSession
	var b strings.Builder
	b.WriteString(boldStyle.Render("New session on ") + m.agentChip(f.agent) + "\n")
	b.WriteString(mutedStyle.Render("Starts a session in a new window of the agent's tmux, with the same account. It appears in the Sessions tab.") + "\n\n")
	labels := []string{"Folder", "First prompt (optional)"}
	for i, in := range f.inputs {
		l := labels[i]
		if i == f.focus {
			l = keyStyle.Render(l)
		} else {
			l = boldStyle.Render(l)
		}
		b.WriteString(l + "\n" + in.View() + "\n")
		if i == 0 && len(f.suggestions) > 0 {
			b.WriteString(dimStyle.Render("  Recent folders (↑ ↓):") + "\n")
			for j, s := range f.suggestions {
				marker := "    "
				if j == f.sug {
					marker = keyStyle.Render("  › ")
				}
				b.WriteString(marker + dimStyle.Render(truncate(s, m.w-8)) + "\n")
			}
		}
		b.WriteString("\n")
	}
	switch {
	case f.busy:
		b.WriteString(m.spin.View() + " Starting…\n\n")
	case f.err != "":
		b.WriteString(errStyle.Render("✗ "+f.err) + "\n\n")
	}
	b.WriteString(help("enter", "next / start", "ctrl+o", "start and open", "tab", "switch field", "esc", "cancel"))
	return b.String()
}
