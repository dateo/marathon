package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"os"
	pathpkg "path"
	"strings"
	"testing"
	"time"

	"github.com/google/jsonschema-go/jsonschema"
)

// Every surface the broker builds is checked against the official A2UI v1.0
// JSON Schemas (testdata/a2ui/v1_0, see SOURCE.md there) with the Basic Catalog,
// plus what a schema cannot say: unique ids, a root, children and bindings that
// point at something that exists.

func loadSchema(t *testing.T, name string) *jsonschema.Schema {
	t.Helper()
	raw, err := os.ReadFile("testdata/a2ui/v1_0/" + name)
	if err != nil {
		t.Fatal(err)
	}
	// Go's regexp (RE2) has no \p{XID_Start}/\p{XID_Continue}; use their usual
	// approximation (UAX #31: letters and letter numbers; plus marks, digits and
	// connector punctuation). The files stay as published.
	raw = []byte(strings.NewReplacer(`\\p{XID_Start}`, `\\p{L}\\p{Nl}`,
		`\\p{XID_Continue}`, `\\p{L}\\p{Nl}\\p{Mn}\\p{Mc}\\p{Nd}\\p{Pc}`).Replace(string(raw)))
	raw = catalogAsDefs(t, raw)
	var s jsonschema.Schema
	if err := json.Unmarshal(raw, &s); err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	return &s
}

// a2uiSchema resolves one of the message schemas. Its references to
// "common_types.json" and "catalog.json" (the catalog in use) load the vendored
// files, whatever directory the reference was resolved against.
func a2uiSchema(t *testing.T, name string) *jsonschema.Resolved {
	t.Helper()
	files := map[string]string{"common_types.json": "common_types.json", "catalog.json": "basic_catalog.json"}
	loader := func(u *url.URL) (*jsonschema.Schema, error) {
		f, ok := files[pathpkg.Base(u.Path)]
		if !ok {
			return nil, fmt.Errorf("no vendored schema for %s", u)
		}
		return loadSchema(t, f), nil
	}
	rs, err := loadSchema(t, name).Resolve(&jsonschema.ResolveOptions{Loader: loader})
	if err != nil {
		t.Fatalf("resolve %s: %v", name, err)
	}
	return rs
}

// sampleItems is one item of every kind and variant the broker renders.
func sampleItems() map[string]Item {
	deadline := time.Now().Add(time.Hour)
	return map[string]Item{
		"permission": {ID: "p1", Kind: "permission", Agent: "claude-1", Cwd: "/w", Tool: "Bash", Summary: "Run the migration",
			Detail: "make migrate", Suggestions: []json.RawMessage{json.RawMessage(`{"type":"addRules"}`)}},
		"permission without rules": {ID: "p2", Kind: "permission", Agent: "claude-1", Tool: "Edit", Summary: "Edit main.go"},
		"question": {ID: "q1", Kind: "question", Agent: "claude-2", Cwd: "/w", Questions: []Question{
			{Question: "Which database?", Options: []Option{{Label: "Postgres", Description: "managed"}, {Label: "SQLite", Preview: "```\n db.sqlite\n```"}}},
			{Question: "Which features?", MultiSelect: true, Options: []Option{{Label: "Auth"}, {Label: "Billing"}}},
		}},
		"idle with open points": {ID: "i1", Kind: "idle", Agent: "claude-1", Cwd: "/w", Pane: "%3",
			Message: "Done.\n\nStill open:\n- pick a port\n- confirm the window", OpenItems: []string{"pick a port", "confirm the window"}},
		"idle outside tmux":      {ID: "i2", Kind: "idle", Agent: "claude-1", Message: "Done."},
		"idle with background":   {ID: "i3", Kind: "idle", Agent: "claude-1", Pane: "%1", Message: "Tests run.", Background: 2},
		"idle with a suggestion": {ID: "i4", Kind: "idle", Agent: "claude-1", Pane: "%1", Message: "Done.", Suggestion: `run "make test" again`},
		"interrupted": {ID: "x1", Kind: "interrupted", Agent: "claude-1", Cwd: "/w", Pane: "%2", Message: "Still working: the rollout runs.",
			Stopped: []StoppedTask{{Task: "b3", Description: "Wait for the rollout", Output: "/tmp/b3.output"}, {Task: "b4"}}},
		"interrupted outside tmux": {ID: "x2", Kind: "interrupted", Agent: "claude-1", Stopped: []StoppedTask{{Task: "b5"}}},
		"dialog trust": {ID: "d1", Kind: "dialog", Agent: "claude-1", Cwd: "/w", Pane: "%2", Message: "Accessing workspace:\n\n/w",
			Choices: []string{"No, exit", "Yes, I trust this folder"}, DefaultChoice: "Yes, I trust this folder", DialogKind: "trust"},
		"dialog other":          {ID: "d2", Kind: "dialog", Agent: "claude-1", Message: "Pick", Choices: []string{"A", "B"}},
		"ask confirm":           {ID: "a1", Kind: "ask", AskKind: "confirm", Agent: "claude-1", Message: "Drop the table?", Deadline: &deadline},
		"ask choice":            {ID: "a2", Kind: "ask", AskKind: "choice", Agent: "claude-1", Message: "Region?", Urgency: "high", Options: []AskOption{{ID: "fra", Label: "Frankfurt"}, {ID: "dub", Label: "Dublin"}}},
		"ask text with default": {ID: "a3", Kind: "ask", AskKind: "text", Agent: "claude-1", Message: "Name?", Default: json.RawMessage(`"x"`)},
		"ask form": {ID: "a4", Kind: "ask", AskKind: "form", Agent: "claude-1", Message: "Release", Fields: []AskField{
			{ID: "version", Label: "Version", Type: "string", Required: true},
			{ID: "replicas", Label: "Replicas", Type: "integer"},
			{ID: "canary", Label: "Canary", Type: "boolean"},
			{ID: "channel", Label: "Channel", Type: "string", Enum: []string{"stable", "beta"}},
			{ID: "notes/long", Label: "Notes", Type: "string", Long: true},
		}},
		"ask form with the agent's surface": {ID: "a5", Kind: "ask", AskKind: "form", Source: "phei", Agent: "claude-1", Message: "Which group?",
			AgentSurface: json.RawMessage(groupSurface)},
	}
}

func TestSurfacesConformToA2UI(t *testing.T) {
	schema := a2uiSchema(t, "agent_to_renderer.json")
	surfaces := map[string][]map[string]any{
		"new session": NewSessionSurface(newSessionForm{Agents: []string{"claude-1", "claude-2"}, Chosen: "claude-2",
			Past: []pastSession{{Agent: "claude-2", ID: "ed05b45e-cc31-43cc-969b-72055bac7d71", Title: "Spec", Cwd: "/w/plugin", Last: time.Now()}},
			Note: "suggested: most usage left before its reset (80 % of 7 d, resets in 5 d)", Teams: []pheiTeam{{ID: "t_0123456789abcdef", Name: "shop", Agents: []string{"claude-2"}}},
			Folders: []folderChoice{{Path: "/w/plugin", Recent: true}, {Path: "/w/shop"}}, Options: true}),
		"new session, tabs": NewSessionSurface(newSessionForm{Agents: []string{"claude-1", "claude-2"}, Chosen: "claude-2", Tabs: true, Options: true,
			Past:    []pastSession{{Agent: "claude-2", ID: "ed05b45e-cc31-43cc-969b-72055bac7d71", Title: "Spec", Cwd: "/w/plugin", Last: time.Now()}},
			Folders: []folderChoice{{Path: "/w/plugin", Recent: true}}, Team: "t_0123456789abcdef", TeamGone: true}),
		"new session, tabs, none to continue, old relay": NewSessionSurface(newSessionForm{Agents: []string{"claude-1"}, Tabs: true, OptionsOld: true}),
		"new session, nothing":                           NewSessionSurface(newSessionForm{}),
	}
	for name, it := range sampleItems() {
		it := it
		surfaces[name] = Surface(&it)
	}
	for name, msgs := range surfaces {
		t.Run(name, func(t *testing.T) {
			if len(msgs) == 0 {
				t.Fatal("no messages")
			}
			for _, m := range msgs {
				raw, _ := json.Marshal(m)
				var inst any
				_ = json.Unmarshal(raw, &inst) // validate plain JSON values, as a renderer receives them
				if err := schema.Validate(inst); err != nil {
					t.Errorf("not A2UI v1.0: %v\n%s", err, raw)
				}
				checkSurface(t, inst)
			}
		})
	}
}

// checkSurface checks what the schema cannot: ids, the tree and the bindings.
func checkSurface(t *testing.T, msg any) {
	t.Helper()
	cs, _ := msg.(map[string]any)["createSurface"].(map[string]any)
	if cs == nil {
		return
	}
	comps, _ := cs["components"].([]any)
	data, _ := cs["dataModel"].(map[string]any)
	ids := map[string]bool{}
	for _, c := range comps {
		id := c.(map[string]any)["id"].(string)
		if ids[id] {
			t.Errorf("duplicate component id %q", id)
		}
		ids[id] = true
	}
	if !ids["root"] {
		t.Error("no component with id root")
	}
	var walk func(v any)
	walk = func(v any) {
		switch x := v.(type) {
		case map[string]any:
			if p, ok := x["@path"].(string); ok && !pointerExists(data, p) {
				t.Errorf("binding %q points at nothing in the data model", p)
			}
			for _, y := range x {
				walk(y)
			}
		case []any:
			for _, y := range x {
				walk(y)
			}
		}
	}
	for _, c := range comps {
		cm := c.(map[string]any)
		if ch, ok := cm["child"].(string); ok && !ids[ch] {
			t.Errorf("%s: child %q does not exist", cm["id"], ch)
		}
		if chs, ok := cm["children"].([]any); ok {
			for _, ch := range chs {
				if !ids[ch.(string)] {
					t.Errorf("%s: child %q does not exist", cm["id"], ch)
				}
			}
		}
		walk(cm)
	}
}

// pointerExists resolves a JSON Pointer (RFC 6901) in the data model.
func pointerExists(data map[string]any, p string) bool {
	var cur any = data
	for _, part := range strings.Split(strings.TrimPrefix(p, "/"), "/") {
		part = strings.ReplaceAll(strings.ReplaceAll(part, "~1", "/"), "~0", "~")
		switch x := cur.(type) {
		case map[string]any:
			v, ok := x[part]
			if !ok {
				return false
			}
			cur = v
		case []any:
			var i int
			if _, err := fmt.Sscan(part, &i); err != nil || i < 0 || i >= len(x) {
				return false
			}
			cur = x[i]
		default:
			return false
		}
	}
	return true
}

// The action message the web renderer and stackctl send (see a2ui.jsx and
// tui/brokerclient.go) must be a valid renderer-to-agent message.
func TestActionMessageConformsToA2UI(t *testing.T) {
	schema := a2uiSchema(t, "renderer_to_agent.json")
	msg := map[string]any{"version": "1.0", "action": map[string]any{
		"name": "answer", "surfaceId": "a4", "sourceComponentId": "send",
		"timestamp": time.Now().UTC().Format(time.RFC3339), "context": map[string]any{"value": map[string]any{"version": "4.2"}}}}
	raw, _ := json.Marshal(msg)
	var inst any
	_ = json.Unmarshal(raw, &inst)
	if err := schema.Validate(inst); err != nil {
		t.Fatalf("action message: %v", err)
	}
	// A malformed one must fail, or the test proves nothing.
	delete(inst.(map[string]any)["action"].(map[string]any), "surfaceId")
	if schema.Validate(inst) == nil {
		t.Fatal("an action without surfaceId passed the schema")
	}
}

// catalogAsDefs moves a catalog's "components" and "functions" (not JSON Schema
// keywords, so the resolver cannot follow "#/components/Text") into $defs and
// rewrites those references; the schemas mean the same.
func catalogAsDefs(t *testing.T, raw []byte) []byte {
	t.Helper()
	var doc map[string]any
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	defs, _ := doc["$defs"].(map[string]any)
	moved := false
	for _, group := range []string{"components", "functions"} {
		m, ok := doc[group].(map[string]any)
		if !ok {
			continue
		}
		if defs == nil {
			defs = map[string]any{}
		}
		for name, sch := range m {
			defs[group+"__"+name] = sch
		}
		delete(doc, group)
		moved = true
	}
	if !moved {
		return raw
	}
	doc["$defs"] = defs
	out, _ := json.Marshal(doc)
	s := string(out)
	for _, group := range []string{"components", "functions"} {
		s = strings.ReplaceAll(s, `#/`+group+`/`, `#/$defs/`+group+`__`)
	}
	return []byte(s)
}

// The schema check must reject what is not A2UI, or it proves nothing.
func TestSurfaceSchemaRejectsViolations(t *testing.T) {
	schema := a2uiSchema(t, "agent_to_renderer.json")
	it := sampleItems()["ask confirm"]
	bad := map[string]func(c []any){
		"unknown component": func(c []any) { c[0].(map[string]any)["component"] = "Fancy" },
		"button without child": func(c []any) {
			for _, x := range c {
				if m := x.(map[string]any); m["component"] == "Button" {
					delete(m, "child")
				}
			}
		},
		"text variant not in the catalog": func(c []any) { c[0].(map[string]any)["variant"] = "headline" },
	}
	for name, spoil := range bad {
		raw, _ := json.Marshal(Surface(&it)[0])
		var inst map[string]any
		_ = json.Unmarshal(raw, &inst)
		comps := inst["createSurface"].(map[string]any)["components"].([]any)
		spoil(comps)
		if schema.Validate(inst) == nil {
			t.Errorf("%s: passed the schema", name)
		}
	}
}

// eventNames returns the name of every action event in a decoded surface. Data
// bindings and an agent's own form fields may also have a "name" key.
func eventNames(v any) []string {
	var out []string
	switch v := v.(type) {
	case map[string]any:
		if a, ok := v["action"].(map[string]any); ok {
			if e, ok := a["event"].(map[string]any); ok {
				name, _ := e["name"].(string)
				out = append(out, name)
			}
		}
		for _, c := range v {
			out = append(out, eventNames(c)...)
		}
	case []any:
		for _, c := range v {
			out = append(out, eventNames(c)...)
		}
	}
	return out
}

func TestQualifiedActionNames(t *testing.T) {
	for name, it := range sampleItems() {
		it := it
		raw, _ := json.Marshal(Surface(&it))
		var msgs any
		_ = json.Unmarshal(raw, &msgs)
		for _, ev := range eventNames(msgs) {
			if !strings.HasPrefix(ev, it.Kind+".") {
				t.Errorf("%s: event %q is not qualified with %s.", name, ev, it.Kind)
			}
		}
	}
	h := newHarness(t)
	ctx := context.Background()
	h.post(ctx, h.hook.URL, "/hook", "hook", map[string]any{"hook_event_name": "Stop", "session_id": "s1", "last_assistant_message": "Done."}, hdr)
	it := h.waitItems(t, 1)[0]
	if resp, out := h.post(ctx, h.ui.URL, "/api/action", "ui", action(it.ID, "permission.allow", map[string]any{}), nil); resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("an action for another kind was accepted: %d %v", resp.StatusCode, out)
	}
	if resp, _ := h.post(ctx, h.ui.URL, "/api/action", "ui", action(it.ID, "idle.dismiss", map[string]any{}), nil); resp.StatusCode >= 300 {
		t.Fatalf("idle.dismiss: %d", resp.StatusCode)
	}
	h.waitItems(t, 0)
}
