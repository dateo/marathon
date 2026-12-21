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

// typedValues is the vendor extension (A2UI's @metadata.extensions) that lets a
// filterable ChoicePicker take what is typed in its search as a value:
// allowCustom, and the search's placeholder. Renderers without it show a plain
// search.
func typedValues(placeholder string) map[string]any {
	return map[string]any{"extensions": map[string]any{"marathon": map[string]any{"allowCustom": true, "placeholder": placeholder}}}
}

// pickVariant is the ChoicePicker variant: several options or one.
func pickVariant(multi bool) string {
	if multi {
		return "multipleSelection"
	}
	return "mutuallyExclusive"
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
			"label": "Reason (sent to the agent when you deny)", "value": path("/reason"), "placeholder": "Why not, or what the agent should do instead…"}))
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
			variant := pickVariant(q.MultiSelect)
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
		if it.Failure != "" {
			title = fmt.Sprintf("**%s** stopped: %s. Send a prompt (for example \"continue\") to try again.", it.Agent,
				strings.TrimPrefix(it.Failure, "Turn stopped, "))
		}
		if it.Background > 0 {
			title = fmt.Sprintf("**%s** is not done: %s still running in the background. "+
				"The agent continues by itself when they finish; a prompt sent now starts right away.", it.Agent, shells(it.Background))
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
						// The point's text above names it; the label is for screen readers only.
						"@accessibility": map[string]any{"label": fmt.Sprintf("Answer to point %d", i+1)}, "variant": pickVariant(p.Kind == "multi"), "displayStyle": "chips",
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
			btns = append(btns, button(&c, "reply", "Send to the agent", "reply", true,
				map[string]any{"open": path("/open"), "choice": path("/choice"), "prompt": path("/prompt")}))
			if it.Suggestion != "" {
				// Claude Code's suggested next prompt, sent as it is.
				btns = append(btns, button(&c, "suggested", fmt.Sprintf("Send: %q", truncate(it.Suggestion, 60)), "reply", false,
					map[string]any{"open": path("/open"), "choice": path("/choice"), "prompt": it.Suggestion}))
			}
		} else {
			children = append(children, c.add(text("no_tmux", noTmux(it, "replies cannot be sent remotely"), true)))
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
				"The agent does not continue by itself.", it.Agent, what), false)),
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
			children = append(children, c.add(text("no_tmux", noTmux(it, "it cannot be continued remotely"), true)))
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
		// the event "answer" with the context {value, comment}; the broker checks
		// and converts the value for the question's kind.
		title := fmt.Sprintf("**%s** asks", it.Agent)
		if it.Urgency == "high" {
			title = fmt.Sprintf("**%s** asks, urgent", it.Agent)
		}
		children = append(children, c.add(text("title", title, false)), c.add(text("prompt", fenceCommands(it.Message), false)))
		if it.HeldBy != "" {
			children = append(children, c.add(text("held", fmt.Sprintf("With its team leader **%s** first; you can answer it anyway.", it.HeldBy), true)))
		}
		var btns []string
		switch it.AskKind {
		case "confirm":
			btns = append(btns,
				button(&c, "yes", "Yes", "answer", true, map[string]any{"value": true, "comment": path("/comment")}),
				button(&c, "no", "No", "answer", false, map[string]any{"value": false, "comment": path("/comment")}))
		case "choice":
			opts := make([]map[string]any, len(it.Options))
			for i, o := range it.Options {
				opts[i] = map[string]any{"label": o.Label, "value": o.ID}
			}
			children = append(children, c.add(map[string]any{"id": "choice", "component": "ChoicePicker", "label": "Your answer",
				"variant": "mutuallyExclusive", "options": opts, "value": path("/choice")}))
			data["choice"] = []any{}
			btns = append(btns, button(&c, "send", "Send answer", "answer", true, map[string]any{"value": path("/choice"), "comment": path("/comment")}))
		case "form":
			if len(it.AgentSurface) > 0 {
				if s, err := readAgentSurface(it.AgentSurface); err == nil {
					var mark = len(c)
					kids, agentBtns, values, err := s.draw(&c)
					if err == nil {
						children = append(children, kids...)
						data["agent"] = values
						btns = append(btns, agentBtns...)
						break
					}
					c = c[:mark] // fall back to the plain form
				}
			}
			form := map[string]any{}
			for i, f := range it.Fields {
				if f.Group != "" { // the options of one multiple-choice question: one picker
					if _, done := form[f.Group]; done {
						continue
					}
					var opts []map[string]any
					question := ""
					for _, g := range it.Fields[i:] {
						if g.Group == f.Group {
							opts = append(opts, map[string]any{"label": g.Choice, "value": g.ID})
							question = strings.TrimSuffix(g.Label, " "+g.Choice)
						}
					}
					children = append(children, c.add(map[string]any{"id": "g_" + f.Group, "component": "ChoicePicker",
						"label": question + " (pick any)", "variant": pickVariant(true), "options": opts,
						"value": path("/form/" + jsonPointerEscape(f.Group))}))
					form[f.Group] = []any{}
					continue
				}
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
			btns = append(btns, button(&c, "send", "Send answer", "answer", true, map[string]any{"value": path("/form"), "comment": path("/comment")}))
		default: // text
			children = append(children, c.add(map[string]any{"id": "text", "component": "TextField", "label": "Your answer",
				"variant": "longText", "value": path("/text"), "placeholder": "Your answer…"}))
			data["text"] = ""
			btns = append(btns, button(&c, "send", "Send answer", "answer", true, map[string]any{"value": path("/text"), "comment": path("/comment")}))
		}
		// A comment goes with any answer: why no, or what else the agent must know.
		children = append(children, c.add(map[string]any{"id": "comment", "component": "TextField", "label": "Comment (optional)",
			"variant": "longText", "value": path("/comment")}))
		data["comment"] = ""
		note := "The agent keeps working meanwhile and picks the answer up when it is sent."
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
	running               bool
}

// label names a past session in the picker: title, folder, when (the form
// lists one agent's sessions, so not the agent).
func (p pastSession) label(now time.Time) string {
	title := clip(firstLine(p.Title), 60)
	if title == "" {
		title = "untitled"
	}
	return fmt.Sprintf("%s · %s · %s", title, filepath.Base(p.Cwd), ago(now.Sub(p.Last)))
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

// newSessionForm is what the New session form offers for one agent.
type newSessionForm struct {
	Agents []string          // agents whose relay can start sessions
	Names  map[string]string // their given names (Agents page), if any
	Chosen string            // the agent the form is for
	Note   string            // why this agent was suggested
	Past   []pastSession     // its earlier sessions, to continue
	Teams  []pheiTeam        // its standing teams
	Team   string            // the team chosen already (Teams page, or before switching agents)
	// TeamGone: the team chosen before does not include this agent.
	TeamGone bool
	Folders  []folderChoice // folder suggestions: recent session folders, then repositories
	// Options: the agent's relay passes model, permission mode and effort on;
	// OptionsOld: it is too old to (the form says so). A local-model agent has neither.
	Options, OptionsOld bool
	// AddDirs: the relay can give a session more folders (claude --add-dir).
	AddDirs bool
	// Tabs: the client renders Tabs (the web UI): "New session" and "Continue
	// earlier" are tabs, each with its own button. Without it the form is flat.
	Tabs bool
}

// folderChoice is a folder New session suggests.
type folderChoice struct {
	Path   string
	Recent bool // a recent session worked there
}

// Choices for claude's options; "" keeps the agent's own setting. The relay
// checks them again (inbox-relay.py, start_flags).
var (
	startModels      = [][2]string{{"", "Default"}, {"fable", "Fable"}, {"opus", "Opus"}, {"sonnet", "Sonnet"}, {"haiku", "Haiku"}}
	startPermissions = [][2]string{{"", "Default"}, {"manual", "Ask"}, {"acceptEdits", "Accept edits"}, {"auto", "Auto"}, {"plan", "Plan"}}
	startEfforts     = [][2]string{{"", "Default"}, {"low", "Low"}, {"medium", "Medium"}, {"high", "High"}, {"xhigh", "Extra high"}, {"max", "Max"}}
)

func choiceOptions(list [][2]string) []map[string]any {
	out := make([]map[string]any, len(list))
	for i, o := range list {
		out[i] = map[string]any{"label": o[1], "value": o[0]}
	}
	return out
}

// NewSessionSurface is the New session form: agent, team, a new session (in a
// folder) or an earlier one to continue (claude --resume), the first prompt and
// claude's options.
func NewSessionSurface(f newSessionForm) []map[string]any {
	var c comps
	children := []string{
		c.add(text("about", "Starts a session in a new window of the agent's tmux, with the agent's account. Answer it here like any other session.", true)),
	}
	data := map[string]any{"prompt": ""}
	if len(f.Agents) == 0 {
		children = append(children, c.add(text("none",
			"No agent can start sessions from here yet: their inbox relay is not running. Rebuild the agent image once (stackctl, Containers, u).", false)))
		col := c.add(map[string]any{"id": "content", "component": "Column", "children": children})
		c.add(map[string]any{"id": "root", "component": "Card", "child": col})
		qualifyEvents(c, "new_session")
		return []map[string]any{{"version": "1.0", "createSurface": map[string]any{
			"surfaceId": newSessionSurface, "catalogId": basicCatalog, "components": []map[string]any(c), "dataModel": data}}}
	}
	chosen := f.Chosen
	if chosen == "" {
		chosen = f.Agents[0]
	}
	// An agent by its given name, with its id: "Shop builder (claude-2)".
	named := func(a string) string {
		if n := f.Names[a]; n != "" && n != a {
			return n + " (" + a + ")"
		}
		return a
	}
	// 1. Agent, and why it was suggested.
	var agentOpts []map[string]any
	for _, a := range f.Agents {
		agentOpts = append(agentOpts, map[string]any{"label": named(a), "value": a})
	}
	data["agent"] = []any{chosen}
	agent := map[string]any{"id": "agent", "component": "ChoicePicker", "label": "Agent",
		"variant": "mutuallyExclusive", "options": agentOpts, "value": path("/agent")}
	if len(f.Agents) > 8 {
		agent["filterable"] = true
	}
	children = append(children, c.add(agent))
	if f.Note != "" { // why this agent: the most usage left before its reset
		children = append(children, c.add(text("suggestion", f.Note, true)))
	}
	// 2. Team.
	if len(f.Teams) > 0 {
		opts := []map[string]any{{"label": "No team", "value": ""}}
		for _, t := range f.Teams {
			opts = append(opts, map[string]any{"label": t.Name, "value": t.ID})
		}
		data["team"] = []any{""}
		if slices.ContainsFunc(f.Teams, func(t pheiTeam) bool { return t.ID == f.Team }) {
			data["team"] = []any{f.Team}
		}
		children = append(children, c.add(map[string]any{"id": "team", "component": "ChoicePicker",
			"label": "Team (the session works with the team's other agents through phei)", "displayStyle": "chips",
			"variant": "mutuallyExclusive", "options": opts, "value": path("/team")}))
	}
	if f.TeamGone {
		children = append(children, c.add(text("team_gone", "The team chosen before does not include "+named(chosen)+": the session starts without a team.", true)))
	}
	// 3. Where: a folder for a new session, or an earlier session to continue.
	data["folderPick"] = []any{""}
	folderOpts := []map[string]any{{"label": "The agent's working folder", "value": ""}}
	for _, fc := range f.Folders {
		label := fc.Path
		if fc.Recent {
			label += " · recent"
		}
		folderOpts = append(folderOpts, map[string]any{"label": label, "value": fc.Path})
	}
	// The search takes a path too: one that is not in the list becomes the
	// folder (typedValues).
	folderPick := c.add(map[string]any{"id": "folder_pick", "component": "ChoicePicker", "label": "Folder",
		"variant": "mutuallyExclusive", "options": folderOpts, "value": path("/folderPick"), "filterable": true,
		"@metadata": typedValues("Search, or type a path: /home/…/src/…")})
	ctx := func(mode string) map[string]any {
		m := map[string]any{"agent": path("/agent"), "folderPick": path("/folderPick"), "prompt": path("/prompt")}
		for _, k := range []string{"resume", "team"} { // only the fields the form has
			if _, ok := data[k]; ok {
				m[k] = path("/" + k)
			}
		}
		if f.Options {
			m["model"], m["permissionMode"], m["effort"] = path("/model"), path("/permissionMode"), path("/effort")
		}
		if f.AddDirs {
			m["addDirs"] = path("/addDirs")
		}
		if mode != "" {
			m["mode"] = mode
		}
		return m
	}
	var sessionOpts []map[string]any
	now := time.Now()
	for _, p := range f.Past {
		sessionOpts = append(sessionOpts, map[string]any{"label": p.label(now), "value": p.Agent + "/" + p.ID})
	}
	var buttons []string
	switch {
	case f.Tabs && len(f.Past) > 0:
		// Each tab has its own button: only the shown tab's reaches the footer.
		data["resume"] = []any{sessionOpts[0]["value"]}
		start := c.add(map[string]any{"id": "start_row", "component": "Row",
			"children": []string{button(&c, "start", "Start session", "start", true, ctx("new"))}})
		resume := c.add(map[string]any{"id": "resume", "component": "ChoicePicker", "label": "Earlier session (claude --resume, in its own folder)",
			"variant": "mutuallyExclusive", "options": sessionOpts, "value": path("/resume"), "filterable": len(sessionOpts) > 5})
		cont := c.add(map[string]any{"id": "continue_row", "component": "Row",
			"children": []string{button(&c, "continue", "Continue session", "start", true, ctx("resume"))}})
		newTab := c.add(map[string]any{"id": "new_tab", "component": "Column", "children": []string{folderPick, start}})
		oldTab := c.add(map[string]any{"id": "continue_tab", "component": "Column", "children": []string{resume, cont}})
		children = append(children, c.add(map[string]any{"id": "where", "component": "Tabs",
			"tabs": []map[string]any{{"title": "New session", "child": newTab}, {"title": "Continue earlier", "child": oldTab}}}))
	default:
		children = append(children, folderPick)
		if len(f.Past) > 0 {
			data["resume"] = []any{""}
			opts := append([]map[string]any{{"label": "No, a new session", "value": ""}}, sessionOpts...)
			children = append(children, c.add(map[string]any{"id": "resume", "component": "ChoicePicker",
				"label":   "Or continue an earlier session of " + named(chosen) + " (claude --resume, in its own folder; the folder above is not used)",
				"variant": "mutuallyExclusive", "options": opts, "value": path("/resume"), "filterable": len(opts) > 6}))
		}
		buttons = append(buttons, button(&c, "start", "Start session", "start", true, ctx("")))
	}
	// More folders the session may work in, new or continued (claude --add-dir).
	if f.AddDirs {
		var opts []map[string]any
		for _, fc := range f.Folders {
			opts = append(opts, map[string]any{"label": fc.Path, "value": fc.Path})
		}
		// Several: picked from the list, or typed in the search (each path a value).
		data["addDirs"] = []any{}
		children = append(children, c.add(map[string]any{"id": "add_dirs", "component": "ChoicePicker",
			"label": "Also give access to (claude --add-dir)", "variant": "multipleSelection",
			"options": opts, "value": path("/addDirs"), "filterable": true,
			"@metadata": typedValues("Search, or type a path and press Enter")}))
	}
	// 4. What: the first prompt, and claude's options.
	children = append(children, c.add(map[string]any{"id": "prompt", "component": "TextField", "label": "First prompt (optional)",
		"placeholder": "What should the agent do? Ctrl+Enter starts.", "variant": "longText", "value": path("/prompt")}))
	if f.Options {
		for _, o := range []struct {
			id, label string
			list      [][2]string
		}{{"model", "Model", startModels}, {"permissionMode", "Permission mode", startPermissions}, {"effort", "Effort", startEfforts}} {
			data[o.id] = []any{""}
			children = append(children, c.add(map[string]any{"id": o.id, "component": "ChoicePicker", "label": o.label,
				"variant": "mutuallyExclusive", "displayStyle": "chips", "options": choiceOptions(o.list), "value": path("/" + o.id)}))
		}
	} else if f.OptionsOld {
		children = append(children, c.add(text("options_old", "Model, permission mode, effort and more folders can be chosen here once "+named(chosen)+" is recreated (its relay is older).", true)))
	}
	if len(buttons) > 0 {
		children = append(children, c.add(map[string]any{"id": "buttons", "component": "Row", "children": buttons}))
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

// noTmux says why an item can only be dismissed, naming the session (the
// broker logs the same, inbox.go Add).
func noTmux(it *Item, what string) string {
	id := it.SessionID
	if len(id) > 8 {
		id = id[:8]
	}
	if id == "" {
		return "This session does not run in tmux, so " + what + "."
	}
	return fmt.Sprintf("This session (%s, session %s) does not run in tmux, so %s.", it.Agent, id, what)
}
