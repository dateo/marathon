package main

import (
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

// A2UI v1.0 surfaces built from the A2UI Basic Catalog. Every inbox item is one
// surface (surfaceId = item ID); buttons emit `action` events whose names the
// broker handles in handleAction.

const basicCatalog = "https://a2ui.org/specification/v1_0/catalogs/basic/catalog.json"

type comps []map[string]any

func (c *comps) add(m map[string]any) string {
	*c = append(*c, m)
	return m["id"].(string)
}

func text(id, s string, caption bool) map[string]any {
	m := map[string]any{"id": id, "component": "Text", "text": s}
	if caption {
		m["variant"] = "caption"
	}
	return m
}

func button(c *comps, id, label, event string, primary bool, ctx map[string]any) string {
	lbl := c.add(text(id+"_label", label, false))
	m := map[string]any{"id": id, "component": "Button", "child": lbl,
		"action": map[string]any{"event": map[string]any{"name": event, "context": ctx}}}
	if primary {
		m["variant"] = "primary"
	}
	return c.add(m)
}

func path(p string) map[string]any { return map[string]any{"@path": p} }

// fence is s as a Markdown code block, its fence longer than any backtick run
// inside s.
func fence(s string) string {
	f := "```"
	for strings.Contains(s, f) {
		f += "`"
	}
	return f + "\n" + s + "\n" + f
}

// Surface renders an item as a createSurface message (components and data
// model inline, as A2UI v1.0 allows).
func Surface(it *Item) []map[string]any {
	var c comps
	var children []string
	data := map[string]any{}
	head := fmt.Sprintf("**%s** · %s", it.Agent, it.Cwd)

	switch it.Kind {
	case "permission":
		children = append(children,
			c.add(text("title", fmt.Sprintf("**%s** asks for permission", it.Agent), false)),
			c.add(text("where", it.Cwd, true)),
			c.add(text("summary", "**"+it.Summary+"**", false)))
		if it.Detail != "" {
			d := it.Detail
			if it.DetailFormat != "text" {
				d = fence(d) // commands, diffs and file contents verbatim
			}
			children = append(children, c.add(text("detail", d, false)))
		}
		children = append(children, c.add(map[string]any{"id": "reason", "component": "TextField",
			"label": "Reason (sent to Claude when you deny)", "value": path("/reason"), "placeholder": "Why not, or what Claude should do instead…"}))
		data["reason"] = ""
		btns := []string{button(&c, "allow", "Allow", "allow", true, map[string]any{})}
		if len(it.Suggestions) > 0 {
			btns = append(btns, button(&c, "allow_always", "Always allow", "allow_always", false, map[string]any{}))
		}
		btns = append(btns, button(&c, "deny", "Deny", "deny", false, map[string]any{"reason": path("/reason")}))
		children = append(children, c.add(map[string]any{"id": "buttons", "component": "Row", "children": btns}))

	case "question":
		children = append(children, c.add(text("title", fmt.Sprintf("**%s** asks", it.Agent), false)),
			c.add(text("where", it.Cwd, true)))
		answers, other := make([]any, len(it.Questions)), make([]any, len(it.Questions))
		for i, q := range it.Questions {
			var opts []map[string]any
			for _, o := range q.Options {
				label := o.Label
				if o.Description != "" {
					label += " · " + o.Description
				}
				opts = append(opts, map[string]any{"label": label, "value": o.Label})
			}
			variant := "mutuallyExclusive"
			if q.MultiSelect {
				variant = "multipleSelection"
			}
			children = append(children,
				c.add(map[string]any{"id": fmt.Sprintf("q%d", i), "component": "ChoicePicker", "label": q.Question,
					"variant": variant, "options": opts, "value": path(fmt.Sprintf("/answers/%d", i))}))
			// Previews (mockups, ASCII art) verbatim below the choice, one per option.
			for j, o := range q.Options {
				if o.Preview != "" {
					children = append(children, c.add(text(fmt.Sprintf("preview%d_%d", i, j), "**"+o.Label+"**\n\n"+fence(o.Preview), false)))
				}
			}
			children = append(children,
				c.add(map[string]any{"id": fmt.Sprintf("other%d", i), "component": "TextField",
					"label": "Other answer (optional)", "value": path(fmt.Sprintf("/other/%d", i)), "placeholder": "Your own answer…"}))
			answers[i], other[i] = []any{}, ""
		}
		data["answers"], data["other"] = answers, other
		btns := []string{
			button(&c, "answer", "Send answer", "answer", true, map[string]any{"answers": path("/answers"), "other": path("/other")}),
			button(&c, "release", "Answer in the terminal", "release", false, map[string]any{}),
		}
		children = append(children, c.add(map[string]any{"id": "buttons", "component": "Row", "children": btns}))

	case "idle":
		data["open"], data["choice"] = []any{}, []any{} // bound by the reply button even without open points
		title := fmt.Sprintf("**%s** is waiting for your next prompt", it.Agent)
		if n := len(it.OpenItems); n > 0 {
			title = fmt.Sprintf("**%s** finished; %s for you. Answer them below, add a next prompt if you like.", it.Agent,
				map[bool]string{true: "1 open point", false: fmt.Sprintf("%d open points", n)}[n == 1])
		}
		if it.Background > 0 {
			title = fmt.Sprintf("**%s** is not done: %s still running in the background. "+
				"Claude continues by itself when they finish; a prompt sent now starts right away.", it.Agent, shells(it.Background))
		}
		children = append(children, c.add(text("title", title, false)),
			c.add(text("where", it.Cwd, true)))
		if msg := StripOpenBlock(it.Message); msg != "" {
			// The open points become fields below, so the list is not repeated here.
			children = append(children, c.add(text("message", truncate(msg, 6000), false)))
		}
		if len(it.OpenItems) > 0 {
			// Each open point as what it is: Yes/No, a choice between the options
			// it names, or a question to answer in words; a comment field for
			// anything the options do not cover (openpoints.go).
			children = append(children, c.add(text("open_title", "**Still open**", false)))
			open, choice := make([]any, len(it.OpenItems)), make([]any, len(it.OpenItems))
			for i, raw := range it.OpenItems {
				p := classifyOpenPoint(raw)
				if len(it.OpenPoints) == len(it.OpenItems) {
					p = it.OpenPoints[i] // as classified when the turn ended, report_turn's options included
				}
				children = append(children, c.add(text(fmt.Sprintf("q%d", i), fmt.Sprintf("**%d.** %s", i+1, p.Text), false)))
				if len(p.Options) > 0 {
					opts := make([]map[string]any, len(p.Options))
					for j, o := range p.Options {
						opts[j] = map[string]any{"label": o, "value": o}
					}
					children = append(children, c.add(map[string]any{"id": fmt.Sprintf("choice%d", i), "component": "ChoicePicker",
						"label": fmt.Sprintf("Answer to point %d", i+1), "variant": "mutuallyExclusive", "displayStyle": "chips",
						"options": opts, "value": path(fmt.Sprintf("/choice/%d", i))}))
				}
				label, ph := "Your answer", "Leave empty to skip…"
				switch {
				case p.Kind == "note":
					label, ph = "Comment (optional)", "Noted, or what to change…"
				case len(p.Options) > 0:
					label, ph = "Comment (optional)", "Anything the options do not cover…"
				}
				children = append(children, c.add(map[string]any{"id": fmt.Sprintf("open%d", i), "component": "TextField",
					"label": label, "placeholder": ph, "value": path(fmt.Sprintf("/open/%d", i))}))
				open[i], choice[i] = "", []any{}
			}
			data["open"], data["choice"] = open, choice
		}
		children = append(children, c.add(map[string]any{"id": "prompt", "component": "TextField",
			"label": "Next prompt", "variant": "longText", "value": path("/prompt"), "placeholder": "Continue with…"}))
		data["prompt"] = ""
		var btns []string
		if it.Pane != "" {
			btns = append(btns, button(&c, "reply", "Send to Claude", "reply", true,
				map[string]any{"open": path("/open"), "choice": path("/choice"), "prompt": path("/prompt")}))
		} else {
			children = append(children, c.add(text("no_tmux", "This session does not run in tmux, so replies cannot be sent remotely.", true)))
		}
		btns = append(btns, button(&c, "dismiss", "Dismiss", "dismiss", false, map[string]any{}))
		children = append(children, c.add(map[string]any{"id": "buttons", "component": "Row", "children": btns}))

	case "interrupted":
		// Background commands died with the previous Claude process; the resumed
		// session does not pick them up by itself (interrupted.go).
		n := len(it.Stopped)
		what := "a background command was still running"
		if n > 1 {
			what = fmt.Sprintf("%d background commands were still running", n)
		}
		children = append(children,
			c.add(text("title", fmt.Sprintf("**%s** was interrupted: the session ended while %s. "+
				"Claude does not continue by itself.", it.Agent, what), false)),
			c.add(text("where", it.Cwd, true)))
		if it.Message != "" {
			children = append(children, c.add(text("message", "Last message: "+it.Message, false)))
		}
		var list strings.Builder
		list.WriteString("**Stopped**\n")
		for _, s := range it.Stopped {
			fmt.Fprintf(&list, "- %s", stoppedLabel(s))
			if s.Output != "" {
				fmt.Fprintf(&list, " (output so far: `%s`)", s.Output)
			}
			list.WriteString("\n")
		}
		children = append(children, c.add(text("stopped", list.String(), false)),
			c.add(map[string]any{"id": "prompt", "component": "TextField", "label": "Add to the instruction (optional)",
				"variant": "longText", "value": path("/prompt"), "placeholder": "For example: skip the rollout check, just report the state…"}))
		data["prompt"] = ""
		var btns []string
		if it.Pane != "" {
			btns = append(btns, button(&c, "continue", "Continue the task", "continue", true, map[string]any{"prompt": path("/prompt")}))
		} else {
			children = append(children, c.add(text("no_tmux", "This session does not run in tmux, so it cannot be continued remotely.", true)))
		}
		btns = append(btns, button(&c, "dismiss", "Dismiss", "dismiss", false, map[string]any{}))
		children = append(children, c.add(map[string]any{"id": "buttons", "component": "Row", "children": btns}))

	case "dialog":
		// A question on Claude Code's screen before the session starts (dialog.go).
		title := fmt.Sprintf("**%s** asks before the session starts", it.Agent)
		if it.DialogKind == "trust" {
			title = fmt.Sprintf("**%s** asks before the session starts: trust this folder?", it.Agent)
		}
		children = append(children, c.add(text("title", title, false)), c.add(text("where", it.Cwd, true)),
			c.add(text("screen", fence(it.Message), false)))
		if it.DefaultChoice != "" {
			children = append(children, c.add(text("default", fmt.Sprintf(
				"If nobody answers within %d seconds, the inbox picks “%s”: the agent runs in its own container.",
				int(trustDefaultAfter.Seconds()), it.DefaultChoice), true)))
		}
		var btns []string
		for i, choice := range it.Choices {
			primary := choice == it.DefaultChoice || (it.DefaultChoice == "" && i == 0)
			btns = append(btns, button(&c, fmt.Sprintf("choice%d", i), choice, "choose", primary, map[string]any{"choice": choice}))
		}
		btns = append(btns, button(&c, "dismiss", "Answer in the terminal", "dismiss", false, map[string]any{}))
		children = append(children, c.add(map[string]any{"id": "buttons", "component": "Row", "children": btns}))

	case "ask":
		// A question an agent asked through the MCP tool ask_user. Every answer is
		// the event "answer" with the context {value}; the broker checks and
		// converts it for the question's kind.
		title := fmt.Sprintf("**%s** asks", it.Agent)
		if it.Urgency == "high" {
			title = fmt.Sprintf("**%s** asks, urgent", it.Agent)
		}
		children = append(children, c.add(text("title", title, false)), c.add(text("prompt", it.Message, false)))
		var btns []string
		switch it.AskKind {
		case "confirm":
			btns = append(btns,
				button(&c, "yes", "Yes", "answer", true, map[string]any{"value": true}),
				button(&c, "no", "No", "answer", false, map[string]any{"value": false}))
		case "choice":
			opts := make([]map[string]any, len(it.Options))
			for i, o := range it.Options {
				opts[i] = map[string]any{"label": o.Label, "value": o.ID}
			}
			children = append(children, c.add(map[string]any{"id": "choice", "component": "ChoicePicker", "label": "Your answer",
				"variant": "mutuallyExclusive", "options": opts, "value": path("/choice")}))
			data["choice"] = []any{}
			btns = append(btns, button(&c, "send", "Send answer", "answer", true, map[string]any{"value": path("/choice")}))
		case "form":
			form := map[string]any{}
			for _, f := range it.Fields {
				label := f.Label
				if f.Required {
					label += " (required)"
				}
				id, bind := "f_"+f.ID, path("/form/"+jsonPointerEscape(f.ID))
				switch {
				case f.Type == "boolean":
					children = append(children, c.add(map[string]any{"id": id, "component": "ChoicePicker", "label": label,
						"variant": "mutuallyExclusive", "value": bind,
						"options": []map[string]any{{"label": "Yes", "value": "true"}, {"label": "No", "value": "false"}}}))
					form[f.ID] = []any{}
				case len(f.Enum) > 0:
					opts := make([]map[string]any, len(f.Enum))
					for i, e := range f.Enum {
						opts[i] = map[string]any{"label": e, "value": e}
					}
					children = append(children, c.add(map[string]any{"id": id, "component": "ChoicePicker", "label": label,
						"variant": "mutuallyExclusive", "options": opts, "value": bind}))
					form[f.ID] = []any{}
				default:
					m := map[string]any{"id": id, "component": "TextField", "label": label, "value": bind}
					switch {
					case f.Long:
						m["variant"] = "longText"
					case f.Type == "number" || f.Type == "integer":
						m["variant"] = "number"
					}
					children = append(children, c.add(m))
					form[f.ID] = ""
				}
			}
			data["form"] = form
			btns = append(btns, button(&c, "send", "Send answer", "answer", true, map[string]any{"value": path("/form")}))
		default: // text
			children = append(children, c.add(map[string]any{"id": "text", "component": "TextField", "label": "Your answer",
				"variant": "longText", "value": path("/text"), "placeholder": "Your answer…"}))
			data["text"] = ""
			btns = append(btns, button(&c, "send", "Send answer", "answer", true, map[string]any{"value": path("/text")}))
		}
		note := "Claude keeps working meanwhile and picks the answer up when it is sent."
		if len(it.Default) > 0 {
			note += " If nobody answers in time, it takes the default: " + string(it.Default) + "."
		}
		children = append(children, c.add(text("deadline", note, true)))
		children = append(children, c.add(map[string]any{"id": "buttons", "component": "Row", "children": btns}))
	default:
		children = append(children, c.add(text("title", head, false)))
	}

	col := c.add(map[string]any{"id": "content", "component": "Column", "children": children})
	c.add(map[string]any{"id": "root", "component": "Card", "child": col})
	qualifyEvents(c, it.Kind)
	return []map[string]any{{
		"version": "1.0",
		"createSurface": map[string]any{
			"surfaceId":  it.ID,
			"catalogId":  basicCatalog,
			"components": []map[string]any(c),
			"dataModel":  data,
		},
	}}
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	cut := s[:n]
	if i := strings.LastIndex(cut, "\n"); i > n/2 {
		cut = cut[:i]
	}
	return cut + "\n…"
}

// NewSessionSurface is the form for starting another Claude session on an
// agent (same account, new tmux window).
// pastSession is an earlier session New session can continue.
type pastSession struct {
	Agent, ID, Title, Cwd string
	Last                  time.Time
}

// label names a past session in the picker: agent, title, folder, when.
func (p pastSession) label(now time.Time) string {
	title := clip(firstLine(p.Title), 60)
	if title == "" {
		title = "untitled"
	}
	return fmt.Sprintf("%s · %s · %s · %s", p.Agent, title, filepath.Base(p.Cwd), ago(now.Sub(p.Last)))
}

// ago is a short "how long ago" for the picker.
func ago(d time.Duration) string {
	switch {
	case d < time.Hour:
		return fmt.Sprintf("%d min ago", int(d.Minutes()))
	case d < 48*time.Hour:
		return fmt.Sprintf("%d h ago", int(d.Hours()))
	}
	return fmt.Sprintf("%d days ago", int(d.Hours()/24))
}

// NewSessionSurface is the New session form; with past sessions it also
// offers to continue one of them (claude --resume) instead.
// teams are the chosen agent's standing teams in phei: a session can be started for one;
// team is the one chosen already (from the Teams page), if the agent is in it.
func NewSessionSurface(agents []string, past []pastSession, chosen, note string, teams []pheiTeam, team string) []map[string]any {
	var c comps
	children := []string{
		c.add(text("about", "Starts Claude in a new window of the agent's tmux, with the agent's account. Answer it here like any other session.", true)),
	}
	data := map[string]any{"folder": "", "prompt": ""}
	if len(agents) == 0 {
		children = append(children, c.add(text("none",
			"No agent can start sessions from here yet: their inbox relay is not running. Rebuild the agent image once (stackctl, Containers, u).", false)))
	} else {
		var opts []map[string]any
		for _, a := range agents {
			opts = append(opts, map[string]any{"label": a, "value": a})
		}
		if chosen == "" {
			chosen = agents[0]
		}
		data["agent"] = []any{chosen}
		children = append(children,
			c.add(map[string]any{"id": "agent", "component": "ChoicePicker", "label": "Agent",
				"variant": "mutuallyExclusive", "options": opts, "value": path("/agent")}))
		if note != "" { // why this agent: the most usage left before its reset
			children = append(children, c.add(text("suggestion", note, true)))
		}
		children = append(children,
			c.add(map[string]any{"id": "folder", "component": "TextField",
				"label": "Folder (optional, default: the agent's working folder)", "value": path("/folder")}),
			c.add(map[string]any{"id": "prompt", "component": "TextField", "label": "First prompt (optional)",
				"variant": "longText", "value": path("/prompt")}))
		if len(past) > 0 {
			opts := []map[string]any{{"label": "No, a new session", "value": ""}}
			now := time.Now()
			for _, p := range past {
				opts = append(opts, map[string]any{"label": p.label(now), "value": p.Agent + "/" + p.ID})
			}
			data["resume"] = []any{""}
			children = append(children, c.add(map[string]any{"id": "resume", "component": "ChoicePicker",
				"label":   "Or continue an earlier session of " + chosen + " (claude --resume, in its folder; the first prompt goes to it)",
				"variant": "mutuallyExclusive", "options": opts, "value": path("/resume")}))
		}
		if len(teams) > 0 {
			opts := []map[string]any{{"label": "No team", "value": ""}}
			for _, t := range teams {
				opts = append(opts, map[string]any{"label": t.Name, "value": t.ID})
			}
			data["team"] = []any{""}
			if slices.ContainsFunc(teams, func(t pheiTeam) bool { return t.ID == team }) {
				data["team"] = []any{team}
			}
			children = append(children, c.add(map[string]any{"id": "team", "component": "ChoicePicker",
				"label":   "Team (the session works with the team's other agents through phei)",
				"variant": "mutuallyExclusive", "options": opts, "value": path("/team")}))
		}
		btn := button(&c, "start", "Start session", "start", true,
			map[string]any{"agent": path("/agent"), "folder": path("/folder"), "prompt": path("/prompt"), "resume": path("/resume"), "team": path("/team")})
		children = append(children, c.add(map[string]any{"id": "buttons", "component": "Row", "children": []string{btn}}))
	}
	col := c.add(map[string]any{"id": "content", "component": "Column", "children": children})
	c.add(map[string]any{"id": "root", "component": "Card", "child": col})
	qualifyEvents(c, "new_session")
	return []map[string]any{{"version": "1.0", "createSurface": map[string]any{
		"surfaceId": newSessionSurface, "catalogId": basicCatalog, "components": []map[string]any(c), "dataModel": data}}}
}

// shells is "1 shell is" / "3 shells are".
func shells(n int) string {
	if n == 1 {
		return "1 shell is"
	}
	return fmt.Sprintf("%d shells are", n)
}

// jsonPointerEscape escapes a key for a JSON Pointer (RFC 6901).
func jsonPointerEscape(k string) string {
	return strings.ReplaceAll(strings.ReplaceAll(k, "~", "~0"), "/", "~1")
}

// qualifyEvents names every button's event "<kind>.<action>" (permission.allow,
// ask.answer, new_session.start …), so an action says which kind of request it
// is for and the broker can refuse one sent to the wrong surface.
func qualifyEvents(c comps, kind string) {
	for _, m := range c {
		if m["component"] != "Button" {
			continue
		}
		ev := m["action"].(map[string]any)["event"].(map[string]any)
		if name := ev["name"].(string); !strings.Contains(name, ".") {
			ev["name"] = kind + "." + name
		}
	}
}

// actionName splits "<kind>.<action>"; an undotted name (older clients) is
// taken as an action of the given kind.
func actionName(name, kind string) (string, error) {
	k, act, dotted := strings.Cut(name, ".")
	if !dotted {
		return name, nil
	}
	if k != kind {
		return "", fmt.Errorf("the action %s is for a %s request, not for this %s request", name, strings.ReplaceAll(k, "_", " "), strings.ReplaceAll(kind, "_", " "))
	}
	return act, nil
}
