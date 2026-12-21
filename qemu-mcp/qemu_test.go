package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// The test binary doubles as a fake qemu-system-x86_64 (FAKE_QEMU=1): it
// opens the serial and QMP sockets of its command line, prints a login
// prompt, echoes what is typed, and answers the QMP commands qemu-mcp uses.
// As qemu-img (FAKE_QEMU_IMG=1) it prints its arguments.

func TestMain(m *testing.M) {
	switch {
	case os.Getenv("FAKE_QEMU") == "1":
		fakeQEMU(os.Args[1:])
		os.Exit(0)
	case os.Getenv("FAKE_QEMU_IMG") == "1":
		if os.Getenv("FAKE_QEMU_IMG_FAIL") != "" {
			os.Stderr.WriteString("qemu-img: Could not open image\n")
			os.Exit(1)
		}
		os.Stdout.WriteString(strings.Join(os.Args[1:], " ") + "\n")
		os.Exit(0)
	}
	os.Exit(m.Run())
}

func socketOf(args []string, prefix string) string {
	for _, a := range args {
		if i := strings.Index(a, prefix); i >= 0 {
			return strings.Split(a[i+len(prefix):], ",")[0]
		}
	}
	return ""
}

func fakeQEMU(args []string) {
	if slices.Contains(args, "fail-now") {
		os.Stderr.WriteString("qemu-system-x86_64: -drive fail-now: Could not open\n")
		os.Exit(1)
	}
	serialPath := socketOf(args, "socket,id=ser0,path=")
	qmpPath := socketOf(args, "unix:")
	sl, err := net.Listen("unix", serialPath)
	if err != nil {
		os.Exit(2)
	}
	ql, err := net.Listen("unix", qmpPath)
	if err != nil {
		os.Exit(2)
	}
	serial, err := sl.Accept() // wait=on: the VM runs once the console is there
	if err != nil {
		os.Exit(2)
	}
	serial.Write([]byte("\x1b[2JBooting test image\r\ntestudo login: "))
	go func() {
		rd := bufio.NewReader(serial)
		for {
			line, err := rd.ReadString('\r')
			if err != nil {
				return
			}
			serial.Write([]byte(strings.TrimSuffix(line, "\r") + "\r\n# "))
		}
	}()
	for {
		conn, err := ql.Accept()
		if err != nil {
			return
		}
		conn.Write([]byte(`{"QMP": {"version": {}, "capabilities": []}}` + "\n"))
		rd := bufio.NewReader(conn)
		for {
			line, err := rd.ReadBytes('\n')
			if err != nil {
				break
			}
			var req struct {
				Execute   string         `json:"execute"`
				Arguments map[string]any `json:"arguments"`
			}
			json.Unmarshal(line, &req)
			conn.Write([]byte(`{"event": "SOMETHING", "data": {}}` + "\n"))
			switch req.Execute {
			case "screendump":
				os.WriteFile(req.Arguments["filename"].(string), []byte("\x89PNG fake"), 0o644)
				conn.Write([]byte(`{"return": {}}` + "\n"))
			case "human-monitor-command":
				if strings.Contains(req.Arguments["command-line"].(string), "nosuchkey") {
					conn.Write([]byte(`{"return": "unknown key: 'nosuchkey'\r\n"}` + "\n"))
				} else {
					conn.Write([]byte(`{"return": ""}` + "\n"))
				}
			case "system_powerdown":
				conn.Write([]byte(`{"return": {}}` + "\n"))
				if os.Getenv("FAKE_QEMU_STUBBORN") == "" {
					time.Sleep(50 * time.Millisecond)
					os.Exit(0)
				}
			case "input-send-event":
				if f := os.Getenv("FAKE_QEMU_INPUT"); f != "" {
					b, _ := json.Marshal(req.Arguments)
					out, _ := os.OpenFile(f, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
					out.Write(append(b, '\n'))
					out.Close()
				}
				conn.Write([]byte(`{"return": {}}` + "\n"))
			case "quit":
				conn.Write([]byte(`{"return": {}}` + "\n"))
				os.Exit(0)
			default:
				conn.Write([]byte(`{"return": {}}` + "\n"))
			}
		}
	}
}

// testConfig has one root (a temp dir with a few images) and the fakes.
func testConfig(t *testing.T) (*config, string) {
	t.Helper()
	root := t.TempDir()
	if real, err := filepath.EvalSymlinks(root); err == nil {
		root = real
	}
	for _, f := range []string{"stick.raw", "live.iso", "vars.template"} {
		os.WriteFile(filepath.Join(root, f), []byte("x"), 0o644)
	}
	os.WriteFile(filepath.Join(root, "ssd.qcow2"), qcow2Image(3, "", "", ""), 0o644)
	state, err := os.MkdirTemp("", "qm") // short: unix socket paths are limited
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(state) })
	exe, _ := os.Executable()
	return &config{Key: "k", Roots: []string{root}, StateDir: state, Binary: exe, ImgBinary: exe,
		OVMFCode: "/fw/OVMF_CODE_4M.fd", OVMFVars: filepath.Join(root, "vars.template"),
		MaxVMs: 1, MaxMemMB: 8192, MaxCPUs: 4, PortLow: 20000, PortHigh: 20099, KVM: true}, root
}

func TestResolveStaysInRoots(t *testing.T) {
	c, root := testConfig(t)
	outside := t.TempDir()
	os.WriteFile(filepath.Join(outside, "secret"), []byte("x"), 0o644)
	os.Symlink(filepath.Join(outside, "secret"), filepath.Join(root, "link"))
	os.Symlink(outside, filepath.Join(root, "dirlink"))

	if p, err := c.resolve(filepath.Join(root, "stick.raw"), true); err != nil || p != filepath.Join(root, "stick.raw") {
		t.Fatalf("inside: %q %v", p, err)
	}
	if _, err := c.resolve(filepath.Join(root, "new.qcow2"), false); err != nil {
		t.Fatalf("new file inside: %v", err)
	}
	for _, bad := range []struct {
		p     string
		exist bool
	}{
		{"stick.raw", true},                                  // relative
		{filepath.Join(root, "..", "x"), false},              // .. out
		{filepath.Join(root, "link"), true},                  // symlink out
		{filepath.Join(root, "dirlink", "new.qcow2"), false}, // new file behind a symlinked folder
		{filepath.Join(outside, "secret"), true},
		{filepath.Join(root, "missing.raw"), true},
		{"/etc/passwd", true},
	} {
		if _, err := c.resolve(bad.p, bad.exist); !errors.Is(err, errPath) {
			t.Errorf("%s: want errPath, got %v", bad.p, err)
		}
	}
}

// The appliance test of the session that asked for this: UEFI, a live ISO
// and a stick on USB, an NVMe SSD that keeps its writes, an uplink with NAT
// and a LAN with forwards to the appliance.
func TestArgsForAnApplianceTest(t *testing.T) {
	c, root := testConfig(t)
	p, err := c.check(Spec{Name: "fw6d", MemoryMB: 4096, Drives: []Drive{
		{Path: filepath.Join(root, "live.iso"), As: "cdrom", Boot: 1},
		{Path: filepath.Join(root, "stick.raw"), As: "usb", Snapshot: true},
		{Path: filepath.Join(root, "ssd.qcow2"), As: "nvme", Boot: 2},
	}, NICs: []NIC{
		{Model: "e1000e"},
		{Net: "192.168.1.0/24", Forwards: []Forward{{Port: 20000, Guest: "192.168.1.1:443"}, {Port: 20001, Guest: "192.168.1.1:22"}}},
	}})
	if err != nil {
		t.Fatal(err)
	}
	got := strings.Join(c.args(p, "/st/fw6d", "/st/fw6d/efi-vars.fd"), " ")
	for _, want := range []string{
		"-machine q35,accel=kvm -cpu host -m 4096 -smp 2",
		"-chardev socket,id=ser0,path=/st/fw6d/serial.sock,server=on,wait=on -serial chardev:ser0",
		"-qmp unix:/st/fw6d/qmp.sock,server=on,wait=off",
		"-drive if=pflash,format=raw,unit=0,readonly=on,file=/fw/OVMF_CODE_4M.fd -drive if=pflash,format=raw,unit=1,file=/st/fw6d/efi-vars.fd",
		"-drive id=d0,if=none,file=" + root + "/live.iso,format=raw,media=cdrom,readonly=on -device ide-cd,bus=ide.0,drive=d0,bootindex=1",
		"-device qemu-xhci,id=xhci -drive id=d1,if=none,file=" + root + "/stick.raw,format=raw,snapshot=on -device usb-storage,bus=xhci.0,removable=on,drive=d1",
		"-drive id=d2,if=none,file=" + root + "/ssd.qcow2,format=qcow2 -device nvme,drive=d2,serial=nvme2,bootindex=2",
		"-netdev user,id=n0 -device e1000e,netdev=n0,mac=52:54:00:12:34:56",
		"-netdev user,id=n1,net=192.168.1.0/24,hostfwd=tcp::20000-192.168.1.1:443,hostfwd=tcp::20001-192.168.1.1:22 -device virtio-net-pci,netdev=n1,mac=52:54:00:12:34:57 -device usb-tablet,bus=xhci.0",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in\n%s", want, got)
		}
	}
	if !slices.Equal(p.Ports, []int{20000, 20001}) {
		t.Fatalf("ports %v", p.Ports)
	}
	// BIOS, no KVM, a comma in a path.
	c.KVM = false
	os.WriteFile(filepath.Join(root, "a,b.raw"), []byte("x"), 0o644)
	p, err = c.check(Spec{Name: "b", Firmware: "bios", Drives: []Drive{{Path: filepath.Join(root, "a,b.raw")}}})
	if err != nil {
		t.Fatal(err)
	}
	got = strings.Join(c.args(p, "/st/b", ""), " ")
	if strings.Contains(got, "pflash") || !strings.Contains(got, "accel=tcg -cpu max") || !strings.Contains(got, "file="+root+"/a,,b.raw,format=raw") ||
		!strings.Contains(got, "-netdev user,id=n0 -device virtio-net-pci") ||
		!strings.HasSuffix(got, "-device qemu-xhci,id=xhci -device usb-tablet,bus=xhci.0") {
		t.Fatalf("bios args: %s", got)
	}
}

func TestCheckRefuses(t *testing.T) {
	c, root := testConfig(t)
	img := filepath.Join(root, "stick.raw")
	for _, s := range []Spec{
		{Name: "Bad Name", Drives: []Drive{{Path: img}}},
		{Name: "a"},
		{Name: "a", MemoryMB: 99999, Drives: []Drive{{Path: img}}},
		{Name: "a", CPUs: 9, Drives: []Drive{{Path: img}}},
		{Name: "a", Firmware: "coreboot", Drives: []Drive{{Path: img}}},
		{Name: "a", Drives: []Drive{{Path: img, As: "floppy"}}},
		{Name: "a", Drives: []Drive{{Path: img, Format: "vmdk"}}},
		{Name: "a", Drives: []Drive{{Path: img, Boot: 1}, {Path: img, Boot: 1}}},
		{Name: "a", Drives: []Drive{{Path: "/etc/shadow"}}},
		{Name: "a", Drives: []Drive{{Path: img}}, NICs: []NIC{{Forwards: []Forward{{Port: 22, Guest: "22"}}}}},
		{Name: "a", Drives: []Drive{{Path: img}}, NICs: []NIC{{Forwards: []Forward{{Port: 20000, Guest: "22"}, {Port: 20000, Guest: "80"}}}}},
		{Name: "a", Drives: []Drive{{Path: img}}, NICs: []NIC{{Net: "192.168.1.0/24", Forwards: []Forward{{Port: 20000, Guest: "10.0.0.1:22"}}}}},
		{Name: "a", Drives: []Drive{{Path: img}}, NICs: []NIC{{Forwards: []Forward{{Port: 20000, Guest: "1.2.3.4:x"}}}}},
		{Name: "a", Drives: []Drive{{Path: img}}, NICs: []NIC{{Net: "fe80::/64"}}},
		{Name: "a", Drives: []Drive{{Path: img}}, NICs: []NIC{{Model: "rtl8139"}}},
		{Name: "a", Firmware: "bios", EFIVars: filepath.Join(root, "v.fd"), Drives: []Drive{{Path: img}}},
	} {
		if _, err := c.check(s); err == nil {
			t.Errorf("accepted %+v", s)
		}
	}
}

func TestConsoleRead(t *testing.T) {
	c := newConsole()
	c.Write([]byte("\x1b[1;32mOK\x1b[0m booted\r\nlogin: "))
	ctx := context.Background()
	// The latest output, cleaned.
	out := readConsole(ctx, c, ReadIn{})
	if out.Text != "OK booted\nlogin: " || out.Next != c.end() || !out.Running {
		t.Fatalf("latest: %+v", out)
	}
	// Wait for a pattern that comes later.
	from := out.Next
	go func() { time.Sleep(50 * time.Millisecond); c.Write([]byte("root\r\n# ")) }()
	out = readConsole(ctx, c, ReadIn{From: &from, WaitFor: `^# $`, Timeout: 5})
	if !out.Matched || out.Text != "root\n# " || out.From != from {
		t.Fatalf("wait: %+v", out)
	}
	// A pattern that does not come: timed out, with what there is.
	from = out.Next
	out = readConsole(ctx, c, ReadIn{From: &from, WaitFor: "never", Timeout: 1})
	if out.Matched || !out.TimedOut || out.Text != "" {
		t.Fatalf("timeout: %+v", out)
	}
	// Any new output, with from and a timeout.
	go func() { time.Sleep(50 * time.Millisecond); c.Write([]byte("more")) }()
	out = readConsole(ctx, c, ReadIn{From: &from, Timeout: 5})
	if out.Text != "more" || out.TimedOut {
		t.Fatalf("new output: %+v", out)
	}
	// max_chars keeps the newest.
	out = readConsole(ctx, c, ReadIn{From: new(int64), MaxChars: 4})
	if out.Text != "more" || !out.Truncated {
		t.Fatalf("max_chars: %+v", out)
	}
	if out := readConsole(ctx, c, ReadIn{WaitFor: "("}); !strings.Contains(out.Text, "not a valid regular expression") {
		t.Fatalf("bad regexp: %+v", out)
	}
	// An ended VM stops the wait at once.
	c.close()
	from = c.end()
	start := time.Now()
	if out := readConsole(ctx, c, ReadIn{From: &from, WaitFor: "never", Timeout: 30}); out.Running || out.TimedOut || time.Since(start) > 2*time.Second {
		t.Fatalf("ended: %+v", out)
	}
}

// What OVMF printed in a real run: private-mode escapes and a countdown
// that rewrites its line.
func TestCleanAsATerminalShowsIt(t *testing.T) {
	in := "\x1b[=3h\x1b[=3hBdsDxe: loading\r\nPress ESC in 5 seconds.\rPress ESC in 4 seconds.\rPress ESC in 1 seconds.\r\nShell> \x1b[1;33mver\x1b[0m\r\n"
	if got := clean(in); got != "BdsDxe: loading\nPress ESC in 1 seconds.\nShell> ver\n" {
		t.Fatalf("clean: %q", got)
	}
	if got := clean("50%\r100%\r"); got != "100%" {
		t.Fatalf("trailing CR: %q", got)
	}
	tl := &tail{}
	tl.Write([]byte("qemu-system-x86_64: -chardev socket,id=ser0,path=/tmp/s,server=on,wait=on: info: QEMU waiting for connection on: disconnected:unix:/tmp/s,server=on\n"))
	if tl.String() != "" {
		t.Fatalf("the waiting notice is not an error: %q", tl.String())
	}
	tl.Write([]byte("qemu-system-x86_64: Could not open 'x'\n"))
	if tl.String() != "qemu-system-x86_64: Could not open 'x'" {
		t.Fatalf("tail: %q", tl.String())
	}
}

func TestConsoleKeepsOffsetsWhenDropping(t *testing.T) {
	c := newConsole()
	c.Write(make([]byte, consoleKeep))
	c.Write([]byte("tail"))
	if c.end() != consoleKeep+4 {
		t.Fatalf("end %d", c.end())
	}
	text, from, _, _, _ := c.since(0)
	if from != 4 || !strings.HasSuffix(text, "tail") {
		t.Fatalf("from %d", from)
	}
}

// call runs an MCP tool through the HTTP server, as an agent would.
func call(t *testing.T, s *mcp.ClientSession, name string, args any) (*mcp.CallToolResult, map[string]any) {
	t.Helper()
	res, err := s.CallTool(context.Background(), &mcp.CallToolParams{Name: name, Arguments: args})
	if err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	var out map[string]any
	if res.StructuredContent != nil {
		raw, _ := json.Marshal(res.StructuredContent)
		json.Unmarshal(raw, &out)
	}
	return res, out
}

func errText(res *mcp.CallToolResult) string {
	if !res.IsError || len(res.Content) == 0 {
		return ""
	}
	if tc, ok := res.Content[0].(*mcp.TextContent); ok {
		return tc.Text
	}
	return "?"
}

type bearer struct{ key string }

func (b bearer) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	r.Header.Set("Authorization", "Bearer "+b.key)
	return http.DefaultTransport.RoundTrip(r)
}

func connect(url, key string) (*mcp.ClientSession, error) {
	client := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "1"}, nil)
	return client.Connect(context.Background(), &mcp.StreamableClientTransport{Endpoint: url,
		HTTPClient: &http.Client{Transport: bearer{key}}}, nil)
}

// TestVMThroughMCP: start a VM (the fake QEMU), wait for its login prompt,
// log in, take a screenshot, press keys, stop it; with the gateway key only.
func TestVMThroughMCP(t *testing.T) {
	c, root := testConfig(t)
	t.Setenv("FAKE_QEMU", "1")
	g := newManager(c)
	t.Cleanup(g.stopAll)
	srv := g.server()
	hs := httptest.NewServer(authed("k", mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return srv }, nil)))
	t.Cleanup(hs.Close)

	if _, err := connect(hs.URL, "wrong"); err == nil {
		t.Fatal("connected with a wrong key")
	}
	s, err := connect(hs.URL, "k")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	res, vm := call(t, s, "vm_start", map[string]any{"name": "fw6d", "drives": []any{
		map[string]any{"path": filepath.Join(root, "ssd.qcow2"), "as": "nvme"},
	}, "nics": []any{map[string]any{"forwards": []any{map[string]any{"port": 20050, "guest": "22"}}}}})
	if res.IsError {
		t.Fatalf("vm_start: %s", errText(res))
	}
	if vm["state"] != "running" || vm["accel"] != "kvm" || !strings.Contains(vm["forwards"].([]any)[0].(string), "qemu-mcp:20050") {
		t.Fatalf("started: %v", vm)
	}
	if _, err := os.Stat(filepath.Join(c.StateDir, "fw6d", "efi-vars.fd")); err != nil {
		t.Fatalf("UEFI variables not made from the template: %v", err)
	}

	// The limit: one VM at a time here.
	res, _ = call(t, s, "vm_start", map[string]any{"name": "two", "drives": []any{map[string]any{"path": filepath.Join(root, "stick.raw")}}})
	if !strings.Contains(errText(res), "QEMU_MAX_VMS") {
		t.Fatalf("second VM: %q", errText(res))
	}

	_, out := call(t, s, "vm_console_read", map[string]any{"name": "fw6d", "from": 0, "wait_for": "login: $", "timeout_seconds": 10})
	if out["matched"] != true || out["text"] != "Booting test image\ntestudo login: " {
		t.Fatalf("login prompt: %v", out)
	}
	next := out["next"]
	call(t, s, "vm_console_send", map[string]any{"name": "fw6d", "text": "root"})
	_, out = call(t, s, "vm_console_read", map[string]any{"name": "fw6d", "from": next, "wait_for": "# $", "timeout_seconds": 10})
	if out["matched"] != true || out["text"] != "root\n# " {
		t.Fatalf("after login: %v", out)
	}

	res, _ = call(t, s, "vm_screenshot", map[string]any{"name": "fw6d"})
	if res.IsError || len(res.Content) != 2 {
		t.Fatalf("screenshot: %s", errText(res))
	}
	if img, ok := res.Content[0].(*mcp.ImageContent); !ok || img.MIMEType != "image/png" || string(img.Data) != "\x89PNG fake" {
		t.Fatalf("screenshot content: %#v", res.Content[0])
	}

	if res, _ = call(t, s, "vm_send_keys", map[string]any{"name": "fw6d", "keys": []string{"esc", "ctrl-alt-f2"}}); res.IsError {
		t.Fatalf("keys: %s", errText(res))
	}
	if res, _ = call(t, s, "vm_send_keys", map[string]any{"name": "fw6d", "keys": []string{"nosuchkey"}}); !strings.Contains(errText(res), "unknown key") {
		t.Fatalf("unknown key: %q", errText(res))
	}
	if res, _ = call(t, s, "vm_send_keys", map[string]any{"name": "fw6d", "keys": []string{"ret; quit"}}); !res.IsError {
		t.Fatal("a monitor command passed as a key")
	}

	_, out = call(t, s, "vm_stop", map[string]any{"name": "fw6d", "timeout_seconds": 5})
	if out["result"] != "VM fw6d shut down" {
		t.Fatalf("stop: %v", out)
	}
	_, list := call(t, s, "vm_list", map[string]any{})
	vms := list["vms"].([]any)
	if len(vms) != 1 || vms[0].(map[string]any)["state"] != "ended" {
		t.Fatalf("after stop: %v", list)
	}
	// The console stays readable after the end.
	_, out = call(t, s, "vm_console_read", map[string]any{"name": "fw6d", "from": 0})
	if !strings.Contains(out["text"].(string), "testudo login:") || out["running"] != false {
		t.Fatalf("console after end: %v", out)
	}
	// Start again under the same name, then forget it.
	if res, _ = call(t, s, "vm_start", map[string]any{"name": "fw6d", "drives": []any{map[string]any{"path": filepath.Join(root, "stick.raw"), "as": "usb"}}}); res.IsError {
		t.Fatalf("restart: %s", errText(res))
	}
	call(t, s, "vm_stop", map[string]any{"name": "fw6d", "force": true, "forget": true})
	_, list = call(t, s, "vm_list", map[string]any{})
	if len(list["vms"].([]any)) != 0 {
		t.Fatalf("after forget: %v", list)
	}
}

func TestStartFailureShowsQEMUsError(t *testing.T) {
	c, root := testConfig(t)
	t.Setenv("FAKE_QEMU", "1")
	g := newManager(c)
	_, err := g.start(context.Background(), Spec{Name: "fail-now", Drives: []Drive{{Path: filepath.Join(root, "stick.raw")}}})
	if err == nil || !strings.Contains(err.Error(), "Could not open") {
		t.Fatalf("want QEMU's error, got %v", err)
	}
	// The name is free again.
	g.mu.Lock()
	_, held := g.vms["fail-now"]
	g.mu.Unlock()
	if held {
		t.Fatal("a failed start keeps its name")
	}
}

func TestStopEndsAStubbornGuest(t *testing.T) {
	c, root := testConfig(t)
	t.Setenv("FAKE_QEMU", "1")
	t.Setenv("FAKE_QEMU_STUBBORN", "1")
	g := newManager(c)
	m, err := g.start(context.Background(), Spec{Name: "s", Drives: []Drive{{Path: filepath.Join(root, "stick.raw")}}})
	if err != nil {
		t.Fatal(err)
	}
	if res := m.stop(false, 200*time.Millisecond); res != "stopped after it did not shut down in time" {
		t.Fatalf("stop: %s", res)
	}
}

func TestDisks(t *testing.T) {
	c, root := testConfig(t)
	t.Setenv("FAKE_QEMU_IMG", "1")
	g := newManager(c)
	ctx := context.Background()
	_, out, err := g.toolDiskCreate(ctx, nil, DiskCreateIn{Path: filepath.Join(root, "new.qcow2"), Size: "20G"})
	if err != nil || out.Result != "create -f qcow2 "+root+"/new.qcow2 20G" {
		t.Fatalf("create: %q %v", out.Result, err)
	}
	_, out, err = g.toolDiskCreate(ctx, nil, DiskCreateIn{Path: filepath.Join(root, "over.qcow2"), Backing: filepath.Join(root, "ssd.qcow2")})
	if err != nil || out.Result != "create -f qcow2 -b "+root+"/ssd.qcow2 -F qcow2 "+root+"/over.qcow2" {
		t.Fatalf("overlay: %q %v", out.Result, err)
	}
	for _, in := range []DiskCreateIn{
		{Path: filepath.Join(root, "stick.raw"), Size: "1G"}, // exists
		{Path: filepath.Join(root, "n.raw")},                 // no size
		{Path: filepath.Join(root, "n.raw"), Size: "1G; rm"}, // bad size
		{Path: "/tmp/n.qcow2", Size: "1G"},                   // outside
		{Path: filepath.Join(root, "n.raw"), Format: "vmdk"}, // format
		{Path: filepath.Join(root, "n.raw"), Format: "raw", Backing: filepath.Join(root, "ssd.qcow2")},
	} {
		if _, _, err := g.toolDiskCreate(ctx, nil, in); err == nil {
			t.Errorf("accepted %+v", in)
		}
	}
	if _, out, err = g.toolDiskInfo(ctx, nil, DiskPathIn{Path: filepath.Join(root, "ssd.qcow2")}); err != nil || out.Result != "info -U -f qcow2 --output=json "+root+"/ssd.qcow2" {
		t.Fatalf("info: %q %v", out.Result, err)
	}
	if _, _, err = g.toolDiskConvert(ctx, nil, DiskConvertIn{From: filepath.Join(root, "ssd.qcow2"), To: filepath.Join(root, "ssd.raw")}); err != nil {
		t.Fatalf("convert: %v", err)
	}
	t.Setenv("FAKE_QEMU_IMG_FAIL", "1")
	if _, _, err = g.toolDiskInfo(ctx, nil, DiskPathIn{Path: filepath.Join(root, "ssd.qcow2")}); err == nil || !strings.Contains(err.Error(), "Could not open image") {
		t.Fatalf("qemu-img's error: %v", err)
	}
}
