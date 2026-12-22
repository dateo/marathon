package main

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"
)

// fakeQemuLive is qemu-mcp's /live: a 64×48 screen and the input it got.
type fakeQemuLive struct {
	*httptest.Server
	mu     sync.Mutex
	inputs []vmInput
}

func newFakeQemuLive(t *testing.T) *fakeQemuLive {
	f := &fakeQemuLive{}
	img := image.NewRGBA(image.Rect(0, 0, 64, 48))
	img.Set(3, 4, color.RGBA{255, 0, 0, 255})
	var pic bytes.Buffer
	_ = png.Encode(&pic, img)
	f.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer gw" {
			http.Error(w, "no key", http.StatusUnauthorized)
			return
		}
		switch r.URL.Path {
		case "/live/screen":
			w.Header().Set("Content-Type", "image/png")
			w.Write(pic.Bytes())
		case "/live/input":
			var in vmInput
			_ = json.NewDecoder(r.Body).Decode(&in)
			f.mu.Lock()
			f.inputs = append(f.inputs, in)
			f.mu.Unlock()
			w.WriteHeader(http.StatusNoContent)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(f.Close)
	return f
}

// keys: every key event qemu-mcp got, in order, as "+usage" and "-usage".
func (f *fakeQemuLive) keys() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []string
	for _, in := range f.inputs {
		for _, k := range in.Keys {
			sign := "-"
			if k.Down {
				sign = "+"
			}
			out = append(out, sign+strconv.Itoa(int(k.Usage)))
		}
	}
	return out
}

func (f *fakeQemuLive) pointers() []vmPointer {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []vmPointer
	for _, in := range f.inputs {
		if in.Pointer != nil {
			out = append(out, *in.Pointer)
		}
	}
	return out
}

func eventually(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for end := time.Now().Add(5 * time.Second); time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
		if ok() {
			return
		}
	}
	t.Fatalf("timed out waiting for %s", what)
}

// rfbViewer opens a join WebSocket and does the VNC handshake (no
// authentication); it returns the connection and the screen's size.
func rfbViewer(t *testing.T, h *harness, query string) (net.Conn, int, int) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	t.Cleanup(cancel)
	ws, _, err := websocket.Dial(ctx, strings.Replace(h.ui.URL, "http", "ws", 1)+"/api/live/join?"+query, &websocket.DialOptions{
		HTTPHeader: http.Header{"Authorization": {"Bearer ui"}}, Subprotocols: []string{"binary"}})
	if err != nil {
		t.Fatal(err)
	}
	c := websocket.NetConn(context.Background(), ws, websocket.MessageBinary)
	t.Cleanup(func() { c.Close() })
	read := func(n int) []byte {
		b := make([]byte, n)
		if _, err := io.ReadFull(c, b); err != nil {
			t.Fatalf("read: %v", err)
		}
		return b
	}
	if v := string(read(12)); !strings.HasPrefix(v, "RFB 003.") {
		t.Fatalf("version %q", v)
	}
	c.Write([]byte("RFB 003.008\n"))
	types := read(int(read(1)[0]))
	if !bytes.Contains(types, []byte{1}) {
		t.Fatalf("security types %v", types)
	}
	c.Write([]byte{1})
	if r := binary.BigEndian.Uint32(read(4)); r != 0 {
		t.Fatalf("security result %d", r)
	}
	c.Write([]byte{1}) // shared
	init := read(24)
	read(int(binary.BigEndian.Uint32(init[20:])))
	return c, int(binary.BigEndian.Uint16(init[0:])), int(binary.BigEndian.Uint16(init[2:]))
}

func rfbKey(c net.Conn, sym uint32, down bool) {
	p := []byte{4, 0, 0, 0, 0, 0, 0, 0}
	if down {
		p[1] = 1
	}
	binary.BigEndian.PutUint32(p[4:], sym)
	c.Write(p)
}

func rfbPointer(c net.Conn, x, y int, mask byte) {
	p := []byte{5, mask, 0, 0, 0, 0}
	binary.BigEndian.PutUint16(p[2:], uint16(x))
	binary.BigEndian.PutUint16(p[4:], uint16(y))
	c.Write(p)
}

// TestJoinVM: a viewer joins a VM over VNC; its keys arrive as the keys the
// VM's German layout needs, whatever the viewer's own layout, and its clicks
// at the position on the VM's screen.
func TestJoinVM(t *testing.T) {
	q := newFakeQemuLive(t)
	t.Setenv("QEMU_MCP_URL", q.URL)
	h := newHarness(t)
	h.b.browsers = newBrowserLive()
	h.b.cfg.GatewayKey = "gw"

	c, w, ht := rfbViewer(t, h, "vm=fw6d&layout=de-DE")
	if w != 64 || ht != 48 {
		t.Fatalf("screen %d×%d", w, ht)
	}
	// "z" is where US has "y"; "@" is AltGr+Q; Control+C keeps Control.
	rfbKey(c, 'z', true)
	rfbKey(c, 'z', false)
	rfbKey(c, '@', true)
	rfbKey(c, '@', false)
	rfbKey(c, 0xffe3, true)
	rfbKey(c, 'c', true)
	rfbKey(c, 'c', false)
	rfbKey(c, 0xffe3, false)
	rfbPointer(c, 10, 20, 1)
	rfbPointer(c, 10, 20, 0)
	want := "+28 -28 +230 +20 -20 -230 +224 +6 -6 -224" // German z: HID 0x1c
	eventually(t, "the keys", func() bool { return len(q.keys()) >= 10 })
	if got := strings.Join(q.keys(), " "); got != want {
		t.Fatalf("keys\n%s\nwant\n%s", got, want)
	}
	eventually(t, "the click", func() bool { return len(q.pointers()) == 2 })
	p := q.pointers()
	if p[0].X != 10 || p[0].Y != 20 || p[0].W != 64 || p[0].H != 48 || strings.Join(p[0].Press, ",") != "left" || strings.Join(p[1].Release, ",") != "left" {
		t.Fatalf("pointer %+v", p)
	}

	// Bad requests are refused before any WebSocket.
	for _, query := range []string{"vm=../x", "vm=fw6d&layout=xx-XX", "agent=claude-1"} {
		req, _ := http.NewRequest(http.MethodGet, h.ui.URL+"/api/live/join?"+query, nil)
		req.Header.Set("Authorization", "Bearer ui")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusBadRequest {
			t.Errorf("%s: %d", query, resp.StatusCode)
		}
	}
}

func postJSON(t *testing.T, h *harness, path, body string) (int, string) {
	t.Helper()
	req, _ := http.NewRequest(http.MethodPost, h.ui.URL+path, strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer ui")
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(b)
}

// TestJoinPasteVM: paste types the text in the VM's layout, one character
// after the other, and says which characters it has no key for.
func TestJoinPasteVM(t *testing.T) {
	q := newFakeQemuLive(t)
	t.Setenv("QEMU_MCP_URL", q.URL)
	h := newHarness(t)
	h.b.browsers = newBrowserLive()
	h.b.cfg.GatewayKey = "gw"
	code, body := postJSON(t, h, "/api/live/join/paste", `{"vm":"fw6d","layout":"de-DE","text":"Y@\n€☃"}`)
	if code != http.StatusOK || !strings.Contains(body, `"skipped":"☃"`) {
		t.Fatalf("paste: %d %s", code, body)
	}
	// Y: Shift+Z position; @: AltGr+Q; Enter; €: AltGr+E.
	want := "+225 +29 -29 -225 +230 +20 -20 -230 +40 -40 +230 +8 -8 -230"
	if got := strings.Join(q.keys(), " "); got != want {
		t.Fatalf("keys\n%s\nwant\n%s", got, want)
	}
	if code, _ := postJSON(t, h, "/api/live/join/paste", `{"vm":"fw6d","text":""}`); code != http.StatusBadRequest {
		t.Fatalf("empty paste: %d", code)
	}
}

// TestJoinBrowserPasteCopy: paste and copy go to the session's own
// Playwright browser through its MCP session.
func TestJoinBrowserPasteCopy(t *testing.T) {
	f := newFakeBrowserMCP(t)
	t.Setenv("PLAYWRIGHT_MCP_URL", f.URL)
	h := newHarness(t)
	h.b.browsers = newBrowserLive()
	const sess = "aaaaaaaa-0000-4000-8000-000000000001"
	h.b.activity.agents = map[string]*Activity{"claude-1": {Agent: "claude-1", Sessions: []SessionActivity{{SessionID: sess, Pid: 101}}}}
	paste := `{"agent":"claude-1","session":"` + sess + `","text":"a\"b</script>"}`
	if code, body := postJSON(t, h, "/api/live/join/paste", paste); code != http.StatusBadGateway || !strings.Contains(body, "no open browser") {
		t.Fatalf("before a browser: %d %s", code, body)
	}
	mcp := func(body string, sid string) {
		req, _ := http.NewRequest(http.MethodPost, h.hook.URL+"/browser/playwright/mcp", strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer hook")
		req.Header.Set("X-Phei-Proc", "claude-1:101")
		if sid != "" {
			req.Header.Set("Mcp-Session-Id", sid)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		io.Copy(io.Discard, resp.Body)
		resp.Body.Close()
	}
	mcp(`{"jsonrpc":"2.0","id":1,"method":"initialize"}`, "")
	mcp(`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"browser_navigate","arguments":{"url":"https://example.org"}}}`, "s1")

	if code, body := postJSON(t, h, "/api/live/join/paste", paste); code != http.StatusOK {
		t.Fatalf("paste: %d %s", code, body)
	}
	calls := f.tools()
	last := calls[len(calls)-1]
	var args struct{ Code string }
	_ = json.Unmarshal([]byte(last["args"]), &args)
	if last["tool"] != playwrightRunCode || last["session"] != "s1" ||
		args.Code != `async (page) => { await page.keyboard.insertText("a\"b\u003c/script\u003e"); }` {
		t.Fatalf("paste call: %v / %q", last, args.Code)
	}

	req, _ := http.NewRequest(http.MethodGet, h.ui.URL+"/api/live/join/copy?agent=claude-1&session="+sess, nil)
	req.Header.Set("Authorization", "Bearer ui")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || string(b) != "{\"text\":\"hüllo\"}\n" {
		t.Fatalf("copy: %d %s", resp.StatusCode, b)
	}
}

// TestBrowserJoinInput: the key names, Chrome DevTools key combinations,
// clicks and Playwright mouse code a viewer's input becomes.
func TestBrowserJoinInput(t *testing.T) {
	for sym, want := range map[uint32]string{0xff0d: "Enter", 0xffe3: "Control", 'a': "a", 0xdf: "ß", 0x1002603: "☃", 0xfe03: "AltGraph", 0x12345: ""} {
		if got := keyName(sym); got != want {
			t.Errorf("keyName(%#x) = %q, want %q", sym, got, want)
		}
	}
	for _, c := range []struct {
		mods []string
		name string
		want string
	}{
		{[]string{"Control"}, "a", "Control+a"},
		{[]string{"Shift"}, "A", "A"},
		{[]string{"Shift"}, "Tab", "Shift+Tab"},
		{[]string{"AltGraph"}, "@", "@"},
		{[]string{"Control", "Shift"}, "R", "Control+R"},
	} {
		if got := devtoolsCombo(c.mods, c.name); got != c.want {
			t.Errorf("devtoolsCombo(%v, %q) = %q, want %q", c.mods, c.name, got, c.want)
		}
	}
	name, args := devtoolsPointer(0.25, 0.5, nil, []string{"left"})
	if fn, _ := args["function"].(string); name != "evaluate_script" || !strings.Contains(fn, "0.25 * innerWidth, y = 0.5 * innerHeight") || !strings.Contains(fn, "el.click()") {
		t.Fatalf("devtools click: %s %v", name, args)
	}
	if name, _ := devtoolsPointer(0.25, 0.5, []string{"left"}, nil); name != "" {
		t.Fatalf("devtools acts on the button going up only, not %q", name)
	}
	if s := playwrightButton("right", true); s != `await page.mouse.down({ button: "right" });` {
		t.Fatalf("right button: %s", s)
	}
	if s := playwrightButton("wheel-down", true); s != "await page.mouse.wheel(0, 120);" {
		t.Fatalf("wheel: %s", s)
	}
}
