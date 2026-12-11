package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

// fakeOpenAI is an OpenAI-compatible server without a key: it lists models and
// answers /v1/chat/completions with answer (whole) or stream (SSE lines).
type fakeOpenAI struct {
	*httptest.Server
	mu     sync.Mutex
	got    []map[string]any
	auth   []string
	answer map[string]any
	stream []string
}

func newFakeOpenAI(t *testing.T, models ...string) *fakeOpenAI {
	f := &fakeOpenAI{}
	f.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		f.auth = append(f.auth, r.Header.Get("Authorization"))
		f.mu.Unlock()
		switch r.URL.Path {
		case "/v1/models":
			data := []map[string]any{}
			for _, m := range models {
				data = append(data, map[string]any{"id": m})
			}
			writeJSON(w, http.StatusOK, map[string]any{"data": data})
		case "/v1/chat/completions":
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			f.mu.Lock()
			f.got = append(f.got, body)
			answer, stream := f.answer, f.stream
			f.mu.Unlock()
			if body["stream"] == true {
				w.Header().Set("Content-Type", "text/event-stream")
				for _, l := range stream {
					io.WriteString(w, "data: "+l+"\n\n")
				}
				io.WriteString(w, "data: [DONE]\n\n")
				return
			}
			writeJSON(w, http.StatusOK, answer)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(f.Close)
	return f
}

func (f *fakeOpenAI) requests() []map[string]any {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]map[string]any(nil), f.got...)
}

// Two local agents; the .env vLLM plus a second server added in the web UI.
func twoServers(t *testing.T) (*harness, *fakeVLLM, *fakeOpenAI) {
	h, v := llmHarness(t, "qwen", "llama")
	h.b.llm = newLLMGateway(v.URL, "vllm-key", filepath.Join(t.TempDir(), "llm.json"),
		[]string{"LLM_TOKEN_LOCAL_1=tok-1", "LLM_TOKEN_LOCAL_2=tok-2"})
	o := newFakeOpenAI(t, "phi", "gemma")
	code, out := uiCall(t, h, http.MethodPut, "/api/llm/server", map[string]any{"name": "LM Studio", "type": "openai", "url": o.URL + "/v1"})
	if code != http.StatusOK || out["id"] != "lm-studio" {
		t.Fatalf("add server: %d %v", code, out)
	}
	return h, v, o
}

func TestLLMPerAgentChoice(t *testing.T) {
	h, v, o := twoServers(t)
	o.answer = map[string]any{"id": "chatcmpl-1", "choices": []any{map[string]any{"message": map[string]any{"content": "hello"}, "finish_reason": "stop"}},
		"usage": map[string]any{"prompt_tokens": 7, "completion_tokens": 2}}
	if code, out := uiCall(t, h, http.MethodPut, "/api/llm/model", map[string]any{"agent": "claude-local-2", "server": "lm-studio", "model": "gemma"}); code != http.StatusNoContent {
		t.Fatalf("choose for claude-local-2: %d %v", code, out)
	}
	if code, _ := uiCall(t, h, http.MethodPut, "/api/llm/model", map[string]any{"server": "vllm", "model": "llama"}); code != http.StatusNoContent {
		t.Fatalf("default: %d", code)
	}
	// claude-local-1 follows the default (vLLM, llama); claude-local-2 has its own.
	resp := llmCall(t, context.Background(), h, "/llm/v1/messages", "tok-1", msgBody)
	resp.Body.Close()
	if got := v.requests(); len(got) != 1 || got[0].Body["model"] != "llama" {
		t.Fatalf("claude-local-1 → vLLM: %+v", got)
	}
	resp = llmCall(t, context.Background(), h, "/llm/v1/messages", "tok-2", msgBody)
	var msg map[string]any
	_ = json.NewDecoder(resp.Body).Decode(&msg)
	resp.Body.Close()
	if got := o.requests(); len(got) != 1 || got[0]["model"] != "gemma" {
		t.Fatalf("claude-local-2 → LM Studio: %+v", got)
	}
	content := msg["content"].([]any)
	if msg["type"] != "message" || msg["stop_reason"] != "end_turn" || content[0].(map[string]any)["text"] != "hello" ||
		msg["usage"].(map[string]any)["input_tokens"] != float64(7) {
		t.Fatalf("translated answer: %v", msg)
	}
	// Without a key, the server gets no Authorization: never the agent's token.
	for _, a := range o.auth {
		if a != "" {
			t.Fatalf("Authorization sent to a server without a key: %q", a)
		}
	}
	// The overview shows both servers, the default and each agent's route.
	code, out := uiCall(t, h, http.MethodGet, "/api/llm", nil)
	raw, _ := json.Marshal(out)
	if code != http.StatusOK || strings.Contains(string(raw), "vllm-key") || len(out["servers"].([]any)) != 2 {
		t.Fatalf("overview: %d %s", code, raw)
	}
	agents := out["agents"].([]any)
	a1, a2 := agents[0].(map[string]any), agents[1].(map[string]any)
	if a1["agent"] != "claude-local-1" || a1["choice"] != nil || a1["model"] != "llama" ||
		a2["server"] != "lm-studio" || a2["model"] != "gemma" {
		t.Fatalf("agents: %v", agents)
	}
	// An empty choice: claude-local-2 follows the default again.
	if code, _ := uiCall(t, h, http.MethodPut, "/api/llm/model", map[string]any{"agent": "claude-local-2"}); code != http.StatusNoContent {
		t.Fatalf("clear: %d", code)
	}
	if _, m, _, _ := h.b.llm.Route(context.Background(), "claude-local-2"); m != "llama" {
		t.Fatalf("after clearing: %s", m)
	}
	// Only local agents and listed models.
	if code, _ := uiCall(t, h, http.MethodPut, "/api/llm/model", map[string]any{"agent": "claude-1", "model": "llama"}); code != http.StatusBadRequest {
		t.Fatalf("claude-1: %d", code)
	}
	if code, _ := uiCall(t, h, http.MethodPut, "/api/llm/model", map[string]any{"server": "lm-studio", "model": "llama"}); code != http.StatusBadRequest {
		t.Fatalf("unlisted on that server: %d", code)
	}
}

func TestLLMServersPersistAndKeysStayHidden(t *testing.T) {
	state := filepath.Join(t.TempDir(), "llm.json")
	// A state file from before servers: its model becomes the default on vLLM.
	os.WriteFile(state, []byte(`{"model":"llama"}`), 0o600)
	v := newFakeVLLM(t, "qwen", "llama")
	g := newLLMGateway(v.URL, "vllm-key", state, []string{"LLM_TOKEN_LOCAL_1=tok-1"})
	if m, stale, err := g.Current(context.Background()); m != "llama" || stale || err != nil {
		t.Fatalf("migrated: %s %v %v", m, stale, err)
	}
	o := newFakeOpenAI(t, "phi")
	id, err := g.SaveServer(llmServerIn{Name: "Ollama box", Type: "ollama", URL: o.URL, Key: "secret-1"})
	if err != nil || id != "ollama-box" {
		t.Fatalf("save: %q %v", id, err)
	}
	if err := g.Choose(context.Background(), "claude-local-1", llmChoice{Server: id, Model: "phi"}); err != nil {
		t.Fatal(err)
	}
	// Renamed, key kept.
	if _, err := g.SaveServer(llmServerIn{ID: id, Name: "Ollama", Type: "ollama", URL: o.URL, KeepKey: true}); err != nil {
		t.Fatal(err)
	}
	// A new URL with the saved key: refused, the key would go to the new host.
	if _, err := g.SaveServer(llmServerIn{ID: id, Name: "Ollama", Type: "ollama", URL: "http://elsewhere.example:11434", KeepKey: true}); !errors.Is(err, errBadRequest) {
		t.Fatalf("new URL kept the key: %v", err)
	}
	if g.server(id).URL != o.URL || g.server(id).Key != "secret-1" {
		t.Fatalf("refused change saved: %+v", g.server(id))
	}
	info, _ := os.Stat(state)
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("state mode %v", info.Mode().Perm())
	}
	again := newLLMGateway(v.URL, "vllm-key", state, []string{"LLM_TOKEN_LOCAL_1=tok-1"})
	if len(again.servers) != 2 || again.servers[1].Name != "Ollama" || again.servers[1].Key != "secret-1" {
		t.Fatalf("after restart: %+v", again.servers)
	}
	if srv, m, _, _ := again.Route(context.Background(), "claude-local-1"); srv.ID != id || m != "phi" {
		t.Fatalf("route after restart: %v %s", srv, m)
	}
	raw, _ := os.ReadFile(state)
	if strings.Contains(string(raw), "vllm-key") {
		t.Fatal("the .env server's key was written to the state file")
	}
	// Removing the server sends its agents back to the default.
	if err := again.RemoveServer(id); err != nil {
		t.Fatal(err)
	}
	if srv, m, _, _ := again.Route(context.Background(), "claude-local-1"); srv.ID != "vllm" || m != "llama" {
		t.Fatalf("after removing: %v %s", srv.ID, m)
	}
	if err := again.RemoveServer("vllm"); err == nil {
		t.Fatal("removed the .env server")
	}
	for _, bad := range []llmServerIn{{Name: "", Type: "openai", URL: o.URL}, {Name: "x", Type: "grpc", URL: o.URL},
		{Name: "x", Type: "openai", URL: "file:///etc"}, {ID: "vllm", Name: "x", Type: "vllm", URL: o.URL}} {
		if _, err := again.SaveServer(bad); err == nil {
			t.Errorf("accepted %+v", bad)
		}
	}
}

// jarCall sends a same-origin JSON request with a session cookie, as the web UI does.
func jarCall(t *testing.T, jar http.CookieJar, method, base, path, body string) (int, map[string]any) {
	t.Helper()
	req, _ := http.NewRequest(method, base+path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Origin", base)
	resp, err := noRedirects(jar).Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var out map[string]any
	_ = json.NewDecoder(resp.Body).Decode(&out)
	return resp.StatusCode, out
}

// Adding and removing servers is for admins; choosing a model is not.
func TestLLMServerAPIIsForAdmins(t *testing.T) {
	h := newOIDCHarness(t, func(c *oidcConfig) {
		c.AllowEmails = []string{"ada@example.org", "grace@example.org"}
		c.AdminEmails = []string{"grace@example.org"}
	})
	h.b.llm = newLLMGateway("", "", "", []string{"LLM_TOKEN_LOCAL_1=tok-1"})
	o := newFakeOpenAI(t, "phi")
	_, user := h.signIn(t, verified("ada@example.org"), nil)
	_, admin := h.signIn(t, verified("grace@example.org"), nil)
	add := `{"name":"box","type":"openai","url":"` + o.URL + `"}`
	if code, out := jarCall(t, user, http.MethodPut, h.ui.URL, "/api/llm/server", add); code != http.StatusForbidden || !strings.Contains(out["error"].(string), "BROKER_OIDC_ADMIN") {
		t.Fatalf("user adds: %d %v", code, out)
	}
	if code, out := jarCall(t, admin, http.MethodPut, h.ui.URL, "/api/llm/server", add); code != http.StatusOK || out["id"] != "box" {
		t.Fatalf("admin adds, without a server from .env: %d %v", code, out)
	}
	if !h.b.llm.configured() {
		t.Fatal("a server added in the web UI makes the gateway configured")
	}
	if code, _ := jarCall(t, user, http.MethodPut, h.ui.URL, "/api/llm/model", `{"agent":"claude-local-1","server":"box","model":"phi"}`); code != http.StatusNoContent {
		t.Fatalf("user chooses a model: %d", code)
	}
	if code, _ := jarCall(t, user, http.MethodDelete, h.ui.URL, "/api/llm/server?id=box", ""); code != http.StatusForbidden {
		t.Fatalf("user removes: %d", code)
	}
	if code, _ := jarCall(t, admin, http.MethodDelete, h.ui.URL, "/api/llm/server?id=box", ""); code != http.StatusNoContent {
		t.Fatalf("admin removes: %d", code)
	}
}

func TestOpenAIRequestTranslation(t *testing.T) {
	in := map[string]any{"model": "m", "max_tokens": 100, "stream": true, "stop_sequences": []any{"END"},
		"system": []any{map[string]any{"type": "text", "text": "Be brief."}},
		"tools": []any{map[string]any{"name": "Read", "description": "read a file", "input_schema": map[string]any{"type": "object"}},
			map[string]any{"type": "web_search_20250305", "name": "web_search"}},
		"tool_choice": map[string]any{"type": "any"},
		"messages": []any{
			map[string]any{"role": "user", "content": "Read a.txt"},
			map[string]any{"role": "assistant", "content": []any{
				map[string]any{"type": "thinking", "thinking": "hm"},
				map[string]any{"type": "text", "text": "Reading."},
				map[string]any{"type": "tool_use", "id": "toolu_1", "name": "Read", "input": map[string]any{"path": "a.txt"}}}},
			map[string]any{"role": "user", "content": []any{
				map[string]any{"type": "tool_result", "tool_use_id": "toolu_1", "content": []any{map[string]any{"type": "text", "text": "42"}}},
				map[string]any{"type": "text", "text": "And now?"}}},
		}}
	raw, _ := json.Marshal(in)
	var body map[string]json.RawMessage
	_ = json.Unmarshal(raw, &body)
	out, err := openAIRequest(body)
	if err != nil {
		t.Fatal(err)
	}
	got, _ := json.Marshal(out)
	var g map[string]any
	_ = json.Unmarshal(got, &g)
	msgs := g["messages"].([]any)
	want := []string{"system", "user", "assistant", "tool", "user"}
	if len(msgs) != len(want) {
		t.Fatalf("messages: %s", got)
	}
	for i, r := range want {
		if msgs[i].(map[string]any)["role"] != r {
			t.Fatalf("message %d: %v", i, msgs[i])
		}
	}
	asst := msgs[2].(map[string]any)
	call := asst["tool_calls"].([]any)[0].(map[string]any)
	if asst["content"] != "Reading." || call["id"] != "toolu_1" || call["function"].(map[string]any)["arguments"] != `{"path":"a.txt"}` {
		t.Fatalf("assistant: %v", asst)
	}
	if tool := msgs[3].(map[string]any); tool["tool_call_id"] != "toolu_1" || tool["content"] != "42" {
		t.Fatalf("tool: %v", tool)
	}
	if len(g["tools"].([]any)) != 1 || g["tool_choice"] != "required" || g["stop"].([]any)[0] != "END" ||
		g["stream_options"].(map[string]any)["include_usage"] != true || msgs[0].(map[string]any)["content"] != "Be brief." {
		t.Fatalf("request: %s", got)
	}
}

// A streamed answer with text and a tool call becomes Anthropic's events.
func TestOpenAIStreamTranslation(t *testing.T) {
	h, _, o := twoServers(t)
	o.stream = []string{
		`{"id":"chatcmpl-9","choices":[{"delta":{"role":"assistant","content":"Let me "}}]}`,
		`{"id":"chatcmpl-9","choices":[{"delta":{"content":"look."}}]}`,
		`{"id":"chatcmpl-9","choices":[{"delta":{"tool_calls":[{"index":0,"id":"call_1","function":{"name":"Read","arguments":"{\"pa"}}]}}]}`,
		`{"id":"chatcmpl-9","choices":[{"delta":{"tool_calls":[{"index":0,"function":{"arguments":"th\":\"a\"}"}}]}}]}`,
		`{"id":"chatcmpl-9","choices":[{"delta":{},"finish_reason":"tool_calls"}]}`,
		`{"id":"chatcmpl-9","choices":[],"usage":{"prompt_tokens":11,"completion_tokens":5}}`,
	}
	if code, _ := uiCall(t, h, http.MethodPut, "/api/llm/model", map[string]any{"agent": "claude-local-1", "server": "lm-studio", "model": "phi"}); code != http.StatusNoContent {
		t.Fatal("choose")
	}
	body := map[string]any{"model": "local", "max_tokens": 10, "stream": true, "messages": []any{map[string]any{"role": "user", "content": "hi"}}}
	resp := llmCall(t, context.Background(), h, "/llm/v1/messages", "tok-1", body)
	defer resp.Body.Close()
	var events []string
	var datas []map[string]any
	sc := bufio.NewScanner(resp.Body)
	for sc.Scan() {
		if e, ok := strings.CutPrefix(sc.Text(), "event: "); ok {
			events = append(events, e)
		}
		if d, ok := strings.CutPrefix(sc.Text(), "data: "); ok {
			var m map[string]any
			_ = json.Unmarshal([]byte(d), &m)
			datas = append(datas, m)
		}
	}
	want := "message_start content_block_start content_block_delta content_block_delta content_block_stop " +
		"content_block_start content_block_delta content_block_delta content_block_stop message_delta message_stop"
	if strings.Join(events, " ") != want {
		t.Fatalf("events:\n%s\nwant\n%s", strings.Join(events, " "), want)
	}
	tool := datas[5]["content_block"].(map[string]any)
	if tool["type"] != "tool_use" || tool["id"] != "call_1" || tool["name"] != "Read" || datas[5]["index"] != float64(1) {
		t.Fatalf("tool block: %v", datas[5])
	}
	args := datas[6]["delta"].(map[string]any)["partial_json"].(string) + datas[7]["delta"].(map[string]any)["partial_json"].(string)
	if args != `{"path":"a"}` {
		t.Fatalf("arguments %q", args)
	}
	md := datas[9]
	if md["delta"].(map[string]any)["stop_reason"] != "tool_use" || md["usage"].(map[string]any)["output_tokens"] != float64(5) {
		t.Fatalf("message_delta: %v", md)
	}
}

func TestOpenAICountTokensIsEstimated(t *testing.T) {
	h, _, o := twoServers(t)
	if code, _ := uiCall(t, h, http.MethodPut, "/api/llm/model", map[string]any{"server": "lm-studio", "model": "phi"}); code != http.StatusNoContent {
		t.Fatal("choose")
	}
	resp := llmCall(t, context.Background(), h, "/llm/v1/messages/count_tokens", "tok-1", msgBody)
	var out map[string]any
	_ = json.NewDecoder(resp.Body).Decode(&out)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || out["input_tokens"].(float64) < 1 || len(o.requests()) != 0 {
		t.Fatalf("count_tokens: %d %v", resp.StatusCode, out)
	}
}
