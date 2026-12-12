package main

import (
	"fmt"
	"strings"
	"time"
)

// Interrupted sessions. A background command (Bash run_in_background) dies with
// its Claude process: a container restart, a closed tmux window. When the session
// is resumed, Claude Code records a task notification "stopped … before the
// previous session ended" but starts no turn, so the session sits there looking
// idle while its task is unfinished. The relay finds these notifications in the
// transcript (SessionActivity.Interrupted) and the broker turns them into an
// inbox item "interrupted" with one action: continue the task.

type StoppedTask struct {
	Task        string `json:"task"`
	ToolUseID   string `json:"toolUseId,omitempty"`
	Summary     string `json:"summary,omitempty"`
	Description string `json:"description,omitempty"` // the Bash call's description
	Output      string `json:"output,omitempty"`      // its output file (partial results)
}

func stoppedKey(sessionID string, tasks []StoppedTask) string {
	ids := make([]string, len(tasks))
	for i, t := range tasks {
		ids[i] = t.Task
	}
	return sessionID + "|" + strings.Join(ids, ",")
}

// SyncInterrupted makes the interrupted items of agent match its latest report:
// one item per session with stopped tasks, none for the others. Sets the person
// dismissed or already continued are not shown again.
func (s *Store) SyncInterrupted(agent string, sessions []SessionActivity) {
	want, reported := map[string]SessionActivity{}, map[string]bool{}
	for _, a := range sessions {
		reported[a.SessionID] = true
		if a.SessionID != "" && len(a.Interrupted) > 0 && !s.isDismissed(stoppedKey(a.SessionID, a.Interrupted)) {
			want[a.SessionID] = a
		}
	}
	s.mu.Lock()
	changed := false
	for id, e := range s.items {
		if e.Agent != agent || e.Kind != "interrupted" {
			continue
		}
		a, ok := want[e.SessionID]
		if ok && stoppedKey(a.SessionID, a.Interrupted) == stoppedKey(e.SessionID, e.Stopped) {
			delete(want, e.SessionID) // already shown
			continue
		}
		if e.Status != "pending" && reported[e.SessionID] {
			continue // "Continue" is being typed in, or failed and shows why
		}
		delete(s.items, id)
		changed = true
	}
	if changed {
		s.bump()
	}
	s.mu.Unlock()
	for _, a := range want {
		it := Item{ID: newID(), Kind: "interrupted", Agent: agent, SessionID: a.SessionID, Cwd: a.Cwd,
			Pane: a.Pane, Proc: a.Proc, Created: time.Now(), Status: "pending", Message: a.Text, Stopped: a.Interrupted}
		it.Summary = "Interrupted: " + stoppedLabel(a.Interrupted[0])
		if n := len(a.Interrupted); n > 1 {
			it.Summary += fmt.Sprintf(" (+%d more)", n-1)
		}
		s.Add(&entry{Item: it})
		if s.takeAutoContinue(a.SessionID) && it.Pane != "" {
			s.Dismiss(stoppedKey(it.SessionID, it.Stopped))
			s.Update(it.ID, func(x *Item) { x.Status, x.Error = "sending", "" })
			s.Enqueue(&Delivery{ID: newID(), Kind: "reply", ItemID: it.ID, Agent: agent, Pane: it.Pane, Proc: it.Proc,
				Text: ContinueText(it.Stopped, "")})
		}
	}
}

// autoContinueFor is how long after a Resume an interrupted task of the
// session is continued by itself: the relay reports it within seconds of
// the session's start.
const autoContinueFor = 10 * time.Minute

// AutoContinue has the next interrupted report of a session resumed after a
// restart continue its task without the person's click: they asked for the
// session to go on by resuming it.
func (s *Store) AutoContinue(sessionID string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.autoContinue[sessionID] = time.Now().Add(autoContinueFor)
}

func (s *Store) takeAutoContinue(sessionID string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	until, ok := s.autoContinue[sessionID]
	delete(s.autoContinue, sessionID)
	for id, t := range s.autoContinue { // drop the ones that never reported
		if time.Now().After(t) {
			delete(s.autoContinue, id)
		}
	}
	return ok && time.Now().Before(until)
}

// SettleInterrupted ends a session's interrupted item because the session moved
// on (a prompt, a tool call, a finished turn): its stopped set is dealt with.
// Only agent's items.
func (s *Store) SettleInterrupted(agent, sessionID string) {
	s.mu.Lock()
	var keys []string
	for id, e := range s.items {
		if e.SessionID == sessionID && e.Agent == agent && e.Kind == "interrupted" {
			keys = append(keys, stoppedKey(e.SessionID, e.Stopped))
			delete(s.items, id)
		}
	}
	if len(keys) > 0 {
		s.bump()
	}
	s.mu.Unlock()
	for _, k := range keys {
		s.Dismiss(k)
	}
}

// Dismiss remembers that the person dealt with this set of stopped tasks.
func (s *Store) Dismiss(key string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.dismissLocked(key)
}

func (s *Store) dismissLocked(key string) {
	if s.dismissed == nil {
		s.dismissed = map[string]time.Time{}
	}
	for k, t := range s.dismissed {
		if time.Since(t) > 48*time.Hour {
			delete(s.dismissed, k)
		}
	}
	s.dismissed[key] = time.Now()
}

func (s *Store) isDismissed(key string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, ok := s.dismissed[key]
	return ok
}

func stoppedLabel(t StoppedTask) string {
	if t.Description != "" {
		return t.Description
	}
	return "background command " + t.Task
}

// ContinueText is what "Continue the task" types into the session.
func ContinueText(tasks []StoppedTask, extra string) string {
	var b strings.Builder
	if len(tasks) == 1 {
		b.WriteString("The previous Claude Code session ended while a background command was still running, so it was stopped and its result never came back:\n")
	} else {
		b.WriteString("The previous Claude Code session ended while background commands were still running, so they were stopped and their results never came back:\n")
	}
	for _, t := range tasks {
		fmt.Fprintf(&b, "- %s", stoppedLabel(t))
		if t.Output != "" {
			fmt.Fprintf(&b, " (output so far: %s)", t.Output)
		}
		b.WriteString("\n")
	}
	b.WriteString("Check the output for partial results, re-run what is still needed (in the background again if it takes long), and continue with the last task.")
	if extra = strings.TrimSpace(extra); extra != "" {
		b.WriteString("\n\n" + extra)
	}
	return b.String()
}
