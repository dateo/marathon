package main

import (
	"context"
	_ "embed"
	"encoding/json"
	"fmt"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
)

//go:embed sessions.py
var sessionsScript string

type Session struct {
	Agent        string           `json:"-"`
	ID           string           `json:"id"`
	Project      string           `json:"project"`
	Cwd          string           `json:"cwd"`
	GitBranch    string           `json:"gitBranch"`
	Title        string           `json:"title"`
	FirstPrompt  string           `json:"firstPrompt"`
	Prompts      int              `json:"prompts"`
	Started      int64            `json:"started"`
	LastActivity int64            `json:"lastActivity"`
	Size         int64            `json:"size"`
	Pending      bool             `json:"pending"`     // running, but no prompt/transcript yet
	Model        string           `json:"model"`       // model of the last response
	Models       map[string]int64 `json:"models"`      // output tokens per model
	Skills       map[string]int   `json:"skills"`      // times each skill was loaded
	Context      int64            `json:"context"`     // tokens sent with the last main-thread request
	Compactions  int              `json:"compactions"` // times Claude Code compacted its context
	Usage        TokenWindow      `json:"usage"`
	Live         *struct {
		Pid    int    `json:"pid"`
		Status string `json:"status"`
		Name   string `json:"name"`
		Tmux   string `json:"tmux"`   // session:window.pane, empty outside tmux
		Window string `json:"window"` // tmux window name
	} `json:"live"`
}

func (s Session) Label() string {
	if s.Pending {
		return "New session (no prompt yet)"
	}
	if s.Title != "" {
		return s.Title
	}
	if s.FirstPrompt != "" {
		return s.FirstPrompt
	}
	return "(no prompt)"
}

var srcPrefix = regexp.MustCompile(`^/home/[^/]+/src/[^/]+/`)
var homePrefix = regexp.MustCompile(`^/home/[^/]+`)

// ShortCwd drops /home/<user>/src/<host>/ so "shop/api" is what remains.
func (s Session) ShortCwd() string {
	if s.Cwd == "" {
		return s.Project
	}
	if p := srcPrefix.ReplaceAllString(s.Cwd, ""); p != s.Cwd {
		return p
	}
	return homePrefix.ReplaceAllString(s.Cwd, "~")
}

func (s Session) Matches(q string) bool {
	q = strings.ToLower(q)
	fields := []string{s.Label(), s.FirstPrompt, s.Cwd, s.ID, s.Agent, s.GitBranch}
	if s.Live != nil {
		fields = append(fields, s.Live.Tmux, s.Live.Name)
	}
	for _, f := range fields {
		if strings.Contains(strings.ToLower(f), q) {
			return true
		}
	}
	return false
}

// Sessions lists every session of every running agent, the newest first (sortByAge).
func (s *Stack) Sessions(ctx context.Context, snap Snapshot) ([]Session, map[string]string) {
	var all []Session
	errs := map[string]string{}
	var mu sync.Mutex
	var wg sync.WaitGroup
	for _, st := range snap.Services {
		if !st.Agent || st.Orphan || !st.Running() {
			continue
		}
		wg.Add(1)
		go func(name string) {
			defer wg.Done()
			cctx, cancel := context.WithTimeout(ctx, 60*time.Second)
			defer cancel()
			out, err := s.output(cctx, "docker", "compose", "exec", "-T", name, "python3", "-c", sessionsScript, "list")
			var list []Session
			if err == nil {
				err = json.Unmarshal([]byte(out), &list)
			}
			mu.Lock()
			defer mu.Unlock()
			if err != nil {
				errs[name] = err.Error()
				return
			}
			for i := range list {
				list[i].Agent = name
			}
			all = append(all, list...)
		}(st.Name)
	}
	wg.Wait()
	sortByAge(all)
	return all, errs
}

// sortByAge lists the newest session first, by when it started, so a session
// keeps its place in the list however active it is (the web UI's Sessions page
// and the Sessions tab show this order).
func sortByAge(all []Session) {
	sort.SliceStable(all, func(i, j int) bool {
		if all[i].Started != all[j].Started {
			return all[i].Started > all[j].Started
		}
		return all[i].Agent+"/"+all[i].ID < all[j].Agent+"/"+all[j].ID
	})
}

// DeleteSession removes a session's transcript and file history. end first
// ends the session's Claude process when it is running but not working on a
// turn (sessions.py refuses a busy one).
func (s *Stack) DeleteSession(ctx context.Context, agent, id string, end bool) error {
	args := []string{"compose", "exec", "-T", agent, "python3", "-c", sessionsScript, "delete", id}
	if end {
		args = append(args, "--end")
	}
	out, err := s.output(ctx, "docker", args...)
	var res struct {
		OK    bool   `json:"ok"`
		Error string `json:"error"`
	}
	if jerr := json.Unmarshal([]byte(out), &res); jerr != nil {
		if err != nil {
			return err
		}
		return fmt.Errorf("unexpected output: %v", jerr)
	}
	if !res.OK {
		return fmt.Errorf("%s", res.Error)
	}
	return nil
}

// resumeScript runs in the agent (bash -c, args: cwd id pid). A live session
// is focused in the tmux pane that hosts it; otherwise it is resumed in a new
// window of the agent's "code" tmux session. Detach with Ctrl-b d.
const resumeScript = `
cwd=$1 id=$2 pid=$3
[ -d "$cwd" ] || cwd=$HOME
if [ -n "$pid" ]; then
  panes=$(tmux list-panes -a -F '#{pane_pid} #{session_name}:#{window_index}.#{pane_index}' 2>/dev/null)
  p=$pid
  while [ -n "$p" ] && [ "$p" -gt 1 ]; do
    target=$(printf '%s\n' "$panes" | awk -v p="$p" '$1==p {print $2; exit}')
    if [ -n "$target" ]; then
      tmux select-window -t "${target%.*}" && tmux select-pane -t "$target"
      ` + claudeKeyBinding + `
      exec tmux attach -t "${target%%:*}"
    fi
    p=$(ps -o ppid= -p "$p" | tr -d ' ')
  done
  echo "Session $id is running (pid $pid) but not inside tmux; cannot attach to it."
  sleep 4
  exit 1
fi
cmd="claude --resume $id; exec bash -l"
if tmux has-session -t code 2>/dev/null; then
  tmux new-window -t code: -c "$cwd" -n claude "$cmd"
else
  tmux new-session -d -s code -c "$cwd" -n claude "$cmd"
fi
` + claudeKeyBinding + `
exec tmux attach -t code
`

// attachScript attaches to the agent's "code" tmux session. A new session
// starts with Claude in its first window; when Claude exits the window drops
// to a login shell instead of closing.
const attachScript = `
if ! tmux has-session -t code 2>/dev/null; then
  tmux new-session -d -s code -n claude 'claude; exec bash -l'
fi
` + claudeKeyBinding + `
exec tmux attach -t code
`

// viewScript is the web terminal's view of the agent's "code" tmux session
// ($1 = the view id, $2 = an optional pane): a grouped session view-<id> with
// the same windows but its own current window, so switching in one browser
// view moves no other view and not stackctl's. It goes away with its client.
// tmux reports the view's active pane as the terminal title
// (stack-pane:%N) whenever it changes, also after ^b n or ^b w, so the page
// always knows which session it shows.
const viewScript = `v="view-$1"; p=$2
if ! tmux has-session -t code 2>/dev/null; then
  tmux new-session -d -s code -n claude 'claude; exec bash -l'
fi
` + claudeKeyBinding + `
at=()
if [ -n "$p" ]; then
  # display-message exits 0 for a pane that is gone, with no output.
  w=$(tmux display-message -p -t "$p" '#{window_id}' 2>/dev/null)
  [ -n "$w" ] || { echo "pane $p is gone"; sleep 3; exit 1; }
  at=(\; select-window -t "$w" \; select-pane -t "$p")
fi
# Created and attached in one command, so no view is left behind when the
# attach fails; destroy-unattached then ends it with its client.
exec tmux new-session -t code -s "$v" \; set destroy-unattached on \; set set-titles on \; set set-titles-string 'stack-pane:#{pane_id}' "${at[@]}"
`

// claudeKeyBinding prepares the running tmux server (it also lives in
// agents/tmux.conf, this makes it work before the image is rebuilt):
//   - Ctrl-b C opens a new window running Claude.
//   - copy-command: tmux 3.3 sends no OSC 52 clipboard sequence for mouse-drag
//     copies, so every copy is also piped here and written to all attached
//     clients as OSC 52; the TUI forwards it to the real clipboard.
//   - viewGuard below.
const claudeKeyBinding = `tmux bind-key C new-window -n claude -c '#{pane_current_path}' 'claude; exec bash -l' 2>/dev/null || true
tmux set -s copy-command ` + "'" + tmuxCopyCommand + "'" + ` 2>/dev/null || true
` + viewGuard

// viewGuard keeps a web terminal view's client in its view (also in
// agents/tmux.conf): ^b ( ) L switch sessions, ^b s and D pick another, ^b w
// lists every session's windows, ^b $ renames the view (hostterm.go then
// cannot end it by name), and the session menu (right-click on the status
// left) has Next, Previous, Rename and New Session. A client that left its
// view could not be ended when its tab closes (hostterm.go). In a view, where
// each Claude session is a window, ^b ( and ) go to the previous and next
// window and ^b s and w list only the view's windows; L, D and $ only say so
// and the menu dims those items. Elsewhere (stackctl's attach of code) all
// stay as tmux has them.
//
// ^b w, tested on tmux 3.3a: choose-tree expands its filter without a client
// (#{client_session} is empty, nothing matches and tmux shows the whole tree),
// so run-shell -C puts the view's name in when the key is pressed. f in the
// tree can still clear the filter, so choosing checks the item's session too:
// a template replaces only its first %%, so run-shell -C -t '%%' expands the
// picked item's session and window and selects it only in the view.
const viewGuard = `tmux bind-key '(' if-shell -F '#{m:view-*,#{session_name}}' 'previous-window' 'switch-client -p' 2>/dev/null || true
tmux bind-key ')' if-shell -F '#{m:view-*,#{session_name}}' 'next-window' 'switch-client -n' 2>/dev/null || true
tmux bind-key L if-shell -F '#{m:view-*,#{session_name}}' "display-message 'A web terminal stays in its own view'" 'switch-client -l' 2>/dev/null || true
tmux bind-key s if-shell -F '#{m:view-*,#{session_name}}' 'run-shell -C "choose-tree -Zw -f \"##{==:##{session_name},#{session_name}}\" { run-shell -C -t \"%%\" \"##{?##{==:##{session_name},#{session_name}},select-window -t ##{window_id},display-message \\\"A web terminal stays in its own view\\\"}\" }"' 'choose-tree -Zs' 2>/dev/null || true
tmux bind-key D if-shell -F '#{m:view-*,#{session_name}}' "display-message 'A web terminal stays in its own view'" 'choose-client -Z' 2>/dev/null || true
tmux bind-key '$' if-shell -F '#{m:view-*,#{session_name}}' "display-message 'A web terminal stays in its own view'" "command-prompt -I '#S' \"rename-session -- '%%'\"" 2>/dev/null || true
tmux bind-key w if-shell -F '#{m:view-*,#{session_name}}' 'run-shell -C "choose-tree -Zw -f \"##{==:##{session_name},#{session_name}}\" { run-shell -C -t \"%%\" \"##{?##{==:##{session_name},#{session_name}},select-window -t ##{window_id},display-message \\\"A web terminal stays in its own view\\\"}\" }"' 'choose-tree -Zw' 2>/dev/null || true
tmux bind-key -n MouseDown3StatusLeft display-menu -T '#[align=centre]#{session_name}' -t = -x M -y W '#{?#{m:view-*,#{session_name}},-,}Next' n 'switch-client -n' '#{?#{m:view-*,#{session_name}},-,}Previous' p 'switch-client -p' '' Renumber N 'move-window -r' '#{?#{m:view-*,#{session_name}},-,}Rename' n "command-prompt -I '#S' \"rename-session -- '%%'\"" '' '#{?#{m:view-*,#{session_name}},-,}New Session' s new-session 'New Window' w new-window 2>/dev/null || true`

const tmuxCopyCommand = `b=$(base64 -w0); for t in $(tmux list-clients | cut -d: -f1); do printf "\033]52;c;%s\007" "$b" > "$t" 2>/dev/null; done`
