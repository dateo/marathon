package main

import (
	"log"
	"net/http"
	"sync"
)

// Sessions belong to the agent that names them first. Hooks and relay reports
// carry session ids (Claude Code's, and the MCP server's Mcp-Session-Id) the
// agent chooses; the token proves the agent, not that the session is its own.
// Without this an agent that learnt another's session id (phei's team_status
// shows them) could end that session's prompts, take its finished turn out of
// the inbox, or set its turn report. The broker keeps no state on disk, so
// after a restart the owners are claimed again: the relays report their
// sessions within seconds. The inbox's own session operations (Store.Release,
// RemoveSession, SettleInterrupted) touch only the calling agent's items as
// well, so a session claimed by the wrong agent blocks its hooks at worst.

type sessionOwners struct {
	mu sync.Mutex
	m  map[string]string // session id → agent
}

// claim records agent as the owner of session id when no agent has it yet and
// says whether agent owns it. An empty id names no session: always fine.
func (o *sessionOwners) claim(id, agent string) bool {
	if id == "" {
		return true
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.m == nil {
		o.m = map[string]string{}
	}
	owner, ok := o.m[id]
	if !ok {
		o.m[id] = agent
		return true
	}
	return owner == agent
}

// ownSessions keeps the sessions of an activity report that are agent's own.
func (b *Broker) ownSessions(agent string, act *Activity) {
	keep := act.Sessions[:0]
	for _, s := range act.Sessions {
		if b.owners.claim(s.SessionID, agent) {
			keep = append(keep, s)
		} else {
			log.Printf("%s: activity names session %s of another agent; left out", agent, s.SessionID)
		}
	}
	act.Sessions = keep
	restarted := act.Restarted[:0]
	for _, s := range act.Restarted {
		if b.owners.claim(s.SessionID, agent) {
			restarted = append(restarted, s)
		}
	}
	act.Restarted = restarted
}

// ownMCPSession refuses a request on the stack's MCP server that names
// another agent's MCP session: ending it (DELETE) would abandon that agent's
// runs. Session ids are random and only their client knows them, so the first
// request that names one (right after initialize, or a revival after a
// restart) comes from its owner.
func (b *Broker) ownMCPSession(h http.Handler) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if id := r.Header.Get(mcpSessionHeader); !b.mcpOwners.claim(id, hookAgent(r)) {
			fail(w, http.StatusForbidden, "MCP session of another agent")
			return
		}
		h.ServeHTTP(w, r)
	}
}
