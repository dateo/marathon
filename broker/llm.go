package main

import (
	"bytes"
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

// The model gateway of the local agents (claude-local-N): their Claude Code
// talks to /llm on the hook listener instead of Anthropic. The broker checks the
// agent's own token, puts the model chosen in the web UI into the request and
// streams it through to our vLLM with the broker's key, which no agent holds.

type llmGateway struct {
	url       *url.URL
	key       string
	statePath string
	tokens    map[string]string // token -> agent
	proxy     *httputil.ReverseProxy
	client    *http.Client

	mu       sync.Mutex
	models   []llmModel
	fetched  time.Time
	failed   error // the last listing's error, kept for llmFailTTL
	failedAt time.Time
	chosen   string // the model chosen in the web UI ("" = none yet), kept in statePath
}

type llmModel struct {
	ID     string `json:"id"`
	MaxLen int    `json:"maxModelLen"`
}

var llmTokenRe = regexp.MustCompile(`^LLM_TOKEN_LOCAL_(\d+)=(.+)$`)

const (
	llmModelsTTL = time.Minute
	// A vLLM that is down is asked again only after this: every request and
	// activity poll would wait for it otherwise.
	llmFailTTL = 15 * time.Second
)

// newLLMGateway reads the agents' tokens from environ (LLM_TOKEN_LOCAL_<n> is
// claude-local-<n>'s). Without a vLLM URL or key it answers 503.
func newLLMGateway(vllmURL, key, statePath string, environ []string) *llmGateway {
	g := &llmGateway{key: key, statePath: statePath, tokens: map[string]string{}, client: &http.Client{Timeout: 10 * time.Second}}
	for _, kv := range environ {
		if m := llmTokenRe.FindStringSubmatch(kv); m != nil {
			g.tokens[m[2]] = "claude-local-" + m[1]
		}
	}
	if raw, err := os.ReadFile(statePath); err == nil && statePath != "" {
		var st struct{ Model string }
		if json.Unmarshal(raw, &st) == nil {
			g.chosen = st.Model
		}
	}
	// The base URL: the gateway adds /v1 itself, so a VLLM_URL ending in /v1 (as
	// OpenAI clients want it) would make /v1/v1/models.
	base := strings.TrimSuffix(strings.TrimRight(vllmURL, "/"), "/v1")
	if u, err := url.Parse(base); err == nil && vllmURL != "" {
		g.url = u
	}
	g.proxy = &httputil.ReverseProxy{
		Rewrite: func(pr *httputil.ProxyRequest) {
			pr.SetURL(g.url)
			pr.Out.URL.Path = g.url.Path + strings.TrimPrefix(pr.In.URL.Path, "/llm")
			pr.Out.URL.RawPath = ""
			for k := range pr.Out.Header {
				if lk := strings.ToLower(k); lk == "x-api-key" || strings.HasPrefix(lk, "anthropic-") && strings.Contains(lk, "key") {
					pr.Out.Header.Del(k)
				}
			}
			pr.Out.Header.Set("Authorization", "Bearer "+g.key)
		},
		FlushInterval: -1, // SSE: every event as it comes
		// vLLM's error answers go to the log as well (clipped), so a 400 says why.
		ModifyResponse: func(resp *http.Response) error {
			if resp.StatusCode < 400 {
				return nil
			}
			head, _ := io.ReadAll(io.LimitReader(resp.Body, 2048))
			log.Printf("llm: vLLM answered %s %s: %s", resp.Request.URL.Path, resp.Status, strings.TrimSpace(string(head)))
			resp.Body = struct {
				io.Reader
				io.Closer
			}{io.MultiReader(bytes.NewReader(head), resp.Body), resp.Body}
			return nil
		},
		ErrorHandler: func(w http.ResponseWriter, r *http.Request, err error) {
			if r.Context().Err() == nil {
				log.Printf("llm: %s: %v", r.URL.Path, err)
			}
			fail(w, http.StatusBadGateway, "the local model server did not answer: "+err.Error())
		},
	}
	return g
}

func (g *llmGateway) configured() bool { return g != nil && g.url != nil && g.key != "" }

// IsLocal reports whether agent is a local agent (one with a gateway token).
func (g *llmGateway) IsLocal(agent string) bool {
	if g == nil {
		return false
	}
	for _, a := range g.tokens {
		if a == agent {
			return true
		}
	}
	return false
}

func (g *llmGateway) agentOf(r *http.Request) (string, bool) {
	got, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	if !ok || got == "" {
		got = r.Header.Get("X-Api-Key")
	}
	agent := ""
	for tok, a := range g.tokens { // every token compared, in constant time
		if subtle.ConstantTimeCompare([]byte(got), []byte(tok)) == 1 {
			agent = a
		}
	}
	return agent, agent != ""
}

// Models lists what vLLM serves, cached for a minute.
func (g *llmGateway) Models(ctx context.Context) ([]llmModel, error) {
	g.mu.Lock()
	if g.models != nil && time.Since(g.fetched) < llmModelsTTL {
		defer g.mu.Unlock()
		return g.models, nil
	}
	if g.failed != nil && time.Since(g.failedAt) < llmFailTTL {
		defer g.mu.Unlock()
		return nil, g.failed
	}
	g.mu.Unlock()
	models, err := g.listModels(ctx)
	g.mu.Lock()
	defer g.mu.Unlock()
	if err != nil {
		g.failed, g.failedAt = err, time.Now()
		return nil, err
	}
	g.models, g.fetched, g.failed = models, time.Now(), nil
	return models, nil
}

func (g *llmGateway) listModels(ctx context.Context) ([]llmModel, error) {
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, g.url.String()+"/v1/models", nil)
	req.Header.Set("Authorization", "Bearer "+g.key)
	resp, err := g.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("vLLM /v1/models: %s", resp.Status)
	}
	var out struct {
		Data []struct {
			ID     string `json:"id"`
			MaxLen int    `json:"max_model_len"`
		} `json:"data"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return nil, fmt.Errorf("vLLM /v1/models: %w", err)
	}
	models := make([]llmModel, 0, len(out.Data))
	for _, d := range out.Data {
		models = append(models, llmModel{ID: d.ID, MaxLen: d.MaxLen})
	}
	return models, nil
}

// Current is the model requests go to: the one chosen, or the first vLLM lists
// (stale when a choice exists but vLLM no longer serves it).
func (g *llmGateway) Current(ctx context.Context) (model string, stale bool, err error) {
	models, err := g.Models(ctx)
	if err != nil {
		return "", false, err
	}
	if len(models) == 0 {
		return "", false, fmt.Errorf("vLLM serves no model")
	}
	g.mu.Lock()
	chosen := g.chosen
	g.mu.Unlock()
	for _, m := range models {
		if m.ID == chosen {
			return chosen, false, nil
		}
	}
	return models[0].ID, chosen != "", nil
}

// Select chooses the model for the local agents; it must be one vLLM serves.
// The choice survives broker restarts (statePath, written atomically).
func (g *llmGateway) Select(ctx context.Context, id string) error {
	models, err := g.Models(ctx)
	if err != nil {
		return err
	}
	if !slices.ContainsFunc(models, func(m llmModel) bool { return m.ID == id }) {
		return fmt.Errorf("%w: vLLM does not serve %q", errNotListed, id)
	}
	if g.statePath != "" { // no state dir: the choice lasts until a restart
		raw, _ := json.Marshal(map[string]string{"model": id})
		tmp := g.statePath + ".tmp"
		if err := os.MkdirAll(filepath.Dir(g.statePath), 0o700); err != nil {
			return err
		}
		if err := os.WriteFile(tmp, raw, 0o600); err != nil {
			return err
		}
		if err := os.Rename(tmp, g.statePath); err != nil {
			return err
		}
	}
	g.mu.Lock()
	g.chosen = id
	g.mu.Unlock()
	log.Printf("llm: local agents use %s now", id)
	return nil
}

var errNotListed = errors.New("not a listed model")

// handleLLMModels: GET /api/llm/models, what vLLM serves and what is chosen.
// A vLLM that cannot be reached is reported in "error", not as a failure.
func (b *Broker) handleLLMModels(w http.ResponseWriter, r *http.Request) {
	if !b.llm.configured() {
		writeJSON(w, http.StatusOK, map[string]any{"configured": false, "models": []llmModel{}})
		return
	}
	out := map[string]any{"configured": true, "models": []llmModel{}, "model": "", "stale": false}
	models, err := b.llm.Models(r.Context())
	if err == nil {
		out["models"] = models
		var model string
		var stale bool
		model, stale, err = b.llm.Current(r.Context())
		out["model"], out["stale"] = model, stale
	}
	if err != nil {
		out["error"] = err.Error()
	}
	writeJSON(w, http.StatusOK, out)
}

// handleLLMSelect: PUT /api/llm/model {model}.
func (b *Broker) handleLLMSelect(w http.ResponseWriter, r *http.Request) {
	if !b.llm.configured() {
		fail(w, http.StatusServiceUnavailable, "no local model configured (VLLM_URL, VLLM_API_KEY)")
		return
	}
	var in struct{ Model string }
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&in); err != nil || in.Model == "" {
		fail(w, http.StatusBadRequest, "model is required")
		return
	}
	switch err := b.llm.Select(r.Context(), in.Model); {
	case errors.Is(err, errNotListed):
		fail(w, http.StatusBadRequest, err.Error())
	case err != nil:
		fail(w, http.StatusBadGateway, err.Error())
	default:
		w.WriteHeader(http.StatusNoContent)
	}
}

const llmMaxBody = 32 << 20

func (g *llmGateway) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if !g.configured() {
		fail(w, http.StatusServiceUnavailable, "no local model configured (VLLM_URL, VLLM_API_KEY)")
		return
	}
	agent, ok := g.agentOf(r)
	if !ok {
		fail(w, http.StatusUnauthorized, "bad token")
		return
	}
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, llmMaxBody))
	var body map[string]json.RawMessage
	if err == nil {
		err = json.Unmarshal(raw, &body)
	}
	if err != nil {
		fail(w, http.StatusBadRequest, "bad request body")
		return
	}
	model, _, err := g.Current(r.Context())
	if err != nil {
		fail(w, http.StatusBadGateway, "no model from the local model server: "+err.Error())
		return
	}
	body["model"], _ = json.Marshal(model)
	moveSystemMessages(body)
	raw, _ = json.Marshal(body)
	r.Body = io.NopCloser(bytes.NewReader(raw))
	r.ContentLength = int64(len(raw))
	r.Header.Set("Content-Length", strconv.Itoa(len(raw)))
	rec := &statusRecorder{ResponseWriter: w, status: http.StatusOK}
	g.proxy.ServeHTTP(rec, r)
	log.Printf("llm: %s %s model=%s status=%d", agent, r.URL.Path, model, rec.status)
}

// moveSystemMessages: Claude Code puts some instructions into messages with the
// role "system" (Anthropic's API takes them); vLLM accepts only user and
// assistant there. Their text moves to the top-level system prompt, in order.
func moveSystemMessages(body map[string]json.RawMessage) {
	var msgs []map[string]json.RawMessage
	if json.Unmarshal(body["messages"], &msgs) != nil {
		return
	}
	var keep []map[string]json.RawMessage
	var texts []string
	for _, m := range msgs {
		var role string
		_ = json.Unmarshal(m["role"], &role)
		if role != "system" {
			keep = append(keep, m)
			continue
		}
		var str string
		if json.Unmarshal(m["content"], &str) == nil {
			texts = append(texts, str)
			continue
		}
		var blocks []struct{ Type, Text string }
		_ = json.Unmarshal(m["content"], &blocks)
		for _, b := range blocks {
			if b.Type == "text" {
				texts = append(texts, b.Text)
			}
		}
	}
	if len(keep) == len(msgs) {
		return
	}
	body["messages"], _ = json.Marshal(keep)
	var str string
	var blocks []map[string]any
	switch {
	case len(body["system"]) == 0 || string(body["system"]) == "null":
		body["system"], _ = json.Marshal(strings.Join(texts, "\n\n"))
	case json.Unmarshal(body["system"], &str) == nil:
		body["system"], _ = json.Marshal(strings.Join(append([]string{str}, texts...), "\n\n"))
	case json.Unmarshal(body["system"], &blocks) == nil:
		for _, t := range texts {
			blocks = append(blocks, map[string]any{"type": "text", "text": t})
		}
		body["system"], _ = json.Marshal(blocks)
	}
}

// statusRecorder keeps the status for the log and passes flushes on (SSE).
type statusRecorder struct {
	http.ResponseWriter
	status int
}

func (s *statusRecorder) WriteHeader(code int) { s.status = code; s.ResponseWriter.WriteHeader(code) }
func (s *statusRecorder) Flush() {
	if f, ok := s.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}
func (s *statusRecorder) Unwrap() http.ResponseWriter { return s.ResponseWriter }

// handleLLM serves the gateway's two paths; b.llm may be nil (not configured).
func (b *Broker) handleLLM(w http.ResponseWriter, r *http.Request) { b.llm.ServeHTTP(w, r) }
