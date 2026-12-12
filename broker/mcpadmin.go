package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"regexp"
	"sort"
	"sync"
	"time"
)

// MCP servers of the stack, for the web UI and stackctl. The list itself is
// config/mcp-servers.json on the host: the host worker reports it (field "mcp"
// of its report) and writes it (operation mcp_save). Each agent's relay applies
// it and reports every server's status from `claude mcp list` (/relay/mcp).

type mcpServerStatus struct {
	Name      string `json:"name"`
	Target    string `json:"target"`
	Transport string `json:"transport"`
	Status    string `json:"status"` // connected | needs_auth | failed | pending | disabled | unknown
	Detail    string `json:"detail"`
	Source    string `json:"source"` // stack | agent | plugin | claude.ai | project
	// Tools and ToolBytes: how many tools a stack HTTP server offers and the
	// size of their definitions' JSON, as the relay measured it (#111).
	Tools     int `json:"tools,omitempty"`
	ToolBytes int `json:"toolBytes,omitempty"`
}

type mcpReport struct {
	Agent     string `json:"agent"`
	CheckedAt int64  `json:"checkedAt"`
	Managed   bool   `json:"managed"` // the agent sees the stack list
	// Local is set by the broker, not the relay: a fenced-in local-model agent
	// does not get the stack list (local-net, phei only), so unmanaged is
	// expected; with LOCAL_AGENT_ACCESS=shared it does, and reports managed.
	Local     bool              `json:"local"`
	SyncError string            `json:"syncError"`
	Error     string            `json:"error"`
	Servers   []mcpServerStatus `json:"servers"`
	Received  time.Time         `json:"received"`
}

type mcpStore struct {
	mu     sync.Mutex
	agents map[string]*mcpReport
}

func (b *Broker) handleRelayMCP(w http.ResponseWriter, r *http.Request) {
	var rep mcpReport
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&rep); err != nil {
		fail(w, http.StatusBadRequest, "bad MCP report")
		return
	}
	var ok bool
	if rep.Agent, ok = claimedAgent(w, r, rep.Agent); !ok {
		return
	}
	rep.Received = time.Now()
	b.mcp.mu.Lock()
	if b.mcp.agents == nil {
		b.mcp.agents = map[string]*mcpReport{}
	}
	b.mcp.agents[rep.Agent] = &rep
	b.mcp.mu.Unlock()
	w.WriteHeader(http.StatusNoContent)
}

// handleMCP: the stack list (from the host worker) and every agent's servers.
func (b *Broker) handleMCP(w http.ResponseWriter, r *http.Request) {
	b.host.mu.Lock()
	connected := b.host.workerConnected()
	var rep struct {
		MCP json.RawMessage `json:"mcp"`
	}
	_ = json.Unmarshal(b.host.report, &rep)
	reportAt := b.host.reportAt
	b.host.mu.Unlock()

	b.mcp.mu.Lock()
	agents := make([]mcpReport, 0, len(b.mcp.agents))
	for _, a := range b.mcp.agents {
		rep := *a
		rep.Local = b.llm.IsLocal(rep.Agent)
		agents = append(agents, rep)
	}
	b.mcp.mu.Unlock()
	sort.Slice(agents, func(i, j int) bool { return agents[i].Agent < agents[j].Agent })

	// Agents whose relay cannot report MCP servers yet (older image).
	var older []string
	b.activity.mu.Lock()
	for name, act := range b.activity.agents {
		if time.Since(act.Updated) < time.Minute && !contains(act.Features, "mcp") {
			older = append(older, name)
		}
	}
	b.activity.mu.Unlock()
	sort.Strings(older)
	writeJSON(w, http.StatusOK, map[string]any{"config": rep.MCP, "configAt": reportAt, "worker": connected,
		"agents": agents, "olderRelays": older})
}

var mcpNameRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,63}$`)

type mcpListEntry struct {
	Name        string         `json:"name"`
	Description string         `json:"description,omitempty"`
	Enabled     bool           `json:"enabled"`
	Config      map[string]any `json:"config"`
}

// checkMCPList is a first check before the host worker validates in full.
func checkMCPList(list []mcpListEntry) error {
	seen := map[string]bool{}
	for _, s := range list {
		if !mcpNameRe.MatchString(s.Name) {
			return fmt.Errorf("%q is not a valid server name (letters, digits, '-', '_', '.')", s.Name)
		}
		if seen[s.Name] {
			return fmt.Errorf("the name %q is used twice", s.Name)
		}
		seen[s.Name] = true
		switch t, _ := s.Config["type"].(string); t {
		case "http", "sse":
			if u, _ := s.Config["url"].(string); u == "" {
				return fmt.Errorf("%s needs a URL", s.Name)
			}
		case "stdio":
			if c, _ := s.Config["command"].(string); c == "" {
				return fmt.Errorf("%s needs a command", s.Name)
			}
		default:
			return fmt.Errorf("%s: type must be http, sse or stdio", s.Name)
		}
	}
	return nil
}

// handleMCPSave hands a new stack list to the host worker, which writes it.
// hash is the list's hash the change was made on: a list changed elsewhere in
// the meantime is not overwritten.
func (b *Broker) handleMCPSave(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Servers []mcpListEntry `json:"servers"`
		Hash    string         `json:"hash"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 256<<10)).Decode(&req); err != nil || req.Servers == nil {
		fail(w, http.StatusBadRequest, "expected {servers, hash}")
		return
	}
	if err := checkMCPList(req.Servers); err != nil {
		fail(w, http.StatusBadRequest, capitalizeFirst(err.Error())+".")
		return
	}
	data, _ := json.Marshal(req)
	b.host.mu.Lock()
	defer b.host.mu.Unlock()
	b.host.expire()
	if !b.host.workerConnected() {
		fail(w, http.StatusConflict, "No host worker is connected, so the list cannot be saved. Start stackctl, or stackctl serve, on the host.")
		return
	}
	j, err := b.host.queue(&hostJob{Action: "mcp_save", Title: hostOps["mcp_save"].title, Data: data})
	if err != nil {
		fail(w, http.StatusConflict, err.Error())
		return
	}
	writeJSON(w, http.StatusAccepted, j)
}

// handleMCPCheck asks the agents' relays to check their servers now; the
// results arrive with their next report.
func (b *Broker) handleMCPCheck(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Agent string `json:"agent"`
	}
	_ = json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<10)).Decode(&req)
	var asked []string
	b.activity.mu.Lock()
	var names []string
	for name, act := range b.activity.agents {
		if (req.Agent == "" || req.Agent == name) && contains(act.Features, "mcp") && time.Since(act.Updated) < time.Minute {
			names = append(names, name)
		}
	}
	b.activity.mu.Unlock()
	for _, name := range names {
		if b.store.RelayConnected(name) {
			b.store.Enqueue(&Delivery{ID: newID(), Kind: "mcp_check", Agent: name})
			asked = append(asked, name)
		}
	}
	sort.Strings(asked)
	writeJSON(w, http.StatusAccepted, map[string]any{"asked": asked})
}

// handleMCPRemove removes a server an agent added itself (not one of the list).
func (b *Broker) handleMCPRemove(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Agent string `json:"agent"`
		Name  string `json:"name"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<10)).Decode(&req); err != nil ||
		!agentRe.MatchString(req.Agent) || req.Name == "" || len(req.Name) > 128 {
		fail(w, http.StatusBadRequest, "agent and name are required")
		return
	}
	if !b.relayHas(req.Agent, "mcp") {
		fail(w, http.StatusConflict, "The relay in "+req.Agent+" cannot manage MCP servers yet. Rebuild the agent image once.")
		return
	}
	if _, ok := b.relayCall(w, r, &Delivery{Kind: "mcp_remove", Agent: req.Agent, Text: req.Name}, 60*time.Second); ok {
		writeJSON(w, http.StatusOK, map[string]any{"ok": true})
	}
}
