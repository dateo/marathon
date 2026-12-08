package main

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"net/url"
	"strings"
	"time"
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

// turnAskAfter: how long a finished turn with open points waits before the
// broker asks phei; one answered in the inbox or the terminal by then never
// reaches the phone.
const turnAskAfter = 15 * time.Second

// turnAdded is the store's onAdd for finished turns: it only waits.
func (b *Broker) turnAdded(it Item) {
	if it.Kind != "idle" || len(it.OpenItems) == 0 || !b.phei.on() {
		return
	}
	after := b.turnAfter
	if after == 0 {
		after = turnAskAfter
	}
	time.AfterFunc(after, func() {
		if err := b.askTurn(context.Background(), it.ID); err != nil {
			log.Printf("phei: turn question for %s not asked: %v", it.Agent, err)
		}
	})
}

// askTurn asks phei about the open points of finished turn id, if it is
// still open, can take a reply (a pane), and was not asked about yet.
func (b *Broker) askTurn(ctx context.Context, id string) error {
	e := b.store.Get(id)
	if e == nil {
		return nil
	}
	b.store.mu.Lock()
	it := e.Item
	b.store.mu.Unlock()
	if it.Kind != "idle" || it.Status != "pending" || it.Pane == "" || it.PheiQuestion != "" || it.SessionID == "" {
		return nil
	}
	q, ok := turnQuestion(it)
	if !ok {
		return nil
	}
	var out pheiQuestion
	if err := b.phei.do(ctx, http.MethodPost, "/api/sessions/"+url.PathEscape("cc-"+it.SessionID)+"/questions", q, nil, &out); err != nil {
		return err
	}
	b.store.Update(id, func(x *Item) { x.PheiQuestion = out.ID })
	return nil
}

// followTurns keeps the broker's turn questions (open: phei's open ones, by
// id) in step with the finished turns they ask about: an answered one is
// typed in as the turn's reply, a finished turn restored after a restart is
// linked to its session's question again, and a question whose turn was
// settled elsewhere (answered in the inbox, typed in the terminal, a new
// turn) is withdrawn.
func (b *Broker) followTurns(ctx context.Context, open map[string]pheiQuestion, items []Item) {
	held := map[string]bool{}
	var unlinked []Item
	for _, it := range items {
		if it.Kind != "idle" || it.Status != "pending" {
			continue
		}
		switch _, ok := open[it.PheiQuestion]; {
		case it.PheiQuestion == "":
			unlinked = append(unlinked, it)
		case ok:
			held[it.PheiQuestion] = true
		default:
			b.turnSettled(ctx, it)
		}
	}
	for _, it := range unlinked {
		for id, q := range open {
			if !held[id] && strings.TrimPrefix(q.Session, "cc-") == it.SessionID {
				held[id] = true
				b.store.Update(it.ID, func(x *Item) { x.PheiQuestion = id })
				break
			}
		}
	}
	for id := range open {
		if !held[id] {
			if err := b.phei.do(ctx, http.MethodDelete, "/api/questions/"+url.PathEscape(id), nil, nil, nil); err != nil {
				log.Printf("phei: turn question %s not withdrawn: %v", id, err)
			}
		}
	}
}

// turnSettled handles a finished turn whose phei question is no longer
// open: answered, its answer goes in as the reply; expired or withdrawn,
// the turn stays in the inbox without it.
func (b *Broker) turnSettled(ctx context.Context, it Item) {
	var q pheiQuestion
	err := b.phei.do(ctx, http.MethodGet, "/api/questions/"+url.PathEscape(it.PheiQuestion), nil, nil, &q)
	if err == nil && q.Status == "answered" && q.Answer != nil {
		text, err := turnReply(it, q.Answer.Value, q.Answer.Comment)
		if err == nil && text != "" {
			b.sendIdleReply(it, text)
			log.Printf("%s: finished turn answered via phei", it.Agent)
			return
		}
		log.Printf("phei: turn answer for %s not used: %v", it.Agent, err)
	}
	b.store.Update(it.ID, func(x *Item) { x.PheiQuestion = "" })
}
