package main

import (
	"encoding/json"
	"fmt"
	"strings"
)

// An agent may ask through phei with its own A2UI v0.9 surface (ask_user's
// surface). The inbox draws it with its own components: the Basic Catalog
// parts agents use (Column, List, Row, Card, Text, Divider, TextField,
// ChoicePicker, Button), each input bound to /agent/<component id>. Every
// button of the agent answers {action, values}: its event name and each
// input's value by component id, as phei's own inboxes do. A surface with
// anything else is not drawn, and the question shows as before.

// agentSurface is an agent's surface, read.
type agentSurface struct {
	comps map[string]map[string]any
	data  map[string]any
}

func readAgentSurface(raw json.RawMessage) (*agentSurface, error) {
	var msgs []map[string]json.RawMessage
	if err := json.Unmarshal(raw, &msgs); err != nil {
		return nil, fmt.Errorf("not a list of A2UI messages")
	}
	s := &agentSurface{comps: map[string]map[string]any{}, data: map[string]any{}}
	for _, m := range msgs {
		var version string
		json.Unmarshal(m["version"], &version)
		if version != "v0.9" {
			return nil, fmt.Errorf("A2UI %q, not v0.9", version)
		}
		if raw, ok := m["createSurface"]; ok {
			var cs struct {
				DataModel map[string]any `json:"dataModel"`
			}
			json.Unmarshal(raw, &cs)
			for k, v := range cs.DataModel {
				s.data[k] = v
			}
		}
		if raw, ok := m["updateComponents"]; ok {
			var uc struct {
				Components []map[string]any `json:"components"`
			}
			if err := json.Unmarshal(raw, &uc); err != nil {
				return nil, err
			}
			for _, c := range uc.Components {
				id, _ := c["id"].(string)
				s.comps[id] = c
			}
		}
		if raw, ok := m["updateDataModel"]; ok {
			var ud struct {
				Path  string `json:"path"`
				Value any    `json:"value"`
			}
			json.Unmarshal(raw, &ud)
			s.set(ud.Path, ud.Value)
		}
	}
	if s.comps["root"] == nil {
		return nil, fmt.Errorf("no root component")
	}
	return s, nil
}

func pointer(p string) []string {
	var out []string
	for _, k := range strings.Split(p, "/") {
		if k != "" {
			out = append(out, strings.ReplaceAll(strings.ReplaceAll(k, "~1", "/"), "~0", "~"))
		}
	}
	return out
}

func (s *agentSurface) set(p string, v any) {
	ks := pointer(p)
	if len(ks) == 0 {
		if m, ok := v.(map[string]any); ok {
			for k, x := range m {
				s.data[k] = x
			}
		}
		return
	}
	o := s.data
	for _, k := range ks[:len(ks)-1] {
		next, ok := o[k].(map[string]any)
		if !ok {
			next = map[string]any{}
			o[k] = next
		}
		o = next
	}
	o[ks[len(ks)-1]] = v
}

func (s *agentSurface) get(p string) any {
	var v any = s.data
	for _, k := range pointer(p) {
		m, ok := v.(map[string]any)
		if !ok {
			return nil
		}
		v = m[k]
	}
	return v
}

// bound is the data path of a {"path": …} binding, or "".
func bound(v any) string {
	m, ok := v.(map[string]any)
	if !ok {
		return ""
	}
	p, _ := m["path"].(string)
	return p
}

// literal is v's value: a binding read from the data model, a
// {literalString} or v itself.
func (s *agentSurface) literal(v any) any {
	if p := bound(v); p != "" {
		return s.get(p)
	}
	if m, ok := v.(map[string]any); ok {
		if l, ok := m["literalString"]; ok {
			return l
		}
	}
	return v
}

func (s *agentSurface) str(v any) string {
	switch x := s.literal(v).(type) {
	case nil:
		return ""
	case string:
		return x
	default:
		return fmt.Sprint(x)
	}
}

// inputs is each input component's kind by id: text, number, one or many.
func (s *agentSurface) inputs() map[string]string {
	out := map[string]string{}
	for id, c := range s.comps {
		switch c["component"] {
		case "TextField":
			out[id] = "text"
			if c["variant"] == "number" {
				out[id] = "number"
			}
		case "ChoicePicker":
			out[id] = "one"
			if c["variant"] == "multipleSelection" {
				out[id] = "many"
			}
		}
	}
	return out
}

func strs(v any) []any {
	switch x := v.(type) {
	case []any:
		out := []any{}
		for _, y := range x {
			out = append(out, fmt.Sprint(y))
		}
		return out
	case nil:
		return []any{}
	case string:
		if x == "" {
			return []any{}
		}
	}
	return []any{fmt.Sprint(v)}
}

// draw adds the agent's components to c, and returns the children of the
// question's column, the initial values and the buttons.
func (s *agentSurface) draw(c *comps) (children, btns []string, values map[string]any, err error) {
	values = map[string]any{}
	type agentButton struct {
		id, label, action string
		primary           bool
	}
	var buttons []agentButton
	var walk func(id string, depth int) (string, error)
	walk = func(id string, depth int) (string, error) {
		a := s.comps[id]
		if a == nil || depth > 30 {
			return "", fmt.Errorf("no component %q", id)
		}
		out := "agent_" + id
		kids := func(v any) ([]string, error) {
			list, _ := v.([]any)
			if m, ok := v.(map[string]any); ok {
				list, _ = m["explicitList"].([]any)
			}
			var ids []string
			for _, k := range list {
				kid, _ := k.(string)
				x, err := walk(kid, depth+1)
				if err != nil {
					return nil, err
				}
				if x != "" {
					ids = append(ids, x)
				}
			}
			return ids, nil
		}
		switch a["component"] {
		case "Column", "List", "Row":
			ids, err := kids(a["children"])
			if err != nil {
				return "", err
			}
			if len(ids) == 0 {
				return "", nil // only buttons: they go below the form
			}
			comp := "Column"
			if a["component"] == "Row" {
				comp = "Row"
			}
			return c.add(map[string]any{"id": out, "component": comp, "children": ids}), nil
		case "Card":
			child, _ := a["child"].(string)
			x, err := walk(child, depth+1)
			if err != nil || x == "" {
				return "", err
			}
			return c.add(map[string]any{"id": out, "component": "Card", "child": x}), nil
		case "Divider":
			return "", nil
		case "Text":
			t := s.str(a["text"])
			if v, _ := a["variant"].(string); strings.HasPrefix(v, "h") && t != "" {
				t = "**" + t + "**"
			}
			return c.add(text(out, t, a["variant"] == "caption")), nil
		case "TextField":
			m := map[string]any{"id": out, "component": "TextField", "label": s.str(a["label"]),
				"value": path("/agent/" + jsonPointerEscape(id))}
			if v, _ := a["variant"].(string); v == "longText" || v == "number" {
				m["variant"] = v
			}
			if p := s.str(a["placeholder"]); p != "" {
				m["placeholder"] = p
			}
			values[id] = s.str(a["value"])
			return c.add(m), nil
		case "ChoicePicker":
			list, _ := a["options"].([]any)
			var opts []map[string]any
			for _, o := range list {
				om, _ := o.(map[string]any)
				v := fmt.Sprint(om["value"])
				label := s.str(om["label"])
				if label == "" {
					label = v
				}
				opts = append(opts, map[string]any{"label": label, "value": v})
			}
			if len(opts) == 0 {
				return "", fmt.Errorf("ChoicePicker %q has no options", id)
			}
			values[id] = strs(s.literal(a["value"]))
			return c.add(map[string]any{"id": out, "component": "ChoicePicker", "label": s.str(a["label"]),
				"variant": pickVariant(a["variant"] == "multipleSelection"), "options": opts,
				"value": path("/agent/" + jsonPointerEscape(id))}), nil
		case "Button":
			action, _ := a["action"].(map[string]any)
			ev, _ := action["event"].(map[string]any)
			name, _ := ev["name"].(string)
			if name == "" {
				return "", fmt.Errorf("button %q has no event", id)
			}
			label := s.str(a["label"])
			if child, _ := a["child"].(string); child != "" && s.comps[child] != nil {
				label = s.str(s.comps[child]["text"])
			}
			if label == "" {
				label = name
			}
			buttons = append(buttons, agentButton{out, label, name, a["variant"] == "primary" || a["primary"] == true})
			return "", nil
		default:
			return "", fmt.Errorf("component %v is not supported", a["component"])
		}
	}
	root, err := walk("root", 0)
	if err != nil {
		return nil, nil, nil, err
	}
	if len(buttons) == 0 {
		return nil, nil, nil, fmt.Errorf("no button")
	}
	if root != "" {
		children = []string{root}
	}
	ctx := map[string]any{}
	for id := range values {
		ctx[id] = path("/agent/" + jsonPointerEscape(id))
	}
	for _, b := range buttons {
		btns = append(btns, button(c, b.id, b.label, "answer", b.primary,
			map[string]any{"value": map[string]any{"action": b.action, "values": ctx}, "comment": path("/comment")}))
	}
	return children, btns, values, nil
}

// agentAnswer is the answer to a question asked with a surface: the action,
// and each input's value as phei's inboxes give it (a text, a number, one
// option's value, or a list for several).
func agentAnswer(raw json.RawMessage, value any) (json.RawMessage, error) {
	s, err := readAgentSurface(raw)
	if err != nil {
		return nil, err
	}
	in, _ := value.(map[string]any)
	action, _ := in["action"].(string)
	if action == "" {
		return nil, fmt.Errorf("press one of the question's buttons")
	}
	got, _ := in["values"].(map[string]any)
	values := map[string]any{}
	for id, kind := range s.inputs() {
		x, ok := got[id]
		if !ok {
			continue
		}
		switch kind {
		case "many":
			values[id] = strs(x)
		case "one":
			l := strs(x)
			values[id] = ""
			if len(l) > 0 {
				values[id] = l[0]
			}
		case "number":
			values[id] = x
			if t, ok := x.(string); ok {
				var n float64
				if _, err := fmt.Sscan(strings.ReplaceAll(strings.TrimSpace(t), ",", "."), &n); err == nil {
					values[id] = n
				} else if strings.TrimSpace(t) == "" {
					values[id] = nil
				} else {
					return nil, fmt.Errorf("%q is not a number", t)
				}
			}
		default:
			values[id] = fmt.Sprint(x)
			if x == nil {
				values[id] = ""
			}
		}
	}
	return json.Marshal(map[string]any{"action": action, "values": values})
}
