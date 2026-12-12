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
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// The model gateway of the local agents (claude-local-N): their Claude Code
// talks to /llm on the hook listener instead of Anthropic. The broker checks the
// agent's own token, picks the model server and the model chosen for that agent
// in the web UI (or the default), and streams the request through with the
// server's key, which no agent holds.
//
// Model servers: the vLLM from .env (VLLM_URL, VLLM_API_KEY), and any number
// added in the web UI (admins), kept with their keys in the broker's state.
// vLLM and Ollama answer Anthropic's /v1/messages themselves; an
// OpenAI-compatible server gets the request translated to /v1/chat/completions
// (llmopenai.go).

const (
	llmTypeVLLM   = "vllm"
	llmTypeOllama = "ollama"
	llmTypeOpenAI = "openai"
	llmEnvServer  = "vllm" // the id of the server from .env
)

var llmTypes = []string{llmTypeVLLM, llmTypeOllama, llmTypeOpenAI}

// llmServer is one model server and its cached model list.
type llmServer struct {
	ID      string
	Name    string
	Type    string
	URL     string // as entered
	Key     string
	FromEnv bool
	base    *url.URL // URL without a trailing /v1

	models   []llmModel
	fetched  time.Time
	failed   error // the last listing's error, kept for llmFailTTL
	failedAt time.Time
}

// speaksMessages: the server answers Anthropic's /v1/messages itself.
func (s *llmServer) speaksMessages() bool { return s.Type != llmTypeOpenAI }

type llmModel struct {
	ID     string `json:"id"`
	MaxLen int    `json:"maxModelLen"`
}

// llmChoice is a server and a model; empty fields mean "the first one".
type llmChoice struct {
	Server string `json:"server"`
	Model  string `json:"model"`
}

// llmSaved is the state file (BROKER_STATE_DIR/llm.json).
type llmSaved struct {
	Model   string               `json:"model,omitempty"` // before servers: the vLLM model
	Servers []llmSavedServer     `json:"servers,omitempty"`
	Default llmChoice            `json:"default"`
	Agents  map[string]llmChoice `json:"agents,omitempty"`
}

type llmSavedServer struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Type string `json:"type"`
	URL  string `json:"url"`
	Key  string `json:"key,omitempty"`
}

type llmGateway struct {
	statePath string
	tokens    map[string]string // token -> agent
	proxy     *httputil.ReverseProxy
	client    *http.Client
	stream    *http.Client // translated requests: no timeout, the request's context ends them

	mu      sync.Mutex
	servers []*llmServer
	def     llmChoice
	agents  map[string]llmChoice

	stats llmStats // how fast the models answered (llmstats.go)
}

var llmTokenRe = regexp.MustCompile(`^LLM_TOKEN_LOCAL_(\d+)=(.+)$`)

const (
	llmModelsTTL = time.Minute
	// A server that is down is asked again only after this: every request and
	// activity poll would wait for it otherwise.
	llmFailTTL = 15 * time.Second
)

type llmServerKey struct{}

// llmBase parses a server URL: http or https with a host; a trailing /v1 (as
// OpenAI clients want it) is dropped, because the gateway adds /v1 itself.
func llmBase(raw string) (*url.URL, error) {
	u, err := url.Parse(strings.TrimSuffix(strings.TrimRight(strings.TrimSpace(raw), "/"), "/v1"))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return nil, fmt.Errorf("%q is not an http(s) URL", raw)
	}
	u.RawQuery, u.Fragment = "", ""
	return u, nil
}

// newLLMGateway reads the agents' tokens from environ (LLM_TOKEN_LOCAL_<n> is
// claude-local-<n>'s), the server from .env (vllmURL and key) and the servers
// and choices saved in statePath. Without any server it answers 503.
func newLLMGateway(vllmURL, key, statePath string, environ []string) *llmGateway {
	g := &llmGateway{statePath: statePath, tokens: map[string]string{}, agents: map[string]llmChoice{},
		client: &http.Client{Timeout: 10 * time.Second}, stream: &http.Client{}}
	for _, kv := range environ {
		if m := llmTokenRe.FindStringSubmatch(kv); m != nil {
			g.tokens[m[2]] = "claude-local-" + m[1]
		}
	}
	if vllmURL != "" && key != "" {
		if u, err := llmBase(vllmURL); err == nil {
			g.servers = append(g.servers, &llmServer{ID: llmEnvServer, Name: "vLLM", Type: llmTypeVLLM,
				URL: vllmURL, Key: key, FromEnv: true, base: u})
		} else {
			log.Printf("llm: VLLM_URL: %v", err)
		}
	}
	if raw, err := os.ReadFile(statePath); err == nil && statePath != "" {
		var st llmSaved
		if err := json.Unmarshal(raw, &st); err != nil {
			log.Printf("llm: %s: %v", statePath, err)
		}
		for _, s := range st.Servers {
			if s.ID == llmEnvServer || g.server(s.ID) != nil || !slices.Contains(llmTypes, s.Type) {
				continue
			}
			if u, err := llmBase(s.URL); err == nil {
				g.servers = append(g.servers, &llmServer{ID: s.ID, Name: s.Name, Type: s.Type, URL: s.URL, Key: s.Key, base: u})
			}
		}
		g.def = st.Default
		if g.def == (llmChoice{}) && st.Model != "" { // a state file from before servers
			g.def = llmChoice{Server: llmEnvServer, Model: st.Model}
		}
		for a, c := range st.Agents {
			g.agents[a] = c
		}
	}
	g.proxy = &httputil.ReverseProxy{
		Rewrite: func(pr *httputil.ProxyRequest) {
			srv := pr.In.Context().Value(llmServerKey{}).(*llmServer)
			pr.SetURL(srv.base)
			pr.Out.URL.Path = srv.base.Path + strings.TrimPrefix(pr.In.URL.Path, "/llm")
			pr.Out.URL.RawPath = ""
			for k := range pr.Out.Header {
				if lk := strings.ToLower(k); lk == "x-api-key" || lk == "authorization" || strings.HasPrefix(lk, "anthropic-") && strings.Contains(lk, "key") {
					pr.Out.Header.Del(k)
				}
			}
			if srv.Key != "" {
				pr.Out.Header.Set("Authorization", "Bearer "+srv.Key)
			}
		},
		FlushInterval: -1, // SSE: every event as it comes
		// The server's error answers go to the log as well (clipped), so a 400 says why.
		ModifyResponse: func(resp *http.Response) error {
			if resp.StatusCode < 400 {
				return nil
			}
			head, _ := io.ReadAll(io.LimitReader(resp.Body, 2048))
			log.Printf("llm: the model server answered %s %s: %s", resp.Request.URL.Path, resp.Status, strings.TrimSpace(string(head)))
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

func (g *llmGateway) configured() bool {
	if g == nil {
		return false
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	return len(g.servers) > 0
}

// server finds a server by id; the caller holds g.mu (or g is not shared yet).
func (g *llmGateway) server(id string) *llmServer {
	for _, s := range g.servers {
		if s.ID == id {
			return s
		}
	}
	return nil
}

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

// LocalAgents lists the local agents, in order of their number.
func (g *llmGateway) LocalAgents() []string {
	if g == nil {
		return nil
	}
	var out []string
	for _, a := range g.tokens {
		if !slices.Contains(out, a) {
			out = append(out, a)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		ni, _ := strconv.Atoi(strings.TrimPrefix(out[i], "claude-local-"))
		nj, _ := strconv.Atoi(strings.TrimPrefix(out[j], "claude-local-"))
		return ni < nj
	})
	return out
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

// Models lists what the server serves, cached for a minute.
func (g *llmGateway) Models(ctx context.Context, srv *llmServer) ([]llmModel, error) {
	g.mu.Lock()
	if srv.models != nil && time.Since(srv.fetched) < llmModelsTTL {
		defer g.mu.Unlock()
		return srv.models, nil
	}
	if srv.failed != nil && time.Since(srv.failedAt) < llmFailTTL {
		defer g.mu.Unlock()
		return nil, srv.failed
	}
	base, key := *srv.base, srv.Key
	g.mu.Unlock()
	models, err := g.listModels(ctx, &base, key)
	g.mu.Lock()
	defer g.mu.Unlock()
	if err != nil {
		srv.failed, srv.failedAt = err, time.Now()
		return nil, err
	}
	srv.models, srv.fetched, srv.failed = models, time.Now(), nil
	return models, nil
}

func (g *llmGateway) listModels(ctx context.Context, base *url.URL, key string) ([]llmModel, error) {
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, base.String()+"/v1/models", nil)
	if key != "" {
		req.Header.Set("Authorization", "Bearer "+key)
	}
	resp, err := g.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("/v1/models: %s", resp.Status)
	}
	var out struct {
		Data []struct {
			ID     string `json:"id"`
			MaxLen int    `json:"max_model_len"`
		} `json:"data"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return nil, fmt.Errorf("/v1/models: %w", err)
	}
	models := make([]llmModel, 0, len(out.Data))
	for _, d := range out.Data {
		models = append(models, llmModel{ID: d.ID, MaxLen: d.MaxLen})
	}
	return models, nil
}

// choiceOf is what was chosen for agent: its own choice, else the default.
func (g *llmGateway) choiceOf(agent string) (llmChoice, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if c, ok := g.agents[agent]; ok && agent != "" {
		return c, true
	}
	return g.def, false
}

// Route is where agent's requests go ("" = the default): the chosen server and
// model, else the first server and the first model it lists. stale: a choice
// exists but its server or model is gone.
func (g *llmGateway) Route(ctx context.Context, agent string) (srv *llmServer, model string, stale bool, err error) {
	choice, _ := g.choiceOf(agent)
	g.mu.Lock()
	if len(g.servers) == 0 {
		g.mu.Unlock()
		return nil, "", false, errors.New("no model server")
	}
	srv = g.server(choice.Server)
	if srv == nil {
		srv, stale = g.servers[0], choice.Server != ""
	}
	g.mu.Unlock()
	models, err := g.Models(ctx, srv)
	if err != nil {
		return srv, "", stale, err
	}
	if len(models) == 0 {
		return srv, "", stale, fmt.Errorf("%s serves no model", srv.Name)
	}
	if !stale {
		for _, m := range models {
			if m.ID == choice.Model {
				return srv, choice.Model, false, nil
			}
		}
	}
	return srv, models[0].ID, stale || choice.Model != "", nil
}

// Current is the default route's model (stale as in Route).
func (g *llmGateway) Current(ctx context.Context) (model string, stale bool, err error) {
	_, model, stale, err = g.Route(ctx, "")
	return model, stale, err
}

var (
	errNotListed  = errors.New("not a listed model")
	errBadRequest = errors.New("bad request")
)

// Choose sets the server and model for agent ("" = the default for all local
// agents); the model must be one the server lists. An agent with an empty
// choice follows the default again. Choices survive restarts (statePath).
func (g *llmGateway) Choose(ctx context.Context, agent string, c llmChoice) error {
	if agent != "" && !g.IsLocal(agent) {
		return fmt.Errorf("%w: %s is not a local agent", errBadRequest, agent)
	}
	if agent != "" && c == (llmChoice{}) {
		g.mu.Lock()
		delete(g.agents, agent)
		err := g.saveLocked()
		g.mu.Unlock()
		log.Printf("llm: %s follows the default now", agent)
		return err
	}
	g.mu.Lock()
	srv := g.server(c.Server)
	if c.Server == "" && len(g.servers) > 0 {
		srv = g.servers[0]
	}
	g.mu.Unlock()
	if srv == nil {
		return fmt.Errorf("%w: no model server %q", errBadRequest, c.Server)
	}
	models, err := g.Models(ctx, srv)
	if err != nil {
		return err
	}
	if !slices.ContainsFunc(models, func(m llmModel) bool { return m.ID == c.Model }) {
		return fmt.Errorf("%w: %s does not serve %q", errNotListed, srv.Name, c.Model)
	}
	c.Server = srv.ID
	g.mu.Lock()
	defer g.mu.Unlock()
	oldDef := g.def
	oldAgent, had := g.agents[agent]
	if agent == "" {
		g.def = c
	} else {
		g.agents[agent] = c
	}
	if err := g.saveLocked(); err != nil {
		g.def = oldDef
		if agent != "" && had {
			g.agents[agent] = oldAgent
		} else if agent != "" {
			delete(g.agents, agent)
		}
		return err
	}
	who := "local agents"
	if agent != "" {
		who = agent
	}
	log.Printf("llm: %s use %s on %s now", who, c.Model, srv.Name)
	return nil
}

// Select chooses the default model on the first server (the call from before
// there were servers).
func (g *llmGateway) Select(ctx context.Context, id string) error {
	return g.Choose(ctx, "", llmChoice{Model: id})
}

// saveLocked writes the servers (not the one from .env) and the choices,
// atomically, readable by the broker only: the file holds the servers' keys.
// Without a state path the settings last until a restart.
func (g *llmGateway) saveLocked() error {
	if g.statePath == "" {
		return nil
	}
	st := llmSaved{Default: g.def, Agents: g.agents}
	for _, s := range g.servers {
		if !s.FromEnv {
			st.Servers = append(st.Servers, llmSavedServer{ID: s.ID, Name: s.Name, Type: s.Type, URL: s.URL, Key: s.Key})
		}
	}
	raw, _ := json.MarshalIndent(st, "", "  ")
	if err := os.MkdirAll(filepath.Dir(g.statePath), 0o700); err != nil {
		return err
	}
	tmp := g.statePath + ".tmp"
	if err := os.WriteFile(tmp, raw, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, g.statePath)
}

// llmServerIn is a server as the web UI sends it. An empty key with KeepKey
// keeps the saved one (keys are write-only), unless the URL changes.
type llmServerIn struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Type    string `json:"type"`
	URL     string `json:"url"`
	Key     string `json:"key"`
	KeepKey bool   `json:"keepKey"`
}

var llmSlugRe = regexp.MustCompile(`[^a-z0-9]+`)

// SaveServer adds a server (no id) or changes one; the server from .env is
// changed in .env only. It returns the server's id.
func (g *llmGateway) SaveServer(in llmServerIn) (string, error) {
	in.Name, in.Key = strings.TrimSpace(in.Name), strings.TrimSpace(in.Key)
	if in.Name == "" || len(in.Name) > 60 {
		return "", fmt.Errorf("%w: a name of 1 to 60 characters", errBadRequest)
	}
	if !slices.Contains(llmTypes, in.Type) {
		return "", fmt.Errorf("%w: type must be one of %s", errBadRequest, strings.Join(llmTypes, ", "))
	}
	base, err := llmBase(in.URL)
	if err != nil {
		return "", fmt.Errorf("%w: %v", errBadRequest, err)
	}
	if strings.ContainsAny(in.Key, "\r\n") || len(in.Key) > 4096 {
		return "", fmt.Errorf("%w: the key is not a single line", errBadRequest)
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	if in.ID == llmEnvServer {
		return "", fmt.Errorf("%w: the server from .env is changed in .env (VLLM_URL, VLLM_API_KEY)", errBadRequest)
	}
	srv := g.server(in.ID)
	switch {
	case in.ID != "" && srv == nil:
		return "", fmt.Errorf("%w: no model server %q", errBadRequest, in.ID)
	case srv != nil && in.KeepKey && in.Key == "" && srv.Key != "" && strings.TrimSpace(in.URL) != srv.URL:
		// The saved key goes to the old server only: a new address could be anyone's.
		return "", fmt.Errorf("%w: enter the key again for the new URL", errBadRequest)
	case srv == nil:
		id := strings.Trim(llmSlugRe.ReplaceAllString(strings.ToLower(in.Name), "-"), "-")
		if id == "" {
			id = "server"
		}
		for n, try := 2, id; ; n++ {
			if g.server(try) == nil && try != llmEnvServer {
				id = try
				break
			}
			try = fmt.Sprintf("%s-%d", id, n)
		}
		srv = &llmServer{ID: id}
		g.servers = append(g.servers, srv)
	}
	old := *srv
	srv.Name, srv.Type, srv.URL, srv.base = in.Name, in.Type, strings.TrimSpace(in.URL), base
	if !in.KeepKey || in.Key != "" {
		srv.Key = in.Key
	}
	srv.models, srv.fetched, srv.failed = nil, time.Time{}, nil // list again
	if err := g.saveLocked(); err != nil {
		if old.ID == "" {
			g.servers = g.servers[:len(g.servers)-1]
		} else {
			*srv = old
		}
		return "", err
	}
	log.Printf("llm: model server %s (%s, %s) saved", srv.ID, srv.Type, srv.URL)
	return srv.ID, nil
}

// RemoveServer removes a server added in the web UI; choices of it fall back
// to the default (an agent's) or the first server (the default).
func (g *llmGateway) RemoveServer(id string) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	if id == llmEnvServer {
		return fmt.Errorf("%w: the server from .env is removed in .env", errBadRequest)
	}
	i := slices.IndexFunc(g.servers, func(s *llmServer) bool { return s.ID == id })
	if i < 0 {
		return fmt.Errorf("%w: no model server %q", errBadRequest, id)
	}
	g.servers = slices.Delete(g.servers, i, i+1)
	if g.def.Server == id {
		g.def = llmChoice{}
	}
	for a, c := range g.agents {
		if c.Server == id {
			delete(g.agents, a)
		}
	}
	log.Printf("llm: model server %s removed", id)
	return g.saveLocked()
}

const llmMaxBody = 32 << 20

func (g *llmGateway) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if !g.configured() {
		fail(w, http.StatusServiceUnavailable, "no local model configured (VLLM_URL, VLLM_API_KEY, or a model server added in the web UI)")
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
	srv, model, _, err := g.Route(r.Context(), agent)
	if err != nil {
		fail(w, http.StatusBadGateway, "no model from the local model server: "+err.Error())
		return
	}
	body["model"], _ = json.Marshal(model)
	g.mu.Lock()
	target := *srv // a copy: the web UI may change the server meanwhile
	g.mu.Unlock()
	target.models = nil
	rec := newMeteredWriter(w)
	if !target.speaksMessages() {
		g.serveOpenAI(rec, r, &target, body)
		g.record(agent, r.URL.Path, target.ID, model, rec, " (translated)")
		return
	}
	moveSystemMessages(body)
	raw, _ = json.Marshal(body)
	r.Body = io.NopCloser(bytes.NewReader(raw))
	r.ContentLength = int64(len(raw))
	r.Header.Set("Content-Length", strconv.Itoa(len(raw)))
	g.proxy.ServeHTTP(rec, r.WithContext(context.WithValue(r.Context(), llmServerKey{}, &target)))
	g.record(agent, r.URL.Path, target.ID, model, rec, "")
}

// record logs a request with its timing and tokens, and keeps a message
// request's numbers for /api/llm (count_tokens is no model call).
func (g *llmGateway) record(agent, path, server, model string, rec *meteredWriter, note string) {
	c := rec.call(model)
	log.Printf("llm: %s %s server=%s model=%s status=%d first=%dms total=%dms in=%d cached=%d out=%d%s",
		agent, path, server, model, c.Status, c.FirstMs, c.TotalMs, c.Input, c.Cached, c.Output, note)
	if strings.HasSuffix(path, "/messages") {
		g.stats.add(agent, c)
	}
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
		texts = append(texts, textOf(m["content"])...)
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

// textOf is the text of Anthropic content: a string, or its text blocks.
func textOf(content json.RawMessage) []string {
	var str string
	if json.Unmarshal(content, &str) == nil {
		return []string{str}
	}
	var blocks []struct{ Type, Text string }
	_ = json.Unmarshal(content, &blocks)
	var out []string
	for _, b := range blocks {
		if b.Type == "text" {
			out = append(out, b.Text)
		}
	}
	return out
}

// handleLLM serves the gateway's two paths; b.llm may be nil (not configured).
func (b *Broker) handleLLM(w http.ResponseWriter, r *http.Request) { b.llm.ServeHTTP(w, r) }
