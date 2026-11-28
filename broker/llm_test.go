package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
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
