package main

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"time"
)

// The web UI's view of the model gateway (llm.go): the model servers and what
// they serve, the default model and each local agent's own choice.
//
//	GET    /api/llm          servers, models, the default and the agents' choices
//	PUT    /api/llm/model    {agent?, server?, model}: a choice ("" agent: the default;
//	                         an agent with no server and model follows the default)
//	PUT    /api/llm/server   {id?, name, type, url, key?, keepKey?}  admins
//	DELETE /api/llm/server?id=…                                     admins
//	GET    /api/llm/models   the default server's models (before servers)

type llmServerOut struct {
	ID      string     `json:"id"`
	Name    string     `json:"name"`
	Type    string     `json:"type"`
	URL     string     `json:"url"`
	HasKey  bool       `json:"hasKey"`
	FromEnv bool       `json:"fromEnv"`
	Models  []llmModel `json:"models"`
	Error   string     `json:"error,omitempty"`
}

type llmRouteOut struct {
	Agent  string     `json:"agent,omitempty"`
	Choice *llmChoice `json:"choice"` // nil: follows the default
	Server string     `json:"server"`
	Model  string     `json:"model"`
	Stale  bool       `json:"stale"`
	Error  string     `json:"error,omitempty"`
}

// llmContext bounds the model servers' listings: a dead one must not hold up the page.
func llmContext(r *http.Request) (context.Context, context.CancelFunc) {
	return context.WithTimeout(r.Context(), 5*time.Second)
}

func (g *llmGateway) routeOut(ctx context.Context, agent string) llmRouteOut {
	out := llmRouteOut{Agent: agent}
	if c, own := g.choiceOf(agent); own {
		out.Choice = &c
	} else if agent == "" && c != (llmChoice{}) {
		out.Choice = &c
	}
	srv, model, stale, err := g.Route(ctx, agent)
	if srv != nil {
		out.Server = srv.ID
	}
	out.Model, out.Stale = model, stale
	if err != nil {
		out.Error = err.Error()
	}
	return out
}

func (b *Broker) handleLLMOverview(w http.ResponseWriter, r *http.Request) {
	g := b.llm
	out := map[string]any{"configured": g.configured(), "servers": []llmServerOut{}, "agents": []llmRouteOut{}}
	if g == nil {
		writeJSON(w, http.StatusOK, out)
		return
	}
	ctx, cancel := llmContext(r)
	defer cancel()
	g.mu.Lock()
	servers := append([]*llmServer(nil), g.servers...)
	g.mu.Unlock()
	list := make([]llmServerOut, 0, len(servers))
	for _, s := range servers {
		g.mu.Lock()
		o := llmServerOut{ID: s.ID, Name: s.Name, Type: s.Type, URL: s.URL, HasKey: s.Key != "", FromEnv: s.FromEnv, Models: []llmModel{}}
		g.mu.Unlock()
		if models, err := g.Models(ctx, s); err != nil {
			o.Error = err.Error()
		} else {
			o.Models = models
		}
		list = append(list, o)
	}
	out["servers"] = list
	if len(servers) > 0 {
		out["default"] = g.routeOut(ctx, "")
		agents := []llmRouteOut{}
		for _, a := range g.LocalAgents() {
			agents = append(agents, g.routeOut(ctx, a))
		}
		out["agents"] = agents
	}
	out["stats"] = g.stats.summary()
	writeJSON(w, http.StatusOK, out)
}

// handleLLMModels: GET /api/llm/models, the default route's server: what it
// serves and what is chosen. A server that cannot be reached is reported in
// "error", not as a failure.
func (b *Broker) handleLLMModels(w http.ResponseWriter, r *http.Request) {
	if !b.llm.configured() {
		writeJSON(w, http.StatusOK, map[string]any{"configured": false, "models": []llmModel{}})
		return
	}
	out := map[string]any{"configured": true, "models": []llmModel{}, "model": "", "stale": false}
	srv, model, stale, err := b.llm.Route(r.Context(), "")
	if srv != nil {
		if models, e := b.llm.Models(r.Context(), srv); e == nil {
			out["models"] = models
		}
	}
	out["model"], out["stale"] = model, stale
	if err != nil {
		out["error"] = err.Error()
	}
	writeJSON(w, http.StatusOK, out)
}

// handleLLMSelect: PUT /api/llm/model {agent?, server?, model}.
func (b *Broker) handleLLMSelect(w http.ResponseWriter, r *http.Request) {
	if !b.llm.configured() {
		fail(w, http.StatusServiceUnavailable, "no local model configured (VLLM_URL, VLLM_API_KEY, or a model server added in the web UI)")
		return
	}
	var in struct{ Agent, Server, Model string }
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&in); err != nil || (in.Model == "" && in.Agent == "") {
		fail(w, http.StatusBadRequest, "model is required")
		return
	}
	if in.Model == "" && in.Server != "" {
		fail(w, http.StatusBadRequest, "model is required")
		return
	}
	ctx, cancel := llmContext(r)
	defer cancel()
	llmAnswer(w, b.llm.Choose(ctx, in.Agent, llmChoice{Server: in.Server, Model: in.Model}), http.StatusNoContent, nil)
}

// handleLLMServerSave: PUT /api/llm/server (admins).
func (b *Broker) handleLLMServerSave(w http.ResponseWriter, r *http.Request) {
	if b.llm == nil {
		fail(w, http.StatusServiceUnavailable, "the model gateway is off")
		return
	}
	var in llmServerIn
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<10)).Decode(&in); err != nil {
		fail(w, http.StatusBadRequest, "bad request body")
		return
	}
	id, err := b.llm.SaveServer(in)
	llmAnswer(w, err, http.StatusOK, map[string]any{"id": id})
}

// handleLLMServerRemove: DELETE /api/llm/server?id=… (admins).
func (b *Broker) handleLLMServerRemove(w http.ResponseWriter, r *http.Request) {
	if b.llm == nil {
		fail(w, http.StatusServiceUnavailable, "the model gateway is off")
		return
	}
	llmAnswer(w, b.llm.RemoveServer(r.URL.Query().Get("id")), http.StatusNoContent, nil)
}

func llmAnswer(w http.ResponseWriter, err error, ok int, body any) {
	switch {
	case errors.Is(err, errNotListed), errors.Is(err, errBadRequest):
		fail(w, http.StatusBadRequest, err.Error())
	case err != nil:
		fail(w, http.StatusBadGateway, err.Error())
	case body == nil:
		w.WriteHeader(ok)
	default:
		writeJSON(w, ok, body)
	}
}
