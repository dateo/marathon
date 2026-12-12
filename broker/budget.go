package main

import (
	"context"
	"log"
	"net/url"
	"sync"
	"time"
)

// Token budgets and circuit breakers for team tasks (#108). phei keeps a
// task's budget and its breakers and decides when it stops; the broker is
// the one that knows what a task's sessions did: after every usage report it
// adds up, per assigned task across the agents, the tokens used, the main
// threads' compactions and the most often failed command, and tells phei.
// When phei answers stop, the broker interrupts the task's running sessions,
// as Stop on the Sessions page does.

// budgetTokens is what a usage row counts against a budget: every token,
// cache reads at a tenth, as they are priced.
func budgetTokens(t Tokens) int64 { return t.In + t.Out + t.CW5 + t.CW1 + t.CR/10 }

type budgetWatch struct {
	busy sync.Mutex
	sent map[string]taskSigns // task → what phei last heard
}

// taskSigns is what a task's sessions did, as phei's usage report takes it.
type taskSigns struct {
	Used        int64    `json:"used"`
	Compactions int      `json:"compactions"`
	Failing     *failing `json:"failing,omitempty"`
}

func (a taskSigns) same(b taskSigns) bool {
	return a.Used == b.Used && a.Compactions == b.Compactions && (a.Failing == nil) == (b.Failing == nil) &&
		(a.Failing == nil || *a.Failing == *b.Failing)
}

type taskSession struct{ agent, id string }

// taskUsage adds up what every session that reported a task did: budget
// tokens and compactions summed, the most often failed command of any.
func (b *Broker) taskUsage() (signs map[string]taskSigns, sessions map[string][]taskSession) {
	signs, sessions = map[string]taskSigns{}, map[string][]taskSession{}
	b.usage.mu.Lock()
	defer b.usage.mu.Unlock()
	for agent, rep := range b.usage.agents {
		tasks := map[string]string{}
		for sid, meta := range rep.Sessions {
			if task := meta.task(); task != "" {
				tasks[sid] = task
				sessions[task] = append(sessions[task], taskSession{agent, sid})
				sg := signs[task]
				sg.Compactions += meta.Compactions
				if f := meta.Failing; f != nil && f.Count > 0 && (sg.Failing == nil || f.Count > sg.Failing.Count) {
					sg.Failing = &failing{Command: f.Command, Count: f.Count}
				}
				signs[task] = sg
			}
		}
		for _, row := range rep.Rows {
			if task := tasks[row.Session]; task != "" {
				sg := signs[task]
				sg.Used += budgetTokens(row.Tokens)
				signs[task] = sg
			}
		}
	}
	return signs, sessions
}

// checkBudgets reports what assigned tasks' sessions did to phei, once per
// change, and interrupts the sessions of a task phei stopped. One check at a time:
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
	signs, sessions := b.taskUsage()
	if b.budgets.sent == nil {
		b.budgets.sent = map[string]taskSigns{}
	}
	changed := false
	for id, n := range signs {
		t, ok := tasks[id]
		if last, seen := b.budgets.sent[id]; !ok || t.Status != "assigned" || seen && last.same(n) {
			continue
		}
		var out struct {
			Stop bool `json:"stop"`
		}
		if err := b.phei.do(ctx, "POST", "/api/teams/tasks/"+url.PathEscape(id)+"/usage", n, nil, &out); err != nil {
			log.Printf("budget: task %s: %v", id, err)
			continue
		}
		b.budgets.sent[id], changed = n, true
		if out.Stop {
			for _, s := range sessions[id] {
				b.interruptSession(s.agent, s.id, "phei stopped task "+id)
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
