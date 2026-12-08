package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"testing"
)

const groupSurface = `[
 {"version":"v0.9","createSurface":{"surfaceId":"tf","catalogId":"https://a2ui.org/specification/v0_9/catalogs/basic/catalog.json"}},
 {"version":"v0.9","updateComponents":{"surfaceId":"tf","components":[
  {"id":"root","component":"Column","children":["title","group","name","kind","testers","buttons"]},
  {"id":"title","component":"Text","text":"TestFlight","variant":"h3"},
  {"id":"group","component":"ChoicePicker","label":"Group","variant":"mutuallyExclusive","options":[{"label":"Team","value":"Team"},{"label":"New group","value":"__new__"}],"value":{"path":"/group"}},
  {"id":"name","component":"TextField","label":"Name","value":{"path":"/name"}},
  {"id":"kind","component":"ChoicePicker","label":"Kind","variant":"mutuallyExclusive","options":[{"label":"Internal","value":"internal"},{"label":"External","value":"external"}],"value":{"path":"/kind"}},
  {"id":"testers","component":"ChoicePicker","label":"Testers","variant":"multipleSelection","options":[{"label":"Ann","value":"ann@example.com"},{"label":"Bob","value":"bob@example.com"}],"value":{"path":"/testers"}},
  {"id":"buttons","component":"Row","children":["ok","cancel"]},
  {"id":"okt","component":"Text","text":"Add build"},
  {"id":"ok","component":"Button","child":"okt","variant":"primary","action":{"event":{"name":"submit","context":{"g":{"path":"/group"}}}}},
  {"id":"ct","component":"Text","text":"Leave"},
  {"id":"cancel","component":"Button","child":"ct","action":{"event":{"name":"cancel"}}}]}},
 {"version":"v0.9","updateDataModel":{"surfaceId":"tf","path":"/","value":{"group":["Team"],"name":"","kind":["internal"],"testers":[]}}}
]`

// TestPheiAgentSurface: a phei question asked with the agent's own surface
// shows its pickers, field and buttons in the inbox, and a button answers
// phei {action, values} by component id.
func TestPheiAgentSurface(t *testing.T) {
	h := newHarness(t)
	f := newFakePhei(t)
	h.b.phei = newPheiSource(f.srv.URL, "phei-tok")
	var surface any
	json.Unmarshal([]byte(groupSurface), &surface)
	f.set(pheiQ("q_1", "form", "Which group?", map[string]any{"surface": surface}))
	ctx := context.Background()
	if err := h.b.syncPhei(ctx); err != nil {
		t.Fatal(err)
	}
	it := h.waitItems(t, 1)[0]
	if len(it.AgentSurface) == 0 {
		t.Fatalf("surface dropped: %+v", it)
	}

	msg := Surface(&it)[0]["createSurface"].(map[string]any)
	byID := map[string]map[string]any{}
	for _, c := range msg["components"].([]map[string]any) {
		byID[c["id"].(string)] = c
	}
	group := byID["agent_group"]
	if group["component"] != "ChoicePicker" || group["variant"] != "mutuallyExclusive" || len(group["options"].([]map[string]any)) != 2 {
		t.Fatalf("group picker: %v", group)
	}
	if testers := byID["agent_testers"]; testers["variant"] != "multipleSelection" {
		t.Fatalf("testers picker: %v", testers)
	}
	ok := byID["agent_ok"]
	ev := ok["action"].(map[string]any)["event"].(map[string]any)
	if ev["name"] != "ask.answer" || ok["variant"] != "primary" || byID[ok["child"].(string)]["text"] != "Add build" {
		t.Fatalf("ok button: %v", ok)
	}
	if c := ev["context"].(map[string]any)["comment"]; fmt.Sprint(c) != fmt.Sprint(path("/comment")) || byID["comment"] == nil {
		t.Fatalf("the agent's buttons send the comment field: %v", ev)
	}
	if byID["agent_cancel"] == nil || byID["send"] != nil {
		t.Fatalf("the agent's buttons, and no Send: %v", byID)
	}
	data := msg["dataModel"].(map[string]any)["agent"].(map[string]any)
	if g := data["group"].([]any); len(g) != 1 || g[0] != "Team" {
		t.Fatalf("initial values: %v", data)
	}

	// The client resolves the button's context against the data model.
	resp, out := h.post(ctx, h.ui.URL, "/api/action", "ui", action("phei-q_1", "answer", map[string]any{"value": map[string]any{
		"action": "submit", "values": map[string]any{"group": []any{"__new__"}, "name": " Phones", "kind": []any{"external"}, "testers": []any{"bob@example.com"}}}, "comment": "Phones for the field test"}), nil)
	if resp == nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("answer: %v %v", resp, out)
	}
	f.mu.Lock()
	got := f.answers
	f.mu.Unlock()
	raw, _ := json.Marshal(got[0]["value"])
	if want := `{"action":"submit","values":{"group":"__new__","kind":"external","name":" Phones","testers":["bob@example.com"]}}`; string(raw) != want {
		t.Fatalf("got %s\nwant %s", raw, want)
	}
	if got[0]["comment"] != "Phones for the field test" {
		t.Fatalf("comment: %v", got[0])
	}
}

func TestAgentSurfaceFallsBack(t *testing.T) {
	for name, s := range map[string]string{
		"v1.0":       `[{"version":"v1.0","updateComponents":{"components":[{"id":"root","component":"Text","text":"x"}]}}]`,
		"unknown":    `[{"version":"v0.9","updateComponents":{"components":[{"id":"root","component":"Video"}]}}]`,
		"no button":  `[{"version":"v0.9","updateComponents":{"components":[{"id":"root","component":"Text","text":"x"}]}}]`,
		"not a list": `{"version":"v0.9"}`,
	} {
		it := pheiQuestion{ID: "q", Kind: "form", Prompt: "?", Surface: json.RawMessage(s)}.item()
		if len(it.AgentSurface) != 0 {
			t.Errorf("%s: kept a surface the inbox cannot draw", name)
		}
	}
	if _, err := agentAnswer(json.RawMessage(groupSurface), map[string]any{"values": map[string]any{}}); err == nil {
		t.Error("an answer without a button's action went through")
	}
}
