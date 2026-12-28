package main

import (
	"context"
	"encoding/json"
	"log"
	"net/http"
	"os"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Checks of done team tasks (TEAM_CHECKS=on): a worker says a task is done
// and names the check it ran; the broker has it run again, apart from the
// worker. It finds done tasks without a check in phei, takes the command in
// backticks from the task's done_when, and queues it for the host worker
// (stackctl), which runs it in a throwaway container of the agent image on a
// copy of the repository at the task's commit and posts the exit code and
// the end of the output back. The broker records the result in phei
// (POST /api/teams/tasks/{id}/check), which tells the delegator of a failed
// check. The broker has no Docker access, so without a host worker that runs
// checks they wait.
//
//	phei done task → queue → worker GET /host/check-next → container
//	                         worker POST /host/check?id= → phei
//
// The container gets the network (dependencies download), no secrets, no
// other mounts, the user's uid, and limits of time, CPU and memory.

const (
	checkEvery = time.Minute
	// checkRecent: only tasks done this recently are checked, so switching
	// checks on does not run a backlog.
	checkRecent = 24 * time.Hour
	// checkTimeout is how long a check may run in its container.
	checkTimeout = 10 * time.Minute
	checkTail    = 2000
)

// checkCommandRe is the first command in backticks of a done_when.
var checkCommandRe = regexp.MustCompile("`([^`\n]+)`")

// checkCommand is the command a done_when names in backticks, or "".
func checkCommand(doneWhen string) string {
	if m := checkCommandRe.FindStringSubmatch(doneWhen); m != nil {
		return strings.TrimSpace(m[1])
	}
	return ""
}

// checkRequest is one check for the host worker.
type checkRequest struct {
	ID      string `json:"id"`
	Task    string `json:"task"`
	Agent   string `json:"agent"`  // the agent whose container holds the repository
	Root    string `json:"root"`   // the repository, as that container sees it
	Commit  string `json:"commit"` // what to check out
	Command string `json:"command"`
	Timeout int    `json:"timeout"` // seconds
}

// checkResult is what the worker posts back.
type checkResult struct {
	State string `json:"state"` // pass, fail or error
	Exit  int    `json:"exit"`
	Tail  string `json:"tail"`
	Error string `json:"error"` // why it could not run (state error)
}

type checkStore struct {
	mu      sync.Mutex
	on      bool
	pending []*checkRequest
	byID    map[string]*checkRequest
	seen    map[string]bool // tasks queued or recorded since the broker started
	wake    chan struct{}
}

func newCheckStore() *checkStore {
	return &checkStore{on: os.Getenv("TEAM_CHECKS") == "on", byID: map[string]*checkRequest{}, seen: map[string]bool{}}
}

func (c *checkStore) signal() {
	if c.wake != nil {
		close(c.wake)
	}
	c.wake = make(chan struct{})
}

func (c *checkStore) waitChan() chan struct{} {
	if c.wake == nil {
		c.wake = make(chan struct{})
	}
	return c.wake
}

// pheiDoneTask is what a check needs of a phei task.
type pheiDoneTask struct {
	ID           string    `json:"id"`
	Status       string    `json:"status"`
	Instructions string    `json:"instructions"`
	SpawnAgent   string    `json:"spawnAgent"`
	Root         string    `json:"root"`
	Updated      time.Time `json:"updated"`
	FinishedAt   time.Time `json:"finishedAt"`
	Spec         *struct {
		DoneWhen string `json:"doneWhen"`
	} `json:"spec"`
	Report *struct {
		Commit string `json:"commit"`
	} `json:"report"`
	Check *struct {
		State string `json:"state"`
	} `json:"check"`
}

func (t pheiDoneTask) doneWhen() string {
	if t.Spec != nil && t.Spec.DoneWhen != "" {
		return t.Spec.DoneWhen
	}
	if m := doneWhenRe.FindStringSubmatch(t.Instructions); m != nil {
		return m[1]
	}
	return ""
}

// scanChecks finds done tasks to check: it queues those with a command and a
// commit, and returns the results to record at once for the others.
func (c *checkStore) scanChecks(tasks []pheiDoneTask, now time.Time) map[string]map[string]any {
	direct := map[string]map[string]any{}
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, t := range tasks {
		done := t.FinishedAt
		if done.IsZero() {
			done = t.Updated
		}
		if t.Status != "done" || t.Check != nil || c.seen[t.ID] || now.Sub(done) > checkRecent {
			continue
		}
		c.seen[t.ID] = true
		cmd := checkCommand(t.doneWhen())
		commit := ""
		if t.Report != nil {
			commit = strings.TrimSpace(t.Report.Commit)
		}
		switch {
		case cmd == "":
			direct[t.ID] = map[string]any{"state": "not_runnable", "tail": "done_when names no command in backticks: " + clip(t.doneWhen(), 300)}
		case commit == "" || t.Root == "" || t.SpawnAgent == "":
			direct[t.ID] = map[string]any{"state": "error", "command": cmd,
				"tail": "the task names no commit, repository or agent to check it on (only spawned tasks with a report.commit are checked)"}
		default:
			r := &checkRequest{ID: newID(), Task: t.ID, Agent: t.SpawnAgent, Root: t.Root, Commit: commit, Command: cmd,
				Timeout: int(checkTimeout / time.Second)}
			c.pending = append(c.pending, r)
			c.byID[r.ID] = r
		}
	}
	if len(c.pending) > 0 {
		c.signal()
	}
	return direct
}

// runChecks looks for done tasks to check every checkEvery.
func (b *Broker) runChecks() {
	if !b.checks.on {
		return
	}
	for range time.Tick(checkEvery) {
		if !b.phei.on() {
			continue
		}
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		if err := b.scanPheiChecks(ctx); err != nil {
			log.Printf("team checks: phei: %v", err)
		}
		cancel()
	}
}

func (b *Broker) scanPheiChecks(ctx context.Context) error {
	var views []struct {
		Tasks []pheiDoneTask `json:"tasks"`
	}
	if err := b.phei.do(ctx, http.MethodGet, "/api/teams", nil, nil, &views); err != nil {
		return err
	}
	var tasks []pheiDoneTask
	for _, v := range views {
		tasks = append(tasks, v.Tasks...)
	}
	for id, res := range b.checks.scanChecks(tasks, time.Now()) {
		b.recordCheck(ctx, id, res)
	}
	return nil
}

// recordCheck sends a check's result to phei.
func (b *Broker) recordCheck(ctx context.Context, task string, res map[string]any) {
	res["ran"] = time.Now()
	if err := b.phei.do(ctx, http.MethodPost, "/api/teams/tasks/"+task+"/check", res, nil, nil); err != nil {
		log.Printf("team checks: recording %s: %v", task, err)
	}
}

// handleHostCheckNext hands the host worker the next check (?wait= seconds, up to 30).
func (b *Broker) handleHostCheckNext(w http.ResponseWriter, r *http.Request) {
	wait, _ := strconv.Atoi(r.URL.Query().Get("wait"))
	deadline := time.After(time.Duration(min(max(wait, 0), 30)) * time.Second)
	for {
		b.checks.mu.Lock()
		if len(b.checks.pending) > 0 {
			req := b.checks.pending[0]
			b.checks.pending = b.checks.pending[1:]
			b.checks.mu.Unlock()
			writeJSON(w, http.StatusOK, req)
			return
		}
		ch := b.checks.waitChan()
		b.checks.mu.Unlock()
		select {
		case <-ch:
		case <-deadline:
			w.WriteHeader(http.StatusNoContent)
			return
		case <-r.Context().Done():
			return
		}
	}
}

// handleHostCheck takes a check's result from the host worker (?id=) and
// records it in phei.
func (b *Broker) handleHostCheck(w http.ResponseWriter, r *http.Request) {
	var res checkResult
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&res); err != nil {
		fail(w, http.StatusBadRequest, "bad check result")
		return
	}
	switch res.State {
	case "pass", "fail", "error":
	default:
		fail(w, http.StatusBadRequest, "state must be pass, fail or error")
		return
	}
	b.checks.mu.Lock()
	req := b.checks.byID[r.URL.Query().Get("id")]
	delete(b.checks.byID, r.URL.Query().Get("id"))
	b.checks.mu.Unlock()
	if req == nil {
		fail(w, http.StatusNotFound, "unknown check")
		return
	}
	tail := res.Tail
	if res.State == "error" && res.Error != "" {
		tail = strings.TrimSpace(res.Error + "\n" + tail)
	}
	if len(tail) > checkTail {
		tail = tail[len(tail)-checkTail:]
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), 20*time.Second)
	defer cancel()
	b.recordCheck(ctx, req.Task, map[string]any{"state": res.State, "command": req.Command, "commit": req.Commit, "exit": res.Exit, "tail": tail})
	w.WriteHeader(http.StatusNoContent)
}
