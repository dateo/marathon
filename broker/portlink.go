package main

import (
	"net"
	"net/http"
	"net/url"
	"strconv"
	"sync"
	"time"
)

// Links to an agent's own server ("http://localhost:8080/" in a chat message)
// become addresses the user's browser can reach. A forwarded port (3000 and
// up) has its host port already; any other port borrows one of the agent's
// spare slots (the rest of its block of ten host ports) for as long as the
// broker runs:
//
//	browser → GET /port-link?agent=claude-1&url=http://localhost:8080/x
//	        → 302 http://<UI host>:8805/x → spare slot 8805 → claude-1:8080

// spareSlots is which agent port each spare host port lends itself to.
type spareSlots struct {
	mu    sync.Mutex
	lent  map[int]spareLoan // host port → loan
	clock func() time.Time  // test hook; nil: time.Now
}

type spareLoan struct {
	port int       // the agent's container port
	used time.Time // last time a link asked for it
}

func (s *spareSlots) now() time.Time {
	if s.clock != nil {
		return s.clock()
	}
	return time.Now()
}

// target is the agent port a spare host port lends itself to now.
func (s *spareSlots) target(host int) (int, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	l, ok := s.lent[host]
	return l.port, ok
}

// lend gives port a host port from slots (one agent's spare slots, in order):
// the one that already serves it, else a free one, else the one whose link
// was asked for longest ago. 0 when the agent has no spare slots.
func (s *spareSlots) lend(slots []int, port int) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.lent == nil {
		s.lent = map[int]spareLoan{}
	}
	pick, free, oldest := 0, 0, 0
	for _, h := range slots {
		l, ok := s.lent[h]
		switch {
		case ok && l.port == port:
			pick = h
		case !ok && free == 0:
			free = h
		case ok && (oldest == 0 || l.used.Before(s.lent[oldest].used)):
			oldest = h
		}
	}
	if pick == 0 {
		pick = free
	}
	if pick == 0 {
		pick = oldest
	}
	if pick != 0 {
		s.lent[pick] = spareLoan{port, s.now()}
	}
	return pick
}

// handlePortLink sends the browser from an agent's local URL to the host port
// that reaches it.
func (b *Broker) handlePortLink(w http.ResponseWriter, r *http.Request) {
	agent := r.URL.Query().Get("agent")
	u, err := url.Parse(r.URL.Query().Get("url"))
	if !stackAgentRe.MatchString(agent) || err != nil || (u.Scheme != "http" && u.Scheme != "https") ||
		!(localHost(u.Hostname()) || u.Hostname() == agent) {
		fail(w, http.StatusBadRequest, "want ?agent=claude-N&url=http://localhost:<port>/…")
		return
	}
	port, err := strconv.Atoi(u.Port())
	if u.Port() == "" {
		port, err = map[string]int{"http": 80, "https": 443}[u.Scheme], nil
	}
	if err != nil || port < 1 || port > 65535 {
		fail(w, http.StatusBadRequest, "bad port in "+u.String())
		return
	}
	host := 0
	var slots []int
	for _, f := range b.ports {
		switch {
		case f.Agent != agent:
		case f.Port == port:
			host = f.Host
		case f.Port == 0:
			slots = append(slots, f.Host)
		}
	}
	if host == 0 {
		host = b.spare.lend(slots, port)
	}
	if host == 0 {
		fail(w, http.StatusConflict, agent+" has no host port for its port "+strconv.Itoa(port)+": agent ports are off (AGENT_PORTS=0) or all forwarded")
		return
	}
	to := hostPortURL(r, strconv.Itoa(host)) + u.EscapedPath()
	if u.RawQuery != "" {
		to += "?" + u.RawQuery
	}
	if u.Fragment != "" {
		to += "#" + u.EscapedFragment()
	}
	http.Redirect(w, r, to, http.StatusFound)
}

// localHost: the name an agent uses for its own container.
func localHost(h string) bool {
	if h == "localhost" || h == "0.0.0.0" {
		return true
	}
	ip := net.ParseIP(h)
	return ip != nil && ip.IsLoopback()
}

// spareFreePage is a spare slot's answer before a link lent it out.
func spareFreePage(f portForward) errorPage {
	return errorPage{Code: http.StatusNotFound, Name: "Not lent out", Icon: "search", Tone: "warning",
		Title: "This port is not connected to an app",
		What:  "Port " + strconv.Itoa(f.Host) + " is one of " + f.Agent + "'s spare ports. It reaches an app only after you open that app's link in the web UI, and it forgets the app when the broker restarts.",
		Todo:  "Open the link from the agent's message in the web UI again."}
}
