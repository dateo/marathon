package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// fakeVLLM is the model server: it lists models and records the requests it gets.
type fakeVLLM struct {
	*httptest.Server
	mu     sync.Mutex
	models []string
	got    []recorded
	// stream, when set, answers /v1/messages itself (SSE tests).
	stream func(w http.ResponseWriter, r *http.Request)
}

type recorded struct {
	Path, Auth string
	Body       map[string]any
}

func newFakeVLLM(t *testing.T, models ...string) *fakeVLLM {
	f := &fakeVLLM{models: models}
	f.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer vllm-key" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		if r.URL.Path == "/v1/models" {
			f.mu.Lock()
			data := []map[string]any{}
			for _, m := range f.models {
				data = append(data, map[string]any{"id": m, "max_model_len": 32768})
			}
			f.mu.Unlock()
			writeJSON(w, http.StatusOK, map[string]any{"object": "list", "data": data})
			return
		}
		raw, _ := io.ReadAll(r.Body)
		var body map[string]any
		_ = json.Unmarshal(raw, &body)
		f.mu.Lock()
		f.got = append(f.got, recorded{Path: r.URL.Path, Auth: r.Header.Get("Authorization"), Body: body})
		stream := f.stream
		f.mu.Unlock()
		if stream != nil {
			stream(w, r)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"type": "message", "model": body["model"], "content": []any{}})
	}))
	t.Cleanup(f.Close)
	return f
}

func (f *fakeVLLM) requests() []recorded {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]recorded(nil), f.got...)
}

// llmHarness: a broker whose gateway talks to a fake vLLM; claude-local-1 holds "tok-1".
func llmHarness(t *testing.T, models ...string) (*harness, *fakeVLLM) {
	f := newFakeVLLM(t, models...)
	h := newHarness(t)
	h.b.llm = newLLMGateway(f.URL, "vllm-key", filepath.Join(t.TempDir(), "llm.json"),
		[]string{"LLM_TOKEN_LOCAL_1=tok-1", "LLM_TOKEN_LOCAL_2=", "PATH=/bin"})
	return h, f
}

func llmCall(t *testing.T, ctx context.Context, h *harness, path, token string, body any) *http.Response {
	raw, _ := json.Marshal(body)
	req, _ := http.NewRequestWithContext(ctx, http.MethodPost, h.hook.URL+path, bytes.NewReader(raw))
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	return resp
}

var msgBody = map[string]any{"model": "local", "max_tokens": 10, "stream": false,
	"messages": []any{map[string]any{"role": "user", "content": "hi"}}, "system": "be brief"}

// Review Focus 3: only the local agents' own tokens open the gateway.
func TestLLMAuth(t *testing.T) {
	h, f := llmHarness(t, "qwen")
	for _, tok := range []string{"", "hook", "wrong", "phei_x"} {
		resp := llmCall(t, context.Background(), h, "/llm/v1/messages", tok, msgBody)
		resp.Body.Close()
		if resp.StatusCode != http.StatusUnauthorized {
			t.Fatalf("token %q: %d, want 401", tok, resp.StatusCode)
		}
	}
	if len(f.requests()) != 0 {
		t.Fatalf("refused requests reached vLLM: %+v", f.requests())
	}
	resp := llmCall(t, context.Background(), h, "/llm/v1/messages", "tok-1", msgBody)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("local agent token: %d", resp.StatusCode)
	}
	got := f.requests()
	if len(got) != 1 || got[0].Auth != "Bearer vllm-key" || got[0].Path != "/v1/messages" {
		t.Fatalf("forwarded: %+v", got)
	}
	if !h.b.llm.IsLocal("claude-local-1") || h.b.llm.IsLocal("claude-local-2") || h.b.llm.IsLocal("claude-1") {
		t.Fatal("IsLocal: only agents with a token are local")
	}
}

func TestLLMReplacesModel(t *testing.T) {
	h, f := llmHarness(t, "qwen", "llama")
	resp := llmCall(t, context.Background(), h, "/llm/v1/messages", "tok-1", msgBody)
	resp.Body.Close()
	got := f.requests()[0].Body
	if got["model"] != "qwen" {
		t.Fatalf("model sent to vLLM: %v", got["model"])
	}
	want, _ := json.Marshal(msgBody)
	var wantMap map[string]any
	_ = json.Unmarshal(want, &wantMap)
	delete(wantMap, "model")
	delete(got, "model")
	a, _ := json.Marshal(wantMap)
	b, _ := json.Marshal(got)
	if !bytes.Equal(a, b) {
		t.Fatalf("other fields changed:\n%s\n%s", a, b)
	}
}

func TestLLMOnlyKnownPaths(t *testing.T) {
	h, f := llmHarness(t, "qwen")
	resp := llmCall(t, context.Background(), h, "/llm/v1/complete", "tok-1", msgBody)
	resp.Body.Close()
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("/llm/v1/complete: %d", resp.StatusCode)
	}
	req, _ := http.NewRequest(http.MethodGet, h.hook.URL+"/llm/v1/messages", nil)
	req.Header.Set("Authorization", "Bearer tok-1")
	r2, _ := http.DefaultClient.Do(req)
	r2.Body.Close()
	if r2.StatusCode != http.StatusNotFound && r2.StatusCode != http.StatusMethodNotAllowed {
		t.Fatalf("GET /llm/v1/messages: %d", r2.StatusCode)
	}
	resp = llmCall(t, context.Background(), h, "/llm/v1/messages/count_tokens", "tok-1", msgBody)
	resp.Body.Close()
	if got := f.requests(); resp.StatusCode != http.StatusOK || len(got) != 1 || got[0].Path != "/v1/messages/count_tokens" {
		t.Fatalf("count_tokens: %d %+v", resp.StatusCode, got)
	}
}

func TestLLMNotConfigured(t *testing.T) {
	h := newHarness(t)
	for _, g := range []*llmGateway{nil, newLLMGateway("", "key", "", []string{"LLM_TOKEN_LOCAL_1=tok-1"}),
		newLLMGateway("http://x", "", "", []string{"LLM_TOKEN_LOCAL_1=tok-1"})} {
		h.b.llm = g
		resp := llmCall(t, context.Background(), h, "/llm/v1/messages", "tok-1", msgBody)
		raw, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		if resp.StatusCode != http.StatusServiceUnavailable || !strings.Contains(string(raw), "no local model configured") {
			t.Fatalf("not configured: %d %s", resp.StatusCode, raw)
		}
	}
}

// Review Focus 1: a streamed answer reaches the agent event by event.
func TestLLMStreamsUnbuffered(t *testing.T) {
	h, f := llmHarness(t, "qwen")
	release := make(chan struct{})
	defer close(release)
	f.stream = func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		io.WriteString(w, "event: message_start\ndata: {\"type\":\"message_start\"}\n\n")
		w.(http.Flusher).Flush()
		select {
		case <-release:
		case <-r.Context().Done():
		}
	}
	first := make(chan string, 1)
	go func() {
		resp := llmCall(t, context.Background(), h, "/llm/v1/messages", "tok-1", msgBody)
		defer resp.Body.Close()
		line, _ := bufio.NewReader(resp.Body).ReadString('\n')
		first <- line
	}()
	select {
	case line := <-first:
		if !strings.HasPrefix(line, "event: message_start") {
			t.Fatalf("first line: %q", line)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("the first event did not arrive before the stream ended: buffered")
	}
}

// Review Focus 2: an agent that goes away stops the generation upstream.
func TestLLMClientGoneCancelsUpstream(t *testing.T) {
	h, f := llmHarness(t, "qwen")
	cancelled := make(chan struct{})
	f.stream = func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		io.WriteString(w, "event: message_start\ndata: {}\n\n")
		w.(http.Flusher).Flush()
		select {
		case <-r.Context().Done():
			close(cancelled)
		case <-time.After(5 * time.Second):
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	resp := llmCall(t, ctx, h, "/llm/v1/messages", "tok-1", msgBody)
	_, _ = bufio.NewReader(resp.Body).ReadString('\n')
	cancel()
	resp.Body.Close()
	select {
	case <-cancelled:
	case <-time.After(2 * time.Second):
		t.Fatal("vLLM kept generating after the agent went away")
	}
}

func TestLLMSelectPersists(t *testing.T) {
	f := newFakeVLLM(t, "a", "b")
	state := filepath.Join(t.TempDir(), "llm.json")
	g := newLLMGateway(f.URL, "vllm-key", state, nil)
	if err := g.Select(context.Background(), "b"); err != nil {
		t.Fatal(err)
	}
	again := newLLMGateway(f.URL, "vllm-key", state, nil)
	if m, stale, err := again.Current(context.Background()); m != "b" || stale || err != nil {
		t.Fatalf("after restart: %q stale=%v err=%v", m, stale, err)
	}
}

// Without a state directory (BROKER_STATE_DIR empty) the choice holds until a
// restart and nothing is written to the working directory.
func TestLLMSelectWithoutStateDir(t *testing.T) {
	f := newFakeVLLM(t, "a", "b")
	t.Chdir(t.TempDir())
	g := newLLMGateway(f.URL, "vllm-key", "", nil)
	if err := g.Select(context.Background(), "b"); err != nil {
		t.Fatal(err)
	}
	if m, _, err := g.Current(context.Background()); m != "b" || err != nil {
		t.Fatalf("chosen %q err=%v", m, err)
	}
	if left, _ := os.ReadDir("."); len(left) != 0 {
		t.Fatalf("files written: %v", left)
	}
}

func TestLLMSelectRefusesUnknown(t *testing.T) {
	f := newFakeVLLM(t, "a", "b")
	state := filepath.Join(t.TempDir(), "llm.json")
	g := newLLMGateway(f.URL, "vllm-key", state, nil)
	if err := g.Select(context.Background(), "zzz"); err == nil {
		t.Fatal("an unlisted model was accepted")
	}
	if _, err := os.Stat(state); !os.IsNotExist(err) {
		t.Fatalf("state file written for a refused model: %v", err)
	}
}

// Review Focus 5: the chosen model was rotated away on the vLLM server.
func TestLLMSelectedModelRotatedAway(t *testing.T) {
	h, f := llmHarness(t, "a", "b")
	if err := h.b.llm.Select(context.Background(), "b"); err != nil {
		t.Fatal(err)
	}
	f.mu.Lock()
	f.models = []string{"a"}
	f.mu.Unlock()
	h.b.llm.mu.Lock()
	h.b.llm.servers[0].fetched = time.Time{} // the next request lists again
	h.b.llm.mu.Unlock()
	if m, stale, _ := h.b.llm.Current(context.Background()); m != "a" || !stale {
		t.Fatalf("rotated away: %q stale=%v", m, stale)
	}
	resp := llmCall(t, context.Background(), h, "/llm/v1/messages", "tok-1", msgBody)
	resp.Body.Close()
	if got := f.requests(); resp.StatusCode != http.StatusOK || got[len(got)-1].Body["model"] != "a" {
		t.Fatalf("request after rotation: %d %+v", resp.StatusCode, got)
	}
}

func uiCall(t *testing.T, h *harness, method, path string, body any) (int, map[string]any) {
	var rd io.Reader
	if body != nil {
		raw, _ := json.Marshal(body)
		rd = bytes.NewReader(raw)
	}
	req, _ := http.NewRequest(method, h.ui.URL+path, rd)
	req.Header.Set("Authorization", "Bearer ui")
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var out map[string]any
	_ = json.NewDecoder(resp.Body).Decode(&out)
	return resp.StatusCode, out
}

func TestLLMModelsAPI(t *testing.T) {
	h, _ := llmHarness(t, "a", "b")
	code, out := uiCall(t, h, http.MethodGet, "/api/llm/models", nil)
	models, _ := out["models"].([]any)
	if code != http.StatusOK || out["configured"] != true || out["model"] != "a" || len(models) != 2 ||
		models[1].(map[string]any)["maxModelLen"] != float64(32768) {
		t.Fatalf("models: %d %v", code, out)
	}
	if code, _ := uiCall(t, h, http.MethodPut, "/api/llm/model", map[string]any{"model": "b"}); code != http.StatusNoContent {
		t.Fatalf("choose b: %d", code)
	}
	if _, out := uiCall(t, h, http.MethodGet, "/api/llm/models", nil); out["model"] != "b" || out["stale"] != false {
		t.Fatalf("after choosing b: %v", out)
	}
	if code, _ := uiCall(t, h, http.MethodPut, "/api/llm/model", map[string]any{"model": "x"}); code != http.StatusBadRequest {
		t.Fatalf("unlisted model: %d", code)
	}
	h.b.llm = nil
	if code, out := uiCall(t, h, http.MethodGet, "/api/llm/models", nil); code != http.StatusOK || out["configured"] != false {
		t.Fatalf("not configured: %d %v", code, out)
	}
	if code, _ := uiCall(t, h, http.MethodPut, "/api/llm/model", map[string]any{"model": "a"}); code != http.StatusServiceUnavailable {
		t.Fatalf("choose without gateway: %d", code)
	}
}

func TestActivityMarksLocalAgents(t *testing.T) {
	h, _ := llmHarness(t, "a")
	for _, a := range []string{"claude-1", "claude-local-1"} {
		h.post(context.Background(), h.hook.URL, "/relay/activity", "hook", map[string]any{"agent": a, "sessions": []any{}}, nil)
	}
	_, out := uiCall(t, h, http.MethodGet, "/api/activity", nil)
	got := map[string]map[string]any{}
	for _, a := range out["agents"].([]any) {
		m := a.(map[string]any)
		got[m["agent"].(string)] = m
	}
	if got["claude-1"]["local"] != false || got["claude-1"]["model"] != nil {
		t.Fatalf("claude-1: %v", got["claude-1"])
	}
	if got["claude-local-1"]["local"] != true || got["claude-local-1"]["model"] != "a" {
		t.Fatalf("claude-local-1: %v", got["claude-local-1"])
	}
}

// A dead or hanging vLLM must not hold up the web UI: activity skips the model
// lookup when no local agent reports, and a failed listing is remembered briefly.
func TestActivitySkipsModelLookupWithoutLocalAgents(t *testing.T) {
	hang := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-r.Context().Done():
		case <-time.After(5 * time.Second):
		}
	}))
	t.Cleanup(hang.Close)
	h := newHarness(t)
	h.b.llm = newLLMGateway(hang.URL, "vllm-key", filepath.Join(t.TempDir(), "llm.json"), []string{"LLM_TOKEN_LOCAL_1=tok-1"})
	h.post(context.Background(), h.hook.URL, "/relay/activity", "hook", map[string]any{"agent": "claude-1", "sessions": []any{}}, nil)
	start := time.Now()
	uiCall(t, h, http.MethodGet, "/api/activity", nil)
	if d := time.Since(start); d > time.Second {
		t.Fatalf("activity without local agents waited %v on vLLM", d)
	}
}

func TestLLMFailedListingIsCachedBriefly(t *testing.T) {
	var mu sync.Mutex
	hits := 0
	down := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		hits++
		mu.Unlock()
		w.WriteHeader(http.StatusBadGateway)
	}))
	t.Cleanup(down.Close)
	g := newLLMGateway(down.URL, "vllm-key", "", nil)
	for range 3 {
		if _, err := g.Models(context.Background(), g.servers[0]); err == nil {
			t.Fatal("a failing vLLM listed models")
		}
	}
	mu.Lock()
	defer mu.Unlock()
	if hits != 1 {
		t.Fatalf("vLLM asked %d times within the failure cache, want 1", hits)
	}
}

// vLLM's error answers are logged (clipped): a 400 shows why, not just that.
func TestLLMLogsUpstreamErrors(t *testing.T) {
	h, f := llmHarness(t, "qwen")
	f.stream = func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
		io.WriteString(w, `{"error":{"message":"thinking is not supported"}}`)
	}
	buf := &lockedBuffer{}
	log.SetOutput(buf)
	t.Cleanup(func() { log.SetOutput(os.Stderr) })
	resp := llmCall(t, context.Background(), h, "/llm/v1/messages", "tok-1", msgBody)
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusBadRequest || !strings.Contains(string(body), "thinking is not supported") {
		t.Fatalf("the agent must still get vLLM's answer: %d %s", resp.StatusCode, body)
	}
	for deadline := time.Now().Add(2 * time.Second); !strings.Contains(buf.String(), "thinking is not supported"); {
		if time.Now().After(deadline) {
			t.Fatalf("not logged: %q", buf.String())
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// lockedBuffer is a log destination the handler writes while the test reads.
type lockedBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *lockedBuffer) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}
func (l *lockedBuffer) String() string { l.mu.Lock(); defer l.mu.Unlock(); return l.b.String() }

// Claude Code puts some instructions as a "system" role into messages; vLLM
// takes only user and assistant there. The gateway moves them to "system".
func TestLLMMovesSystemMessages(t *testing.T) {
	h, f := llmHarness(t, "qwen")
	for _, tc := range []struct {
		name   string
		system any
		want   any
	}{
		{"no system", nil, "Name the session."},
		{"system string", "be brief", "be brief\n\nName the session."},
		{"system blocks", []any{map[string]any{"type": "text", "text": "be brief"}},
			[]any{map[string]any{"type": "text", "text": "be brief"}, map[string]any{"type": "text", "text": "Name the session."}}},
	} {
		body := map[string]any{"model": "local", "max_tokens": 10, "messages": []any{
			map[string]any{"role": "user", "content": "hi"},
			map[string]any{"role": "system", "content": []any{map[string]any{"type": "text", "text": "Name the session."}}},
		}}
		if tc.system != nil {
			body["system"] = tc.system
		}
		resp := llmCall(t, context.Background(), h, "/llm/v1/messages", "tok-1", body)
		resp.Body.Close()
		got := f.requests()
		sent := got[len(got)-1].Body
		msgs := sent["messages"].([]any)
		if len(msgs) != 1 || msgs[0].(map[string]any)["role"] != "user" {
			t.Fatalf("%s: messages %v", tc.name, msgs)
		}
		a, _ := json.Marshal(sent["system"])
		b, _ := json.Marshal(tc.want)
		if string(a) != string(b) {
			t.Fatalf("%s: system %s, want %s", tc.name, a, b)
		}
	}
}

// VLLM_URL as OpenAI clients want it, ending in /v1, is the same server.
func TestLLMBaseURLIgnoresV1(t *testing.T) {
	for _, raw := range []string{"http://10.0.0.1:8000", "http://10.0.0.1:8000/", "http://10.0.0.1:8000/v1", "http://10.0.0.1:8000/v1/"} {
		g := newLLMGateway(raw, "k", "", []string{"LLM_TOKEN_LOCAL_3=tok-3"})
		if len(g.servers) != 1 || g.servers[0].base.String() != "http://10.0.0.1:8000" {
			t.Errorf("%s: servers %v", raw, g.servers)
		}
		if g.tokens["tok-3"] != "claude-local-3" {
			t.Errorf("tokens %v", g.tokens)
		}
	}
}
