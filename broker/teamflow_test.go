package main

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestFlowPrompt(t *testing.T) {
	task := "Fix the flaky login test."
	cases := []struct {
		name    string
		flow    teamFlow
		prompt  string
		spawned bool
		want    string
	}{
		{"off", teamFlow{}, task, false, task},
		{"pstack", teamFlow{Pstack: true}, task, false, "/pstack:poteto-mode " + task},
		{"goal, default condition", teamFlow{Goal: true}, task, false,
			"/goal Task: " + task + "\n\nDone when " + doneStarted + "; or stop after 60 turns."},
		{"goal for a spawned session reports with team_task", teamFlow{Goal: true}, task, true,
			"/goal Task: " + task + "\n\nDone when " + doneSpawned + "; or stop after 60 turns."},
		{"both, the last Done when line is the condition", teamFlow{Pstack: true, Goal: true},
			task + "\nDone when: not this\nMore context.\n  done when: the test passes 20 runs in a row  ", false,
			"/goal Load the pstack:poteto-mode skill first and work in it. Task: " + task + "\nDone when: not this\nMore context.\n\n" +
				"Done when the test passes 20 runs in a row; or stop after 60 turns."},
		{"a command stays as typed", teamFlow{Pstack: true, Goal: true}, "/compact", false, "/compact"},
		{"empty", teamFlow{Pstack: true, Goal: true}, "  ", false, ""},
	}
	for _, c := range cases {
		if got := flowPrompt(c.flow, c.prompt, c.spawned); got != c.want {
			t.Errorf("%s:\n got %q\nwant %q", c.name, got, c.want)
		}
	}
	// A task too long for /goal's condition still gets pstack.
	long := strings.Repeat("x", goalMax)
	if got := flowPrompt(teamFlow{Pstack: true, Goal: true}, long, false); got != "/pstack:poteto-mode "+long {
		t.Errorf("long task: %.40q…", got)
	}
	if got := flowPrompt(teamFlow{Goal: true}, long, false); got != long {
		t.Errorf("long task without pstack: %.40q…", got)
	}
}

func TestTeamFlowsPersist(t *testing.T) {
	dir := t.TempDir()
	f := newTeamFlows(dir)
	if err := f.set("t_0123456789abcdef", teamFlow{Pstack: true, Goal: true}); err != nil {
		t.Fatal(err)
	}
	if got := newTeamFlows(dir).get("t_0123456789abcdef"); got != (teamFlow{Pstack: true, Goal: true}) {
		t.Fatalf("after reload: %+v", got)
	}
	_ = f.set("t_0123456789abcdef", teamFlow{})
	if got := newTeamFlows(dir).all(); len(got) != 0 {
		t.Fatalf("both off should remove it: %+v", got)
	}
	var none *teamFlows
	if none.get("t_0123456789abcdef") != (teamFlow{}) {
		t.Fatal("no store: no flow")
	}
}

func TestTeamFlowsAPI(t *testing.T) {
	b := &Broker{cfg: Config{UIToken: "ui"}, store: NewStore(), flows: newTeamFlows("")}
	srv := httptest.NewServer(b.uiMux())
	defer srv.Close()
	do := func(method, path, body string) *http.Response {
		req, _ := http.NewRequest(method, srv.URL+path, strings.NewReader(body))
		for k, v := range uiAuth {
			req.Header.Set(k, v)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		return resp
	}
	if c := do("PUT", "/api/teamflows/t_0123456789abcdef", `{"pstack":true,"goal":true}`).StatusCode; c != 200 {
		t.Fatalf("put: %d", c)
	}
	if b.flows.get("t_0123456789abcdef") != (teamFlow{Pstack: true, Goal: true}) {
		t.Fatal("not stored")
	}
	if c := do("PUT", "/api/teamflows/nope", `{"pstack":true}`).StatusCode; c != 400 {
		t.Fatalf("bad team id: %d", c)
	}
	if c := do("GET", "/api/teamflows", "").StatusCode; c != 200 {
		t.Fatalf("get: %d", c)
	}
}
