package main

import (
	"fmt"
	"strings"
)

// Quick answers: buttons on the push notification that answer a question
// without opening the app. iOS shows only the buttons of categories the app
// registered before the push arrived, so the labels are fixed: Yes and No, or
// the numbers 1 to 4 with the options numbered in the alert body. The payload
// carries, per button, the A2UI action that the button sends ("quick"); the app
// sends it as it is, so the broker alone decides what an answer means.
//
// Categories (registered by the iOS app, PushManager.swift):
//
//	MARATHON_YESNO          Yes, No
//	MARATHON_PICK2..4       1 … n
//	MARATHON_IDLE_YESNO     Yes, No, Reply
//	MARATHON_IDLE_PICK2..3  1 … n, Reply
//
// iOS shows at most four buttons, so an idle choice with Reply has three.

const (
	quickMaxPick     = 4
	quickOptionRunes = 40
)

type quickAnswer struct {
	Name    string         `json:"name"`
	Context map[string]any `json:"context"`
}

type quickPlan struct {
	Category string
	Question string   // shown in the body above numbered options
	Options  []string // numbered in the body (PICK categories only)
	Actions  []quickAnswer
}

// planQuick decides whether an item can be answered from the notification and
// with which buttons; ok is false when it cannot.
func planQuick(it Item) (quickPlan, bool) {
	switch it.Kind {
	case "idle":
		// One open point with options, in a tmux session (replies are pasted).
		if it.Pane == "" || len(it.OpenPoints) != 1 {
			return quickPlan{}, false
		}
		p := it.OpenPoints[0]
		if p.Kind == "multi" || len(p.Options) < 2 || len(p.Options) > quickMaxPick-1 { // Reply takes the fourth button
			return quickPlan{}, false
		}
		acts := make([]quickAnswer, len(p.Options))
		for i, o := range p.Options {
			acts[i] = quickAnswer{"idle.reply", map[string]any{
				"open": []any{""}, "choice": []any{[]any{o}}, "prompt": ""}}
		}
		if p.Kind == "yesno" {
			return quickPlan{Category: "MARATHON_IDLE_YESNO", Actions: acts}, true
		}
		return quickPlan{Category: fmt.Sprintf("MARATHON_IDLE_PICK%d", len(acts)), Question: p.Text,
			Options: p.Options, Actions: acts}, true

	case "question":
		// Claude's AskUserQuestion: one single-choice question.
		if len(it.Questions) != 1 || it.Questions[0].MultiSelect {
			return quickPlan{}, false
		}
		q := it.Questions[0]
		if len(q.Options) < 2 || len(q.Options) > quickMaxPick {
			return quickPlan{}, false
		}
		var labels []string
		var acts []quickAnswer
		for _, o := range q.Options {
			labels = append(labels, o.Label)
			acts = append(acts, quickAnswer{"question.answer", map[string]any{
				"answers": []any{o.Label}, "other": []any{""}}})
		}
		return pickPlan(q.Question, labels, acts)

	case "ask":
		switch it.AskKind {
		case "confirm":
			return quickPlan{Category: "MARATHON_YESNO", Actions: []quickAnswer{
				{"ask.answer", map[string]any{"value": true}},
				{"ask.answer", map[string]any{"value": false}},
			}}, true
		case "choice":
			if len(it.Options) < 2 || len(it.Options) > quickMaxPick {
				return quickPlan{}, false
			}
			var labels []string
			var acts []quickAnswer
			for _, o := range it.Options {
				labels = append(labels, o.Label)
				acts = append(acts, quickAnswer{"ask.answer", map[string]any{"value": []any{o.ID}}})
			}
			return pickPlan(it.Message, labels, acts)
		}

	case "dialog":
		if len(it.Choices) < 2 || len(it.Choices) > quickMaxPick {
			return quickPlan{}, false
		}
		var acts []quickAnswer
		for _, c := range it.Choices {
			acts = append(acts, quickAnswer{"dialog.choose", map[string]any{"choice": c}})
		}
		q := it.Summary
		if it.DialogKind == "trust" {
			q = "Trust this folder?"
		}
		return pickPlan(q, it.Choices, acts)
	}
	return quickPlan{}, false
}

func pickPlan(question string, labels []string, acts []quickAnswer) (quickPlan, bool) {
	if len(labels) == 2 && strings.EqualFold(labels[0], "yes") && strings.EqualFold(labels[1], "no") {
		return quickPlan{Category: "MARATHON_YESNO", Actions: acts}, true
	}
	return quickPlan{Category: fmt.Sprintf("MARATHON_PICK%d", len(acts)), Question: question,
		Options: labels, Actions: acts}, true
}

// body is the alert body for a numbered choice: the question, then one line
// per option, the question cut so that the options fit.
func (q quickPlan) body(fallback string) string {
	if len(q.Options) == 0 {
		return trimRunes(oneLine(fallback), pushBodyMax)
	}
	lines := make([]string, len(q.Options))
	room := pushBodyMax
	for i, o := range q.Options {
		lines[i] = fmt.Sprintf("%d  %s", i+1, trimRunes(oneLine(o), quickOptionRunes))
		room -= len([]rune(lines[i])) + 1
	}
	head := oneLine(q.Question)
	if head == "" {
		head = oneLine(fallback)
	}
	return trimRunes(head, max(room, 40)) + "\n" + strings.Join(lines, "\n")
}
