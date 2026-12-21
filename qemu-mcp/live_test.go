package main

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// TestLiveView: the broker's live view reads the VM list, the screen and the
// console's end over plain HTTP, with the gateway key only.
func TestLiveView(t *testing.T) {
	c, root := testConfig(t)
	t.Setenv("FAKE_QEMU", "1")
	g := newManager(c)
	t.Cleanup(g.stopAll)
	srv := g.server()
	hs := httptest.NewServer(authed("k", g.liveMux()))
	t.Cleanup(hs.Close)
	ms := httptest.NewServer(authed("k", mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return srv }, nil)))
	t.Cleanup(ms.Close)
	s, err := connect(ms.URL, "k")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if res, _ := call(t, s, "vm_start", map[string]any{"name": "fw6d", "drives": []any{
		map[string]any{"path": filepath.Join(root, "ssd.qcow2"), "as": "nvme"}}}); res.IsError {
		t.Fatalf("vm_start: %s", errText(res))
	}
	call(t, s, "vm_console_read", map[string]any{"name": "fw6d", "from": 0, "wait_for": "login: $", "timeout_seconds": 10})

	get := func(path, key string) (*http.Response, string) {
		req, _ := http.NewRequest(http.MethodGet, hs.URL+path, nil)
		req.Header.Set("Authorization", "Bearer "+key)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		return resp, string(b)
	}
	if resp, _ := get("/live/vms", "wrong"); resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("wrong key: %d", resp.StatusCode)
	}
	_, body := get("/live/vms", "k")
	var list struct{ VMs []liveVM }
	if json.Unmarshal([]byte(body), &list) != nil || len(list.VMs) != 1 || list.VMs[0].Name != "fw6d" || !list.VMs[0].Running {
		t.Fatalf("vms: %s", body)
	}
	// Two pictures at once (the agent's and the live view) do not get in each other's way.
	done := make(chan string, 2)
	for range 2 {
		go func() { r, b := get("/live/screen?name=fw6d", "k"); done <- r.Header.Get("Content-Type") + "|" + b }()
	}
	for range 2 {
		select {
		case got := <-done:
			if got != "image/png|\x89PNG fake" {
				t.Fatalf("screen: %q", got)
			}
		case <-time.After(20 * time.Second):
			t.Fatal("screen took too long")
		}
	}
	_, body = get("/live/console?name=fw6d", "k")
	if !strings.Contains(body, "testudo login:") {
		t.Fatalf("console: %s", body)
	}
	if resp, _ := get("/live/screen?name=nope", "k"); resp.StatusCode != http.StatusNotFound {
		t.Fatalf("unknown VM: %d", resp.StatusCode)
	}
}

// TestLiveInput: a joined viewer's keys and clicks reach QEMU as qcodes and
// absolute tablet positions; bad input is refused before QEMU sees it.
func TestLiveInput(t *testing.T) {
	c, root := testConfig(t)
	t.Setenv("FAKE_QEMU", "1")
	log := filepath.Join(t.TempDir(), "input.log")
	t.Setenv("FAKE_QEMU_INPUT", log)
	g := newManager(c)
	t.Cleanup(g.stopAll)
	if _, err := g.start(t.Context(), Spec{Name: "fw6d", Drives: []Drive{{Path: filepath.Join(root, "ssd.qcow2"), As: "nvme"}}}); err != nil {
		t.Fatal(err)
	}
	hs := httptest.NewServer(authed("k", g.liveMux()))
	t.Cleanup(hs.Close)
	post := func(body string) int {
		req, _ := http.NewRequest(http.MethodPost, hs.URL+"/live/input", strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer k")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		return resp.StatusCode
	}
	if code := post(`{"name":"fw6d","keys":[{"usage":225,"down":true},{"usage":4,"down":true}],"pointer":{"x":799,"y":0,"w":800,"h":600,"press":["left"]}}`); code != http.StatusNoContent {
		t.Fatalf("input: %d", code)
	}
	for body, want := range map[string]int{
		`{"name":"fw6d","keys":[{"usage":1,"down":true}]}`:                       http.StatusBadRequest,
		`{"name":"fw6d","pointer":{"x":1,"y":1,"w":0,"h":600}}`:                  http.StatusBadRequest,
		`{"name":"fw6d","pointer":{"x":1,"y":1,"w":8,"h":6,"press":["thumb"]}}`: http.StatusBadRequest,
		`{"name":"nope","keys":[{"usage":4,"down":true}]}`:                       http.StatusNotFound,
	} {
		if code := post(body); code != want {
			t.Errorf("%s: %d, want %d", body, code, want)
		}
	}
	raw, _ := os.ReadFile(log)
	got := strings.TrimSpace(string(raw))
	want := `{"events":[{"data":{"down":true,"key":{"data":"shift","type":"qcode"}},"type":"key"},{"data":{"down":true,"key":{"data":"a","type":"qcode"}},"type":"key"},{"data":{"axis":"x","value":32767},"type":"abs"},{"data":{"axis":"y","value":0},"type":"abs"},{"data":{"button":"left","down":true},"type":"btn"}]}`
	if got != want {
		t.Fatalf("QMP got\n%s\nwant\n%s", got, want)
	}
}
