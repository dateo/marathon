package main

// The artifact library: a local copy of the claude.ai artifacts the agents
// publish, edit or read, from every agent's account, for the web UI's
// Artifacts page and for every agent (the marathon MCP server's tools). The
// claude.ai artifact tools cannot change who may see an artifact, so marathon
// shows them locally instead.
//
//	agent's Claude session → transcript → relay (inbox-relay.py, artifact_loop)
//	  → POST /relay/artifacts: the claude-artifacts tool calls and their answers
//	broker: interprets them and keeps the files in BROKER_STATE_DIR/artifacts
//	web UI: GET /api/artifacts…, the page sandboxed at /artifact-view/<token>/…
//	agents: GET /relay/artifacts… with the gateway key
//
// What a call does to the copy:
//   - publish_version: its content is the new index.html;
//   - publish_files: the files the relay read from the agent's disk;
//   - edit_version: the edits applied to the copy, as claude.ai applies them
//     (each old_text exactly once, in order); one that does not apply marks the
//     copy stale;
//   - read_artifact: the page it returned, also when read in parts (the parts
//     of one version are joined once all lines are there);
//   - list_artifacts and get_artifact: title, link and latest version only.
// Artifacts of other people (read_artifact's owned_by_user false, list's rel
// "shared") are left out: they are shared on claude.ai already.

import (
	"bytes"
	"crypto/hmac"
	"encoding/base64"
	"encoding/json"
	"errors"
	"log"
	"mime"
	"net/http"
	"net/url"
	"os"
	pathpkg "path"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	artifactsDirName  = "artifacts"
	maxArtifactFile   = 16 << 20 // claude.ai's limit for one document
	maxArtifactReport = 64 << 20
	artifactViewTTL   = time.Hour
	artifactHistory   = 30   // events kept per artifact
	artifactSeenIDs   = 5000 // tool call ids remembered, so a relay's resend changes nothing
	artifactReadLines = 400  // lines an agent gets per read by default
)

var (
	artifactSlugRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9-]{5,63}$`)
	artifactPathRe = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_ .@()+,=~-]*(/[A-Za-z0-9_][A-Za-z0-9_ .@()+,=~-]*)*$`)
	untrustedTag   = regexp.MustCompile(`</?untrusted-document-[A-Za-z0-9]+>`)
	openDocTag     = regexp.MustCompile(`<untrusted-document-([A-Za-z0-9]+)>`)
	htmlTitleRe    = regexp.MustCompile(`(?is)<title[^>]*>(.*?)</title>`)
)

func validArtifactPath(p string) bool {
	return len(p) <= 300 && artifactPathRe.MatchString(p) && !strings.Contains("/"+p+"/", "/../") && !strings.Contains("/"+p+"/", "/./")
}

type artifactFile struct {
	Path  string `json:"path"`
	Bytes int    `json:"bytes"`
}

type artifactTouch struct {
	At      time.Time `json:"at"`
	Agent   string    `json:"agent"`
	Account string    `json:"account,omitempty"`
	Session string    `json:"session,omitempty"`
	Action  string    `json:"action"` // published, edited, read, listed
	Version string    `json:"version,omitempty"`
}

type artifactInfo struct {
	Slug    string         `json:"slug"`
	Title   string         `json:"title"`
	URL     string         `json:"url,omitempty"`
	Version string         `json:"version,omitempty"` // the latest version marathon heard of
	Agent   string         `json:"agent"`             // the agent and account that last touched it
	Account string         `json:"account,omitempty"`
	Updated time.Time      `json:"updated"`
	Files   []artifactFile `json:"files"`
	// ContentVersion is the version the local copy shows; Stale: an edit could
	// not be applied or a file could not be read, so the copy is incomplete.
	ContentVersion string          `json:"contentVersion,omitempty"`
	Stale          bool            `json:"stale,omitempty"`
	History        []artifactTouch `json:"history,omitempty"`
}

func (a *artifactInfo) file(p string) int {
	for i, f := range a.Files {
		if f.Path == p {
			return i
		}
	}
	return -1
}

type artifactStore struct {
	mu    sync.Mutex
	dir   string // "": in memory only
	m     map[string]*artifactInfo
	data  map[string][]byte // slug + "/" + path, when dir is ""
	seen  []string          // tool call ids handled, oldest first
	seenS map[string]bool
	parts map[string]*artifactParts // slug + "@" + version
}

// artifactParts collects a page read_artifact returned in parts.
type artifactParts struct {
	total int
	lines map[int]string
}

type artifactIndex struct {
	Artifacts map[string]*artifactInfo `json:"artifacts"`
	Seen      []string                 `json:"seen"`
}

func newArtifactStore(stateDir string) *artifactStore {
	s := &artifactStore{m: map[string]*artifactInfo{}, data: map[string][]byte{}, seenS: map[string]bool{}, parts: map[string]*artifactParts{}}
	if stateDir == "" {
		return s
	}
	s.dir = filepath.Join(stateDir, artifactsDirName)
	raw, err := os.ReadFile(filepath.Join(s.dir, "index.json"))
	if err != nil {
		if !os.IsNotExist(err) {
			log.Printf("artifacts: %v", err)
		}
		return s
	}
	var idx artifactIndex
	if err := json.Unmarshal(raw, &idx); err != nil {
		log.Printf("artifacts: index.json: %v", err)
		return s
	}
	for slug, a := range idx.Artifacts {
		if artifactSlugRe.MatchString(slug) && a != nil {
			s.m[slug] = a
		}
	}
	for _, id := range idx.Seen {
		s.remember(id)
	}
	return s
}

func (s *artifactStore) remember(id string) {
	if id == "" || s.seenS[id] {
		return
	}
	s.seen = append(s.seen, id)
	s.seenS[id] = true
	for len(s.seen) > artifactSeenIDs {
		delete(s.seenS, s.seen[0])
		s.seen = s.seen[1:]
	}
}

// saveLocked writes the index; s.mu is held.
func (s *artifactStore) saveLocked() {
	if s.dir == "" {
		return
	}
	raw, _ := json.Marshal(artifactIndex{Artifacts: s.m, Seen: s.seen})
	if err := os.MkdirAll(s.dir, 0o700); err != nil {
		log.Printf("artifacts: %v", err)
		return
	}
	tmp := filepath.Join(s.dir, "index.json.tmp")
	if err := os.WriteFile(tmp, raw, 0o600); err == nil {
		err = os.Rename(tmp, filepath.Join(s.dir, "index.json"))
		if err != nil {
			log.Printf("artifacts: %v", err)
		}
	} else {
		log.Printf("artifacts: %v", err)
	}
}

func (s *artifactStore) filePath(slug, p string) string {
	return filepath.Join(s.dir, slug, filepath.FromSlash(p))
}

func (s *artifactStore) readLocked(slug, p string) ([]byte, bool) {
	if s.dir == "" {
		b, ok := s.data[slug+"/"+p]
		return b, ok
	}
	b, err := os.ReadFile(s.filePath(slug, p))
	return b, err == nil
}

func (s *artifactStore) writeLocked(a *artifactInfo, p string, body []byte) error {
	if s.dir == "" {
		s.data[a.Slug+"/"+p] = body
	} else {
		full := s.filePath(a.Slug, p)
		if err := os.MkdirAll(filepath.Dir(full), 0o700); err != nil {
			return err
		}
		if err := os.WriteFile(full, body, 0o600); err != nil {
			return err
		}
	}
	if i := a.file(p); i >= 0 {
		a.Files[i].Bytes = len(body)
	} else {
		a.Files = append(a.Files, artifactFile{Path: p, Bytes: len(body)})
		sort.Slice(a.Files, func(i, j int) bool { return a.Files[i].Path < a.Files[j].Path })
	}
	return nil
}

func (s *artifactStore) removeLocked(a *artifactInfo, p string) {
	if s.dir == "" {
		delete(s.data, a.Slug+"/"+p)
	} else {
		_ = os.Remove(s.filePath(a.Slug, p))
	}
	if i := a.file(p); i >= 0 {
		a.Files = append(a.Files[:i], a.Files[i+1:]...)
	}
}

func (s *artifactStore) dropLocked(slug string) {
	if s.dir == "" {
		for k := range s.data {
			if strings.HasPrefix(k, slug+"/") {
				delete(s.data, k)
			}
		}
	} else {
		_ = os.RemoveAll(filepath.Join(s.dir, slug))
	}
	delete(s.m, slug)
}

// ---- what the relay reports -----------------------------------------------------

type artifactEvent struct {
	ID      string          `json:"id"`   // the tool call's id
	Tool    string          `json:"tool"` // publish_version, publish_files, edit_version, read_artifact, get_artifact, list_artifacts
	Session string          `json:"session,omitempty"`
	TS      string          `json:"ts,omitempty"`
	Input   json.RawMessage `json:"input"`
	Result  string          `json:"result"`
	Error   bool            `json:"error,omitempty"`
	// Files: publish_files' files as the relay read them from the agent's disk.
	Files []struct {
		As    string `json:"as"`
		Data  string `json:"data,omitempty"` // base64
		Error string `json:"error,omitempty"`
	} `json:"files,omitempty"`
}

type artifactReport struct {
	Agent   string          `json:"agent"`
	Account string          `json:"account"`
	Events  []artifactEvent `json:"events"`
}

// summaryOf: the JSON object an artifact tool answers with (after a notice
// line, if any) and the text after it.
func summaryOf(result string) (map[string]any, string) {
	i := strings.Index(result, "{")
	if i < 0 {
		return nil, result
	}
	dec := json.NewDecoder(strings.NewReader(result[i:]))
	var m map[string]any
	if err := dec.Decode(&m); err != nil {
		return nil, result
	}
	return m, result[i+int(dec.InputOffset()):]
}

// documentOf: the text the tool wrapped in its untrusted-document tag.
func documentOf(rest string) (string, bool) {
	m := openDocTag.FindStringSubmatchIndex(rest)
	if m == nil {
		return "", false
	}
	end := strings.Index(rest[m[1]:], "</untrusted-document-"+rest[m[2]:m[3]]+">")
	if end < 0 {
		return "", false
	}
	return rest[m[1] : m[1]+end], true
}

func artStr(m map[string]any, k string) string {
	if m == nil {
		return ""
	}
	if v, ok := m[k].(string); ok {
		return strings.TrimSpace(untrustedTag.ReplaceAllString(v, ""))
	}
	return ""
}

func num(m map[string]any, k string) int {
	if v, ok := m[k].(float64); ok {
		return int(v)
	}
	return 0
}

func titleOf(html []byte) string {
	if m := htmlTitleRe.FindSubmatch(html); m != nil {
		return strings.Join(strings.Fields(string(m[1])), " ")
	}
	return ""
}

// apply records one tool call; it reports whether anything changed.
func (s *artifactStore) apply(agent, account string, e artifactEvent) bool {
	if e.Error || e.ID == "" {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.seenS[e.ID] {
		return false
	}
	s.remember(e.ID)
	var in map[string]any
	_ = json.Unmarshal(e.Input, &in)
	sum, rest := summaryOf(e.Result)
	at, err := time.Parse(time.RFC3339Nano, e.TS)
	if err != nil {
		at = time.Now()
	}
	touch := func(a *artifactInfo, action, version string) {
		a.Agent, a.Account, a.Updated = agent, account, at
		a.History = append(a.History, artifactTouch{At: at, Agent: agent, Account: account, Session: e.Session, Action: action, Version: version})
		if len(a.History) > artifactHistory {
			a.History = a.History[len(a.History)-artifactHistory:]
		}
	}
	// get: the artifact by slug, made when create is set.
	get := func(slug string, create bool) *artifactInfo {
		if !artifactSlugRe.MatchString(slug) {
			return nil
		}
		a := s.m[slug]
		if a == nil && create {
			a = &artifactInfo{Slug: slug, Files: []artifactFile{}}
			s.m[slug] = a
		}
		return a
	}
	meta := func(a *artifactInfo, m map[string]any) {
		if t := artStr(m, "title"); t != "" {
			a.Title = t
		}
		if u := artStr(m, "url"); strings.HasPrefix(u, "https://") {
			a.URL = u
		}
		if v := strings.TrimSuffix(artStr(m, "version"), "#part"); v != "" {
			a.Version = v
		}
	}
	changed := false
	switch e.Tool {
	case "publish_version":
		slug := artStr(sum, "slug")
		if slug == "" {
			slug = artStr(in, "slug")
		}
		content, _ := in["content"].(string)
		a := get(slug, true)
		if a == nil || content == "" || len(content) > maxArtifactFile {
			return false
		}
		meta(a, sum)
		if a.Title == "" {
			a.Title = artStr(in, "title")
		}
		if a.Title == "" {
			a.Title = titleOf([]byte(content))
		}
		if err := s.writeLocked(a, "index.html", []byte(content)); err != nil {
			log.Printf("artifacts: %s: %v", slug, err)
			a.Stale = true
		} else {
			a.Stale = false
		}
		a.ContentVersion = a.Version
		touch(a, "published", a.Version)
		changed = true
	case "publish_files":
		slug := artStr(sum, "slug")
		if slug == "" {
			slug = artStr(in, "slug")
		}
		a := get(slug, true)
		if a == nil {
			return false
		}
		meta(a, sum)
		if a.Title == "" {
			a.Title = artStr(in, "title")
		}
		named := map[string]bool{}
		stale := false
		for _, f := range e.Files {
			p := strings.TrimPrefix(f.As, "/")
			if !validArtifactPath(p) {
				continue
			}
			named[p] = true
			body, err := base64.StdEncoding.DecodeString(f.Data)
			if f.Error != "" || err != nil || f.Data == "" || len(body) > maxArtifactFile {
				stale = true
				continue
			}
			if err := s.writeLocked(a, p, body); err != nil {
				log.Printf("artifacts: %s: %v", slug, err)
				stale = true
			}
		}
		if artStr(in, "mode") == "replace" {
			for _, f := range append([]artifactFile(nil), a.Files...) {
				if !named[f.Path] {
					s.removeLocked(a, f.Path)
				}
			}
		}
		if rm, ok := in["remove"].([]any); ok {
			for _, v := range rm {
				if p, ok := v.(string); ok && validArtifactPath(strings.TrimPrefix(p, "/")) {
					s.removeLocked(a, strings.TrimPrefix(p, "/"))
				}
			}
		}
		if a.Title == "" {
			if body, ok := s.readLocked(slug, "index.html"); ok {
				a.Title = titleOf(body)
			}
		}
		a.Stale = stale
		a.ContentVersion = a.Version
		touch(a, "published", a.Version)
		changed = true
	case "edit_version":
		a := get(artStr(in, "slug"), true)
		if a == nil {
			return false
		}
		meta(a, sum)
		if t := artStr(in, "title"); t != "" {
			a.Title = t
		}
		p := strings.TrimPrefix(artStr(in, "path"), "/")
		if p == "" {
			p = "index.html"
		}
		body, ok := s.readLocked(a.Slug, p)
		edits, _ := in["edits"].([]any)
		if !ok || a.Stale || !validArtifactPath(p) || len(edits) == 0 {
			a.Stale = a.Stale || len(edits) > 0
		} else {
			text := string(body)
			for _, ed := range edits {
				m, _ := ed.(map[string]any)
				old, _ := m["old_text"].(string)
				repl, _ := m["new_text"].(string)
				if old == "" || strings.Count(text, old) != 1 {
					ok = false
					break
				}
				text = strings.Replace(text, old, repl, 1)
			}
			if ok && len(text) <= maxArtifactFile && s.writeLocked(a, p, []byte(text)) == nil {
				a.ContentVersion = a.Version
			} else {
				a.Stale = true
			}
		}
		touch(a, "edited", a.Version)
		changed = true
	case "read_artifact":
		if owned, ok := sum["owned_by_user"].(bool); ok && !owned {
			return false
		}
		a := get(artStr(sum, "slug"), true)
		doc, found := documentOf(rest)
		if a == nil || !found {
			return false
		}
		meta(a, sum)
		version := artStr(sum, "version")
		if strings.HasSuffix(version, "#part") {
			total, offset := num(sum, "total_lines"), num(sum, "offset")
			if total <= 0 || offset <= 0 || total > 2_000_000 {
				return false
			}
			key := a.Slug + "@" + strings.TrimSuffix(version, "#part")
			ps := s.parts[key]
			if ps == nil {
				ps = &artifactParts{total: total, lines: map[int]string{}}
				s.parts[key] = ps
			}
			for i, line := range strings.SplitAfter(doc, "\n") {
				if line != "" && offset+i <= total {
					ps.lines[offset+i] = line
				}
			}
			if len(ps.lines) < ps.total {
				return true // more parts to come; the metadata changed
			}
			var buf strings.Builder
			for i := 1; i <= ps.total; i++ {
				buf.WriteString(ps.lines[i])
			}
			delete(s.parts, key)
			doc = buf.String()
		}
		if len(doc) > maxArtifactFile || s.writeLocked(a, "index.html", []byte(doc)) != nil {
			return false
		}
		a.ContentVersion, a.Stale = strings.TrimSuffix(version, "#part"), false
		if a.Title == "" {
			a.Title = titleOf([]byte(doc))
		}
		touch(a, "read", a.ContentVersion)
		changed = true
	case "get_artifact":
		if a := get(artStr(sum, "slug"), false); a != nil {
			meta(a, sum)
			changed = true
		}
	case "list_artifacts":
		list, _ := sum["artifacts"].([]any)
		for _, v := range list {
			m, _ := v.(map[string]any)
			if artStr(m, "rel") != "mine" || m["soft_deleted"] == true {
				continue
			}
			a := get(artStr(m, "slug"), true)
			if a == nil {
				continue
			}
			fresh := a.Agent == ""
			meta(a, m)
			if fresh {
				touch(a, "listed", a.Version)
				if t, err := time.Parse(time.RFC3339, artStr(m, "updated_at")); err == nil {
					a.Updated = t
				}
			}
			changed = true
		}
	}
	return changed
}

// ---- views ---------------------------------------------------------------------

func (s *artifactStore) list() []artifactInfo {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]artifactInfo, 0, len(s.m))
	for _, a := range s.m {
		c := *a
		c.History = nil
		c.Files = append([]artifactFile(nil), a.Files...)
		out = append(out, c)
	}
	sort.Slice(out, func(i, j int) bool {
		if !out[i].Updated.Equal(out[j].Updated) {
			return out[i].Updated.After(out[j].Updated)
		}
		return out[i].Slug < out[j].Slug
	})
	return out
}

func (s *artifactStore) info(slug string) (artifactInfo, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	a := s.m[slug]
	if a == nil {
		return artifactInfo{}, false
	}
	c := *a
	c.Files = append([]artifactFile(nil), a.Files...)
	c.History = append([]artifactTouch(nil), a.History...)
	return c, true
}

func (s *artifactStore) read(slug, p string) ([]byte, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.m[slug] == nil || s.m[slug].file(p) < 0 {
		return nil, false
	}
	return s.readLocked(slug, p)
}

func (s *artifactStore) forget(slug string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.m[slug] == nil {
		return false
	}
	s.dropLocked(slug)
	s.saveLocked()
	return true
}

// ---- relay and agents (hook listener, the agent's hook token) ------------------------------

func (b *Broker) handleRelayArtifacts(w http.ResponseWriter, r *http.Request) {
	var rep artifactReport
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxArtifactReport)).Decode(&rep); err != nil {
		fail(w, http.StatusBadRequest, "bad artifact report")
		return
	}
	var ok bool
	if rep.Agent, ok = claimedAgent(w, r, rep.Agent); !ok {
		return
	}
	changed := false
	for _, e := range rep.Events {
		if b.arts.apply(rep.Agent, strings.TrimSpace(rep.Account), e) {
			changed = true
		}
	}
	b.arts.mu.Lock()
	b.arts.saveLocked() // also the ids seen, so a resend after a restart changes nothing
	b.arts.mu.Unlock()
	if changed {
		b.events.publish("artifacts", "")
	}
	w.WriteHeader(http.StatusNoContent)
}

// handleAgentArtifacts: the library for an agent's marathon MCP server.
//
//	GET /relay/artifacts?q=        the artifacts, newest first
//	GET /relay/artifacts/{slug}?path=&offset=&limit=   lines of one file
func (b *Broker) handleAgentArtifacts(w http.ResponseWriter, r *http.Request) {
	q := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("q")))
	var out []map[string]any
	for _, a := range b.arts.list() {
		if q != "" && !strings.Contains(strings.ToLower(a.Title+" "+a.Slug+" "+a.Account+" "+a.Agent), q) {
			continue
		}
		files := make([]string, 0, len(a.Files))
		for _, f := range a.Files {
			files = append(files, f.Path)
		}
		out = append(out, map[string]any{"slug": a.Slug, "title": a.Title, "url": a.URL, "account": a.Account, "agent": a.Agent,
			"updated": a.Updated, "version": a.Version, "local_version": a.ContentVersion, "stale": a.Stale, "files": files,
			"outdated": a.ContentVersion != "" && a.Version != "" && a.ContentVersion != a.Version})
	}
	writeJSON(w, http.StatusOK, map[string]any{"artifacts": out})
}

func (b *Broker) handleAgentArtifact(w http.ResponseWriter, r *http.Request) {
	slug := r.PathValue("slug")
	a, ok := b.arts.info(slug)
	if !ok {
		fail(w, http.StatusNotFound, "no artifact "+slug+" in marathon's library")
		return
	}
	p := strings.TrimPrefix(r.URL.Query().Get("path"), "/")
	if p == "" {
		p = "index.html"
	}
	body, ok := b.arts.read(slug, p)
	if !ok {
		fail(w, http.StatusNotFound, "marathon has no copy of "+p+" of this artifact (only its title and link)")
		return
	}
	offset, _ := strconv.Atoi(r.URL.Query().Get("offset"))
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	if offset < 1 {
		offset = 1
	}
	if limit < 1 || limit > 5000 {
		limit = artifactReadLines
	}
	if !isTextual(p, body) {
		writeJSON(w, http.StatusOK, map[string]any{"slug": slug, "title": a.Title, "path": p, "bytes": len(body), "binary": true})
		return
	}
	lines := strings.SplitAfter(string(body), "\n")
	if n := len(lines); n > 0 && lines[n-1] == "" {
		lines = lines[:n-1]
	}
	from, to := min(offset-1, len(lines)), min(offset-1+limit, len(lines))
	res := map[string]any{"slug": slug, "title": a.Title, "url": a.URL, "account": a.Account, "path": p,
		"version": a.ContentVersion, "stale": a.Stale, "total_lines": len(lines), "offset": offset,
		"text": strings.Join(lines[from:to], "")}
	if to < len(lines) {
		res["next_offset"] = to + 1
	}
	writeJSON(w, http.StatusOK, res)
}

func isTextual(p string, body []byte) bool {
	ct := mime.TypeByExtension(strings.ToLower(pathpkg.Ext(p)))
	if ct == "" {
		ct = http.DetectContentType(body)
	}
	return strings.HasPrefix(ct, "text/") || strings.Contains(ct, "json") || strings.Contains(ct, "javascript") ||
		strings.Contains(ct, "svg") || strings.Contains(ct, "xml")
}

// ---- web UI ----------------------------------------------------------------------

// handleArtifacts: GET /api/artifacts: the library and which agents can add
// their account's older artifacts (their relay reports artifact calls).
func (b *Broker) handleArtifacts(w http.ResponseWriter, r *http.Request) {
	type agentRow struct {
		Agent   string `json:"agent"`
		Account string `json:"account,omitempty"`
		Name    string `json:"name,omitempty"`
		Ready   bool   `json:"ready"`
	}
	var agents []agentRow
	b.activity.mu.Lock()
	for name, act := range b.activity.agents {
		if b.llm.IsLocal(name) {
			continue // the local model has no claude.ai account
		}
		agents = append(agents, agentRow{Agent: name, Account: act.Identity["email"], Ready: contains(act.Features, "artifacts")})
	}
	b.activity.mu.Unlock()
	for i := range agents {
		agents[i].Name = b.looks.get(agents[i].Agent).Name
	}
	sort.Slice(agents, func(i, j int) bool { return agentLess(agents[i].Agent, agents[j].Agent) })
	writeJSON(w, http.StatusOK, map[string]any{"artifacts": b.arts.list(), "agents": agents})
}

// agentLess sorts claude-2 before claude-10 and the local agents last.
func agentLess(a, b string) bool {
	la, lb := strings.Contains(a, "local"), strings.Contains(b, "local")
	if la != lb {
		return lb
	}
	na, _ := strconv.Atoi(a[strings.LastIndex(a, "-")+1:])
	nb, _ := strconv.Atoi(b[strings.LastIndex(b, "-")+1:])
	if na != nb {
		return na < nb
	}
	return a < b
}

// handleArtifact: GET /api/artifacts/{slug}: one artifact with its history and
// the link of its sandboxed local copy.
func (b *Broker) handleArtifact(w http.ResponseWriter, r *http.Request) {
	slug := r.PathValue("slug")
	a, ok := b.arts.info(slug)
	if !ok {
		fail(w, http.StatusNotFound, "This artifact is not in marathon's library (any more).")
		return
	}
	res := map[string]any{"artifact": a}
	if a.file("index.html") >= 0 {
		res["view"] = "/artifact-view/" + b.artifactGrant(slug, time.Now().Add(artifactViewTTL)) + "/index.html"
	}
	writeJSON(w, http.StatusOK, res)
}

// handleArtifactForget: DELETE /api/artifacts/{slug} (admins): drop the local
// copy. The artifact on claude.ai stays as it is.
func (b *Broker) handleArtifactForget(w http.ResponseWriter, r *http.Request) {
	if !b.arts.forget(r.PathValue("slug")) {
		fail(w, http.StatusNotFound, "This artifact is not in marathon's library (any more).")
		return
	}
	b.events.publish("artifacts", "")
	w.WriteHeader(http.StatusNoContent)
}

// artifactImportPrompt asks an agent to read its account's artifacts once, so
// its relay hands them to the library. It changes nothing on claude.ai.
const artifactImportPrompt = "Add this account's claude.ai artifacts to marathon's artifact library. " +
	"Call list_artifacts of the claude-artifacts server (your own artifacts only, all pages: use paged and next_cursor), " +
	"then read_artifact for each of your own artifacts; when a page comes in parts (next_offset), read every part at the same version. " +
	"Skip artifacts made from a type (read_artifact does not serve them) and soft-deleted ones. " +
	"Only read: do not publish, edit, share or delete anything. Marathon keeps a copy of what you read. " +
	"Finally say how many artifacts you read and which you skipped."

// handleArtifactImport: POST /api/artifacts/import {agent}: start a session in
// the agent that reads its account's artifacts.
func (b *Broker) handleArtifactImport(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Agent string `json:"agent"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&req); err != nil || !stackAgentRe.MatchString(req.Agent) {
		fail(w, http.StatusBadRequest, "choose an agent")
		return
	}
	if b.llm.IsLocal(req.Agent) {
		fail(w, http.StatusBadRequest, req.Agent+" runs on the local model and has no claude.ai artifacts")
		return
	}
	if !b.relayHas(req.Agent, "artifacts") {
		msg := req.Agent + " does not report artifacts yet: recreate the agent once (its relay is older)"
		if !b.relayReported(req.Agent) {
			msg = "no report from " + req.Agent + "'s relay yet: wait a few seconds and try again"
		}
		fail(w, http.StatusConflict, msg)
		return
	}
	d := &Delivery{ID: newID(), Kind: "start", Agent: req.Agent, Text: artifactImportPrompt, result: make(chan DeliveryResult, 1)}
	b.store.Enqueue(d)
	log.Printf("%s: artifact import requested", req.Agent)
	select {
	case res := <-d.result:
		if !res.OK {
			fail(w, http.StatusBadGateway, res.Error)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "agent": req.Agent, "pane": res.Pane})
	case <-time.After(40 * time.Second):
		fail(w, http.StatusGatewayTimeout, "the relay in "+req.Agent+" did not answer")
	case <-r.Context().Done():
	}
}

// ---- the sandboxed local copy -----------------------------------------------------

func (b *Broker) artifactGrant(slug string, expiry time.Time) string {
	msg := slug + "|" + strconv.FormatInt(expiry.Unix(), 10)
	return base64.RawURLEncoding.EncodeToString([]byte(msg + "|" + b.sign("artifact-view", msg)))
}

func (b *Broker) parseArtifactGrant(token string) (string, error) {
	raw, err := base64.RawURLEncoding.DecodeString(token)
	if err != nil {
		return "", err
	}
	parts := strings.Split(string(raw), "|")
	if len(parts) != 3 || !hmac.Equal([]byte(parts[2]), []byte(b.sign("artifact-view", parts[0]+"|"+parts[1]))) {
		return "", errors.New("bad signature")
	}
	exp, err := strconv.ParseInt(parts[1], 10, 64)
	if err != nil || time.Now().Unix() > exp || !artifactSlugRe.MatchString(parts[0]) {
		return "", errors.New("expired")
	}
	return parts[0], nil
}

// handleArtifactView serves a file of the local copy in an opaque origin, as
// the file viewer does (fileCSP): no cookie, no broker API, no other host.
func (b *Broker) handleArtifactView(w http.ResponseWriter, r *http.Request) {
	h := w.Header()
	h.Set("Cache-Control", "no-store")
	slug, err := b.parseArtifactGrant(r.PathValue("token"))
	if b.cfg.UIToken == "" || err != nil {
		fail(w, http.StatusForbidden, "This link is invalid or has expired. Open the artifact from the web UI again.")
		return
	}
	p := r.PathValue("path")
	if u, err := url.PathUnescape(p); err == nil {
		p = u
	}
	if !validArtifactPath(p) {
		fail(w, http.StatusForbidden, "That path is not part of this artifact.")
		return
	}
	body, ok := b.arts.read(slug, p)
	// The Artifacts page shows the copy in a frame: only the UI itself may frame it.
	h.Set("Content-Security-Policy", fileCSP+"; frame-ancestors 'self'")
	h.Set("X-Frame-Options", "SAMEORIGIN")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Content-Disposition", "inline")
	if !ok {
		fail(w, http.StatusNotFound, "marathon has no copy of "+p+" of this artifact.")
		return
	}
	ct := mime.TypeByExtension(strings.ToLower(pathpkg.Ext(p)))
	if ct == "" {
		ct = http.DetectContentType(body)
	}
	h.Set("Content-Type", ct)
	h.Set("Content-Length", strconv.Itoa(len(body)))
	_, _ = w.Write(bytes.Clone(body))
}
