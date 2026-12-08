package main

import (
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

// The shape of an open point, so the inbox can offer the right control instead
// of a text field for everything: a yes/no question gets Yes and No, a choice
// ("…, or …?") one option per alternative, a note (no question) only a comment.
//
// Agents are asked (agents/managed-CLAUDE.md) to name the options explicitly:
// "- Give k3s more RAM or reserve memory? [more RAM | reserve memory]". The
// heuristics below are for points written without them.

type OpenPoint struct {
	Text    string   `json:"text"`              // the point as shown, without an option list
	Kind    string   `json:"kind"`              // yesno | choice | multi | text | note
	Options []string `json:"options,omitempty"` // yesno, choice and multi (several may be picked)
}

var (
	optionListRe = regexp.MustCompile(`\s*\[([^\[\]]+\|[^\[\]]+)\]\s*\.?\s*$`)
	// A question that starts with an auxiliary verb is answered with yes or no.
	auxStartRe  = regexp.MustCompile(`(?i)^(should|shall|do|does|did|is|are|was|were|can|could|will|would|has|have|may|might|must|need)\b`)
	auxInsideRe = regexp.MustCompile(`(?i)(^|[,;:]\s+|\.\s+)(should|shall|do|does|did|is|are|can|could|will|would|has|have|may|must)\s`)
	// "Should it get X" → "get X": the auxiliary and its subject before an alternative.
	auxSubjectRe = regexp.MustCompile(`(?i)^(should|shall|do|does|did|is|are|can|could|will|would|may|must)\s+(it|they|we|i|you|he|she|this|that|these|those|the\s+\S+|\S+)\s+`)
	orSplitRe    = regexp.MustCompile(`(?i),?\s+or\s+`)
	wantToRe     = regexp.MustCompile(`(?i)^(want|like|prefer)\s+(to\s+)?`)
	sentenceRe   = regexp.MustCompile(`[.!]\s+`)
)

func classifyOpenPoint(item string) OpenPoint {
	item = strings.TrimSpace(item)
	if m := optionListRe.FindStringSubmatchIndex(item); m != nil {
		var opts []string
		for _, o := range strings.Split(item[m[2]:m[3]], "|") {
			if o = strings.TrimSpace(o); o != "" {
				opts = append(opts, o)
			}
		}
		if len(opts) >= 2 {
			kind := "choice"
			if len(opts) == 2 && strings.EqualFold(opts[0], "yes") && strings.EqualFold(opts[1], "no") {
				kind, opts = "yesno", []string{"Yes", "No"}
			}
			return OpenPoint{Text: strings.TrimSpace(item[:m[0]]), Kind: kind, Options: capitalizeAll(opts)}
		}
	}
	q := strings.LastIndex(item, "?")
	if q < 0 {
		return OpenPoint{Text: item, Kind: "note"}
	}
	// The question is the last sentence before the question mark.
	question := item[:q]
	if locs := sentenceRe.FindAllStringIndex(question, -1); len(locs) > 0 {
		question = question[locs[len(locs)-1][1]:]
	}
	if opts := alternatives(question); len(opts) >= 2 {
		return OpenPoint{Text: item, Kind: "choice", Options: opts}
	}
	if auxStartRe.MatchString(question) || auxInsideRe.MatchString(question) {
		return OpenPoint{Text: item, Kind: "yesno", Options: []string{"Yes", "No"}}
	}
	return OpenPoint{Text: item, Kind: "text"}
}

// alternatives splits "…: A, or B" / "Should it get A, or B" into its options.
func alternatives(question string) []string {
	part := question
	if i := strings.LastIndex(part, ":"); i >= 0 {
		part = part[i+1:]
	}
	if !orSplitRe.MatchString(part) {
		return nil
	}
	// "A, or B / C": "or" separates the alternatives, a spaced slash too
	// (an unspaced one, as in "build/push", belongs to the words).
	var raw []string
	for _, o := range orSplitRe.Split(part, -1) {
		raw = append(raw, strings.Split(o, " / ")...)
	}
	if len(raw) < 2 || len(raw) > 5 {
		return nil
	}
	var opts []string
	for _, o := range raw {
		o = strings.NewReplacer("`", "", "**", "", "__", "").Replace(o)
		// "Shall I commit …" → "commit …", "do you want to build …" → "build …"
		o = auxSubjectRe.ReplaceAllString(strings.TrimSpace(o), "")
		o = wantToRe.ReplaceAllString(o, "")
		o = strings.Trim(strings.TrimSpace(o), ",;.")
		// A long alternative is a sentence, not an option: let the person write.
		if o == "" || utf8.RuneCountInString(o) > 90 {
			return nil
		}
		opts = append(opts, o)
	}
	return capitalizeAll(opts)
}

func capitalizeAll(xs []string) []string {
	out := make([]string, len(xs))
	for i, x := range xs {
		r, n := utf8.DecodeRuneInString(x)
		out[i] = string(unicode.ToUpper(r)) + x[n:]
	}
	return out
}
