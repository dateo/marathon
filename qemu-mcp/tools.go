package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// The MCP tools: start, watch, drive and stop VMs, and make and read disks.

type manager struct {
	cfg *config
	mu  sync.Mutex
	vms map[string]*machine
}

func newManager(cfg *config) *manager { return &manager{cfg: cfg, vms: map[string]*machine{}} }

func (g *manager) get(name string) (*machine, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	m, ok := g.vms[name]
	if !ok {
		return nil, fmt.Errorf("no VM named %q (vm_list shows them)", name)
	}
	return m, nil
}

func (g *manager) start(ctx context.Context, s Spec) (*machine, error) {
	p, err := g.cfg.check(s)
	if err != nil {
		return nil, err
	}
	g.mu.Lock()
	running := 0
	for name, m := range g.vms {
		if !m.running() {
			continue
		}
		if name == p.Name {
			g.mu.Unlock()
			return nil, fmt.Errorf("VM %q runs already: stop it first", p.Name)
		}
		running++
		for _, a := range m.plan.Ports {
			for _, b := range p.Ports {
				if a == b {
					g.mu.Unlock()
					return nil, fmt.Errorf("port %d is forwarded by VM %q", a, name)
				}
			}
		}
	}
	if running >= g.cfg.MaxVMs {
		g.mu.Unlock()
		return nil, fmt.Errorf("%d VMs run already, the most at once (QEMU_MAX_VMS): stop one first", running)
	}
	old := g.vms[p.Name]
	delete(g.vms, p.Name)
	g.vms[p.Name] = nil // holds the name while QEMU starts
	g.mu.Unlock()
	if old != nil {
		old.closeConns()
	}
	release := func() {
		g.mu.Lock()
		if g.vms[p.Name] == nil {
			delete(g.vms, p.Name)
		}
		g.mu.Unlock()
	}
	for _, port := range p.Ports {
		if !freePort(port) {
			release()
			return nil, fmt.Errorf("port %d is in use", port)
		}
	}
	dir := filepath.Join(g.cfg.StateDir, p.Name)
	_ = os.RemoveAll(dir)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		release()
		return nil, err
	}
	m, err := g.cfg.launch(ctx, p, dir)
	if err != nil {
		release()
		return nil, err
	}
	g.mu.Lock()
	g.vms[p.Name] = m
	g.mu.Unlock()
	return m, nil
}

func (g *manager) stopAll() {
	g.mu.Lock()
	vms := make([]*machine, 0, len(g.vms))
	for _, m := range g.vms {
		if m != nil {
			vms = append(vms, m)
		}
	}
	g.mu.Unlock()
	for _, m := range vms {
		if m.running() {
			m.kill()
		}
	}
}

// ---- tool inputs and outputs ------------------------------------------------

type VMInfo struct {
	Name     string   `json:"name"`
	State    string   `json:"state" jsonschema:"running or ended"`
	Ended    string   `json:"ended,omitempty" jsonschema:"why QEMU ended"`
	Accel    string   `json:"accel" jsonschema:"kvm, or tcg (emulated, much slower)"`
	MemoryMB int      `json:"memory_mb"`
	CPUs     int      `json:"cpus"`
	Uptime   string   `json:"uptime"`
	Drives   []string `json:"drives"`
	Forwards []string `json:"forwards,omitempty" jsonschema:"reach the guest from your agent at these addresses"`
	Console  int64    `json:"console_end" jsonschema:"console offset after the last output"`
	QEMULog  string   `json:"qemu_log,omitempty" jsonschema:"the end of what QEMU printed, if anything"`
}

func info(m *machine) VMInfo {
	p := m.plan
	v := VMInfo{Name: p.Name, State: "running", Accel: m.accel, MemoryMB: p.MemoryMB, CPUs: p.CPUs,
		Uptime: time.Since(m.started).Round(time.Second).String(), Console: m.console.end(), QEMULog: m.stderr.String()}
	if !m.running() {
		v.State = "ended"
		m.mu.Lock()
		v.Ended = m.exitErr
		m.mu.Unlock()
	}
	for _, d := range p.Drives {
		s := fmt.Sprintf("%s %s (%s", d.As, d.Path, d.Format)
		if d.Snapshot {
			s += ", writes discarded"
		}
		if d.ReadOnly {
			s += ", read-only"
		}
		if d.Boot > 0 {
			s += fmt.Sprintf(", boot %d", d.Boot)
		}
		v.Drives = append(v.Drives, s+")")
	}
	for i, n := range p.NICs {
		for _, f := range n.Forwards {
			proto := "tcp"
			if f.UDP {
				proto = "udp"
			}
			v.Forwards = append(v.Forwards, fmt.Sprintf("qemu-mcp:%d → card %d %s %s", f.Port, i+1, proto, f.Guest))
		}
	}
	return v
}

type NameIn struct {
	Name string `json:"name"`
}

type ListOut struct {
	VMs   []VMInfo `json:"vms"`
	KVM   bool     `json:"kvm" jsonschema:"whether VMs run with KVM"`
	Roots []string `json:"roots" jsonschema:"the folders images and disks may be in"`
	Max   int      `json:"max_vms"`
}

type ReadIn struct {
	Name     string `json:"name"`
	From     *int64 `json:"from,omitempty" jsonschema:"console offset to read from (next of the last read); omit for the latest output"`
	WaitFor  string `json:"wait_for,omitempty" jsonschema:"a regular expression (Go syntax) to wait for in the output from 'from' on, such as 'login: $'"`
	Timeout  int    `json:"timeout_seconds,omitempty" jsonschema:"how long to wait for wait_for or for any new output: default 60 with wait_for, else 0; at most 600"`
	MaxChars int    `json:"max_chars,omitempty" jsonschema:"at most this much text, the newest; default 16000"`
}

type ReadOut struct {
	Text      string `json:"text" jsonschema:"console output, terminal escapes removed"`
	From      int64  `json:"from"`
	Next      int64  `json:"next" jsonschema:"pass as from to read on"`
	Matched   bool   `json:"matched,omitempty"`
	TimedOut  bool   `json:"timed_out,omitempty"`
	Truncated bool   `json:"truncated,omitempty" jsonschema:"older output was left out (max_chars)"`
	Running   bool   `json:"running"`
}

type SendIn struct {
	Name    string `json:"name"`
	Text    string `json:"text" jsonschema:"what to type on the serial console; control characters such as \u0003 (Ctrl-C) work"`
	NoEnter bool   `json:"no_enter,omitempty" jsonschema:"do not press Enter after the text"`
}

type KeysIn struct {
	Name string   `json:"name"`
	Keys []string `json:"keys" jsonschema:"keys for the VM's screen and keyboard, in QEMU's names, such as ret, esc, f2, ctrl-alt-f2, shift-a"`
}

type StopIn struct {
	Name    string `json:"name"`
	Force   bool   `json:"force,omitempty" jsonschema:"end QEMU at once, like pulling the plug"`
	Timeout int    `json:"timeout_seconds,omitempty" jsonschema:"how long the guest may take to shut down after the power button; default 60, at most 600"`
	Forget  bool   `json:"forget,omitempty" jsonschema:"also drop the VM from the list, with its console output"`
}

type Done struct {
	Result string `json:"result"`
}

type DiskCreateIn struct {
	Path    string `json:"path" jsonschema:"absolute path of the new image; it must not exist"`
	Size    string `json:"size,omitempty" jsonschema:"such as 20G or 512M; with backing, defaults to the backing image's size"`
	Format  string `json:"format,omitempty" jsonschema:"qcow2 (default) or raw"`
	Backing string `json:"backing,omitempty" jsonschema:"for qcow2: an image the new one starts from and records only changes to (an overlay)"`
}

type DiskPathIn struct {
	Path string `json:"path"`
}

type DiskConvertIn struct {
	From   string `json:"from"`
	To     string `json:"to" jsonschema:"must not exist"`
	Format string `json:"format,omitempty" jsonschema:"of the new image: raw (default) or qcow2"`
}

var sizeRe = regexp.MustCompile(`^[0-9]{1,6}[KMGT]?$`)

// ---- the server -------------------------------------------------------------

func (g *manager) server() *mcp.Server {
	srv := mcp.NewServer(&mcp.Implementation{Name: "qemu-mcp", Version: "1"}, &mcp.ServerOptions{
		Instructions: "Runs QEMU VMs for you, for testing Linux images: boot an image (UEFI or BIOS) from disks you attach as NVMe, " +
			"SATA, virtio, USB stick or CD-ROM, follow and type on its serial console, take screenshots, press keys, and make, " +
			"read and convert disk images. Images must be in the shared repositories (vm_list shows the folders); paths are " +
			"the same as in your agent. A forward makes a guest port reachable from your agent as qemu-mcp:<port>. Use " +
			"snapshot on drives that must stay unchanged; without it the VM writes to the image. Stop VMs when done: few run at once.",
	})
	mcp.AddTool(srv, &mcp.Tool{Name: "vm_start", Description: "Start a VM. It boots at once; read its serial console with vm_console_read " +
		"(for a Linux guest, put console=ttyS0 on the kernel command line) or look at its screen with vm_screenshot."}, g.toolStart)
	mcp.AddTool(srv, &mcp.Tool{Name: "vm_list", Description: "The VMs, running and ended, with their drives, forwards and console offset; whether KVM is there; the allowed folders."}, g.toolList)
	mcp.AddTool(srv, &mcp.Tool{Name: "vm_console_read", Description: "Read a VM's serial console from an offset, optionally waiting until a regular expression shows up. " +
		"Pass the returned next as from to read on without repeats."}, g.toolRead)
	mcp.AddTool(srv, &mcp.Tool{Name: "vm_console_send", Description: "Type text on a VM's serial console, with Enter after it unless no_enter."}, g.toolSend)
	mcp.AddTool(srv, &mcp.Tool{Name: "vm_screenshot", Description: "A PNG picture of the VM's screen (the graphics card, not the serial console)."}, g.toolScreenshot)
	mcp.AddTool(srv, &mcp.Tool{Name: "vm_send_keys", Description: "Press keys on the VM's keyboard, one key or chord after the other (for boot menus, firmware setup, a graphical console)."}, g.toolKeys)
	mcp.AddTool(srv, &mcp.Tool{Name: "vm_stop", Description: "Shut a VM down with the power button, and end it if it does not within the timeout (or at once with force). Its console stays readable unless forget."}, g.toolStop)
	mcp.AddTool(srv, &mcp.Tool{Name: "disk_create", Description: "Make a new, empty disk image (or a qcow2 overlay on a backing image)."}, g.toolDiskCreate)
	mcp.AddTool(srv, &mcp.Tool{Name: "disk_info", Description: "qemu-img info of an image: format, virtual size, space used, backing file. Works while a VM uses it."}, g.toolDiskInfo)
	mcp.AddTool(srv, &mcp.Tool{Name: "disk_convert", Description: "Convert an image, such as a VM's qcow2 disk to raw so other tools can read its partitions. Stop the VM that writes it first."}, g.toolDiskConvert)
	return srv
}

func (g *manager) toolStart(ctx context.Context, _ *mcp.CallToolRequest, in Spec) (*mcp.CallToolResult, VMInfo, error) {
	m, err := g.start(ctx, in)
	if err != nil {
		return nil, VMInfo{}, err
	}
	return nil, info(m), nil
}

func (g *manager) toolList(_ context.Context, _ *mcp.CallToolRequest, _ struct{}) (*mcp.CallToolResult, ListOut, error) {
	g.mu.Lock()
	out := ListOut{VMs: []VMInfo{}, KVM: g.cfg.KVM, Roots: g.cfg.Roots, Max: g.cfg.MaxVMs}
	for _, m := range g.vms {
		if m != nil {
			out.VMs = append(out.VMs, info(m))
		}
	}
	g.mu.Unlock()
	sort.Slice(out.VMs, func(i, j int) bool { return out.VMs[i].Name < out.VMs[j].Name })
	return nil, out, nil
}

func (g *manager) toolRead(ctx context.Context, _ *mcp.CallToolRequest, in ReadIn) (*mcp.CallToolResult, ReadOut, error) {
	m, err := g.get(in.Name)
	if err != nil {
		return nil, ReadOut{}, err
	}
	return nil, *readConsole(ctx, m.console, in), nil
}

// readConsole is vm_console_read on a console; an invalid wait_for or
// limits come back as text, not as a failure.
func readConsole(ctx context.Context, c *console, in ReadIn) *ReadOut {
	maxChars := in.MaxChars
	if maxChars <= 0 || maxChars > 100000 {
		maxChars = 16000
	}
	var re *regexp.Regexp
	if in.WaitFor != "" {
		var err error
		if re, err = regexp.Compile("(?m)" + in.WaitFor); err != nil {
			return &ReadOut{Text: "wait_for is not a valid regular expression: " + err.Error()}
		}
	}
	timeout := in.Timeout
	if timeout <= 0 && re != nil {
		timeout = 60
	}
	timeout = min(timeout, 600)
	from := int64(-1)
	if in.From != nil {
		from = *in.From
	}
	deadline := time.Now().Add(time.Duration(timeout) * time.Second)
	for {
		start := from
		if start < 0 {
			start = c.end() - int64(maxChars)
		}
		raw, got, end, notify, closed := c.since(start)
		text := clean(raw)
		out := &ReadOut{From: got, Next: end, Running: !closed}
		done := false
		switch {
		case re != nil:
			done = re.MatchString(text)
			out.Matched = done
		case in.From != nil && timeout > 0:
			done = end > got // any new output
		default:
			done = true
		}
		if !done && (closed || time.Now().After(deadline)) {
			out.TimedOut = !closed
			done = true
		}
		if done {
			if r := []rune(text); len(r) > maxChars {
				text, out.Truncated = string(r[len(r)-maxChars:]), true
			}
			out.Text = text
			return out
		}
		select {
		case <-notify:
		case <-time.After(time.Until(deadline)):
		case <-ctx.Done():
			out.Text, out.TimedOut = text, true
			return out
		}
	}
}

func (g *manager) toolSend(_ context.Context, _ *mcp.CallToolRequest, in SendIn) (*mcp.CallToolResult, Done, error) {
	m, err := g.get(in.Name)
	if err != nil {
		return nil, Done{}, err
	}
	if !m.running() {
		return nil, Done{}, fmt.Errorf("VM %q has ended", in.Name)
	}
	if len(in.Text) > 8192 {
		return nil, Done{}, errors.New("text: at most 8192 bytes at a time")
	}
	text := in.Text
	if !in.NoEnter {
		text += "\r"
	}
	m.serial.SetWriteDeadline(time.Now().Add(10 * time.Second))
	if _, err := m.serial.Write([]byte(text)); err != nil {
		return nil, Done{}, fmt.Errorf("console: %w", err)
	}
	return nil, Done{Result: fmt.Sprintf("typed %d bytes; output continues from offset %d", len(text), m.console.end())}, nil
}

func (g *manager) toolScreenshot(_ context.Context, _ *mcp.CallToolRequest, in NameIn) (*mcp.CallToolResult, any, error) {
	m, err := g.get(in.Name)
	if err != nil {
		return nil, nil, err
	}
	if !m.running() {
		return nil, nil, fmt.Errorf("VM %q has ended", in.Name)
	}
	png, err := m.screen()
	if err != nil {
		return nil, nil, err
	}
	return &mcp.CallToolResult{Content: []mcp.Content{
		&mcp.ImageContent{Data: png, MIMEType: "image/png"},
		&mcp.TextContent{Text: fmt.Sprintf("Screen of %s, %d bytes.", in.Name, len(png))},
	}}, nil, nil
}

func (g *manager) toolKeys(_ context.Context, _ *mcp.CallToolRequest, in KeysIn) (*mcp.CallToolResult, Done, error) {
	m, err := g.get(in.Name)
	if err != nil {
		return nil, Done{}, err
	}
	if !m.running() {
		return nil, Done{}, fmt.Errorf("VM %q has ended", in.Name)
	}
	if len(in.Keys) == 0 || len(in.Keys) > 64 {
		return nil, Done{}, errors.New("keys: 1 to 64")
	}
	for _, k := range in.Keys {
		if !keyRe.MatchString(k) {
			return nil, Done{}, fmt.Errorf("key %q: QEMU key names joined by -, such as ctrl-alt-f2", k)
		}
	}
	for _, k := range in.Keys {
		raw, err := m.qmp.run("human-monitor-command", map[string]any{"command-line": "sendkey " + k}, 5*time.Second)
		if err != nil {
			return nil, Done{}, err
		}
		var msg string
		if json.Unmarshal(raw, &msg) == nil && strings.TrimSpace(msg) != "" {
			return nil, Done{}, fmt.Errorf("key %q: %s", k, strings.TrimSpace(msg))
		}
		time.Sleep(50 * time.Millisecond)
	}
	return nil, Done{Result: fmt.Sprintf("pressed %d keys", len(in.Keys))}, nil
}

func (g *manager) toolStop(_ context.Context, _ *mcp.CallToolRequest, in StopIn) (*mcp.CallToolResult, Done, error) {
	m, err := g.get(in.Name)
	if err != nil {
		return nil, Done{}, err
	}
	grace := in.Timeout
	if grace <= 0 {
		grace = 60
	}
	res := m.stop(in.Force, time.Duration(min(grace, 600))*time.Second)
	if in.Forget {
		g.mu.Lock()
		if g.vms[in.Name] == m {
			delete(g.vms, in.Name)
		}
		g.mu.Unlock()
		_ = os.RemoveAll(m.dir)
	}
	return nil, Done{Result: fmt.Sprintf("VM %s %s", in.Name, res)}, nil
}

// qemuImg runs qemu-img (15 minutes at most) and returns its output.
func (g *manager) qemuImg(ctx context.Context, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Minute)
	defer cancel()
	out, err := exec.CommandContext(ctx, g.cfg.ImgBinary, args...).CombinedOutput()
	if err != nil {
		return "", fmt.Errorf("qemu-img %s: %v: %s", args[0], err, strings.TrimSpace(string(out)))
	}
	return strings.TrimSpace(string(out)), nil
}

func format(f, def string) (string, error) {
	switch f {
	case "":
		return def, nil
	case "raw", "qcow2":
		return f, nil
	}
	return "", fmt.Errorf("%w: format %q: raw or qcow2", errInvalid, f)
}

func (g *manager) newPath(p string) (string, error) {
	real, err := g.cfg.resolve(p, false)
	if err != nil {
		return "", err
	}
	if _, err := os.Lstat(real); err == nil {
		return "", fmt.Errorf("%s exists already", p)
	}
	return real, nil
}

func (g *manager) toolDiskCreate(ctx context.Context, _ *mcp.CallToolRequest, in DiskCreateIn) (*mcp.CallToolResult, Done, error) {
	f, err := format(in.Format, "qcow2")
	if err != nil {
		return nil, Done{}, err
	}
	path, err := g.newPath(in.Path)
	if err != nil {
		return nil, Done{}, err
	}
	args := []string{"create", "-f", f}
	if in.Backing != "" {
		if f != "qcow2" {
			return nil, Done{}, errors.New("backing needs format qcow2")
		}
		b, bf, err := g.image(in.Backing)
		if err != nil {
			return nil, Done{}, err
		}
		args = append(args, "-b", b, "-F", bf)
	} else if in.Size == "" {
		return nil, Done{}, errors.New("size is required without backing")
	}
	args = append(args, path)
	if in.Size != "" {
		if !sizeRe.MatchString(in.Size) {
			return nil, Done{}, fmt.Errorf("size %q: such as 20G or 512M", in.Size)
		}
		args = append(args, in.Size)
	}
	out, err := g.qemuImg(ctx, args...)
	if err != nil {
		return nil, Done{}, err
	}
	return nil, Done{Result: out}, nil
}

// image resolves an existing image, finds its format by its content (so
// qemu-img never probes one) and checks the files its header names.
func (g *manager) image(p string) (path, format string, err error) {
	if path, err = g.cfg.resolve(p, true); err != nil {
		return "", "", err
	}
	if format, err = imageFormat(path); err != nil {
		return "", "", err
	}
	if err = g.cfg.checkImage(path, format); err != nil {
		return "", "", err
	}
	return path, format, nil
}

func (g *manager) toolDiskInfo(ctx context.Context, _ *mcp.CallToolRequest, in DiskPathIn) (*mcp.CallToolResult, Done, error) {
	path, f, err := g.image(in.Path)
	if err != nil {
		return nil, Done{}, err
	}
	out, err := g.qemuImg(ctx, "info", "-U", "-f", f, "--output=json", path)
	if err != nil {
		return nil, Done{}, err
	}
	return nil, Done{Result: out}, nil
}

func (g *manager) toolDiskConvert(ctx context.Context, _ *mcp.CallToolRequest, in DiskConvertIn) (*mcp.CallToolResult, Done, error) {
	f, err := format(in.Format, "raw")
	if err != nil {
		return nil, Done{}, err
	}
	from, fromFormat, err := g.image(in.From)
	if err != nil {
		return nil, Done{}, err
	}
	to, err := g.newPath(in.To)
	if err != nil {
		return nil, Done{}, err
	}
	if _, err := g.qemuImg(ctx, "convert", "-U", "-f", fromFormat, "-O", f, from, to); err != nil {
		return nil, Done{}, err
	}
	return nil, Done{Result: fmt.Sprintf("wrote %s (%s)", in.To, f)}, nil
}
