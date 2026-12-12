package main

import (
	"context"
	"log"
	"net/url"
	"sync"
	"time"
)

// Token budgets for team tasks (#108). phei keeps a task's budget and decides
// what happens at 80 % and 100 %; the broker is the one that knows what a
// task used: after every usage report it adds up each budgeted, assigned
// task's sessions across the agents and tells phei. When phei answers stop,
// the broker interrupts the task's running sessions, as Stop on the Sessions
// page does.

// budgetTokens is what a usage row counts against a budget: every token,
// cache reads at a tenth, as they are priced.
func budgetTokens(t Tokens) int64 { return t.In + t.Out + t.CW5 + t.CW1 + t.CR/10 }

type budgetWatch struct {
	busy sync.Mutex
	sent map[string]int64 // task → the used tokens phei last heard
}

type taskSession struct{ agent, id string }

// taskUsage adds up the budget tokens of every session that reported a task.
func (b *Broker) taskUsage() (used map[string]int64, sessions map[string][]taskSession) {
	used, sessions = map[string]int64{}, map[string][]taskSession{}
	b.usage.mu.Lock()
	defer b.usage.mu.Unlock()
	for agent, rep := range b.usage.agents {
		tasks := map[string]string{}
		for sid, meta := range rep.Sessions {
			if task := meta.task(); task != "" {
				tasks[sid] = task
				sessions[task] = append(sessions[task], taskSession{agent, sid})
			}
		}
		for _, row := range rep.Rows {
			if task := tasks[row.Session]; task != "" {
				used[task] += budgetTokens(row.Tokens)
			}
		}
	}
	return used, sessions
}

// checkBudgets reports the usage of budgeted tasks to phei, once per change,
// and interrupts the sessions of a task phei stopped. One check at a time:
// a report that comes in meanwhile is in the next one's numbers.
func (b *Broker) checkBudgets() {
	if !b.phei.on() || !b.budgets.busy.TryLock() {
		return
	}
	defer b.budgets.busy.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	tasks, err := b.teamTasks(ctx)
	if err != nil {
		return
	}
	used, sessions := b.taskUsage()
	if b.budgets.sent == nil {
		b.budgets.sent = map[string]int64{}
	}
	changed := false
	for id, n := range used {
		t, ok := tasks[id]
		if !ok || t.Budget <= 0 || t.Status != "assigned" || b.budgets.sent[id] == n {
			continue
		}
		var out struct {
			Stop bool `json:"stop"`
		}
		if err := b.phei.do(ctx, "POST", "/api/teams/tasks/"+url.PathEscape(id)+"/usage", map[string]int64{"used": n}, nil, &out); err != nil {
			log.Printf("budget: task %s: %v", id, err)
			continue
		}
		b.budgets.sent[id], changed = n, true
		if out.Stop {
			for _, s := range sessions[id] {
				b.interruptSession(s.agent, s.id, "task "+id+" used its budget")
			}
		}
	}
	if changed { // the usage page and the board show the new state at once
		b.taskInfo.mu.Lock()
		b.taskInfo.tasks = nil
		b.taskInfo.mu.Unlock()
	}
}

// interruptSession stops a running session's turn, as Esc in its terminal does.
func (b *Broker) interruptSession(agent, sid, why string) {
	s, live := b.liveSession(agent, sid)
	if !live || s.Pane == "" || !b.relayHas(agent, "interrupt") || !b.store.RelayConnected(agent) {
		return
	}
	d := &Delivery{ID: newID(), Kind: "interrupt", Agent: agent, Pane: s.Pane, Proc: s.Proc, result: make(chan DeliveryResult, 1)}
	b.store.Enqueue(d)
	log.Printf("%s: session %s interrupted: %s", agent, sid, why)
}
