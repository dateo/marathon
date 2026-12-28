package main

import (
	"context"
	"log"
	"regexp"
	"sync"
	"time"
)

// A session a team leader spawned ends by itself once its team task is done or
// failed and it has sat idle for spawnEndIdle: the leader has the time to ask a
// follow-up, and nothing keeps a finished worker's Claude process and context
// in memory after that. The broker decides (it knows phei's tasks); the relay
// ends the process ("end" delivery) and keeps the transcript, so the session
// can be resumed from the web UI.
//
// A session whose task the user moved to another agent (the tuner's
// rebalancing, phei's move) was told to push its work and hand over; it ends
// once it has been idle for spawnMovedIdle.

const (
	spawnEndIdle   = 15 * time.Minute
	spawnMovedIdle = 2 * time.Minute
	spawnEndEvery  = time.Minute
	spawnEndRetry  = 10 * time.Minute // an end the relay refused or missed is asked again after this
)

// The worktree a spawned session works in: <repo>.worktrees/k_<task id>.
var spawnWorktreeRe = regexp.MustCompile(`\.worktrees/(k_[0-9a-f]{16})(?:/|$)`)

// sessionTask is the team task a session works on: what its relay read from
// $PHEI_TASK, else the task named by its worktree (a session resumed by hand
// has no $PHEI_TASK).
func sessionTask(s SessionActivity) string {
	if s.Task != "" {
		return s.Task
	}
	if m := spawnWorktreeRe.FindStringSubmatch(s.Cwd); m != nil {
		return m[1]
	}
	return ""
}

// spawnEnder remembers which sessions it asked to end, so a pass does not ask
// again while the relay works on it.
type spawnEnder struct {
	mu    sync.Mutex
	asked map[string]time.Time // agent/session → when
}

// finishedSpawns are the sessions to end now: working on a finished task
// and idle for as long as finished says for it, on a relay that can end
// sessions, and not asked for within spawnEndRetry.
func (e *spawnEnder) finishedSpawns(acts []*Activity, finished map[string]time.Duration, now time.Time) []*Delivery {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.asked == nil {
		e.asked = map[string]time.Time{}
	}
	var out []*Delivery
	for _, act := range acts {
		if !contains(act.Features, "end") {
			continue
		}
		for _, s := range act.Sessions {
			task := sessionTask(s)
			idle, ok := finished[task]
			if task == "" || !ok || s.Status != "idle" || s.Shells > 0 || now.Sub(time.Unix(s.Since, 0)) < idle {
				continue
			}
			key := act.Agent + "/" + s.SessionID
			if at, ok := e.asked[key]; ok && now.Sub(at) < spawnEndRetry {
				continue
			}
			e.asked[key] = now
			out = append(out, &Delivery{Kind: "end", Agent: act.Agent, Session: s.SessionID, Pane: s.Pane, Proc: s.Proc, Task: task})
		}
	}
	for key, at := range e.asked {
		if now.Sub(at) > 2*spawnEndRetry {
			delete(e.asked, key)
		}
	}
	return out
}

// finishedTasks asks phei which team tasks are done or failed, or were
// moved to another agent, and how long their sessions may sit idle.
func (b *Broker) finishedTasks(ctx context.Context) (map[string]time.Duration, error) {
	var views []struct {
		Tasks []struct {
			ID      string `json:"id"`
			Status  string `json:"status"`
			MovedTo string `json:"movedTo"`
		} `json:"tasks"`
	}
	if err := b.phei.do(ctx, "GET", "/api/teams", nil, nil, &views); err != nil {
		return nil, err
	}
	out := map[string]time.Duration{}
	for _, v := range views {
		for _, t := range v.Tasks {
			switch {
			case t.Status == "done" || t.Status == "failed":
				out[t.ID] = spawnEndIdle
			case t.Status == "cancelled" && t.MovedTo != "":
				out[t.ID] = spawnMovedIdle
			}
		}
	}
	return out, nil
}

// runSpawnEnder ends finished spawned sessions, once a minute.
func (b *Broker) runSpawnEnder() {
	for range time.Tick(spawnEndEvery) {
		if !b.phei.on() {
			continue
		}
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		finished, err := b.finishedTasks(ctx)
		cancel()
		if err != nil {
			log.Printf("ending finished spawns: phei: %v", err)
			continue
		}
		b.activity.mu.Lock()
		acts := make([]*Activity, 0, len(b.activity.agents))
		for _, a := range b.activity.agents {
			if time.Since(a.Updated) < time.Minute { // a stale report may name ended sessions
				acts = append(acts, a)
			}
		}
		b.activity.mu.Unlock()
		for _, d := range b.spawnEnd.finishedSpawns(acts, finished, time.Now()) {
			log.Printf("%s: ending session %s, its task %s is finished", d.Agent, d.Session, d.Task)
			d.ID = newID()
			b.store.Enqueue(d)
		}
	}
}
