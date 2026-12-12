package main

import (
	"regexp"
	"strings"
	"sync"
)

// agentName matches the compose service name of a numbered agent container,
// such as "marathon-claude-2-1", and captures "claude-2". The trailing number
// is the compose replica index.
var agentName = regexp.MustCompile(`(?:^|-)(claude-\d+)(?:-\d+)?$`)

// agentFrom turns the names of a reverse DNS lookup of the caller's address
// (like "marathon-claude-2-1.marathon_docker-net.") into the agent it
// belongs to, "claude-<n>". It returns "" for callers that are not a numbered
// agent. The local agent, claude-local, runs on the host with its own Docker
// and must never get an identity here.
func agentFrom(names []string) string {
	for _, name := range names {
		label, _, _ := strings.Cut(name, ".")
		if strings.Contains(label, "claude-local-") {
			continue
		}
		if m := agentName.FindStringSubmatch(label); m != nil {
			return m[1]
		}
	}
	return ""
}

// approvals remembers the containers the user allowed an agent to create,
// so that a later start or exec needs no second question. They are kept by
// full ID with the agent they belong to: the gate rewrites every container
// path to the full ID once it checked the owner, so a name, a rename or a
// short ID never decides, and one agent's approval is never another's.
type approvals struct {
	mu    sync.Mutex
	owner map[string]string // full ID -> agent
}

func newApprovals() *approvals {
	return &approvals{owner: map[string]string{}}
}

// add records that agent's container id was approved.
func (a *approvals) add(agent, id string) {
	if id == "" || agent == "" {
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	a.owner[id] = agent
}

// has reports whether id is the full ID of a container approved for agent.
func (a *approvals) has(agent, id string) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	owner, ok := a.owner[id]
	return ok && owner == agent
}

// remove forgets the container id, after the daemon removed it.
func (a *approvals) remove(id string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	delete(a.owner, id)
}
