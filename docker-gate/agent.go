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
// later start of the same container needs no second question. Each approved
// container is kept by its full ID with its current name; the gate follows
// renames and removals so that a name never outlives its container.
type approvals struct {
	mu    sync.Mutex
	names map[string]string // full ID -> name, "" when unnamed
}

func newApprovals() *approvals {
	return &approvals{names: map[string]string{}}
}

// add records an approved container by its full ID and its name.
func (a *approvals) add(id, name string) {
	if id == "" {
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	a.names[id] = strings.TrimPrefix(name, "/")
}

// has reports whether ref, as a client may write it in a path, names an
// approved container: the full ID, its 12-character short form, or the name
// with or without the leading slash the daemon reports.
func (a *approvals) has(ref string) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.find(ref) != ""
}

// hasID reports whether id is the full ID of an approved container.
func (a *approvals) hasID(id string) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	_, ok := a.names[id]
	return ok
}

// rename moves the name of the container ref names to name, after the
// daemon renamed it.
func (a *approvals) rename(ref, name string) {
	name = strings.TrimPrefix(name, "/")
	a.mu.Lock()
	defer a.mu.Unlock()
	id := a.find(ref)
	for other, n := range a.names {
		if n == name && other != id {
			a.names[other] = "" // stale: the daemon gave the name away
		}
	}
	if id != "" {
		a.names[id] = name
	}
}

// remove forgets the container ref names, after the daemon removed it.
func (a *approvals) remove(ref string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if id := a.find(ref); id != "" {
		delete(a.names, id)
	}
}

// find returns the full ID of the approved container ref names, or "".
// The caller holds mu.
func (a *approvals) find(ref string) string {
	ref = strings.TrimPrefix(ref, "/")
	if ref == "" {
		return ""
	}
	if _, ok := a.names[ref]; ok {
		return ref
	}
	for id, name := range a.names {
		if name == ref || len(ref) == 12 && strings.HasPrefix(id, ref) {
			return id
		}
	}
	return ""
}
