package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
)

// The agents' forwarded ports: the broker listens on each host port and proxies
// to the agent's container port, behind the web UI's sign-in and access list.
// scripts/agents-config.py writes AGENT_PORT_MAP and publishes the host ports.

// stackAgentRe is the set of agent names the stack creates (tui's termAgentRe).
var stackAgentRe = regexp.MustCompile(`^claude-(local-)?[0-9]+$`)

type portForward struct {
	Agent      string
	Port, Host int // container port (0: a spare slot, see spareSlots), host port
}

// parsePortMap reads "claude-1:3000=8800,claude-1:3001=8801": agent, container
// port, host port. "claude-1:*=8805" is a spare slot: a host port the broker
// lends to whatever agent port a link names (spareSlots). A host port in
// reserved (the broker's own) is refused.
func parsePortMap(s string, reserved ...int) ([]portForward, error) {
	var out []portForward
	seen := map[int]bool{}
	for _, item := range strings.Split(s, ",") {
		if item = strings.TrimSpace(item); item == "" {
			continue
		}
		left, hostStr, ok := strings.Cut(item, "=")
		agent, portStr, ok2 := strings.Cut(left, ":")
		if !ok || !ok2 || !stackAgentRe.MatchString(agent) {
			return nil, fmt.Errorf("%q: want <agent>:<port>=<host port>", item)
		}
		port, err1 := strconv.Atoi(portStr)
		if portStr == "*" {
			port, err1 = 0, nil
		} else if port < 1 {
			err1 = errors.New("port")
		}
		host, err2 := strconv.Atoi(hostStr)
		if err1 != nil || err2 != nil || port > 65535 || host < 1 || host > 65535 {
			return nil, fmt.Errorf("%q: ports must be 1 to 65535", item)
		}
		if slices.Contains(reserved, host) {
			return nil, fmt.Errorf("%q: host port %d is the broker's own", item, host)
		}
		if seen[host] {
			return nil, fmt.Errorf("%q: host port %d is used twice", item, host)
		}
		seen[host] = true
		out = append(out, portForward{agent, port, host})
	}
	return out, nil
}

// startPortProxies listens on every forwarded host port. A port that cannot be
// opened is logged and skipped; the broker keeps running.
func (b *Broker) startPortProxies() {
	for _, f := range b.ports {
		go func() {
			if err := listen(":"+strconv.Itoa(f.Host), b.portProxy(f)); err != nil {
				log.Printf("agent port %d (%s:%d): %v", f.Host, f.Agent, f.Port, err)
			}
		}()
	}
}

// portProxy serves one forwarded port. The agent's app sees the request as it
// is, except for the broker's own cookies, and its response is passed through
// unchanged (no UI security headers) except for a Set-Cookie that would
// overwrite them.
func (b *Broker) portProxy(f portForward) http.Handler {
	type targetKey struct{}
	rp := &httputil.ReverseProxy{
		Rewrite: func(pr *httputil.ProxyRequest) {
			pr.SetURL(pr.In.Context().Value(targetKey{}).(*url.URL))
			pr.Out.Host = pr.In.Host // the app sees the address the user typed
			pr.SetXForwarded()
			stripBrokerCookies(pr.Out.Header)
		},
		ModifyResponse: func(resp *http.Response) error {
			if vals := resp.Header.Values("Set-Cookie"); len(vals) > 0 {
				resp.Header.Del("Set-Cookie")
				for _, v := range vals {
					if name, _, _ := strings.Cut(v, "="); !isBrokerCookie(strings.TrimSpace(name)) {
						resp.Header.Add("Set-Cookie", v)
					}
				}
			}
			return nil
		},
		ErrorHandler: func(w http.ResponseWriter, r *http.Request, err error) {
			to := f
			if f.Port == 0 {
				to.Port, _ = b.spare.target(f.Host)
			}
			log.Printf("agent port %d (%s:%d): %v", f.Host, to.Agent, to.Port, err)
			var oe *net.OpError
			if errors.As(err, &oe) && oe.Op == "dial" {
				writeError(w, r, portDownPage(to))
				return
			}
			http.Error(w, "bad gateway", http.StatusBadGateway)
		},
	}
	proxy := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !b.validSession(r) {
			writeError(w, r, portSignInPage(webUIURL(r)))
			return
		}
		to := f
		if f.Port == 0 {
			port, ok := b.spare.target(f.Host)
			if !ok {
				writeError(w, r, spareFreePage(f))
				return
			}
			to.Port = port
		}
		target := "http://" + net.JoinHostPort(to.Agent, strconv.Itoa(to.Port))
		if b.portTarget != nil {
			target = b.portTarget(to)
		}
		u, err := url.Parse(target)
		if err != nil {
			log.Printf("agent port %d: bad target %q: %v", f.Host, target, err)
			http.NotFound(w, r)
			return
		}
		rp.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), targetKey{}, u)))
	})
	return b.restrictAll(proxy)
}

func isBrokerCookie(name string) bool { return name == cookieName || name == oidcStateCookie }

// stripBrokerCookies removes the broker's session and sign-in cookies from the
// Cookie header, so the agent's app never sees them.
func stripBrokerCookies(h http.Header) {
	var keep []string
	for _, line := range h.Values("Cookie") {
		for _, part := range strings.Split(line, ";") {
			part = strings.TrimSpace(part)
			name, _, _ := strings.Cut(part, "=")
			if part != "" && !isBrokerCookie(name) {
				keep = append(keep, part)
			}
		}
	}
	h.Del("Cookie")
	if len(keep) > 0 {
		h.Set("Cookie", strings.Join(keep, "; "))
	}
}

// webUIURL is BROKER_PUBLIC_URL when set, else the web UI on the host the
// request came to, on BROKER_PORT.
func webUIURL(r *http.Request) string {
	if u := strings.TrimSpace(env("BROKER_PUBLIC_URL", "")); u != "" {
		return u
	}
	return hostPortURL(r, env("BROKER_PORT", "8791")) + "/"
}

// hostPortURL is scheme://host:port for a port of this machine as the user
// reaches it: the scheme and host of BROKER_PUBLIC_URL when set, else http and
// the host the request came to.
func hostPortURL(r *http.Request, port string) string {
	scheme, host := "http", r.Host
	if u, err := url.Parse(strings.TrimSpace(env("BROKER_PUBLIC_URL", ""))); err == nil && u.Scheme != "" && u.Hostname() != "" {
		scheme, host = u.Scheme, u.Hostname()
	} else if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	return scheme + "://" + net.JoinHostPort(strings.Trim(host, "[]"), port)
}

// handlePorts lists the forwarded ports by agent, for the web UI.
func (b *Broker) handlePorts(w http.ResponseWriter, r *http.Request) {
	type entry struct {
		Port int `json:"port"`
		Host int `json:"host"`
	}
	agents := map[string][]entry{}
	for _, f := range b.ports {
		if f.Port == 0 {
			continue // a spare slot; /port-link lends it
		}
		agents[f.Agent] = append(agents[f.Agent], entry{f.Port, f.Host})
	}
	for _, list := range agents {
		sort.Slice(list, func(i, j int) bool { return list[i].Host < list[j].Host })
	}
	writeJSON(w, http.StatusOK, map[string]any{"agents": agents})
}
