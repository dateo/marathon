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

// turnReply is the reply for phei's answer to turnQuestion(it), asked as
// kind: the answers to the open points as the inbox composes them, the
// comment as the prompt. The kind is phei's, not turnQuestion's today: a
// restored turn may read differently (no report_turn options).
func turnReply(it Item, kind string, value json.RawMessage, comment string) (string, error) {
	if len(it.OpenItems) == 0 {
		return "", fmt.Errorf("the turn has no open points")
	}
	answers := make([]string, len(it.OpenItems))
	switch kind {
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
	b.linkTurn(id, out.ID)
	return nil
}

// linkTurn records that finished turn item asks phei's question q.
func (b *Broker) linkTurn(item, q string) {
	b.store.Update(item, func(x *Item) { x.PheiQuestion = q })
	b.turnMu.Lock()
	if b.turnLinked == nil {
		b.turnLinked = map[string]bool{}
	}
	b.turnLinked[q] = true
	b.turnMu.Unlock()
}

// turnWarnOnce logs a failure about question q once.
func (b *Broker) turnWarnOnce(q, format string, args ...any) {
	b.turnMu.Lock()
	defer b.turnMu.Unlock()
	if b.turnWarned == nil {
		b.turnWarned = map[string]bool{}
	}
	if !b.turnWarned[q] {
		b.turnWarned[q] = true
		log.Printf(format, args...)
	}
}

// turnPointsOf is the numbered points of a turn question's prompt: what the
// question asks, whatever the summary above it said.
func turnPointsOf(prompt string) string {
	if _, points, ok := strings.Cut(prompt, "\n\n"); ok {
		return points
	}
	return prompt
}

// followTurns keeps the broker's turn questions (open: phei's open ones, by
// id) in step with the finished turns they ask about: an answered one is
// typed in as the turn's reply; a finished turn restored after a restart is
// linked to the open question of its session that asks the same points; and
// a question this broker linked whose turn was settled elsewhere (answered
// in the inbox, typed in the terminal, a new turn) is withdrawn. Questions it
// never linked (asked before a restart and not restored yet, or by another
// broker) are left alone.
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
			held[it.PheiQuestion] = true
			b.turnSettled(ctx, it)
		}
	}
	for _, it := range unlinked {
		want, ok := turnQuestion(it)
		if !ok {
			continue
		}
		for id, q := range open {
			if !held[id] && strings.TrimPrefix(q.Session, "cc-") == it.SessionID && turnPointsOf(q.Prompt) == turnPointsOf(want.Prompt) {
				held[id] = true
				b.linkTurn(it.ID, id)
				break
			}
		}
	}
	b.turnMu.Lock()
	var withdraw []string
	for id := range b.turnLinked {
		_, isOpen := open[id]
		switch {
		case !isOpen && !held[id]:
			delete(b.turnLinked, id) // settled, and no turn waits on it
		case isOpen && !held[id]:
			withdraw = append(withdraw, id)
		}
	}
	b.turnMu.Unlock()
	for _, id := range withdraw {
		err := b.phei.do(ctx, http.MethodDelete, "/api/questions/"+url.PathEscape(id), nil, nil, nil)
		if code := pheiStatus(err); err == nil || code == http.StatusNotFound || code == http.StatusConflict {
			b.turnMu.Lock()
			delete(b.turnLinked, id)
			b.turnMu.Unlock()
			continue
		}
		b.turnWarnOnce(id, "phei: turn question %s not withdrawn: %v", id, err)
	}
}

// turnSettled handles a finished turn whose phei question is no longer
// open: answered, its answer goes in as the reply; expired, withdrawn or
// gone, the turn stays in the inbox without it. When phei cannot be asked,
// the link stays and the next sync looks again.
func (b *Broker) turnSettled(ctx context.Context, it Item) {
	var q pheiQuestion
	err := b.phei.do(ctx, http.MethodGet, "/api/questions/"+url.PathEscape(it.PheiQuestion), nil, nil, &q)
	if err != nil && pheiStatus(err) != http.StatusNotFound {
		b.turnWarnOnce(it.PheiQuestion, "phei: turn question %s not looked up: %v", it.PheiQuestion, err)
		return
	}
	if err == nil && q.Status == "pending" {
		return // open again (a sync in between); the next sync sees it
	}
	if err == nil && q.Status == "answered" && q.Answer != nil {
		switch text, err := turnReply(it, q.Kind, q.Answer.Value, q.Answer.Comment); {
		case err != nil:
			log.Printf("phei: turn answer for %s not used: %v", it.Agent, err)
		case text == "":
			log.Printf("phei: turn answer for %s was empty", it.Agent)
		default:
			if b.sendIdleReply(it, text) {
				log.Printf("%s: finished turn answered via phei", it.Agent)
			}
			return
		}
	}
	b.store.Update(it.ID, func(x *Item) { x.PheiQuestion = "" })
}
