package main

import (
	"fmt"
	"math"
	"strings"
	"time"
)

// usageFresh is how old an agent's usage report may be to steer a suggestion.
const usageFresh = 15 * time.Minute

// suggestAgent picks the agent New session starts on: the one with the most
// plan usage left before its reset. Per window, the percent left divided by
// the hours until it resets (capacity about to reset is spent or lost); an
// agent counts by its tightest window. Agents without a fresh report come
// last; with none at all it is the first agent and no note.
func suggestAgent(agents []string, reports map[string]*UsageReport, now time.Time) (string, string) {
	best, bestScore, note := "", -1.0, ""
	for _, a := range agents {
		rep := reports[a]
		if rep == nil || now.Sub(rep.updated) > usageFresh {
			continue
		}
		score, why, ok := math.Inf(1), "", false
		for name, w := range rep.Limits {
			at, err := time.Parse(time.RFC3339, w.ResetsAt)
			if err != nil {
				continue
			}
			left, hours := math.Max(0, 100-w.Utilization), at.Sub(now).Hours()
			if hours <= 0 {
				left = 100 // the window has reset since the report
			}
			if rate := left / math.Max(hours, 0.25); rate < score {
				score, ok = rate, true
				why = fmt.Sprintf("%.0f %% of %s, resets in %s", left, windowLabel(name), untilLabel(at.Sub(now)))
			}
		}
		if ok && score > bestScore {
			best, bestScore, note = a, score, "suggested: most usage left before its reset ("+why+")"
		}
	}
	if best == "" && len(agents) > 0 {
		return agents[0], ""
	}
	return best, note
}

// windowLabel names a plan window briefly: five_hour → "5 h", seven_day → "7 d".
func windowLabel(name string) string {
	switch name {
	case "five_hour":
		return "5 h"
	case "seven_day":
		return "7 d"
	}
	return strings.ReplaceAll(name, "_", " ")
}

// untilLabel is a rough duration: minutes, hours, or days.
func untilLabel(d time.Duration) string {
	switch {
	case d < time.Hour:
		return fmt.Sprintf("%d min", int(math.Max(0, d.Minutes())))
	case d < 24*time.Hour:
		return fmt.Sprintf("%.0f h", d.Hours())
	}
	return fmt.Sprintf("%.0f d", d.Hours()/24)
}
