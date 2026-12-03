package main

import (
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// Links in stackctl's embedded terminal, found with the rules of the web
// terminal (broker/webui/src/lib/agentlinks.js): URLs that point at an
// agent's own forwarded ports, and absolute file paths. This file only
// finds them; the terminal view draws them.

const (
	defaultAgentCount = 2
	defaultLocalCount = 1
	defaultAgentPorts = 5
	defaultAgentBase  = 8800
	maxAgentPorts     = 10
	agentPortFirst    = 3000
	agentPortStride   = 10
	agentPortLocalGap = 500
	linkTrailingChars = ".,;:)]}'\""
)

// linkConfig is what the finder needs from .env: the broker's public URL and,
// per agent, the container port -> host port map.
type linkConfig struct {
	Base  string
	Ports map[string]map[int]int
}

// linkSpan is one link in a row: cells Start..End (End exclusive) are drawn
// as a hyperlink to URL. Columns index the row's runes (midterm stores one
// rune per cell, wide runes included).
type linkSpan struct {
	Start, End int
	URL        string
}

// agentPortMap is the port formula of port_map in scripts/agents-config.py.
func agentPortMap(agents, local, count, base int) map[string]map[int]int {
	out := map[string]map[int]int{}
	if count <= 0 {
		return out
	}
	add := func(name string, offset int) {
		m := map[int]int{}
		for k := 0; k < count; k++ {
			m[agentPortFirst+k] = offset + k
		}
		out[name] = m
	}
	for n := 0; n < agents; n++ {
		add("claude-"+strconv.Itoa(n+1), base+agentPortStride*n)
	}
	for n := 0; n < local; n++ {
		add("claude-local-"+strconv.Itoa(n+1), base+agentPortLocalGap+agentPortStride*n)
	}
	return out
}

// linkConfigFromEnv reads the settings from .env, with the defaults and the
// leniency of scripts/agents-config.py: a bad number falls back to its
// default, more than 10 ports per agent means no ports.
func linkConfigFromEnv(env *EnvFile) linkConfig {
	cfg := linkConfig{}
	if env == nil {
		return cfg
	}
	num := func(key string, def int) int {
		v, _ := env.Get(key)
		v = strings.TrimSpace(v)
		if v == "" {
			return def
		}
		n, err := strconv.Atoi(v)
		if err != nil || n < 0 {
			return def
		}
		return n
	}
	base, _ := env.Get("BROKER_PUBLIC_URL")
	cfg.Base = strings.TrimRight(strings.TrimSpace(base), "/")
	// the base goes into OSC 8 sequences: anything but printable ASCII means no links
	for _, r := range cfg.Base {
		if r <= 0x20 || r >= 0x7f {
			cfg.Base = ""
			break
		}
	}
	count := num("AGENT_PORTS", defaultAgentPorts)
	if count > maxAgentPorts {
		count = 0
	}
	cfg.Ports = agentPortMap(agentCount(env, agentCountKey), num("LOCAL_AGENT_COUNT", defaultLocalCount), count, num("AGENT_PORT_BASE", defaultAgentBase))
	return cfg
}

var (
	linkURLRe  = regexp.MustCompile(`https?://[^\s<>"'` + "`" + `]+`)
	linkPathRe = regexp.MustCompile(`/(?:[^\s:'"` + "`" + `<>|()\[\]{}]|:[0-9])+`)
	pathLocRe  = regexp.MustCompile(`^(/.*?):([0-9]+)(?::[0-9]+)?$`)
)

func trimLinkTail(s string) string {
	for len(s) > 1 && strings.ContainsRune(linkTrailingChars, rune(s[len(s)-1])) {
		s = s[:len(s)-1]
	}
	return s
}

// findLinks returns the links in one terminal row, left to right, without
// overlap. Without a base URL there are none.
func findLinks(cfg linkConfig, agent string, row []rune) []linkSpan {
	if cfg.Base == "" || len(row) == 0 {
		return nil
	}
	hasSlash := false
	for _, r := range row {
		if r == '/' {
			hasSlash = true
			break
		}
	}
	if !hasSlash { // every URL and path has one
		return nil
	}
	line := string(row)
	// byte offset -> rune index, so spans index row
	idx := make([]int, len(line)+1)
	n := 0
	for b := range line {
		idx[b] = n
		n++
	}
	idx[len(line)] = n
	var out []linkSpan
	var taken [][2]int // byte ranges of every URL, linked or not
	for _, m := range linkURLRe.FindAllStringIndex(line, -1) {
		text := trimLinkTail(line[m[0]:m[1]])
		end := m[0] + len(text)
		taken = append(taken, [2]int{m[0], end})
		if href := agentURLHref(cfg, agent, text); href != "" {
			out = append(out, linkSpan{idx[m[0]], idx[end], href})
		}
	}
	var paths []linkSpan
	for _, m := range linkPathRe.FindAllStringIndex(line, -1) {
		before := byte(' ')
		if m[0] > 0 {
			before = line[m[0]-1]
		}
		if !strings.ContainsRune(" \t('\"", rune(before)) {
			continue
		}
		text := trimLinkTail(line[m[0]:m[1]])
		if strings.HasPrefix(text, "//") {
			continue
		}
		end := m[0] + len(text)
		overlap := false
		for _, t := range taken {
			if m[0] < t[1] && end > t[0] {
				overlap = true
				break
			}
		}
		if overlap {
			continue
		}
		path, ln := text, ""
		if loc := pathLocRe.FindStringSubmatch(text); loc != nil {
			path, ln = loc[1], loc[2]
		}
		href := cfg.Base + "/view.html?agent=" + url.QueryEscape(agent) + "&path=" + url.QueryEscape(path)
		if ln != "" && ln != "0" {
			href += "#L" + ln
		}
		paths = append(paths, linkSpan{idx[m[0]], idx[end], href})
	}
	out = append(out, paths...)
	sort.Slice(out, func(i, j int) bool { return out[i].Start < out[j].Start })
	return out
}

// agentURLHref is the broker URL for a local URL of the agent on a forwarded
// port, or "" to leave it alone.
func agentURLHref(cfg linkConfig, agent, raw string) string {
	// The link goes into an OSC 8 sequence: only printable ASCII is safe there
	// (this also rejects C0 and C1 controls such as ESC, BEL and U+009C).
	for _, r := range raw {
		if r <= 0x20 || r >= 0x7f {
			return ""
		}
	}
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") {
		return ""
	}
	switch strings.ToLower(u.Hostname()) {
	case "localhost", "127.0.0.1", "0.0.0.0", "::1", agent:
	default:
		return ""
	}
	port := 80
	if u.Scheme == "https" {
		port = 443
	}
	if p := u.Port(); p != "" {
		n, err := strconv.Atoi(p)
		if err != nil {
			return ""
		}
		port = n
	}
	host, ok := cfg.Ports[agent][port]
	if !ok {
		return ""
	}
	bu, err := url.Parse(cfg.Base)
	if err != nil || bu.Hostname() == "" {
		return ""
	}
	h := bu.Hostname()
	if strings.Contains(h, ":") {
		h = "[" + h + "]"
	}
	// keep the URL's own path, query and fragment as written
	rest := raw[strings.Index(raw, "//")+2:]
	if i := strings.IndexAny(rest, "/?#"); i >= 0 {
		rest = rest[i:]
	} else {
		rest = ""
	}
	return bu.Scheme + "://" + h + ":" + strconv.Itoa(host) + rest
}
