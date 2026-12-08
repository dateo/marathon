package main

import (
	"encoding/json"
	"strings"
	"testing"
)

func turnItem(msg string) Item {
	return idleItem(Item{ID: "i1", Kind: "idle", Agent: "claude-4", SessionID: "s9", Pane: "%2", Status: "pending"}, msg, 0, nil)
}

// TestTurnQuestionKinds: one yes/no point is a confirm, one point with
// options a choice, anything else a form with a field per point.
func TestTurnQuestionKinds(t *testing.T) {
	q, ok := turnQuestion(turnItem("Ready.\n\nStill open:\n- Turn on auto-merge for !1125? [yes | no]"))
	if !ok || q.Kind != "confirm" || q.Source != "turn" || q.TimeoutSeconds != 86400 {
		t.Fatalf("yes/no: %v %+v", ok, q)
	}
	if !strings.HasPrefix(q.Prompt, "**claude-4** finished: ") || !strings.Contains(q.Prompt, "\n\n1. Turn on auto-merge for !1125?") {
		t.Fatalf("prompt %q", q.Prompt)
	}
	q, _ = turnQuestion(turnItem("Still open:\n- Which database? [Postgres | SQLite]"))
	if q.Kind != "choice" || len(q.Options) != 2 || q.Options[0]["id"] != "Postgres" || q.Options[1]["label"] != "SQLite" {
		t.Fatalf("choice: %+v", q)
	}
	q, _ = turnQuestion(turnItem("Still open:\n- Deploy now? [yes | no]\n- Which tag should it get?"))
	props, _ := q.Schema["properties"].(map[string]any)
	if q.Kind != "form" || props["p0"].(map[string]any)["type"] != "boolean" || props["p1"].(map[string]any)["type"] != "string" {
		t.Fatalf("form: %+v", q)
	}
	it := turnItem("Done.")
	it.OpenItems = []string{"Which checks?"}
	it.OpenPoints = []OpenPoint{{Text: "Which checks?", Kind: "multi", Options: []string{"lint", "test"}}}
	q, _ = turnQuestion(it)
	props, _ = q.Schema["properties"].(map[string]any)
	if p0 := props["p0"].(map[string]any); q.Kind != "form" || p0["type"] != "array" {
		t.Fatalf("multi: %+v", q)
	}
	if _, ok := turnQuestion(turnItem("All done.")); ok {
		t.Fatal("a turn without open points asks nothing")
	}
}

// TestTurnReply: phei's answer becomes the reply the inbox would send.
func TestTurnReply(t *testing.T) {
	one := turnItem("Still open:\n- Turn on auto-merge for !1125? [yes | no]")
	got, err := turnReply(one, json.RawMessage(`true`), "after lunch")
	if want := ComposeReply(one.OpenItems, []string{"Yes"}, "after lunch"); err != nil || got != want {
		t.Fatalf("confirm: %q %v, want %q", got, err, want)
	}
	two := turnItem("Still open:\n- Deploy now? [yes | no]\n- Which tag should it get?")
	for value, answers := range map[string][]string{
		`{"p0":false,"p1":"v2"}`: {"No", "v2"},
		`{"p1":"v2"}`:            {"", "v2"},
	} {
		got, err := turnReply(two, json.RawMessage(value), "")
		if want := ComposeReply(two.OpenItems, answers, ""); err != nil || got != want {
			t.Fatalf("form %s: %q %v, want %q", value, got, err, want)
		}
	}
	choice := turnItem("Still open:\n- Which database? [Postgres | SQLite]")
	for _, value := range []string{`"SQLite"`, `["SQLite"]`} {
		if got, _ := turnReply(choice, json.RawMessage(value), ""); got != ComposeReply(choice.OpenItems, []string{"SQLite"}, "") {
			t.Fatalf("choice %s: %q", value, got)
		}
	}
	multi := turnItem("Done.")
	multi.OpenItems = []string{"Which checks?", "Anything else?"}
	multi.OpenPoints = []OpenPoint{{Text: "Which checks?", Kind: "multi", Options: []string{"lint", "test"}}, {Text: "Anything else?", Kind: "text"}}
	if got, _ := turnReply(multi, json.RawMessage(`{"p0":["lint","test"]}`), ""); got != ComposeReply(multi.OpenItems, []string{"lint, test", ""}, "") {
		t.Fatalf("multi: %q", got)
	}
	if _, err := turnReply(two, json.RawMessage(`"nonsense"`), ""); err == nil {
		t.Fatal("a form answer that is no object is an error")
	}
}
