package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"log"
	"sync"
	"time"
)

// Finished turns survive restarts. The inbox lives in memory, so a broker
// redeploy drops every "finished, N open points" item, and an agent restart
// drops them too (the resumed Claude is a new process). The session then looks
// merely idle although its last message still asks for answers. So when an
// agent reports an idle session that has no inbox item, the broker reads the
// end of its transcript through the relay and, if the last turn ended with a
// "Still open:" list, puts the item back. Answered or dismissed messages are
// remembered (idleKey) and not restored again.

type restoreState struct {
	mu      sync.Mutex
	checked map[string]time.Time // sessionID|transcript mtime already looked at
}

func idleKey(sessionID, msg string) string {
	h := sha256.Sum256([]byte(msg))
	return "idle|" + sessionID + "|" + hex.EncodeToString(h[:8])
}

// claim returns false if this state of the session was already checked.
func (r *restoreState) claim(key string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.checked == nil {
		r.checked = map[string]time.Time{}
	}
	if _, ok := r.checked[key]; ok {
		return false
	}
	for k, t := range r.checked {
		if time.Since(t) > 24*time.Hour {
			delete(r.checked, k)
		}
	}
	r.checked[key] = time.Now()
	return true
}

func (r *restoreState) release(key string) {
	r.mu.Lock()
	delete(r.checked, key)
	r.mu.Unlock()
}

// HasSession reports whether any inbox item belongs to the session.
func (s *Store) HasSession(sessionID string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, e := range s.items {
		if e.SessionID == sessionID {
			return true
		}
	}
	return false
}

func (b *Broker) restoreIdle(act *Activity) {
	for _, s := range act.Sessions {
		if s.SessionID == "" || s.Status != "idle" || s.New || s.Pane == "" || len(s.Interrupted) > 0 ||
			b.store.HasSession(s.SessionID) || !b.store.RelayConnected(act.Agent) {
			continue
		}
		key := s.SessionID + "|" + time.Unix(s.Since, 0).UTC().Format(time.RFC3339)
		if !b.restore.claim(key) {
			continue
		}
		go b.restoreOne(act.Agent, s, key)
	}
}

func (b *Broker) restoreOne(agent string, s SessionActivity, key string) {
	d := &Delivery{ID: newID(), Kind: "transcript", Agent: agent, Session: s.SessionID, result: make(chan DeliveryResult, 1)}
	b.store.Enqueue(d)
	var res DeliveryResult
	select {
	case res = <-d.result:
	case <-time.After(30 * time.Second):
		b.restore.release(key) // try again with the next report
		return
	}
	if !res.OK {
		b.restore.release(key)
		return
	}
	var conv struct {
		Entries []struct {
			Kind string `json:"kind"`
			Text string `json:"text"`
		} `json:"entries"`
	}
	if json.Unmarshal(res.Data, &conv) != nil {
		return
	}
	// The last turn's final text: the last assistant text after the last prompt.
	last := ""
	for _, e := range conv.Entries {
		switch e.Kind {
		case "user":
			last = ""
		case "text":
			last = e.Text
		}
	}
	if last == "" || len(OpenItems(last)) == 0 || b.store.isDismissed(idleKey(s.SessionID, last)) || b.store.HasSession(s.SessionID) {
		return
	}
	base := Item{ID: newID(), Agent: agent, SessionID: s.SessionID, Cwd: s.Cwd, Pane: s.Pane, Proc: s.Proc,
		Created: time.Unix(s.Since, 0), Status: "pending"}
	it := idleItem(base, last, s.Shells, nil)
	// Not news: the turn ended before the restart (and was pushed then).
	b.store.Add(&entry{Item: it, quiet: true})
	log.Printf("%s: finished turn of %s restored to the inbox (open points: %d)", agent, s.SessionID, len(it.OpenItems))
}
