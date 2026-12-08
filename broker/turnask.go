package main

import (
	"encoding/json"
	"fmt"
	"strings"
)

// A finished turn's open points as a phei question, so they reach the
// person's phei channels (phone) and not only this inbox, and phei's answer
// as the reply the inbox would type in.

// turnAsk is the body of phei's POST /api/sessions/{session}/questions.
type turnAsk struct {
	Prompt         string              `json:"prompt"`
	Kind           string              `json:"kind"`
	Options        []map[string]string `json:"options,omitempty"`
	Schema         map[string]any      `json:"schema,omitempty"`
	TimeoutSeconds int                 `json:"timeout_seconds"`
	Source         string              `json:"source"`
}

// turnAskTimeout: a turn question stays open a day, then expires quietly
// (the inbox item stays).
const turnAskTimeout = 24 * 60 * 60

// turnPoints are it's open points as classified when the turn ended, or now.
func turnPoints(it Item) []OpenPoint {
	if len(it.OpenPoints) == len(it.OpenItems) {
		return it.OpenPoints
	}
	out := make([]OpenPoint, len(it.OpenItems))
	for i, raw := range it.OpenItems {
		out[i] = classifyOpenPoint(raw)
	}
	return out
}

// turnQuestion is the question for a finished turn: one yes/no point a
// confirm, one point with options a choice (both get buttons on a phone),
// anything else a form with an optional field pN per point. False without
// open points.
func turnQuestion(it Item) (turnAsk, bool) {
	points := turnPoints(it)
	if len(points) == 0 {
		return turnAsk{}, false
	}
	var b strings.Builder
	fmt.Fprintf(&b, "**%s** finished: %s\n", it.Agent, it.Summary)
	for i, p := range points {
		fmt.Fprintf(&b, "\n%d. %s", i+1, p.Text)
	}
	q := turnAsk{Prompt: b.String(), TimeoutSeconds: turnAskTimeout, Source: "turn"}
	if len(points) == 1 && points[0].Kind == "yesno" {
		q.Kind = "confirm"
		return q, true
	}
	if len(points) == 1 && points[0].Kind == "choice" {
		q.Kind = "choice"
		for _, o := range points[0].Options {
			q.Options = append(q.Options, map[string]string{"id": o, "label": o})
		}
		return q, true
	}
	props := map[string]any{}
	for i, p := range points {
		field := map[string]any{"title": p.Text, "type": "string"}
		switch p.Kind {
		case "yesno":
			field["type"] = "boolean"
		case "choice":
			field["enum"] = p.Options
		case "multi":
			field["type"], field["items"] = "array", map[string]any{"type": "string", "enum": p.Options}
		}
		props[fmt.Sprintf("p%d", i)] = field
	}
	q.Kind, q.Schema = "form", map[string]any{"type": "object", "properties": props}
	return q, true
}

// turnReply is the reply for phei's answer to turnQuestion(it): the answers
// to the open points as the inbox composes them, the comment as the prompt.
func turnReply(it Item, value json.RawMessage, comment string) (string, error) {
	q, ok := turnQuestion(it)
	if !ok {
		return "", fmt.Errorf("the turn has no open points")
	}
	answers := make([]string, len(it.OpenItems))
	switch q.Kind {
	case "confirm", "choice":
		answers[0] = answerText(value)
	default:
		var fields map[string]json.RawMessage
		if err := json.Unmarshal(value, &fields); err != nil {
			return "", fmt.Errorf("a form answer must be an object: %w", err)
		}
		for i := range answers {
			answers[i] = answerText(fields[fmt.Sprintf("p%d", i)])
		}
	}
	return ComposeReply(it.OpenItems, answers, comment), nil
}

// answerText is one answer in words: Yes/No, the text, or a list's entries.
func answerText(raw json.RawMessage) string {
	var v any
	if len(raw) == 0 || json.Unmarshal(raw, &v) != nil {
		return ""
	}
	switch x := v.(type) {
	case bool:
		return map[bool]string{true: "Yes", false: "No"}[x]
	case string:
		return x
	case []any:
		var parts []string
		for _, e := range x {
			if s, ok := e.(string); ok && s != "" {
				parts = append(parts, s)
			}
		}
		return strings.Join(parts, ", ")
	}
	return ""
}
