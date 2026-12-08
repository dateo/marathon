package main

import (
	"encoding/json"
	"slices"
	"testing"
)

// phei's form for an AskUserQuestion with a single and a multiSelect question,
// as phei 0.x sends it: one boolean per option of the multiSelect question.
const pheiMixed = `{"id":"q_1","sessionId":"cc-s1","agent":"claude-2","kind":"form","status":"pending",
 "prompt":"Pick one?\nPick several?",
 "schema":{"type":"object","required":["q1"],"properties":{
  "q1":{"type":"string","title":"Pick one?","enum":["Alpha","Beta"]},
  "q2_1":{"type":"boolean","title":"Pick several? Web app"},
  "q2_2":{"type":"boolean","title":"Pick several? Web API"}}}}`

func TestPheiMultiSelectIsOnePicker(t *testing.T) {
	var q pheiQuestion
	if err := json.Unmarshal([]byte(pheiMixed), &q); err != nil {
		t.Fatal(err)
	}
	it := q.item()
	var pickers []map[string]any
	for _, c := range Surface(&it)[0]["createSurface"].(map[string]any)["components"].([]map[string]any) {
		if c["component"] == "ChoicePicker" {
			pickers = append(pickers, c)
		}
	}
	if len(pickers) != 2 {
		t.Fatalf("want the single choice and one multiple-choice picker, got %v", pickers)
	}
	multi := pickers[1]
	opts := multi["options"].([]map[string]any)
	if multi["variant"] != "multipleSelection" || multi["label"] != "Pick several? (pick any)" ||
		len(opts) != 2 || opts[0]["label"] != "Web app" || opts[1]["label"] != "Web API" {
		t.Fatalf("multiple-choice picker: %v", multi)
	}

	// The answer goes back to phei as its fields: every option true or false.
	ask := &question{Kind: it.AskKind, Fields: it.Fields}
	raw, err := ask.coerce(map[string]any{"q1": []any{"Beta"}, "q2": []any{"q2_2"}})
	if err == nil {
		err = ask.validate(raw)
	}
	if err != nil {
		t.Fatal(err)
	}
	var got map[string]any
	_ = json.Unmarshal(raw, &got)
	if got["q1"] != "Beta" || got["q2_1"] != false || got["q2_2"] != true {
		t.Fatalf("answer for phei: %s", raw)
	}
}

func TestPheiBooleansThatAreNoOptionsStayYesNo(t *testing.T) {
	fields := []AskField{{ID: "q1_1", Type: "boolean", Label: "Something else"}, {ID: "dryrun", Type: "boolean", Label: "Dry run"}}
	groupChecks(fields, "Which?")
	if fields[0].Group != "" || fields[1].Group != "" {
		t.Fatalf("grouped fields that are not options of a prompt line: %+v", fields)
	}
}

func TestOpenPointMultiSelect(t *testing.T) {
	rep, ok := parseTurnReport(map[string]any{"summary": "done", "open_points": []any{
		map[string]any{"question": "Which targets?", "options": []any{"web", "api", "cli"}, "multi_select": true}}})
	if !ok || rep.Points[0].Kind != "multi" || !slices.Equal(rep.Points[0].Options, []string{"Web", "Api", "Cli"}) {
		t.Fatalf("report: %v %+v", ok, rep)
	}
	for _, bad := range []map[string]any{
		{"question": "Q?", "multi_select": true},                                 // no options to pick from
		{"question": "Q?", "options": []any{"a", "b"}, "multi_select": "yes"}, // not a boolean
	} {
		if _, ok := parseTurnReport(map[string]any{"summary": "s", "open_points": []any{bad}}); ok {
			t.Fatalf("accepted %v", bad)
		}
	}
	it := idleItem(Item{Agent: "a", Pane: "%1"}, "reply", 0, &rep)
	for _, c := range Surface(&it)[0]["createSurface"].(map[string]any)["components"].([]map[string]any) {
		if c["id"] == "choice0" && c["variant"] != "multipleSelection" {
			t.Fatalf("open point picker: %v", c)
		}
	}
	if got := mergeAnswers(1, []any{[]any{"Web", "Cli"}}, []string{"and docs"}); got[0] != "Web, Cli — and docs" {
		t.Fatalf("merged answer: %q", got[0])
	}
	if _, ok := planQuick(it); ok {
		t.Fatal("a multiple choice cannot be answered with one tap")
	}
}
