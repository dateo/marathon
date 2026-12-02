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

// approvals remembers the containers the user allowed to start, so that a
// later start of the same container needs no second question.
type approvals struct {
	mu    sync.Mutex
	ids   map[string]bool
	names map[string]bool
}

func newApprovals() *approvals {
	return &approvals{ids: map[string]bool{}, names: map[string]bool{}}
}

// add records an approved container by its full ID and its name.
func (a *approvals) add(id, name string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if id != "" {
		a.ids[id] = true
	}
	if name = strings.TrimPrefix(name, "/"); name != "" {
		a.names[name] = true
	}
}

// has reports whether ref, as a client may write it in a path, names an
// approved container: the full ID, its 12-character short form, or the name
// with or without the leading slash the daemon reports.
func (a *approvals) has(ref string) bool {
	ref = strings.TrimPrefix(ref, "/")
	if ref == "" {
		return false
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.names[ref] || a.ids[ref] {
		return true
	}
	if len(ref) == 12 {
		for id := range a.ids {
			if strings.HasPrefix(id, ref) {
				return true
			}
		}
	}
	return false
}
