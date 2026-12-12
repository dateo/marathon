package main

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"sync"
	"time"

	"github.com/atotto/clipboard"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/creack/pty"
	"github.com/vito/midterm"
)

// termPane runs a command (docker compose exec … tmux) on a pseudo-terminal
// and keeps a VT emulator of its screen, which the TUI draws inside its own
// layout. Keys typed while the pane is open are encoded and written to the pty.
type termPane struct {
	Title   string
	Agent   string
	vt      *midterm.Terminal
	pty     *os.File
	cmd     *exec.Cmd
	notify  chan struct{}
	started time.Time

	// vtMu serialises everything that touches the emulator: midterm's Write
	// takes no lock, so drawing while tmux output arrived raced and panicked.
	vtMu sync.Mutex

	links linkConfig // set once at start; read-only afterwards

	mu         sync.Mutex
	done       bool
	err        error
	Prefix     bool      // Ctrl-b was the last key: tmux waits for a command key
	copied     string    // text tmux copied, not yet reported to the UI
	lastInput  time.Time // the user's last key or mouse event sent to this pane
	held       string    // a clipboard write without a user action; F2 copies it
	heldNew    bool      // held is not yet reported to the UI
	carry      []byte    // incomplete OSC 52 sequence from the previous read
	lastCopy   string    // reader goroutine only
	lastCopyAt time.Time
}

type termOutputMsg struct{ p *termPane }
type termExitMsg struct {
	p   *termPane
	err error
}

func startTerm(root, agent, title string, rows, cols int, links linkConfig, args ...string) (*termPane, tea.Cmd, error) {
	c := exec.Command("docker", args...)
	c.Dir = root
	c.Env = append(os.Environ(), "TERM=xterm-256color")
	f, err := pty.StartWithSize(c, &pty.Winsize{Rows: uint16(rows), Cols: uint16(cols)})
	if err != nil {
		return nil, nil, err
	}
	vt := midterm.NewTerminal(rows, cols)
	vt.Raw = true           // a real terminal: LF moves down only, no implied CR
	vt.ForwardResponses = f // answer cursor-position / device-attribute queries
	p := &termPane{Title: title, Agent: agent, vt: vt, pty: f, cmd: c, links: links,
		notify: make(chan struct{}, 1), started: time.Now()}
	go p.readLoop()
	return p, p.wait(), nil
}

func (p *termPane) readLoop() {
	// STACKCTL_TERMLOG=<file> records the raw tmux output for debugging.
	var raw *os.File
	if path := os.Getenv("STACKCTL_TERMLOG"); path != "" {
		raw, _ = os.Create(path)
		defer raw.Close()
	}
	buf := make([]byte, 64*1024)
	for {
		n, err := p.pty.Read(buf)
		if n > 0 && raw != nil {
			_, _ = raw.Write(buf[:n])
		}
		if n > 0 {
			p.scanOSC52(buf[:n])
			p.vtMu.Lock()
			_, _ = p.vt.Write(buf[:n])
			p.vtMu.Unlock()
			select { // coalesce: one pending redraw is enough
			case p.notify <- struct{}{}:
			default:
			}
		}
		if err != nil {
			break
		}
	}
	werr := p.cmd.Wait()
	p.pty.Close()
	p.mu.Lock()
	p.done, p.err = true, werr
	p.mu.Unlock()
	close(p.notify)
}

func (p *termPane) wait() tea.Cmd {
	return func() tea.Msg {
		if _, ok := <-p.notify; ok {
			return termOutputMsg{p: p}
		}
		p.mu.Lock()
		defer p.mu.Unlock()
		return termExitMsg{p: p, err: p.err}
	}
}

func (p *termPane) Resize(rows, cols int) {
	p.vtMu.Lock()
	defer p.vtMu.Unlock()
	if rows < 2 || cols < 10 || (rows == p.vt.Height && cols == p.vt.Width) {
		return
	}
	p.vt.Resize(rows, cols)
	_ = pty.Setsize(p.pty, &pty.Winsize{Rows: uint16(rows), Cols: uint16(cols)})
}

func (p *termPane) Send(k tea.KeyMsg) {
	b := keyBytes(k)
	if len(b) == 0 {
		return
	}
	p.mu.Lock()
	p.Prefix = len(b) == 1 && b[0] == 0x02 && !p.Prefix
	p.lastInput = time.Now()
	p.mu.Unlock()
	_, _ = p.pty.Write(b)
}

// copyGestureWindow: how long after the user's key or mouse event in the pane a
// clipboard write (OSC 52) still counts as theirs. tmux's copy mode and Claude
// Code's copy follow a key or a drag; a write without one comes from the agent
// alone (paste-jacking) and is held until the user copies it with F2.
const copyGestureWindow = 2 * time.Second

var osc52 = []byte("\x1b]52;")

// scanOSC52 picks clipboard writes (OSC 52) out of tmux's output. The terminal
// emulator ignores them, so without this a tmux copy never reaches the user.
func (p *termPane) scanOSC52(data []byte) {
	b := append(p.carry, data...)
	p.carry = nil
	for {
		i := bytes.Index(b, osc52)
		if i < 0 {
			for k := len(osc52) - 1; k > 0; k-- { // sequence start split across reads
				if bytes.HasSuffix(b, osc52[:k]) {
					p.carry = append([]byte(nil), b[len(b)-k:]...)
					break
				}
			}
			return
		}
		rest := b[i+len(osc52):]
		end, termLen := -1, 0
		if j := bytes.IndexByte(rest, 0x07); j >= 0 {
			end, termLen = j, 1
		}
		if j := bytes.Index(rest, []byte("\x1b\\")); j >= 0 && (end < 0 || j < end) {
			end, termLen = j, 2
		}
		if end < 0 {
			if len(b)-i < 8<<20 {
				p.carry = append([]byte(nil), b[i:]...)
			}
			return
		}
		p.handleOSC52(rest[:end])
		b = rest[end+termLen:]
	}
}

func (p *termPane) handleOSC52(payload []byte) {
	_, data, ok := bytes.Cut(payload, []byte(";"))
	if !ok || len(data) == 0 || string(data) == "?" {
		return
	}
	text, err := base64.StdEncoding.DecodeString(string(data))
	if err != nil || len(text) == 0 {
		return
	}
	// A keyboard copy arrives twice (tmux's own OSC 52 and copy-command).
	if string(text) == p.lastCopy && time.Since(p.lastCopyAt) < 2*time.Second {
		return
	}
	p.mu.Lock()
	if time.Since(p.lastInput) > copyGestureWindow {
		p.held, p.heldNew = string(text), true
		p.mu.Unlock()
		return
	}
	p.mu.Unlock()
	p.lastCopy, p.lastCopyAt = string(text), time.Now()
	p.forwardCopy(string(text))
}

// forwardCopy writes text to the user's clipboard.
func (p *termPane) forwardCopy(text string) {
	// Both routes: OSC 52 for terminals that support it (also over SSH), the
	// host clipboard (wl-copy/xclip/xsel) for those that do not, e.g. VTE.
	if copyToTerminal != nil {
		copyToTerminal(base64.StdEncoding.EncodeToString([]byte(text)))
	}
	if copyToHost != nil {
		go copyToHost(text)
	}
	p.mu.Lock()
	p.copied = text
	p.mu.Unlock()
}

// TakeHeld reports a clipboard write held since the last call (its length in
// characters, 0 for none).
func (p *termPane) TakeHeld() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	if !p.heldNew {
		return 0
	}
	p.heldNew = false
	return len([]rune(p.held))
}

// HasHeld: whether a held clipboard write waits for the user's F2.
func (p *termPane) HasHeld() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.held != ""
}

// CopyHeld copies the held clipboard write, on the user's explicit request.
func (p *termPane) CopyHeld() int {
	p.mu.Lock()
	text := p.held
	p.held, p.heldNew = "", false
	p.mu.Unlock()
	if text == "" {
		return 0
	}
	p.forwardCopy(text)
	p.TakeCopied()
	return len([]rune(text))
}

// Clipboard sinks; tests replace them.
var (
	copyToTerminal = func(b64 string) { _, _ = fmt.Fprintf(os.Stdout, "\x1b]52;c;%s\x07", b64) }
	copyToHost     = func(text string) { _ = clipboard.WriteAll(text) }
)

// TakeCopied returns text copied since the last call.
func (p *termPane) TakeCopied() string {
	p.mu.Lock()
	defer p.mu.Unlock()
	c := p.copied
	p.copied = ""
	return c
}

// SendMouse forwards a mouse event (SGR encoding) at pane-relative x/y.
func (p *termPane) SendMouse(e tea.MouseEvent, x, y int) {
	if x < 0 || y < 0 || x >= p.vt.Width || y >= p.vt.Height {
		return
	}
	var b int
	switch e.Button {
	case tea.MouseButtonLeft:
		b = 0
	case tea.MouseButtonMiddle:
		b = 1
	case tea.MouseButtonRight:
		b = 2
	case tea.MouseButtonWheelUp:
		b = 64
	case tea.MouseButtonWheelDown:
		b = 65
	case tea.MouseButtonWheelLeft:
		b = 66
	case tea.MouseButtonWheelRight:
		b = 67
	default:
		b = 3
	}
	if e.Action == tea.MouseActionMotion {
		b += 32
	}
	if e.Shift {
		b += 4
	}
	if e.Alt {
		b += 8
	}
	if e.Ctrl {
		b += 16
	}
	final := 'M'
	if e.Action == tea.MouseActionRelease {
		final = 'm'
	}
	p.mu.Lock()
	p.lastInput = time.Now()
	p.mu.Unlock()
	_, _ = fmt.Fprintf(p.pty, "\x1b[<%d;%d;%d%c", b, x+1, y+1, final)
}

// Detach asks tmux to detach (Ctrl-b d) and kills the client if it does not
// exit promptly. The tmux session itself keeps running in the container.
func (p *termPane) Detach() {
	_, _ = p.pty.Write([]byte{0x02, 'd'})
	go func() {
		time.Sleep(2 * time.Second)
		p.mu.Lock()
		done := p.done
		p.mu.Unlock()
		if !done && p.cmd.Process != nil {
			_ = p.cmd.Process.Kill()
		}
	}()
}

func (p *termPane) View() string {
	p.vtMu.Lock()
	defer p.vtMu.Unlock()
	var b strings.Builder
	for row := 0; row < p.vt.Height; row++ {
		if row > 0 {
			b.WriteByte('\n')
		}
		b.WriteString(p.renderLine(row))
		b.WriteString("\x1b[0m")
	}
	return b.String()
}

// renderLine draws one row; should the emulator still fail on an odd
// sequence, that row falls back to plain text instead of taking the TUI down.
func (p *termPane) renderLine(row int) (out string) {
	var b strings.Builder
	defer func() {
		if recover() != nil {
			out = ""
			if row < len(p.vt.Content) {
				out = string(p.vt.Content[row])
			}
		}
	}()
	_ = p.vt.RenderLine(&b, row)
	if spans := findLinks(p.links, p.Agent, p.vt.Content[row]); len(spans) > 0 {
		return linkRendered(b.String(), spans)
	}
	return b.String()
}

// renderLinked is the row as midterm's Line.Display draws it, with an OSC 8
// hyperlink around each span.
func renderLinked(content []rune, format []midterm.Format, spans []linkSpan) string {
	return linkRendered(midterm.Line{Content: content, Format: format}.Display(), spans)
}

// linkRendered puts OSC 8 open/close sequences around the given cells of an
// already rendered row. Escape sequences in it are copied as they are and take
// no cell; every other rune is one cell. A link closes right after its last
// cell, so a trailing reset stays outside it.
func linkRendered(s string, spans []linkSpan) string {
	var b strings.Builder
	cell, next, end := 0, 0, 0 // cell index, next span, b.Len() after the last cell
	open := false
	closeAt := func() {
		out := b.String()
		b.Reset()
		b.WriteString(out[:end])
		b.WriteString("\x1b]8;;\x1b\\")
		b.WriteString(out[end:])
		open = false
	}
	rs := []rune(s)
	for i := 0; i < len(rs); i++ {
		if rs[i] == 0x1b && i+1 < len(rs) && rs[i+1] == '[' {
			j := i + 2
			for j < len(rs) && (rs[j] < 0x40 || rs[j] > 0x7e) {
				j++
			}
			if j < len(rs) {
				j++
			}
			b.WriteString(string(rs[i:j]))
			i = j - 1
			continue
		}
		if open && cell == spans[next-1].End {
			closeAt()
		}
		if !open && next < len(spans) && cell == spans[next].Start {
			b.WriteString("\x1b]8;;" + spans[next].URL + "\x1b\\")
			open = true
			next++
		}
		b.WriteRune(rs[i])
		end = b.Len()
		cell++
	}
	if open {
		closeAt()
	}
	return b.String()
}

// LastLine is the last non-empty screen line, used to explain early exits.
func (p *termPane) LastLine() string {
	p.vtMu.Lock()
	defer p.vtMu.Unlock()
	for row := p.vt.Height - 1; row >= 0; row-- {
		if row < len(p.vt.Content) {
			if s := strings.TrimSpace(string(p.vt.Content[row])); s != "" {
				return s
			}
		}
	}
	return ""
}

func (p *termPane) PrefixActive() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.Prefix
}

// keyBytes encodes a Bubble Tea key event as the bytes a terminal would send.
func keyBytes(k tea.KeyMsg) []byte {
	var s string
	switch k.Type {
	case tea.KeyRunes:
		s = string(k.Runes)
		if k.Paste {
			s = "\x1b[200~" + sanitizePaste(s) + "\x1b[201~"
		}
	case tea.KeySpace:
		s = " "
	case tea.KeyUp:
		s = "\x1b[A"
	case tea.KeyDown:
		s = "\x1b[B"
	case tea.KeyRight:
		s = "\x1b[C"
	case tea.KeyLeft:
		s = "\x1b[D"
	case tea.KeyShiftUp:
		s = "\x1b[1;2A"
	case tea.KeyShiftDown:
		s = "\x1b[1;2B"
	case tea.KeyShiftRight:
		s = "\x1b[1;2C"
	case tea.KeyShiftLeft:
		s = "\x1b[1;2D"
	case tea.KeyCtrlUp:
		s = "\x1b[1;5A"
	case tea.KeyCtrlDown:
		s = "\x1b[1;5B"
	case tea.KeyCtrlRight:
		s = "\x1b[1;5C"
	case tea.KeyCtrlLeft:
		s = "\x1b[1;5D"
	case tea.KeyHome:
		s = "\x1b[H"
	case tea.KeyEnd:
		s = "\x1b[F"
	case tea.KeyPgUp:
		s = "\x1b[5~"
	case tea.KeyPgDown:
		s = "\x1b[6~"
	case tea.KeyDelete:
		s = "\x1b[3~"
	case tea.KeyInsert:
		s = "\x1b[2~"
	case tea.KeyShiftTab:
		s = "\x1b[Z"
	case tea.KeyF1:
		s = "\x1bOP"
	case tea.KeyF2:
		s = "\x1bOQ"
	case tea.KeyF3:
		s = "\x1bOR"
	case tea.KeyF4:
		s = "\x1bOS"
	case tea.KeyF5:
		s = "\x1b[15~"
	case tea.KeyF6:
		s = "\x1b[17~"
	case tea.KeyF7:
		s = "\x1b[18~"
	case tea.KeyF8:
		s = "\x1b[19~"
	case tea.KeyF9:
		s = "\x1b[20~"
	case tea.KeyF10:
		s = "\x1b[21~"
	case tea.KeyF11:
		s = "\x1b[23~"
	case tea.KeyF12:
		s = "\x1b[24~"
	default:
		// Control characters (Ctrl-A…Ctrl-_, Enter, Tab, Esc, Backspace) use
		// their byte value as KeyType.
		if (k.Type >= 0 && k.Type < 32) || k.Type == 127 {
			s = string([]byte{byte(k.Type)})
		}
	}
	if s != "" && k.Alt {
		s = "\x1b" + s
	}
	return []byte(s)
}

// sanitizePaste drops C0 controls but tab, newline and carriage return, DEL
// and C1 controls: every ESC, so nothing in a paste (the clipboard may hold an
// agent's text) can end the bracket early and type the rest.
func sanitizePaste(s string) string {
	return strings.Map(func(r rune) rune {
		if (r < 0x20 && r != '\t' && r != '\n' && r != '\r') || (r >= 0x7f && r <= 0x9f) {
			return -1
		}
		return r
	}, s)
}
