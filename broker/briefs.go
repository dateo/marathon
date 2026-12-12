package main

import (
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

// Repository briefs (#111): a summary of a repository at a commit, written by
// the session that explored it, so the next session (a spawned one above all)
// reads it instead of exploring the same repository again. Repositories mount
// at the same path in every agent, so a brief is kept per path, the newest few
// commits each. The marathon MCP server (agents/turn-mcp.py) reads and writes
// them and works out how far a brief is behind the repository's HEAD.

const (
	briefsFile     = "repo-briefs.json"
	briefMaxBytes  = 64 << 10
	briefsPerRepo  = 5
	briefsMaxRepos = 500
)

var commitRe = regexp.MustCompile(`^[0-9a-f]{40}$`)

type repoBrief struct {
	Commit  string    `json:"commit"`
	Agent   string    `json:"agent"`
	Written time.Time `json:"written"`
	Text    string    `json:"text"`
}

type briefStore struct {
	mu   sync.Mutex
	path string                 // "" keeps them in memory only
	m    map[string][]repoBrief // repository root → newest first
}

func newBriefStore(stateDir string) *briefStore {
	s := &briefStore{m: map[string][]repoBrief{}}
	if stateDir == "" {
		return s
	}
	s.path = filepath.Join(stateDir, briefsFile)
	raw, err := os.ReadFile(s.path)
	if err != nil {
		if !os.IsNotExist(err) {
			log.Printf("repository briefs: %v", err)
		}
		return s
	}
	if err := json.Unmarshal(raw, &s.m); err != nil {
		log.Printf("repository briefs: %s: %v", s.path, err)
		s.m = map[string][]repoBrief{}
	}
	return s
}

func (s *briefStore) get(root string) []repoBrief {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.m[root])
}

// put keeps b as root's newest brief; a brief of the same commit is replaced.
func (s *briefStore) put(root string, b repoBrief) error {
	if s == nil {
		return errors.New("this broker keeps no briefs")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	list := slices.DeleteFunc(slices.Clone(s.m[root]), func(x repoBrief) bool { return x.Commit == b.Commit })
	list = append([]repoBrief{b}, list...)
	if len(list) > briefsPerRepo {
		list = list[:briefsPerRepo]
	}
	s.m[root] = list
	if len(s.m) > briefsMaxRepos { // forget the repository written to longest ago
		oldest, at := "", time.Now()
		for r, l := range s.m {
			if len(l) > 0 && l[0].Written.Before(at) {
				oldest, at = r, l[0].Written
			}
		}
		delete(s.m, oldest)
	}
	if s.path == "" {
		return nil
	}
	raw, _ := json.Marshal(s.m)
	tmp := s.path + ".tmp"
	if err := os.WriteFile(tmp, raw, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, s.path)
}

func validRoot(root string) bool {
	return safePathRe.MatchString(root) && !slices.Contains(strings.Split(root, "/"), "..") && len(root) <= 512
}

// handleRelayBriefs: GET ?root= lists a repository's briefs, newest first.
func (b *Broker) handleRelayBriefs(w http.ResponseWriter, r *http.Request) {
	root := strings.TrimRight(r.URL.Query().Get("root"), "/")
	if !validRoot(root) {
		fail(w, http.StatusBadRequest, "root must be a repository's absolute path")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"root": root, "briefs": b.briefs.get(root)})
}

// handleRelayBriefSave: POST {root, commit, text} keeps the agent's brief.
func (b *Broker) handleRelayBriefSave(w http.ResponseWriter, r *http.Request) {
	var in struct{ Root, Commit, Text string }
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, briefMaxBytes+4<<10)).Decode(&in); err != nil {
		fail(w, http.StatusBadRequest, "send {root, commit, text} (the text at most 64 KiB)")
		return
	}
	in.Root, in.Text = strings.TrimRight(in.Root, "/"), strings.TrimSpace(in.Text)
	switch {
	case !validRoot(in.Root):
		fail(w, http.StatusBadRequest, "root must be a repository's absolute path")
	case !commitRe.MatchString(in.Commit):
		fail(w, http.StatusBadRequest, "commit must be a full commit id")
	case in.Text == "" || len(in.Text) > briefMaxBytes || !utf8.ValidString(in.Text):
		fail(w, http.StatusBadRequest, "the brief must be UTF-8 text of 1 byte to 64 KiB")
	default:
		brief := repoBrief{Commit: in.Commit, Agent: hookAgent(r), Written: time.Now().UTC(), Text: in.Text}
		if err := b.briefs.put(in.Root, brief); err != nil {
			fail(w, http.StatusInternalServerError, "could not save: "+err.Error())
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"root": in.Root, "commit": brief.Commit, "written": brief.Written})
	}
}

// briefHint is the line a spawned session's first prompt gets about root's brief.
func (b *Broker) briefHint(agent, root string) string {
	if b.briefs == nil || b.fenced(agent) {
		return "" // no store, or a fenced-in local agent (it has no brief tools)
	}
	list := b.briefs.get(root)
	if len(list) == 0 {
		return "This repository has no brief yet. Once you know your way around it, write one with " +
			"write_repo_brief (marathon MCP server) for the sessions after you: layout, how to build and test, conventions, pitfalls."
	}
	sort.SliceStable(list, func(i, j int) bool { return list[i].Written.After(list[j].Written) })
	return "Before you explore this repository, read its brief with read_repo_brief (marathon MCP server; written by " +
		list[0].Agent + " at commit " + list[0].Commit[:8] + "): it says how far it is behind and what changed since. " +
		"If you find it wrong or far behind, write a new one with write_repo_brief when your task is done."
}
