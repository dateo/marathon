package main

import (
	"context"
	"sync"
	"time"
)

// Cost per team task (the usage page's Team tasks): the relay reports which
// phei task each session worked on with its usage (sessionMeta.Task), and the
// broker adds what phei knows about the task: its title, team, status and how
// often it was offered. The page sums the sessions of a task in its range, so
// it can show what a done task costs and what failed tasks cost.

// taskInfo is a phei team task as the usage page needs it.
type taskInfo struct {
	Title    string    `json:"title"`
	Team     string    `json:"team"`
	Status   string    `json:"status"`
	Attempts int       `json:"attempts,omitempty"`
	Updated  time.Time `json:"updated,omitzero"`
	// Tier is the model tier a spawned task ran on ("" the agent's default),
	// EscalatedFrom the failed task it tried again (spawntier.go).
	Tier          string `json:"tier,omitempty"`
	EscalatedFrom string `json:"escalatedFrom,omitempty"`
	// Budget is its token budget (0: none), BudgetUsed what phei last heard
	// it used, BudgetState "", warned or stopped (budget.go).
	Budget      int64  `json:"budget,omitempty"`
	BudgetUsed  int64  `json:"budgetUsed,omitempty"`
	BudgetState string `json:"budgetState,omitempty"`
	// Breaker says why a circuit breaker stopped it ("" it did not).
	Breaker string `json:"breaker,omitempty"`
	// Compare groups the tasks of one A/B comparison (phei team_spawn
	// compare_tiers, #112); Created is when the task was made, for its duration.
	Compare     string    `json:"compare,omitempty"`
	Created     time.Time `json:"created,omitzero"`
	Compactions int       `json:"compactions,omitempty"`
}

// taskInfoTTL: the usage page refreshes every minute; phei is asked at most this often.
const taskInfoTTL = 30 * time.Second

type taskInfoCache struct {
	mu    sync.Mutex
	at    time.Time
	tasks map[string]taskInfo
}

// teamTasks returns phei's team tasks by id, cached for taskInfoTTL.
func (b *Broker) teamTasks(ctx context.Context) (map[string]taskInfo, error) {
	c := &b.taskInfo
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.tasks != nil && time.Since(c.at) < taskInfoTTL {
		return c.tasks, nil
	}
	var views []struct {
		Team struct {
			ID   string `json:"id"`
			Name string `json:"name"`
		} `json:"team"`
		Tasks []struct {
			ID       string    `json:"id"`
			Title    string    `json:"title"`
			Status   string    `json:"status"`
			Attempts int       `json:"attempts"`
			Updated  time.Time `json:"updated,omitzero"`
			Tier     string    `json:"tier"`
			Escal    string    `json:"escalatedFrom"`
			Budget   int64     `json:"budget"`
			Used     int64     `json:"budgetUsed"`
			State    string    `json:"budgetState"`
			Breaker  string    `json:"breaker"`
			Compare  string    `json:"compare"`
			Created  time.Time `json:"created,omitzero"`
			Compact  int       `json:"compactions"`
		} `json:"tasks"`
	}
	if err := b.phei.do(ctx, "GET", "/api/teams", nil, nil, &views); err != nil {
		return nil, err
	}
	tasks := map[string]taskInfo{}
	for _, v := range views {
		team := v.Team.Name
		if team == "" {
			team = v.Team.ID
		}
		for _, t := range v.Tasks {
			tasks[t.ID] = taskInfo{Title: t.Title, Team: team, Status: t.Status, Attempts: t.Attempts, Updated: t.Updated,
				Tier: t.Tier, EscalatedFrom: t.Escal, Budget: t.Budget, BudgetUsed: t.Used, BudgetState: t.State, Breaker: t.Breaker,
				Compare: t.Compare, Created: t.Created, Compactions: t.Compact}
		}
	}
	c.tasks, c.at = tasks, time.Now()
	return tasks, nil
}

// usageTasks is the "tasks" of /api/usage: what phei knows about each task in
// ids. A task phei no longer has keeps its id with status "unknown"; without
// phei the error says why.
func (b *Broker) usageTasks(ids map[string]bool) (map[string]taskInfo, string) {
	out := map[string]taskInfo{}
	if len(ids) == 0 {
		return out, ""
	}
	var known map[string]taskInfo
	errText := ""
	if b.phei.on() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		var err error
		known, err = b.teamTasks(ctx)
		cancel()
		if err != nil {
			errText = "phei: " + err.Error()
		}
	} else {
		errText = "phei is not configured"
	}
	for id := range ids {
		if t, ok := known[id]; ok {
			out[id] = t
		} else {
			out[id] = taskInfo{Status: "unknown"}
		}
	}
	return out, errText
}
