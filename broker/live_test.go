package main

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

// fakeBrowserMCP stands in for playwright-mcp: initialize names a session,
// tools/call answers over SSE, the screenshot tool with a picture of that
// session.
type fakeBrowserMCP struct {
	*httptest.Server
	mu    sync.Mutex
	calls []map[string]string // tool, session, version, auth
	n     int
}

func newFakeBrowserMCP(t *testing.T) *fakeBrowserMCP {
	f := &fakeBrowserMCP{}
	f.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var m struct {
			ID     any    `json:"id"`
			Method string `json:"method"`
			Params struct {
				Name      string          `json:"name"`
				Arguments json.RawMessage `json:"arguments"`
			} `json:"params"`
		}
		_ = json.NewDecoder(r.Body).Decode(&m)
		sid := r.Header.Get("Mcp-Session-Id")
		if m.Method == "initialize" {
			f.mu.Lock()
			f.n++
			sid = fmt.Sprintf("s%d", f.n)
			f.mu.Unlock()
			w.Header().Set("Mcp-Session-Id", sid)
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprintf(w, `{"jsonrpc":"2.0","id":%v,"result":{}}`, m.ID)
			return
		}
		f.mu.Lock()
		f.calls = append(f.calls, map[string]string{"tool": m.Params.Name, "session": sid,
			"version": r.Header.Get("Mcp-Protocol-Version"), "auth": r.Header.Get("Authorization"), "proc": r.Header.Get("X-Phei-Proc"), "args": string(m.Params.Arguments)})
		f.mu.Unlock()
		id, _ := json.Marshal(m.ID)
		content := `[{"type":"text","text":"done"}]`
		if m.Params.Name == playwrightRunCode && strings.Contains(string(m.Params.Arguments), "mcopy") {
			content = `[{"type":"text","text":"### Result\n\"mcopy:aMO8bGxv:mcopy\""}]` // "hüllo"
		}
		if m.Params.Name == "browser_take_screenshot" {
			content = fmt.Sprintf(`[{"type":"text","text":"Took the screenshot"},{"type":"image","mimeType":"image/png","data":%q}]`,
				base64.StdEncoding.EncodeToString([]byte("PNG of "+sid)))
		}
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprintf(w, "event: message\ndata: {\"jsonrpc\":\"2.0\",\"id\":%s,\"result\":{\"content\":%s}}\n\n", id, content)
	}))
	t.Cleanup(f.Close)
	return f
}

func (f *fakeBrowserMCP) tools() []map[string]string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]map[string]string(nil), f.calls...)
}

// TestLiveBrowser: the agents' MCP traffic to Playwright goes through the
// broker unchanged; the web UI then gets a picture of exactly the browser of
// the session it shows, and none once that browser is closed.
func TestLiveBrowser(t *testing.T) {
	f := newFakeBrowserMCP(t)
	t.Setenv("PLAYWRIGHT_MCP_URL", f.URL)
	h := newHarness(t)
	h.b.browsers = newBrowserLive()
	h.b.activity.agents = map[string]*Activity{"claude-1": {Agent: "claude-1", Sessions: []SessionActivity{
		{SessionID: "aaaaaaaa-0000-4000-8000-000000000001", Pid: 101},
		{SessionID: "aaaaaaaa-0000-4000-8000-000000000002", Pid: 202},
	}}}

	// Two Claude processes, each with its own MCP session.
	mcpCall := func(proc, sid, body string) *http.Response {
		req, _ := http.NewRequest(http.MethodPost, h.hook.URL+"/browser/playwright/mcp", strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer hook")
		req.Header.Set("X-Phei-Proc", proc)
		req.Header.Set("Mcp-Protocol-Version", "2025-06-18")
		req.Header.Set("Accept", "application/json, text/event-stream")
		if sid != "" {
			req.Header.Set("Mcp-Session-Id", sid)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		io.Copy(io.Discard, resp.Body)
		resp.Body.Close()
		return resp
	}
	if r := mcpCall("claude-1:101", "", `{"jsonrpc":"2.0","id":1,"method":"initialize"}`); r.Header.Get("Mcp-Session-Id") != "s1" {
		t.Fatalf("initialize through the broker: %v", r.Header)
	}
	mcpCall("claude-1:202", "", `{"jsonrpc":"2.0","id":1,"method":"initialize"}`)
	// Without the agents' key the broker refuses.
	req, _ := http.NewRequest(http.MethodPost, h.hook.URL+"/browser/playwright/mcp", strings.NewReader(`{}`))
	if resp, _ := http.DefaultClient.Do(req); resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("no key: %d", resp.StatusCode)
	}

	live := func(session string) (int, string) {
		req, _ := http.NewRequest(http.MethodGet, h.ui.URL+"/api/live/browser?agent=claude-1&session="+session, nil)
		req.Header.Set("Authorization", "Bearer ui")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, string(b)
	}
	// No browser opened yet: no picture, and no screenshot call that would open one.
	if code, _ := live("aaaaaaaa-0000-4000-8000-000000000001"); code != http.StatusNoContent {
		t.Fatalf("before any browser step: %d", code)
	}
	mcpCall("claude-1:101", "s1", `{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"browser_navigate","arguments":{"url":"https://example.org"}}}`)
	code, body := live("aaaaaaaa-0000-4000-8000-000000000001")
	if code != http.StatusOK || body != "PNG of s1" {
		t.Fatalf("live picture: %d %q", code, body)
	}
	// The other session has no open browser.
	if code, _ := live("aaaaaaaa-0000-4000-8000-000000000002"); code != http.StatusNoContent {
		t.Fatalf("other session: %d", code)
	}
	calls := f.tools()
	last := calls[len(calls)-1]
	if last["tool"] != "browser_take_screenshot" || last["session"] != "s1" || last["version"] != "2025-06-18" || last["auth"] != "" || calls[0]["proc"] != "" {
		t.Fatalf("calls to Playwright: %v", calls)
	}
	// A second look within the interval reuses the picture.
	live("aaaaaaaa-0000-4000-8000-000000000001")
	if n := len(f.tools()); n != len(calls) {
		t.Fatalf("screenshots taken: %d, want %d", n, len(calls))
	}
	mcpCall("claude-1:101", "s1", `{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"browser_close","arguments":{}}}`)
	if code, _ := live("aaaaaaaa-0000-4000-8000-000000000001"); code != http.StatusNoContent {
		t.Fatalf("after browser_close: %d", code)
	}
}

func TestToolCalls(t *testing.T) {
	got := toolCalls([]byte(`[{"method":"tools/call","params":{"name":"a"}},{"method":"ping"},{"method":"tools/call","params":{"name":"b"}}]`))
	if strings.Join(got, ",") != "a,b" {
		t.Fatalf("batch: %v", got)
	}
	if got := toolCalls(bytes.TrimSpace([]byte(` {"method":"tools/call","params":{"name":"x"}}`))); len(got) != 1 {
		t.Fatalf("one: %v", got)
	}
}

// TestLiveVM: the VM view passes qemu-mcp's /live with the gateway key.
func TestLiveVM(t *testing.T) {
	var gotAuth, gotPath string
	q := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth, gotPath = r.Header.Get("Authorization"), r.URL.String()
		w.Header().Set("Content-Type", "image/png")
		w.Write([]byte("VM screen"))
	}))
	t.Cleanup(q.Close)
	t.Setenv("QEMU_MCP_URL", q.URL)
	h := newHarness(t)
	h.b.cfg.GatewayKey = "gw"
	h.b.browsers = newBrowserLive()
	req, _ := http.NewRequest(http.MethodGet, h.ui.URL+"/api/live/vm/screen?name=fw6d&x=1", nil)
	req.Header.Set("Authorization", "Bearer ui")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if string(b) != "VM screen" || gotAuth != "Bearer gw" || gotPath != "/live/screen?name=fw6d" {
		t.Fatalf("passed: %q %q %q", b, gotAuth, gotPath)
	}
	req, _ = http.NewRequest(http.MethodGet, h.ui.URL+"/api/live/vm/../env", nil)
	req.Header.Set("Authorization", "Bearer ui")
	if resp, _ := http.DefaultClient.Do(req); resp.StatusCode == http.StatusOK {
		t.Fatal("other paths must not pass")
	}
}

// TestLiveDocker: the Docker view passes docker-gate's /live with the gate's
// token, and says when Docker for the agents is off.
func TestLiveDocker(t *testing.T) {
	var gotAuth, gotPath string
	gate := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth, gotPath = r.Header.Get("Authorization"), r.URL.String()
		if r.URL.Path == "/live/logs" {
			w.WriteHeader(http.StatusNotFound)
			w.Write([]byte(`{"message":"no such container"}`))
			return
		}
		w.Write([]byte(`{"containers":[]}`))
	}))
	t.Cleanup(gate.Close)
	t.Setenv("DOCKER_GATE_LIVE_URL", gate.URL)
	h := newHarness(t)
	h.b.browsers = newBrowserLive()
	get := func(path string) (int, string) {
		req, _ := http.NewRequest(http.MethodGet, h.ui.URL+path, nil)
		req.Header.Set("Authorization", "Bearer ui")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		b, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		return resp.StatusCode, string(b)
	}
	if code, body := get("/api/live/docker/containers?agent=claude-2"); code != http.StatusNotFound || !strings.Contains(body, `"off":true`) {
		t.Fatalf("off: %d %s", code, body)
	}
	h.b.cfg.DockerGateToken = "gatetest"
	code, body := get("/api/live/docker/containers?agent=claude-2&x=1")
	if code != http.StatusOK || body != `{"containers":[]}` || gotAuth != "Bearer gatetest" || gotPath != "/live/containers?agent=claude-2" {
		t.Fatalf("passed: %d %q %q %q", code, body, gotAuth, gotPath)
	}
	if code, body := get("/api/live/docker/logs?id=abc"); code != http.StatusNotFound || !strings.Contains(body, "no such container") {
		t.Fatalf("logs error: %d %s", code, body)
	}
	if code, _ := get("/api/live/docker/events"); code == http.StatusOK {
		t.Fatal("other views must not pass")
	}
}
