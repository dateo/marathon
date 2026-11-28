package main

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"log"
	"strings"
	"time"
)

// Startup questions. Claude Code asks some questions on its own screen before
// a session starts: whether to trust the folder, whether to use a project's
// .mcp.json servers. No hook fires for them, so a new session just sat there.
// The relay reads the screen of sessions that have no transcript yet and
// reports a selection list it finds (SessionActivity.Dialog); the broker shows
// it as an inbox item "dialog" and answers by having the relay move to the
// chosen option. The trust question is answered "Yes, I trust this folder"
// after 30 seconds if nobody answers: the agents run in containers, which is
// the stack's isolation, and a session waiting unseen helps nobody.

type StartDialog struct {
	Text     string   `json:"text"`
	Options  []string `json:"options"`
	Selected int      `json:"selected"`
	Kind     string   `json:"kind"` // trust | other
}

const trustDefaultAfter = 30 * time.Second

func dialogKey(agent, proc, text string, options []string) string {
	h := sha256.Sum256([]byte(agent + "\x00" + proc + "\x00" + text + "\x00" + strings.Join(options, "\x00")))
	return "dialog|" + hex.EncodeToString(h[:8])
}

func trustChoice(options []string) string {
	for _, o := range options {
		l := strings.ToLower(o)
		if strings.HasPrefix(l, "yes") && strings.Contains(l, "trust") {
			return o
		}
	}
	return ""
}

// dialogSummary is the item's one line: the folder for the trust question.
func dialogSummary(d *StartDialog) string {
	if d.Kind == "trust" {
		for _, l := range strings.Split(d.Text, "\n") {
			if l = strings.TrimSpace(l); strings.HasPrefix(l, "/") {
				return "Trust this folder? " + l
			}
		}
		return "Trust this folder?"
	}
	for _, l := range strings.Split(d.Text, "\n") {
		if l = strings.TrimSpace(l); l != "" {
			return clip(l, 160)
		}
	}
	return "A question before the session starts"
}

// SyncDialogs makes the dialog items of agent match its latest report.
func (s *Store) SyncDialogs(agent string, sessions []SessionActivity) {
	want, reported := map[string]SessionActivity{}, map[string]bool{}
	for _, a := range sessions {
		reported[a.Proc] = true
		if a.Dialog == nil || a.Pane == "" || a.Proc == "" || len(a.Dialog.Options) < 2 {
			continue
		}
		k := dialogKey(agent, a.Proc, a.Dialog.Text, a.Dialog.Options)
		if !s.isDismissed(k) {
			want[k] = a
		}
	}
	s.mu.Lock()
	changed := false
	for id, e := range s.items {
		if e.Agent != agent || e.Kind != "dialog" {
			continue
		}
		k := dialogKey(agent, e.Proc, e.Message, e.Choices)
		if _, ok := want[k]; ok {
			delete(want, k) // already shown
			continue
		}
		if e.Status != "pending" && reported[e.Proc] {
			continue // being answered, or failed and shows why
		}
		delete(s.items, id)
		changed = true
	}
	if changed {
		s.bump()
	}
	s.mu.Unlock()
	for _, a := range want {
		d := a.Dialog
		it := Item{ID: newID(), Kind: "dialog", Agent: agent, SessionID: a.SessionID, Cwd: a.Cwd, Pane: a.Pane, Proc: a.Proc,
			Created: time.Now(), Status: "pending", Message: d.Text, Choices: d.Options, DialogKind: d.Kind, Summary: dialogSummary(d)}
		if d.Kind == "trust" {
			if c := trustChoice(d.Options); c != "" {
				it.DefaultChoice = c
				deadline := time.Now().Add(trustDefaultAfter)
				it.Deadline = &deadline
			}
		}
		s.Add(&entry{Item: it})
		log.Printf("%s: startup question on %s: %s", agent, a.Pane, it.Summary)
	}
}

// chooseDialog has the relay pick choice on the session's screen.
func (b *Broker) chooseDialog(it Item, choice, via string) error {
	found := false
	for _, c := range it.Choices {
		found = found || c == choice
	}
	if !found {
		return fmt.Errorf("%q is not one of the options", choice)
	}
	if !b.store.RelayConnected(it.Agent) {
		return fmt.Errorf("no stack-inbox-relay is running in %s; answer in the terminal", it.Agent)
	}
	b.store.Dismiss(dialogKey(it.Agent, it.Proc, it.Message, it.Choices))
	b.store.Update(it.ID, func(x *Item) { x.Status, x.Error = "sending", "" })
	b.store.Enqueue(&Delivery{ID: newID(), Kind: "select", ItemID: it.ID, Agent: it.Agent, Pane: it.Pane, Proc: it.Proc, Text: choice})
	log.Printf("%s: startup question answered %q (%s)", it.Agent, choice, via)
	return nil
}

// dialogDefaults answers trust questions nobody answered in time.
func (b *Broker) dialogDefaults() {
	for range time.Tick(time.Second) {
		var due []Item
		b.store.mu.Lock()
		for _, e := range b.store.items {
			if e.Kind == "dialog" && e.Status == "pending" && e.DefaultChoice != "" && e.Deadline != nil && time.Now().After(*e.Deadline) {
				due = append(due, e.Item)
			}
		}
		b.store.mu.Unlock()
		for _, it := range due {
			if err := b.chooseDialog(it, it.DefaultChoice, "no answer within 30 s"); err != nil {
				b.store.Update(it.ID, func(x *Item) { x.Status, x.Error = "failed", err.Error() })
			}
		}
	}
}
