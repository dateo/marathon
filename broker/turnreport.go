package main

import (
	"strings"
	"sync"
	"unicode/utf8"
)

// report_turn: Claude reports the end of its turn in structured form through the
// agent's `marathon` MCP server (agents/turn-mcp.py), just before it stops. The
// tool only confirms; the broker takes the arguments from the PostToolUse hook
// and builds the finished turn's inbox item from them (summary and open points
// with their options) instead of parsing the "Still open:" list out of the
// reply. Without a report, or with one it cannot use, the reply is parsed as
// before.

const reportTurnTool = "mcp__marathon__report_turn"

const (
	maxReportSummary = 180
	maxReportPoints  = 10
	maxReportOptions = 6
)

type turnReport struct {
	Summary string
	Points  []OpenPoint
}

// turnReports holds each session's report until its turn ends, keyed by
// agent and session: another agent naming the session reaches none of it.
type turnReports struct {
	mu sync.Mutex
	m  map[string]turnReport
}

func turnKey(agent, session string) string { return agent + "\x00" + session }

func (t *turnReports) set(agent, session string, r turnReport) {
	if session == "" {
		return
	}
	session = turnKey(agent, session)
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.m == nil {
		t.m = map[string]turnReport{}
	}
	t.m[session] = r
}

// take returns and forgets the session's report.
func (t *turnReports) take(agent, session string) *turnReport {
	session = turnKey(agent, session)
	t.mu.Lock()
	defer t.mu.Unlock()
	r, ok := t.m[session]
	if !ok {
		return nil
	}
	delete(t.m, session)
	return &r
}

func (t *turnReports) drop(agent, session string) {
	session = turnKey(agent, session)
	t.mu.Lock()
	defer t.mu.Unlock()
	delete(t.m, session)
}

// parseTurnReport checks report_turn's arguments as the tool does; ok is false
// for a report the inbox cannot show.
func parseTurnReport(in map[string]any) (turnReport, bool) {
	summary := strings.TrimSpace(str(in, "summary"))
	if summary == "" || strings.Contains(summary, "\n") || utf8.RuneCountInString(summary) > maxReportSummary {
		return turnReport{}, false
	}
	r := turnReport{Summary: summary}
	raw, _ := in["open_points"].([]any)
	if in["open_points"] != nil && raw == nil || len(raw) > maxReportPoints {
		return turnReport{}, false
	}
	for _, x := range raw {
		p, _ := x.(map[string]any)
		q := strings.TrimSpace(oneLine(str(p, "question")))
		if q == "" {
			return turnReport{}, false
		}
		point := OpenPoint{Text: q, Kind: "text"}
		if m, isBool := p["multi_select"].(bool); p["multi_select"] != nil && !isBool || m && p["options"] == nil {
			return turnReport{}, false
		}
		if p["options"] != nil {
			opts, ok := stringList(p["options"])
			if !ok || len(opts) < 2 || len(opts) > maxReportOptions {
				return turnReport{}, false
			}
			point.Kind, point.Options = "choice", capitalizeAll(opts)
			if multi, _ := p["multi_select"].(bool); multi {
				point.Kind = "multi"
			} else if len(opts) == 2 && strings.EqualFold(opts[0], "yes") && strings.EqualFold(opts[1], "no") {
				point.Kind, point.Options = "yesno", []string{"Yes", "No"}
			}
		}
		r.Points = append(r.Points, point)
	}
	return r, true
}

func stringList(v any) ([]string, bool) {
	xs, ok := v.([]any)
	if !ok {
		return nil, false
	}
	var out []string
	for _, x := range xs {
		s, ok := x.(string)
		if s = strings.TrimSpace(s); !ok || s == "" {
			return nil, false
		}
		out = append(out, s)
	}
	return out, true
}
