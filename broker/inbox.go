package main

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
)

// Item is one thing a Claude session is waiting for. Its ID doubles as the
// A2UI surfaceId of the surface that renders it.
type Item struct {
	ID   string `json:"id"`
	Kind string `json:"kind"` // permission | question | idle | ask | interrupted | dialog
	// Source "phei": a question phei holds (phei.go); answers go to phei.
	Source    string `json:"source,omitempty"`
	Agent     string `json:"agent"`
	SessionID string `json:"sessionId"`
	// SessionTitle is filled in by /api/inbox from the relays and the host's
	// session list: the session's name, or its first prompt.
	SessionTitle string    `json:"sessionTitle,omitempty"`
	Cwd          string    `json:"cwd"`
	Pane         string    `json:"pane,omitempty"` // tmux pane (%N) the session runs in
	Proc         string    `json:"proc,omitempty"` // "pid:starttime" of the Claude process
	Created      time.Time `json:"created"`

	// permission / question
	Tool    string         `json:"tool,omitempty"`
	Input   map[string]any `json:"input,omitempty"`
	Summary string         `json:"summary"`
	Detail  string         `json:"detail,omitempty"`
	// DetailFormat: "code" (a command, a diff, file contents: shown verbatim) or
	// "text" (Markdown: a plan, a prompt, a tool's arguments).
	DetailFormat string `json:"detailFormat,omitempty"`
	// Hook that asked (question items): "PermissionRequest" or PreToolUse (empty);
	// the answer goes back in that hook's format.
	Hook        string            `json:"hook,omitempty"`
	Suggestions []json.RawMessage `json:"suggestions,omitempty"`
	Questions   []Question        `json:"questions,omitempty"`
	Deadline    *time.Time        `json:"deadline,omitempty"` // question falls back to the terminal then

	// idle
	Message    string      `json:"message,omitempty"`    // last assistant message
	OpenItems  []string    `json:"openItems,omitempty"`  // parsed from a "Still open:" list
	OpenPoints []OpenPoint `json:"openPoints,omitempty"` // the same, classified (yes/no, choice, text, note)
	// Background shells (run_in_background) still running when the turn ended:
	// Claude continues by itself when they finish, so the session is not done.
	Background int `json:"background,omitempty"`
	// Failure: the turn ended with an API error (StopFailure), such as a
	// connection lost mid-response; Claude waits for a prompt to try again.
	Failure string `json:"failure,omitempty"`
	// Suggestion: the next prompt Claude Code suggests in its input box, as the
	// relay last saw it (suggestion.go).
	Suggestion string `json:"suggestion,omitempty"`
	// PheiQuestion: the phei question that asks about these open points on
	// the person's phei channels (turnask.go).
	PheiQuestion string `json:"pheiQuestion,omitempty"`

	// interrupted: background commands stopped when the previous process ended;
	// Message holds the last assistant text.
	Stopped []StoppedTask `json:"stopped,omitempty"`

	// dialog: a question on Claude Code's screen before the session starts;
	// Message holds its text. DefaultChoice is picked at Deadline if set.
	Choices       []string `json:"choices,omitempty"`
	DefaultChoice string   `json:"defaultChoice,omitempty"`
	DialogKind    string   `json:"dialogKind,omitempty"` // trust | other

	// ask (MCP ask_user): Message holds the prompt.
	AskKind string `json:"askKind,omitempty"` // confirm | choice | text | form
	// HeldBy (phei): the team leader who answers first; the person may anyway.
	HeldBy  string      `json:"heldBy,omitempty"`
	Options []AskOption `json:"options,omitempty"`
	Fields  []AskField  `json:"fields,omitempty"`
	// AgentSurface (phei): the agent's own A2UI v0.9 surface (agentsurface.go).
	AgentSurface json.RawMessage `json:"agentSurface,omitempty"`
	Urgency      string          `json:"urgency,omitempty"`
	Default      json.RawMessage `json:"default,omitempty"` // the answer assumed on timeout

	Status string `json:"status"` // pending | sending | failed
	Error  string `json:"error,omitempty"`

	A2UI []map[string]any `json:"a2ui"`
}

type Question struct {
	Question    string   `json:"question"`
	Header      string   `json:"header,omitempty"`
	MultiSelect bool     `json:"multiSelect,omitempty"`
	Options     []Option `json:"options"`
}

type Option struct {
	Label       string `json:"label"`
	Description string `json:"description,omitempty"`
	Preview     string `json:"preview,omitempty"` // a mockup for a monospace box (single-select only)
}

// entry carries the reply channel of a blocking hook request.
type entry struct {
	Item
	reply chan any
	quiet bool // not news to the person (restored after a restart): no push
}

// Delivery is work for the agent-side relay: paste a reply into a tmux pane
// (kind "reply") or start a new Claude session in a tmux window (kind "start").
type Delivery struct {
	ID     string `json:"id"`
	Kind   string `json:"kind"`
	ItemID string `json:"itemId,omitempty"`
	Agent  string `json:"agent"`
	Cwd    string `json:"cwd,omitempty"`
	Pane   string `json:"pane"`
	Proc   string `json:"proc"` // the relay pastes only if this process still owns the pane
	Text   string `json:"text"`
	// start: the phei team (id) the session is started for ($PHEI_TEAM), and
	// for a session a team leader spawned, its task ($PHEI_TASK) and the new
	// git worktree it works in
	Team     string    `json:"team,omitempty"`
	Task     string    `json:"task,omitempty"`
	Worktree *Worktree `json:"worktree,omitempty"`
	// start of a spawned session: its name, the task's title
	Title string `json:"title,omitempty"`
	// start: claude's command line options from New session
	Options *StartOptions `json:"options,omitempty"`
	// transcript: which session and from which byte on; start: the session to resume
	Session string `json:"session,omitempty"`
	Cursor  int64  `json:"cursor,omitempty"`
	// upload: the file's content, base64 (Text is its name)
	Data   string `json:"data,omitempty"`
	queued time.Time
	handed time.Time
	result chan DeliveryResult // "start": the caller waits for the relay's answer
}

// StartOptions are the Claude Code options New session may set (claude --model,
// --permission-mode, --effort); empty ones keep the agent's own settings.
type StartOptions struct {
	Model          string `json:"model,omitempty"`
	PermissionMode string `json:"permissionMode,omitempty"`
	Effort         string `json:"effort,omitempty"`
	// AddDirs: more folders the session may work in (claude --add-dir).
	AddDirs []string `json:"addDirs,omitempty"`
}

// Worktree is a new git worktree of Root on Branch, made by the relay.
type Worktree struct {
	Root   string `json:"root"`
	Branch string `json:"branch"`
}

type DeliveryResult struct {
	OK    bool            `json:"ok"`
	Error string          `json:"error"`
	Pane  string          `json:"pane"`
	Data  json.RawMessage `json:"data,omitempty"` // transcript: the entries
}

// finish reports a delivery's outcome to whoever waits for it.
func (d *Delivery) finish(r DeliveryResult) {
	if d.result != nil {
		select {
		case d.result <- r:
		default:
		}
	}
}

type Store struct {
	mu        sync.Mutex
	items     map[string]*entry
	version   int64
	changed   chan struct{} // closed and replaced on every change
	queue     map[string][]*Delivery
	inflight  map[string]*Delivery
	wake      map[string]chan struct{}
	relaySeen map[string]time.Time // last poll of each agent's stack-inbox-relay
	// autoContinue: sessions resumed after a restart (Resume), until when an
	// interrupted task of theirs is continued without asking (interrupted.go)
	autoContinue map[string]time.Time
	dismissed    map[string]time.Time // interrupted sets the person dealt with (stoppedKey)
	// onAdd is told about every new item (push.go); set before serving.
	onAdd func(Item)
	// isLocal names the local-model agents, which never run in tmux (llm.go).
	isLocal func(agent string) bool
}

func NewStore() *Store {
	return &Store{items: map[string]*entry{}, changed: make(chan struct{}),
		queue: map[string][]*Delivery{}, inflight: map[string]*Delivery{}, wake: map[string]chan struct{}{},
		relaySeen: map[string]time.Time{}, autoContinue: map[string]time.Time{}}
}

func newID() string {
	b := make([]byte, 8)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// bump must be called with mu held.
func (s *Store) bump() {
	s.version++
	close(s.changed)
	s.changed = make(chan struct{})
}

func (s *Store) Add(e *entry) {
	e.A2UI = Surface(&e.Item)
	s.mu.Lock()
	_, existed := s.items[e.ID]
	s.items[e.ID] = e
	s.bump()
	it := e.Item
	s.mu.Unlock()
	if !existed && !e.quiet && s.onAdd != nil {
		s.onAdd(it)
	}
	if !existed && needsPane(it) && it.Pane == "" && (s.isLocal == nil || !s.isLocal(it.Agent)) {
		// Its flyout can only dismiss it: Claude ran outside tmux, so the hook
		// had no TMUX_PANE. Logged to find out which sessions do that.
		log.Printf("%s: %s item without a tmux pane (session %s in %s)", it.Agent, it.Kind, it.SessionID, it.Cwd)
	}
}

// needsPane: the items answered by typing into the session's pane (a reply,
// continuing an interrupted task); without one the flyout only dismisses them.
func needsPane(it Item) bool { return it.Kind == "idle" || it.Kind == "interrupted" }

func (s *Store) Remove(id string) {
	s.mu.Lock()
	if _, ok := s.items[id]; ok {
		delete(s.items, id)
		s.bump()
	}
	s.mu.Unlock()
}

func (s *Store) Get(id string) *entry {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.items[id]
}

// Item returns a copy of item id, taken under the lock; false when it is gone.
// Get hands out the live entry, whose fields other goroutines change.
func (s *Store) Item(id string) (Item, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if e := s.items[id]; e != nil {
		return e.Item, true
	}
	return Item{}, false
}

// claimReply marks item id as being answered ("sending") if it waits for an
// answer (pending, or failed and tried again); false when an answer is on its
// way already, so a turn answered twice gets one reply.
func (s *Store) claimReply(id string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	e := s.items[id]
	if e == nil || (e.Status != "pending" && e.Status != "failed") {
		return false
	}
	e.Status, e.Error = "sending", ""
	s.bump()
	return true
}

func (s *Store) Update(id string, f func(*Item)) {
	s.mu.Lock()
	if e := s.items[id]; e != nil {
		f(&e.Item)
		s.bump()
	}
	s.mu.Unlock()
}

// RemoveSession drops agent's items of a session; kinds limits which (nil = all).
func (s *Store) RemoveSession(agent, sessionID string, kinds ...string) {
	if sessionID == "" { // names no session
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	changed := false
	for id, e := range s.items {
		if e.SessionID != sessionID || e.Agent != agent {
			continue
		}
		if len(kinds) > 0 && !contains(kinds, e.Kind) {
			continue
		}
		if e.Kind == "idle" { // answered or superseded: not to be restored (restore.go)
			s.dismissLocked(idleKey(e.SessionID, e.Message))
		}
		delete(s.items, id)
		changed = true
	}
	if changed {
		s.bump()
	}
}

func contains(list []string, v string) bool {
	for _, x := range list {
		if x == v {
			return true
		}
	}
	return false
}

// Release settles blocking requests that are no longer pending in the session
// (answered in the terminal, tool already ran, turn over): their hook gets an
// empty reply ("no decision", which Claude ignores at that point) and exits.
// Only agent's own requests: another agent naming the session releases nothing.
func (s *Store) Release(agent, sessionID string, match func(*Item) bool) int {
	if sessionID == "" { // no session: docker-gate's questions have none, and must stay
		return 0
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	n := 0
	for id, e := range s.items {
		if e.SessionID != sessionID || e.Agent != agent || e.reply == nil || (match != nil && !match(&e.Item)) {
			continue
		}
		select {
		case e.reply <- map[string]any{}:
		default:
		}
		delete(s.items, id)
		n++
	}
	if n > 0 {
		s.bump()
	}
	return n
}

// PruneIdle drops idle items of agent whose Claude process is no longer alive
// (killed without a SessionEnd hook, e.g. by closing its tmux window).
func (s *Store) PruneIdle(agent string, alive map[string]bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	changed := false
	for id, e := range s.items {
		if e.Agent == agent && (e.Kind == "idle" || e.Kind == "interrupted" || e.Kind == "dialog") && e.Proc != "" && !alive[e.Proc] {
			delete(s.items, id)
			changed = true
		}
	}
	if changed {
		s.bump()
	}
}

// Snapshot returns blocking requests first (oldest first), then idle sessions.
func (s *Store) Snapshot() ([]Item, int64, <-chan struct{}) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]Item, 0, len(s.items))
	for _, e := range s.items {
		out = append(out, e.Item)
	}
	rank := func(it Item) int {
		if it.Kind == "idle" && len(it.OpenItems) == 0 {
			return 1 // nothing asked: after everything that waits for an answer
		}
		return 0
	}
	sort.Slice(out, func(i, j int) bool {
		if rank(out[i]) != rank(out[j]) {
			return rank(out[i]) < rank(out[j])
		}
		return out[i].Created.Before(out[j].Created)
	})
	return out, s.version, s.changed
}

// ---- relay queue -------------------------------------------------------------

func (s *Store) wakeCh(agent string) chan struct{} {
	ch, ok := s.wake[agent]
	if !ok {
		ch = make(chan struct{}, 1)
		s.wake[agent] = ch
	}
	return ch
}

// Agents lists the agents whose relay polled within the last minute.
func (s *Store) Agents() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []string
	for a, t := range s.relaySeen {
		if time.Since(t) < time.Minute {
			out = append(out, a)
		}
	}
	sort.Strings(out)
	return out
}

// RelayConnected reports whether agent's relay polled within the last minute
// (it long-polls every 25 s while it runs).
func (s *Store) RelayConnected(agent string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return time.Since(s.relaySeen[agent]) < time.Minute
}

func (s *Store) Enqueue(d *Delivery) {
	d.queued = time.Now()
	s.mu.Lock()
	s.queue[d.Agent] = append(s.queue[d.Agent], d)
	ch := s.wakeCh(d.Agent)
	s.mu.Unlock()
	select {
	case ch <- struct{}{}:
	default:
	}
}

// Next hands out the next delivery for agent, waiting up to wait.
func (s *Store) Next(agent string, wait time.Duration, done <-chan struct{}) *Delivery {
	deadline := time.NewTimer(wait)
	defer deadline.Stop()
	for {
		s.mu.Lock()
		s.relaySeen[agent] = time.Now()
		if q := s.queue[agent]; len(q) > 0 {
			d := q[0]
			s.queue[agent] = q[1:]
			d.handed = time.Now()
			s.inflight[d.ID] = d
			s.mu.Unlock()
			return d
		}
		ch := s.wakeCh(agent)
		s.mu.Unlock()
		select {
		case <-ch:
		case <-deadline.C:
			return nil
		case <-done:
			return nil
		}
	}
}

// Done settles delivery id with the relay's answer. Only agent's own relay
// settles its deliveries: another agent's id changes nothing.
func (s *Store) Done(agent, id string, res DeliveryResult) {
	s.mu.Lock()
	d := s.inflight[id]
	if d == nil || d.Agent != agent {
		s.mu.Unlock()
		return
	}
	delete(s.inflight, id)
	s.mu.Unlock()
	d.finish(res)
	ok, errMsg := res.OK, res.Error
	if d.Kind == "start" {
		return
	}
	if ok {
		s.Remove(d.ItemID)
		return
	}
	s.Update(d.ItemID, func(it *Item) { it.Status, it.Error = "failed", errMsg })
}

// Janitor fails deliveries a relay took but never confirmed.
func (s *Store) Janitor() {
	for range time.Tick(5 * time.Second) {
		s.mu.Lock()
		var stale, unclaimed []*Delivery
		for id, d := range s.inflight {
			if time.Since(d.handed) > 30*time.Second {
				stale = append(stale, d)
				delete(s.inflight, id)
			}
		}
		for agent, q := range s.queue {
			keep := q[:0]
			for _, d := range q {
				if time.Since(d.queued) > 20*time.Second {
					unclaimed = append(unclaimed, d)
				} else {
					keep = append(keep, d)
				}
			}
			s.queue[agent] = keep
		}
		s.mu.Unlock()
		for _, d := range append(append([]*Delivery{}, stale...), unclaimed...) {
			d.finish(DeliveryResult{Error: "the relay in " + d.Agent + " did not answer"})
		}
		for _, d := range stale {
			s.Update(d.ItemID, func(it *Item) {
				it.Status, it.Error = "failed", "the agent took the reply but did not confirm pasting it"
			})
		}
		for _, d := range unclaimed {
			s.Update(d.ItemID, func(it *Item) {
				it.Status, it.Error = "failed", "no stack-inbox-relay picked it up in "+d.Agent
			})
		}
	}
}

// ---- "Still open:" parsing -------------------------------------------------------

var openHeading = regexp.MustCompile(`(?i)^\s*(?:#+\s*)?[*_]*\s*(still open|open points|open questions|open items|noch offen|offene punkte|offene fragen|offen)\s*[*_]*\s*:?\s*[*_]*\s*:?\s*(.*)$`)
var listItem = regexp.MustCompile(`^\s*(?:[-*•]|\d+[.)])\s+(.+)$`)

// noneItem is a "Still open:" entry that says there is nothing ("- None.").
var noneItem = regexp.MustCompile(`(?i)^[*_]*\s*(none|nothing|n/a|keine[rs]?|nichts)\s*[.!]?\s*[*_]*$`)

// OpenItems extracts the list that follows a "Still open:" heading (the last
// one, if Claude wrote several). An inline item on the heading line counts too.
func OpenItems(msg string) []string {
	lines := strings.Split(strings.ReplaceAll(msg, "\r\n", "\n"), "\n")
	var found []string
	for i := 0; i < len(lines); i++ {
		m := openHeading.FindStringSubmatch(lines[i])
		if m == nil {
			continue
		}
		var items []string
		none := false // the list says there is nothing open: an earlier list no longer counts
		if rest := strings.TrimSpace(m[2]); noneItem.MatchString(rest) {
			none = true
		} else if rest != "" {
			items = append(items, cleanItem(rest))
		}
		for j := i + 1; j < len(lines); j++ {
			t := strings.TrimSpace(lines[j])
			if t == "" {
				if len(items) > 0 {
					break
				}
				continue
			}
			lm := listItem.FindStringSubmatch(lines[j])
			if lm == nil {
				break
			}
			if noneItem.MatchString(strings.TrimSpace(lm[1])) {
				none = true
				continue
			}
			items = append(items, cleanItem(lm[1]))
		}
		if len(items) > 0 {
			found = items
		} else if none {
			found = nil
		}
	}
	return found
}

// cleanItem removes emphasis that wraps the whole item ("**db**" -> "db") but
// keeps inline emphasis ("**Review** the API").
// StripOpenBlock removes the "Still open:" heading and its list (the last one,
// the one OpenItems returns) from a message.
func StripOpenBlock(msg string) string {
	lines := strings.Split(strings.ReplaceAll(msg, "\r\n", "\n"), "\n")
	start, end := -1, -1
	for i := 0; i < len(lines); i++ {
		if openHeading.MatchString(lines[i]) {
			j := i + 1
			for j < len(lines) && (strings.TrimSpace(lines[j]) == "" && j == i+1 || listItem.MatchString(lines[j])) {
				j++
			}
			if j > i+1 || strings.TrimSpace(openHeading.FindStringSubmatch(lines[i])[2]) != "" {
				start, end = i, j
			}
		}
	}
	if start < 0 {
		return strings.TrimSpace(msg)
	}
	out := append(append([]string{}, lines[:start]...), lines[end:]...)
	return strings.TrimSpace(strings.Join(out, "\n"))
}

func cleanItem(s string) string {
	s = strings.TrimSpace(s)
	for _, w := range []string{"**", "__", "*", "_"} {
		if len(s) > 2*len(w) && strings.HasPrefix(s, w) && strings.HasSuffix(s, w) &&
			!strings.Contains(s[len(w):len(s)-len(w)], w) {
			s = strings.TrimSpace(s[len(w) : len(s)-len(w)])
		}
	}
	return s
}

// ComposeReply turns the answers to open items plus a free prompt into the
// text that is pasted into the session.
func ComposeReply(open []string, answers []string, prompt string) string {
	var lines []string
	for i, item := range open {
		if i < len(answers) && strings.TrimSpace(answers[i]) != "" {
			lines = append(lines, fmt.Sprintf("%d. %s\n   %s", i+1, item, strings.TrimSpace(answers[i])))
		}
	}
	var b strings.Builder
	if p := strings.TrimSpace(prompt); p != "" {
		b.WriteString(p)
	}
	if len(lines) > 0 {
		if b.Len() > 0 {
			b.WriteString("\n\n")
		}
		b.WriteString("Answers to the open points:\n")
		b.WriteString(strings.Join(lines, "\n"))
	}
	return b.String()
}
