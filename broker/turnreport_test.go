package main

import (
	"context"
	"reflect"
	"strings"
	"testing"
)

func reportHook(session string, args map[string]any) map[string]any {
	return map[string]any{"hook_event_name": "PostToolUse", "session_id": session, "cwd": "/w",
		"tool_name": reportTurnTool, "tool_input": args}
}

// A report_turn of the turn gives the idle item its summary and open points;
// the reply text is not parsed then.
func TestReportTurnBuildsIdleItem(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	h.post(ctx, h.hook.URL, "/hook", "hook", reportHook("s1", map[string]any{
		"summary": "Fixed the push environment for TestFlight builds",
		"open_points": []any{
			map[string]any{"question": "Open a PR now?", "options": []any{"yes", "no"}},
			map[string]any{"question": "Which targets to keep?", "options": []any{"both", "web only", "API only"}},
			map[string]any{"question": "Which port should the API use?"},
		}}), hdr)
	h.post(ctx, h.hook.URL, "/hook", "hook", map[string]any{"hook_event_name": "Stop", "session_id": "s1", "cwd": "/w",
		"last_assistant_message": "Some preamble first.\n\nStill open:\n- something else entirely"}, hdr)
	it := h.waitItems(t, 1)[0]
	want := []OpenPoint{
		{Text: "Open a PR now?", Kind: "yesno", Options: []string{"Yes", "No"}},
		{Text: "Which targets to keep?", Kind: "choice", Options: []string{"Both", "Web only", "API only"}},
		{Text: "Which port should the API use?", Kind: "text"},
	}
	if !reflect.DeepEqual(it.OpenPoints, want) || len(it.OpenItems) != 3 || it.OpenItems[0] != "Open a PR now?" {
		t.Fatalf("open points %+v / %v", it.OpenPoints, it.OpenItems)
	}
	if it.Summary != "3 open points: Open a PR now?" {
		t.Fatalf("summary %q", it.Summary)
	}

	// The report is used once: the next turn without one is parsed from its text.
	h.post(ctx, h.hook.URL, "/hook", "hook", map[string]any{"hook_event_name": "Stop", "session_id": "s1", "cwd": "/w",
		"last_assistant_message": "Done.\n\nStill open:\n- pick a name"}, hdr)
	it = h.waitItems(t, 1)[0]
	if len(it.OpenItems) != 1 || it.OpenItems[0] != "pick a name" {
		t.Fatalf("second turn %+v", it.OpenItems)
	}
}

func TestReportTurnSummaryAndReset(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	// Nothing open: the summary is the report's, not the reply's first line.
	h.post(ctx, h.hook.URL, "/hook", "hook", reportHook("s2", map[string]any{"summary": "All tests pass", "open_points": []any{}}), hdr)
	h.post(ctx, h.hook.URL, "/hook", "hook", map[string]any{"hook_event_name": "Stop", "session_id": "s2", "cwd": "/w",
		"last_assistant_message": "Let me summarise.\n\nEverything is green."}, hdr)
	if it := h.waitItems(t, 1)[0]; it.Summary != "All tests pass" || len(it.OpenPoints) != 0 {
		t.Fatalf("item %+v", it)
	}

	// A report from before a new prompt belongs to the previous turn.
	h.post(ctx, h.hook.URL, "/hook", "hook", reportHook("s2", map[string]any{"summary": "stale"}), hdr)
	h.post(ctx, h.hook.URL, "/hook", "hook", map[string]any{"hook_event_name": "UserPromptSubmit", "session_id": "s2", "cwd": "/w"}, hdr)
	h.post(ctx, h.hook.URL, "/hook", "hook", map[string]any{"hook_event_name": "Stop", "session_id": "s2", "cwd": "/w",
		"last_assistant_message": "Fresh reply"}, hdr)
	if it := h.waitItems(t, 1)[0]; it.Summary != "Fresh reply" {
		t.Fatalf("stale report used: %+v", it)
	}
}

func TestParseTurnReportRejectsWhatTheInboxCannotShow(t *testing.T) {
	bad := []map[string]any{
		{},
		{"summary": "  "},
		{"summary": "two\nlines"},
		{"summary": strings.Repeat("x", maxReportSummary+1)},
		{"summary": "ok", "open_points": "not a list"},
		{"summary": "ok", "open_points": []any{map[string]any{"question": ""}}},
		{"summary": "ok", "open_points": []any{map[string]any{"question": "One?", "options": []any{"only"}}}},
		{"summary": "ok", "open_points": []any{map[string]any{"question": "One?", "options": []any{"a", ""}}}},
	}
	for _, in := range bad {
		if _, ok := parseTurnReport(in); ok {
			t.Errorf("accepted %v", in)
		}
	}
	if r, ok := parseTurnReport(map[string]any{"summary": " Done ", "open_points": nil}); !ok || r.Summary != "Done" || len(r.Points) != 0 {
		t.Fatalf("good report: %+v %v", r, ok)
	}
}
