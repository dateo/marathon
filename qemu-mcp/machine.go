package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"syscall"
	"time"
)

// A running (or ended) VM: its QEMU process, its serial console and QMP.

const consoleKeep = 4 << 20 // console bytes kept per VM

// console is the serial output, with offsets that keep counting when old
// output is dropped, so a reader can continue where it stopped.
type console struct {
	mu     sync.Mutex
	buf    []byte
	base   int64         // offset of buf[0]
	notify chan struct{} // closed and replaced on new output
	closed bool
}

func newConsole() *console { return &console{notify: make(chan struct{})} }

func (c *console) Write(p []byte) (int, error) {
	c.mu.Lock()
	c.buf = append(c.buf, p...)
	if over := len(c.buf) - consoleKeep; over > 0 {
		c.buf = append([]byte(nil), c.buf[over:]...)
		c.base += int64(over)
	}
	close(c.notify)
	c.notify = make(chan struct{})
	c.mu.Unlock()
	return len(p), nil
}

func (c *console) close() {
	c.mu.Lock()
	if !c.closed {
		c.closed = true
		close(c.notify)
		c.notify = make(chan struct{})
	}
	c.mu.Unlock()
}

// end is the offset after the last byte.
func (c *console) end() int64 {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.base + int64(len(c.buf))
}

// since is the output from offset from (clamped to what is kept), the end
// offset, and a channel closed on the next output.
func (c *console) since(from int64) (string, int64, int64, <-chan struct{}, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	end := c.base + int64(len(c.buf))
	if from < c.base {
		from = c.base
	}
	if from > end {
		from = end
	}
	return string(c.buf[from-c.base:]), from, end, c.notify, c.closed
}

var ansiRe = regexp.MustCompile(`\x1b(\[[0-9;?<=>]*[ -/]*[@-~]|\][^\x07\x1b]*(\x07|\x1b\\)|[()][0-9A-Za-z]|[=>78DEHMc])`)

// clean drops terminal escapes and control characters: the agent reads
// text. A line rewritten with carriage returns (a countdown, a progress bar)
// keeps only its last version, as a terminal shows it.
func clean(s string) string {
	s = ansiRe.ReplaceAllString(s, "")
	s = strings.ReplaceAll(s, "\r\n", "\n")
	lines := strings.Split(s, "\n")
	for i, line := range lines {
		if strings.Contains(line, "\r") {
			parts := strings.Split(line, "\r")
			line = ""
			for j := len(parts) - 1; j >= 0; j-- {
				if parts[j] != "" {
					line = parts[j]
					break
				}
			}
		}
		lines[i] = strings.Map(func(r rune) rune {
			if r < 0x20 && r != '\t' {
				return -1
			}
			return r
		}, line)
	}
	return strings.Join(lines, "\n")
}

// qmp is a QEMU Machine Protocol connection, one command at a time.
type qmp struct {
	mu   sync.Mutex
	conn net.Conn
	rd   *bufio.Reader
}

func dialQMP(path string) (*qmp, error) {
	conn, err := net.DialTimeout("unix", path, 5*time.Second)
	if err != nil {
		return nil, err
	}
	q := &qmp{conn: conn, rd: bufio.NewReaderSize(conn, 64<<10)}
	conn.SetDeadline(time.Now().Add(10 * time.Second))
	defer conn.SetDeadline(time.Time{})
	if _, err := q.rd.ReadBytes('\n'); err != nil { // the greeting
		conn.Close()
		return nil, fmt.Errorf("qmp greeting: %w", err)
	}
	if _, err := q.run("qmp_capabilities", nil, 10*time.Second); err != nil {
		conn.Close()
		return nil, err
	}
	return q, nil
}

// run sends one command and returns its "return", skipping events.
func (q *qmp) run(cmd string, args any, timeout time.Duration) (json.RawMessage, error) {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.conn.SetDeadline(time.Now().Add(timeout))
	defer q.conn.SetDeadline(time.Time{})
	req := map[string]any{"execute": cmd}
	if args != nil {
		req["arguments"] = args
	}
	raw, _ := json.Marshal(req)
	if _, err := q.conn.Write(append(raw, '\n')); err != nil {
		return nil, fmt.Errorf("qmp %s: %w", cmd, err)
	}
	for {
		line, err := q.rd.ReadBytes('\n')
		if err != nil {
			return nil, fmt.Errorf("qmp %s: %w", cmd, err)
		}
		var resp struct {
			Return json.RawMessage `json:"return"`
			Error  *struct {
				Class string `json:"class"`
				Desc  string `json:"desc"`
			} `json:"error"`
			Event string `json:"event"`
		}
		if json.Unmarshal(line, &resp) != nil || resp.Event != "" {
			continue
		}
		if resp.Error != nil {
			return nil, fmt.Errorf("qmp %s: %s", cmd, resp.Error.Desc)
		}
		return resp.Return, nil
	}
}

func (q *qmp) close() { q.conn.Close() }

// machine is one VM.
type machine struct {
	plan    *plan
	dir     string
	accel   string
	started time.Time
	cmd     *exec.Cmd
	console *console
	serial  net.Conn
	qmp     *qmp
	done    chan struct{} // closed when QEMU exited

	mu       sync.Mutex
	exitErr  string // why QEMU ended
	stderr   *tail
	stopping bool
}

// tail keeps the last bytes of QEMU's stderr for errors.
type tail struct {
	mu  sync.Mutex
	buf []byte
}

func (t *tail) Write(p []byte) (int, error) {
	t.mu.Lock()
	t.buf = append(t.buf, p...)
	if len(t.buf) > 8192 {
		t.buf = t.buf[len(t.buf)-8192:]
	}
	t.mu.Unlock()
	return len(p), nil
}

// String is what QEMU printed, without its notice that it waits for the
// console (it does, by design, until qemu-mcp connects).
func (t *tail) String() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	var keep []string
	for _, line := range strings.Split(string(t.buf), "\n") {
		if !strings.Contains(line, "QEMU waiting for connection on") {
			keep = append(keep, line)
		}
	}
	return strings.TrimSpace(strings.Join(keep, "\n"))
}

func (m *machine) running() bool {
	select {
	case <-m.done:
		return false
	default:
		return true
	}
}

// launch starts QEMU for p in dir and connects to its console and QMP.
func (c *config) launch(ctx context.Context, p *plan, dir string) (*machine, error) {
	vars := ""
	if p.Firmware == "uefi" {
		vars = p.EFIVars
		if vars == "" {
			vars = filepath.Join(dir, "efi-vars.fd")
		}
		if _, err := os.Stat(vars); errors.Is(err, os.ErrNotExist) {
			if err := copyFile(c.OVMFVars, vars); err != nil {
				return nil, fmt.Errorf("UEFI variables: %w", err)
			}
		}
	}
	m := &machine{plan: p, dir: dir, accel: "tcg", started: time.Now(), console: newConsole(), done: make(chan struct{}), stderr: &tail{}}
	if c.KVM {
		m.accel = "kvm"
	}
	m.cmd = exec.Command(c.Binary, c.args(p, dir, vars)...)
	m.cmd.Stdout = m.stderr
	m.cmd.Stderr = m.stderr
	m.cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := m.cmd.Start(); err != nil {
		return nil, fmt.Errorf("start %s: %w", c.Binary, err)
	}
	go func() {
		err := m.cmd.Wait()
		m.mu.Lock()
		if err != nil {
			m.exitErr = err.Error()
		} else {
			m.exitErr = "exited"
		}
		m.mu.Unlock()
		m.console.close()
		close(m.done)
	}()
	// QEMU waits for the console before it runs the VM: nothing is lost.
	serial, err := dialWhile(ctx, m, filepath.Join(dir, "serial.sock"))
	if err != nil {
		m.kill()
		return nil, err
	}
	m.serial = serial
	go func() {
		log, _ := os.Create(filepath.Join(dir, "serial.log"))
		var w io.Writer = m.console
		if log != nil {
			defer log.Close()
			w = io.MultiWriter(m.console, log)
		}
		_, _ = io.Copy(w, serial)
	}()
	if m.qmp, err = dialQMPWhile(ctx, m, filepath.Join(dir, "qmp.sock")); err != nil {
		m.kill()
		return nil, err
	}
	return m, nil
}

// dialWhile connects to a socket QEMU makes, while QEMU runs (30 s at most).
func dialWhile(ctx context.Context, m *machine, path string) (net.Conn, error) {
	deadline := time.Now().Add(30 * time.Second)
	for {
		conn, err := net.DialTimeout("unix", path, time.Second)
		if err == nil {
			return conn, nil
		}
		if !m.running() {
			return nil, m.failure()
		}
		if time.Now().After(deadline) || ctx.Err() != nil {
			return nil, fmt.Errorf("QEMU did not open %s: %v", filepath.Base(path), err)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

func dialQMPWhile(ctx context.Context, m *machine, path string) (*qmp, error) {
	deadline := time.Now().Add(30 * time.Second)
	for {
		q, err := dialQMP(path)
		if err == nil {
			return q, nil
		}
		if !m.running() {
			return nil, m.failure()
		}
		if time.Now().After(deadline) || ctx.Err() != nil {
			return nil, fmt.Errorf("QEMU's monitor did not answer: %v", err)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// failure is why QEMU ended, with the end of what it printed.
func (m *machine) failure() error {
	<-m.done
	m.mu.Lock()
	defer m.mu.Unlock()
	if s := m.stderr.String(); s != "" {
		return fmt.Errorf("QEMU ended (%s): %s", m.exitErr, s)
	}
	return fmt.Errorf("QEMU ended (%s)", m.exitErr)
}

// kill ends QEMU at once and waits for it.
func (m *machine) kill() {
	if m.cmd.Process != nil {
		_ = syscall.Kill(-m.cmd.Process.Pid, syscall.SIGKILL)
	}
	<-m.done
	m.closeConns()
}

func (m *machine) closeConns() {
	if m.serial != nil {
		m.serial.Close()
	}
	if m.qmp != nil {
		m.qmp.close()
	}
}

// stop powers the VM down like a power button, and kills it if it has not
// ended after grace (or at once with force).
func (m *machine) stop(force bool, grace time.Duration) string {
	m.mu.Lock()
	m.stopping = true
	m.mu.Unlock()
	if !m.running() {
		m.closeConns()
		return "had ended"
	}
	if !force && m.qmp != nil {
		if _, err := m.qmp.run("system_powerdown", nil, 5*time.Second); err == nil {
			select {
			case <-m.done:
				m.closeConns()
				return "shut down"
			case <-time.After(grace):
			}
		}
	}
	if m.qmp != nil {
		_, _ = m.qmp.run("quit", nil, 2*time.Second)
		select {
		case <-m.done:
			m.closeConns()
			if force {
				return "stopped"
			}
			return "stopped after it did not shut down in time"
		case <-time.After(3 * time.Second):
		}
	}
	m.kill()
	return "killed"
}

func copyFile(from, to string) error {
	in, err := os.Open(from)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(to, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	return out.Close()
}
