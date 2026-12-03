package main

// How each agent shows up in the web UI: a name instead of its id (claude-1)
// and an icon. Set on the Agents page by an admin and kept in
// BROKER_STATE_DIR/agent-looks.json. Without a name the agent's
// AGENT_N_LABEL from .env is used, which its relay reports as identity alias.

import (
	"encoding/json"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"unicode/utf8"
)

const agentLooksFile = "agent-looks.json"

// agentIcons are the icons the web UI bundles (webui/src/lib/brandicons.js);
// "" is the plain coloured square, "ai" a generic sparkle (no logo).
var agentIcons = map[string]bool{"": true, "claude": true, "anthropic": true, "nvidia": true, "amd": true, "ai": true}

// agentNameRe: letters, digits, spaces and a few marks; no markup, no controls.
var agentNameRe = regexp.MustCompile(`^[\p{L}\p{N} ._@+()-]*$`)

type agentLook struct {
	Name string `json:"name,omitempty"`
	Icon string `json:"icon,omitempty"`
}

type agentLooks struct {
	mu   sync.Mutex
	path string // "" keeps them in memory only
	m    map[string]agentLook
}

func newAgentLooks(stateDir string) *agentLooks {
	l := &agentLooks{m: map[string]agentLook{}}
	if stateDir == "" {
		return l
	}
	l.path = filepath.Join(stateDir, agentLooksFile)
	raw, err := os.ReadFile(l.path)
	if err != nil {
		if !os.IsNotExist(err) {
			log.Printf("agent looks: %v", err)
		}
		return l
	}
	if err := json.Unmarshal(raw, &l.m); err != nil {
		log.Printf("agent looks: %s: %v", l.path, err)
		l.m = map[string]agentLook{}
	}
	return l
}

func (l *agentLooks) get(agent string) agentLook {
	if l == nil {
		return agentLook{}
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.m[agent]
}

func (l *agentLooks) set(agent string, look agentLook) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if look == (agentLook{}) {
		delete(l.m, agent)
	} else {
		l.m[agent] = look
	}
	if l.path == "" {
		return nil
	}
	raw, _ := json.MarshalIndent(l.m, "", "  ")
	tmp := l.path + ".tmp"
	if err := os.WriteFile(tmp, raw, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, l.path)
}

// lookOf is what the web UI shows for agent: the name set here, else the
// AGENT_N_LABEL its relay reports (when it differs from the id), and the icon.
func (b *Broker) lookOf(agent string, identity map[string]string) map[string]string {
	look := b.looks.get(agent)
	name, from := look.Name, "set"
	if name == "" {
		if alias := identity["alias"]; alias != "" && alias != agent {
			name, from = alias, "env"
		} else {
			from = ""
		}
	}
	return map[string]string{"name": name, "icon": look.Icon, "from": from}
}

// handleAgentLook (PUT /api/agents/look, admins): {"agent", "name", "icon"};
// an empty name goes back to AGENT_N_LABEL or the id.
func (b *Broker) handleAgentLook(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Agent string `json:"agent"`
		Name  string `json:"name"`
		Icon  string `json:"icon"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<10)).Decode(&req); err != nil || !agentRe.MatchString(req.Agent) {
		fail(w, http.StatusBadRequest, "agent is required")
		return
	}
	req.Name = strings.Join(strings.Fields(req.Name), " ")
	if utf8.RuneCountInString(req.Name) > 40 || !agentNameRe.MatchString(req.Name) {
		fail(w, http.StatusBadRequest, "The name may have up to 40 letters, digits, spaces and . _ @ + ( ) -")
		return
	}
	if !agentIcons[req.Icon] {
		fail(w, http.StatusBadRequest, "unknown icon")
		return
	}
	if err := b.looks.set(req.Agent, agentLook{Name: req.Name, Icon: req.Icon}); err != nil {
		log.Printf("agent looks: cannot save: %v", err)
		fail(w, http.StatusInternalServerError, "cannot save: "+err.Error())
		return
	}
	log.Printf("%s: name %q, icon %q set from the web", req.Agent, req.Name, req.Icon)
	b.events.publish("activity", req.Agent)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "look": b.lookOf(req.Agent, nil)})
}
