package main

import (
	"context"
	"net/http"
	"strings"
	"testing"
)

// Every answer to an agent's question can carry a comment: the human says
// why, or what else the agent must know ("No: the firewall must change too").

// TestAskSurfacesHaveAComment: every ask surface has the comment field, and
// every button that answers sends it.
func TestAskSurfacesHaveAComment(t *testing.T) {
	for name, it := range sampleItems() {
		if it.Kind != "ask" {
			continue
		}
		t.Run(name, func(t *testing.T) {
			cs := Surface(&it)[0]["createSurface"].(map[string]any)
			if cs["dataModel"].(map[string]any)["comment"] != "" {
				t.Fatalf("data model: %v", cs["dataModel"])
			}
			var field map[string]any
			answers := 0
			for _, m := range cs["components"].([]map[string]any) {
				if m["id"] == "comment" {
					field = m
				}
				if m["component"] != "Button" {
					continue
				}
				ev := m["action"].(map[string]any)["event"].(map[string]any)
				if ev["name"] != "ask.answer" {
					continue
				}
				answers++
				if c, _ := ev["context"].(map[string]any)["comment"].(map[string]any); c["@path"] != "/comment" {
					t.Errorf("%s sends no comment: %v", m["id"], ev["context"])
				}
			}
			if field == nil || field["component"] != "TextField" || field["label"] != "Comment (optional)" || field["variant"] != "longText" ||
				field["value"].(map[string]any)["@path"] != "/comment" {
				t.Fatalf("comment field: %v", field)
			}
			if answers == 0 {
				t.Fatal("no answer buttons")
			}
		})
	}
}

func TestMCPAnswerComment(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	cs := mcpClient(t, h, "hook", "claude-1")
	ask := func(prompt string) string {
		out, _ := call(t, cs, "ask_user", map[string]any{"prompt": prompt, "kind": "confirm", "wait_seconds": 0})
		h.waitItems(t, 1)
		return out["question_id"].(string)
	}

	qid := ask("Will you create these DNS records?")
	if resp, _ := h.post(ctx, h.ui.URL, "/api/action", "ui", action(qid, "answer",
		map[string]any{"value": false, "comment": "  DNS alone won't do, the firewall must change too  "}), nil); resp.StatusCode != http.StatusOK {
		t.Fatalf("answer: %d", resp.StatusCode)
	}
	out, _ := call(t, cs, "await_answer", map[string]any{"question_id": qid, "wait_seconds": 0})
	if out["answer"] != false || out["comment"] != "DNS alone won't do, the firewall must change too" {
		t.Fatalf("await: %v", out)
	}

	// An empty comment is no comment; one over 2000 characters is refused.
	qid = ask("Ship?")
	if resp, _ := h.post(ctx, h.ui.URL, "/api/action", "ui", action(qid, "answer",
		map[string]any{"value": true, "comment": strings.Repeat("ä", 2001)}), nil); resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("long comment: %d", resp.StatusCode)
	}
	h.post(ctx, h.ui.URL, "/api/action", "ui", action(qid, "answer", map[string]any{"value": true, "comment": ""}), nil)
	out, _ = call(t, cs, "await_answer", map[string]any{"question_id": qid, "wait_seconds": 0})
	if _, ok := out["comment"]; ok || out["answer"] != true {
		t.Fatalf("await: %v", out)
	}
}

// TestPheiAnswerComment: the comment goes to phei with the value; without
// one the body is as before.
func TestPheiAnswerComment(t *testing.T) {
	h := newHarness(t)
	f := newFakePhei(t)
	h.b.phei = newPheiSource(f.srv.URL, "phei-tok")
	f.set(pheiQ("q_1", "confirm", "Create the DNS records?", nil), pheiQ("q_2", "confirm", "Ship?", nil))
	ctx := context.Background()
	if err := h.b.syncPhei(ctx); err != nil {
		t.Fatal(err)
	}
	h.waitItems(t, 2)
	h.post(ctx, h.ui.URL, "/api/action", "ui", action("phei-q_1", "answer", map[string]any{"value": false, "comment": " firewall too "}), nil)
	h.post(ctx, h.ui.URL, "/api/action", "ui", action("phei-q_2", "answer", map[string]any{"value": true, "comment": ""}), nil)
	f.mu.Lock()
	got := f.answers
	f.mu.Unlock()
	if len(got) != 2 || got[0]["value"] != false || got[0]["comment"] != "firewall too" {
		t.Fatalf("answers: %v", got)
	}
	if _, ok := got[1]["comment"]; ok {
		t.Fatalf("empty comment sent: %v", got[1])
	}
}
