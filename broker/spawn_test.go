package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// TestHookSpawn: phei, as the stack's spawner client, has the broker start a
// team leader's spawned session on the agent's relay, in a new worktree.
func TestHookSpawn(t *testing.T) {
	h := newHarness(t)
	const shop, task = "t_0123456789abcdef", "k_0123456789abcdef"
	fake := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, []map[string]any{
			{"team": map[string]any{"id": shop, "name": "shop", "agents": []string{"claude-1", "claude-2"}}},
		})
	}))
	t.Cleanup(fake.Close)
	h.b.phei = newPheiSource(fake.URL, "phei-admin")
	relay := func(features ...string) {
		h.post(context.Background(), h.hook.URL, "/relay/activity", "hook", map[string]any{"agent": "claude-2", "sessions": []any{}, "features": features}, map[string]string{"X-Agent": "claude-2"})
	}
	h.b.store.mu.Lock()
	h.b.store.relaySeen["claude-2"] = time.Now()
	h.b.store.mu.Unlock()
	body := func(over map[string]any) map[string]any {
		b := map[string]any{"agent": "claude-2", "team": shop, "task": task, "prompt": "Fix the tests", "root": "/home/dev/src/shop", "title": "Flaky login test"}
		for k, v := range over {
			b[k] = v
		}
		return b
	}
	spawn := func(token string, b map[string]any) (*http.Response, map[string]any) {
		return h.post(context.Background(), h.hook.URL, "/hook/spawn", token, b, nil)
	}

	if resp, out := spawn("spawn", body(nil)); resp.StatusCode != http.StatusServiceUnavailable || !strings.Contains(fmt.Sprint(out["error"]), "PHEI_SPAWN_TOKEN") {
		t.Fatalf("without a spawn token configured: %d %v", resp.StatusCode, out)
	}
	h.b.cfg.SpawnToken = "spawn"
	// Review Focus 1: the agents' hook token does not open it.
	if resp, _ := spawn("hook", body(nil)); resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("hook token: %d", resp.StatusCode)
	}
	for _, bad := range []map[string]any{{"agent": "x y"}, {"team": "shop"}, {"task": "k_1"}, {"root": "src/shop"}, {"root": "/home/../etc"}, {"root": "/home/dev/src/#(touch x)"}} {
		if resp, _ := spawn("spawn", body(bad)); resp.StatusCode != http.StatusBadRequest {
			t.Fatalf("%v: %d", bad, resp.StatusCode)
		}
	}
	if resp, _ := spawn("spawn", body(map[string]any{"agent": "claude-3"})); resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("agent not in the team: %d", resp.StatusCode)
	}
	// Review Focus 4: a relay without "spawn".
	relay("interrupt", "team")
	if resp, out := spawn("spawn", body(nil)); resp.StatusCode != http.StatusConflict || !strings.Contains(fmt.Sprint(out["error"]), "recreate") {
		t.Fatalf("old relay: %d %v", resp.StatusCode, out)
	}
	relay("interrupt", "team", "spawn")

	next := func() Delivery {
		req, _ := http.NewRequest(http.MethodGet, h.hook.URL+"/relay/next?agent=claude-2", nil)
		req.Header.Set("Authorization", "Bearer hook")
		resp, err := http.DefaultClient.Do(req)
		if err != nil || resp.StatusCode != 200 {
			t.Fatalf("relay next: %v %v", err, resp)
		}
		defer resp.Body.Close()
		var d Delivery
		_ = json.NewDecoder(resp.Body).Decode(&d)
		return d
	}
	type result struct {
		code int
		out  map[string]any
	}
	for _, c := range []struct {
		ok   bool
		err  string
		want int
	}{{true, "", http.StatusOK}, {false, "git worktree add failed: already exists", http.StatusBadGateway}} {
		done := make(chan result)
		go func() { resp, out := spawn("spawn", body(nil)); done <- result{resp.StatusCode, out} }()
		d := next()
		if d.Kind != "start" || d.Team != shop || d.Task != task || d.Text != "Fix the tests" || d.Title != "Flaky login test" || d.Worktree == nil ||
			d.Worktree.Root != "/home/dev/src/shop" || d.Worktree.Branch != "spawn/shop/"+task || d.Options != nil {
			t.Fatalf("delivery %+v %+v", d, d.Worktree)
		}
		h.post(context.Background(), h.hook.URL, "/relay/done", "hook", map[string]any{"id": d.ID, "ok": c.ok, "error": c.err, "pane": "%7"}, nil)
		got := <-done
		if got.code != c.want || (c.ok && got.out["pane"] != "%7") || (!c.ok && !strings.Contains(fmt.Sprint(got.out["error"]), "already exists")) {
			t.Fatalf("spawn answer: %+v", got)
		}
	}

	// A team with pstack and goals: the spawned session starts as a goal.
	h.b.flows = newTeamFlows("")
	_ = h.b.flows.set(shop, teamFlow{Pstack: true, Goal: true})
	done := make(chan int)
	go func() { resp, _ := spawn("spawn", body(nil)); done <- resp.StatusCode }()
	d := next()
	if want := flowPrompt(teamFlow{Pstack: true, Goal: true}, "Fix the tests", true); d.Text != want || !strings.Contains(d.Text, "team_task") {
		t.Fatalf("spawned with %q, want %q", d.Text, want)
	}
	h.post(context.Background(), h.hook.URL, "/relay/done", "hook", map[string]any{"id": d.ID, "ok": true, "pane": "%8"}, nil)
	<-done

	// #111: the first prompt names the repository's brief, before the Done-when line.
	h.b.flows = newTeamFlows("")
	h.b.briefs = newBriefStore("")
	_ = h.b.briefs.put("/home/dev/src/shop", repoBrief{Commit: strings.Repeat("ab", 20), Agent: "claude-1", Written: time.Now(), Text: "# shop"})
	go func() {
		resp, _ := spawn("spawn", body(map[string]any{"prompt": "Fix the tests\nDone when: go test passes"}))
		done <- resp.StatusCode
	}()
	d = next()
	if !strings.HasPrefix(d.Text, "Fix the tests\n\nBefore you explore this repository, read its brief with read_repo_brief") ||
		!strings.Contains(d.Text, "at commit abababab") || !strings.HasSuffix(d.Text, "\nDone when: go test passes") {
		t.Fatalf("spawned with %q", d.Text)
	}
	h.post(context.Background(), h.hook.URL, "/relay/done", "hook", map[string]any{"id": d.ID, "ok": true, "pane": "%9"}, nil)
	<-done

	// #109: a tier starts the session with its model and effort; an unknown tier is refused.
	if resp, _ := spawn("spawn", body(map[string]any{"tier": "huge"})); resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("unknown tier: %d", resp.StatusCode)
	}
	h.b.spawnTiers = map[string]StartOptions{"small": {Model: "haiku"}, "large": {Model: "opus", Effort: "max"}}
	answer := make(chan map[string]any)
	go func() { _, out := spawn("spawn", body(map[string]any{"tier": "large"})); answer <- out }()
	d = next()
	if d.Options == nil || d.Options.Model != "opus" || d.Options.Effort != "max" {
		t.Fatalf("large tier options: %+v", d.Options)
	}
	h.post(context.Background(), h.hook.URL, "/relay/done", "hook", map[string]any{"id": d.ID, "ok": true, "pane": "%9"}, nil)
	if out := <-answer; out["model"] != "opus" || out["effort"] != "max" {
		t.Fatalf("spawn answer: %v", out)
	}
}

func TestSpawnTiers(t *testing.T) {
	env := map[string]string{"SPAWN_TIER_SMALL": "haiku", "SPAWN_TIER_LARGE": "opus[1m]:xhigh"}
	tiers, errs := spawnTiersFromEnv(func(k string) string { return env[k] })
	if len(errs) != 0 || tiers["small"].Model != "haiku" || tiers["small"].Effort != "" ||
		tiers["default"].Model != "" || tiers["large"].Model != "opus[1m]" || tiers["large"].Effort != "xhigh" {
		t.Fatalf("tiers %+v %v", tiers, errs)
	}
	// Defaults, and a bad setting keeps its default and is reported.
	env = map[string]string{"SPAWN_TIER_LARGE": "Opus;rm:high"}
	tiers, errs = spawnTiersFromEnv(func(k string) string { return env[k] })
	if len(errs) != 1 || tiers["small"].Model != "sonnet" || tiers["small"].Effort != "low" || tiers["large"].Model != "opus" || tiers["large"].Effort != "high" {
		t.Fatalf("defaults %+v %v", tiers, errs)
	}
	for _, bad := range []string{"opus:fast", "a b", "-x"} {
		if _, err := parseTier(bad); err == nil {
			t.Errorf("parseTier(%q) should fail", bad)
		}
	}
	if o, err := parseTier(":medium"); err != nil || o.Model != "" || o.Effort != "medium" {
		t.Errorf("effort only: %+v %v", o, err)
	}
}

// Review Focus 5: Resume of a spawned session passes its task again.
func TestRestartedSpawnedSessionKeepsItsTask(t *testing.T) {
	h := newHarness(t)
	const sid = "ed05b45e-cc31-43cc-969b-72055bac7d71"
	h.post(context.Background(), h.hook.URL, "/relay/activity", "hook", map[string]any{"agent": "claude-2", "sessions": []any{},
		"features":  []string{"restarted", "spawn"},
		"restarted": []map[string]any{{"sessionId": sid, "cwd": "/w/shop", "window": "claude", "team": "t_0123456789abcdef", "task": "k_0123456789abcdef", "title": "Fix"}}}, nil)
	h.b.store.mu.Lock()
	h.b.store.relaySeen["claude-2"] = time.Now()
	h.b.store.mu.Unlock()
	done := make(chan struct{})
	go func() {
		h.post(context.Background(), h.ui.URL, "/api/restarted/resume", "ui", map[string]any{"agent": "claude-2", "session": sid}, nil)
		close(done)
	}()
	req, _ := http.NewRequest(http.MethodGet, h.hook.URL+"/relay/next?agent=claude-2", nil)
	req.Header.Set("Authorization", "Bearer hook")
	resp, _ := http.DefaultClient.Do(req)
	var d Delivery
	_ = json.NewDecoder(resp.Body).Decode(&d)
	resp.Body.Close()
	if d.Task != "k_0123456789abcdef" || d.Worktree != nil {
		t.Fatalf("resume delivery: %+v", d)
	}
	h.post(context.Background(), h.hook.URL, "/relay/done", "hook", map[string]any{"id": d.ID, "ok": true, "pane": "%3"}, nil)
	<-done
}

// Branch names git accepts for every phei team name.
func TestSpawnBranch(t *testing.T) {
	for name, want := range map[string]string{"shop": "spawn/shop/k_1", ".hidden": "spawn/_hidden/k_1", "a..b": "spawn/a_b/k_1",
		"x.lock": "spawn/x_lock/k_1", "a.": "spawn/a_/k_1"} {
		if got := spawnBranch(name, "k_1"); got != want {
			t.Errorf("%q → %q, want %q", name, got, want)
		}
	}
}
