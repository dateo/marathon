package main

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"
)

// quickOf returns the payload's category and its quick answers as the app sees
// them (decoded from JSON).
func quickOf(t *testing.T, it Item) (string, string, []map[string]any) {
	t.Helper()
	raw, err := json.Marshal(pushPayload(it))
	if err != nil {
		t.Fatal(err)
	}
	var p struct {
		Aps struct {
			Alert    struct{ Body string }
			Category string
		}
		Quick []map[string]any
	}
	if err := json.Unmarshal(raw, &p); err != nil {
		t.Fatal(err)
	}
	return p.Aps.Category, p.Aps.Alert.Body, p.Quick
}

// sendQuick posts a quick answer as the app does: the action as it came.
func sendQuick(t *testing.T, h *harness, id string, q map[string]any) int {
	t.Helper()
	resp, out := h.post(context.Background(), h.ui.URL, "/api/action", "ui",
		action(id, q["name"].(string), q["context"].(map[string]any)), nil)
	if resp.StatusCode >= 300 {
		t.Logf("answer: %v", out)
	}
	return resp.StatusCode
}

func TestQuickCategories(t *testing.T) {
	yesno := OpenPoint{Text: "Open a PR?", Kind: "yesno", Options: []string{"Yes", "No"}}
	three := OpenPoint{Text: "Which targets?", Kind: "choice", Options: []string{"Both", "Web only", "API only"}}
	four := OpenPoint{Text: "Which?", Kind: "choice", Options: []string{"A", "B", "C", "D"}}
	free := OpenPoint{Text: "Which port?", Kind: "text"}
	opts := func(labels ...string) []Option {
		var o []Option
		for _, l := range labels {
			o = append(o, Option{Label: l})
		}
		return o
	}
	cases := []struct {
		name string
		it   Item
		want string // "" = no quick answers
		n    int
	}{
		{"idle yes/no", Item{Kind: "idle", Pane: "%1", OpenPoints: []OpenPoint{yesno}}, "MARATHON_IDLE_YESNO", 2},
		{"idle choice", Item{Kind: "idle", Pane: "%1", OpenPoints: []OpenPoint{three}}, "MARATHON_IDLE_PICK3", 3},
		{"idle choice too long for Reply", Item{Kind: "idle", Pane: "%1", OpenPoints: []OpenPoint{four}}, "", 0},
		{"idle free answer", Item{Kind: "idle", Pane: "%1", OpenPoints: []OpenPoint{free}}, "", 0},
		{"idle two points", Item{Kind: "idle", Pane: "%1", OpenPoints: []OpenPoint{yesno, yesno}}, "", 0},
		{"idle outside tmux", Item{Kind: "idle", OpenPoints: []OpenPoint{yesno}}, "", 0},
		{"question", Item{Kind: "question", Questions: []Question{{Question: "Color?", Options: opts("Red", "Blue")}}}, "MARATHON_PICK2", 2},
		{"question yes/no", Item{Kind: "question", Questions: []Question{{Question: "Go?", Options: opts("Yes", "No")}}}, "MARATHON_YESNO", 2},
		{"question multi-select", Item{Kind: "question", Questions: []Question{{Question: "Sizes?", MultiSelect: true, Options: opts("S", "M")}}}, "", 0},
		{"two questions", Item{Kind: "question", Questions: []Question{{Question: "A?", Options: opts("1", "2")}, {Question: "B?", Options: opts("1", "2")}}}, "", 0},
		{"question five options", Item{Kind: "question", Questions: []Question{{Question: "A?", Options: opts("1", "2", "3", "4", "5")}}}, "", 0},
		{"ask confirm", Item{Kind: "ask", AskKind: "confirm"}, "MARATHON_YESNO", 2},
		{"ask choice", Item{Kind: "ask", AskKind: "choice", Options: []AskOption{{"a", "A"}, {"b", "B"}, {"c", "C"}}}, "MARATHON_PICK3", 3},
		{"ask text", Item{Kind: "ask", AskKind: "text"}, "", 0},
		{"dialog", Item{Kind: "dialog", Choices: []string{"Yes, proceed", "No, exit"}}, "MARATHON_PICK2", 2},
		{"permission keeps its own", Item{Kind: "permission"}, "", 0},
	}
	for _, tc := range cases {
		cat, _, quick := quickOf(t, tc.it)
		if tc.want == "" {
			if quick != nil || cat != "MARATHON_"+strings.ToUpper(tc.it.Kind) {
				t.Errorf("%s: %s %v, want no quick answers", tc.name, cat, quick)
			}
			continue
		}
		if cat != tc.want || len(quick) != tc.n {
			t.Errorf("%s: %s with %d answers, want %s with %d", tc.name, cat, len(quick), tc.want, tc.n)
		}
	}
}

func TestQuickBodyNumbersTheOptions(t *testing.T) {
	it := Item{Kind: "ask", AskKind: "choice", Message: strings.Repeat("Which one? ", 40),
		Options: []AskOption{{"a", "Postgres"}, {"b", "SQLite"}, {"c", strings.Repeat("x", 80)}}}
	_, body, _ := quickOf(t, it)
	lines := strings.Split(body, "\n")
	if len(lines) != 4 || lines[1] != "1  Postgres" || lines[2] != "2  SQLite" || !strings.HasPrefix(lines[3], "3  xxx") ||
		!strings.HasSuffix(lines[3], "…") || !strings.HasSuffix(lines[0], "…") {
		t.Fatalf("body %q", body)
	}
	if n := len([]rune(body)); n > pushBodyMax {
		t.Fatalf("body has %d characters", n)
	}
}

func TestQuickLeftOutWhenThePayloadIsTooLarge(t *testing.T) {
	long := strings.Repeat("y", 1200)
	it := Item{Kind: "dialog", Summary: "Pick", Choices: []string{long, long, long}}
	cat, _, quick := quickOf(t, it)
	if quick != nil || cat != "MARATHON_DIALOG" {
		t.Fatalf("%s %d answers", cat, len(quick))
	}
}

// The answers a notification carries work as the inbox's buttons do.
func TestQuickAnswersAreAccepted(t *testing.T) {
	h := newHarness(t)
	h.b.store.mu.Lock()
	h.b.store.relaySeen["claude-1"] = time.Now()
	h.b.store.mu.Unlock()

	// A finished turn with one yes/no point: Yes is pasted as the answer to it.
	h.post(context.Background(), h.hook.URL, "/hook", "hook", map[string]any{"hook_event_name": "Stop", "session_id": "s1",
		"cwd": "/w", "last_assistant_message": "Done.\n\nStill open:\n- Open a PR now? [yes | no]"}, hdr)
	it := h.waitItems(t, 1)[0]
	cat, _, quick := quickOf(t, it)
	if cat != "MARATHON_IDLE_YESNO" {
		t.Fatalf("category %s", cat)
	}
	if code := sendQuick(t, h, it.ID, quick[0]); code != 202 {
		t.Fatalf("yes: %d", code)
	}
	req, _ := http.NewRequest(http.MethodGet, h.hook.URL+"/relay/next?agent=claude-1", nil)
	req.Header.Set("Authorization", "Bearer hook")
	resp, err := http.DefaultClient.Do(req)
	if err != nil || resp.StatusCode != 200 {
		t.Fatalf("relay next: %v %v", err, resp)
	}
	var d Delivery
	_ = json.NewDecoder(resp.Body).Decode(&d)
	if d.Text != "Answers to the open points:\n1. Open a PR now? [yes | no]\n   Yes" {
		t.Fatalf("pasted %q", d.Text)
	}

	// Claude's question with one single choice: the second button picks the second option.
	q := map[string]any{"hook_event_name": "PreToolUse", "session_id": "s2", "tool_name": "AskUserQuestion",
		"tool_input": map[string]any{"questions": []any{map[string]any{"question": "Color?",
			"options": []any{map[string]any{"label": "Red"}, map[string]any{"label": "Blue"}}}}}}
	done := make(chan map[string]any)
	go func() { _, out := h.post(context.Background(), h.hook.URL, "/hook", "hook", q, hdr); done <- out }()
	var qi Item
	for qi.Kind != "question" {
		for _, x := range h.inbox(t) {
			if x.Kind == "question" {
				qi = x
			}
		}
		time.Sleep(10 * time.Millisecond)
	}
	if _, _, quick = quickOf(t, qi); len(quick) != 2 {
		t.Fatalf("question quick %v", quick)
	}
	if code := sendQuick(t, h, qi.ID, quick[1]); code != 200 {
		t.Fatalf("answer: %d", code)
	}
	got := (<-done)["hookSpecificOutput"].(map[string]any)
	if got["updatedInput"].(map[string]any)["answers"].(map[string]any)["Color?"] != "Blue" {
		t.Fatalf("reply %v", got)
	}
}

// report_turn's options reach the inbox's fields, not only the notification.
func TestIdleSurfaceUsesReportedOptions(t *testing.T) {
	it := Item{ID: "x", Kind: "idle", Agent: "a", Pane: "%1", OpenItems: []string{"Which targets?"},
		OpenPoints: []OpenPoint{{Text: "Which targets?", Kind: "choice", Options: []string{"Both", "Web only"}}}}
	raw, _ := json.Marshal(Surface(&it))
	if !strings.Contains(string(raw), `"Web only"`) {
		t.Fatalf("surface lacks the reported options: %s", raw)
	}
}
