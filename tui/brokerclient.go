package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"sort"
	"strings"
	"time"
)

// InboxItem mirrors the session-broker's Item (see broker/inbox.go). The TUI
// renders these fields directly; the A2UI surfaces are for the web client.
type InboxItem struct {
	ID          string            `json:"id"`
	Kind        string            `json:"kind"`
	Agent       string            `json:"agent"`
	SessionID   string            `json:"sessionId"`
	Cwd         string            `json:"cwd"`
	Pane        string            `json:"pane"`
	Proc        string            `json:"proc"` // "pid:starttime" of the Claude process
	Created     time.Time         `json:"created"`
	Tool        string            `json:"tool"`
	Summary     string            `json:"summary"`
	Detail      string            `json:"detail"`
	Suggestions []json.RawMessage `json:"suggestions"`
	Questions   []struct {
		Question    string `json:"question"`
		Header      string `json:"header"`
		MultiSelect bool   `json:"multiSelect"`
		Options     []struct {
			Label       string `json:"label"`
			Description string `json:"description"`
		} `json:"options"`
	} `json:"questions"`
	Deadline   *time.Time `json:"deadline"`
	Message    string     `json:"message"`
	OpenItems  []string   `json:"openItems"`
	OpenPoints []struct {
		Text    string   `json:"text"`
		Kind    string   `json:"kind"`
		Options []string `json:"options"`
	} `json:"openPoints"`
	Background int `json:"background"` // background shells still running at the end of the turn
	// dialog: a question on Claude Code's screen before the session starts
	Choices       []string `json:"choices"`
	DefaultChoice string   `json:"defaultChoice"`
	DialogKind    string   `json:"dialogKind"`
	// interrupted: background commands stopped when the session's previous process ended
	Stopped []struct {
		Task        string `json:"task"`
		Description string `json:"description"`
		Output      string `json:"output"`
	} `json:"stopped"`
	// ask: a question from the stack MCP server (ask_user); Message holds the prompt.
	AskKind string `json:"askKind"` // confirm | choice | text | form
	Options []struct {
		ID    string `json:"id"`
		Label string `json:"label"`
	} `json:"options"`
	Fields []struct {
		ID       string   `json:"id"`
		Label    string   `json:"label"`
		Type     string   `json:"type"`
		Enum     []string `json:"enum"`
		Required bool     `json:"required"`
	} `json:"fields"`
	Urgency string          `json:"urgency"`
	Default json.RawMessage `json:"default"`
	// The item's A2UI surface (createSurface messages); stackctl reads the
	// button ids and event names from it.
	A2UI []struct {
		CreateSurface struct {
			Components []struct {
				ID        string `json:"id"`
				Component string `json:"component"`
				Action    struct {
					Event struct {
						Name    string         `json:"name"`
						Context map[string]any `json:"context"`
					} `json:"event"`
				} `json:"action"`
			} `json:"components"`
		} `json:"createSurface"`
	} `json:"a2ui"`
	Status string `json:"status"`
	Error  string `json:"error"`
}

type brokerClient struct {
	base, token string
	http        *http.Client
}

// brokerClient reads the broker address and token from .env. The second
// return value explains why the inbox is not usable yet.
func (m *model) brokerClient() (*brokerClient, string) {
	return newBrokerClient(m.env)
}

func newBrokerClient(env *EnvFile) (*brokerClient, string) {
	if env == nil {
		return nil, "no .env yet"
	}
	get := func(k string) string { v, _ := env.Get(k); return v }
	token := get("BROKER_TOKEN")
	if token == "" || isPlaceholder(token) {
		return nil, "no BROKER_TOKEN yet"
	}
	host := firstNonEmpty(get("BROKER_BIND"), "127.0.0.1")
	if host == "0.0.0.0" || host == "::" {
		host = "127.0.0.1"
	}
	port := firstNonEmpty(get("BROKER_PORT"), "8791")
	return &brokerClient{base: "http://" + net.JoinHostPort(host, port), token: token,
		http: &http.Client{Timeout: 40 * time.Second}}, ""
}

func (c *brokerClient) do(ctx context.Context, method, path string, body any, out any) error {
	var rd *bytes.Reader
	if body != nil {
		raw, _ := json.Marshal(body)
		rd = bytes.NewReader(raw)
	} else {
		rd = bytes.NewReader(nil)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.base+path, rd)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+c.token)
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.http.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		var e struct {
			Error string `json:"error"`
		}
		_ = json.NewDecoder(resp.Body).Decode(&e)
		if e.Error == "" {
			e.Error = resp.Status
		}
		return fmt.Errorf("%s", e.Error)
	}
	if out != nil {
		return json.NewDecoder(resp.Body).Decode(out)
	}
	return nil
}

// Inbox long-polls: it returns when the inbox version differs from since, or
// after wait seconds.
func (c *brokerClient) Inbox(ctx context.Context, since int64, wait int) ([]InboxItem, int64, error) {
	var out struct {
		Version int64       `json:"version"`
		Items   []InboxItem `json:"items"`
	}
	err := c.do(ctx, http.MethodGet, fmt.Sprintf("/api/inbox?since=%d&wait=%d", since, wait), nil, &out)
	return out.Items, out.Version, err
}

// Action sends an A2UI action message, the same one the web renderer sends:
// the event name and component id of the surface's button for this action
// (name is the action without its kind, e.g. "allow" for "permission.allow").
func (c *brokerClient) Action(ctx context.Context, item InboxItem, name string, context map[string]any) error {
	event, source := item.button(name, context)
	msg := map[string]any{"version": "1.0", "action": map[string]any{
		"name": event, "surfaceId": item.ID, "sourceComponentId": source,
		"timestamp": time.Now().UTC().Format(time.RFC3339), "context": context}}
	return c.do(ctx, http.MethodPost, "/api/action", msg, nil)
}

// button finds the surface's button for an action. Several buttons can send the
// same event (Yes and No both send ask.answer); then the one whose literal
// context matches wins. Without a surface (an older broker) the plain name is used.
func (it InboxItem) button(name string, context map[string]any) (event, id string) {
	want := it.Kind + "." + name
	for _, m := range it.A2UI {
		for _, comp := range m.CreateSurface.Components {
			ev := comp.Action.Event
			if comp.Component != "Button" || (ev.Name != want && ev.Name != name) {
				continue
			}
			match := true
			for k, v := range ev.Context {
				if _, bound := v.(map[string]any); bound {
					continue // a binding: any value
				}
				if fmt.Sprint(context[k]) != fmt.Sprint(v) {
					match = false
				}
			}
			if event == "" || match {
				event, id = ev.Name, comp.ID
			}
			if match {
				return event, id
			}
		}
	}
	if event == "" {
		return name, name
	}
	return event, id
}

// ---- interface picker ----------------------------------------------------------

type bindChoice struct {
	addr, label string
	iface       string     // interface name, empty for loopback and "all"
	network     *net.IPNet // the interface's network, for hints on allowed clients
}

// 100.64.0.0/10 (carrier-grade NAT) is what Tailscale and similar overlay VPNs use.
var cgnat = &net.IPNet{IP: net.IPv4(100, 64, 0, 0), Mask: net.CIDRMask(10, 32)}

// bindChoices lists the host's IPv4 addresses, loopback first, then "all".
func bindChoices() []bindChoice {
	out := []bindChoice{{addr: "127.0.0.1", label: "Loopback: this machine only (recommended)"}}
	ifaces, _ := net.Interfaces()
	sort.Slice(ifaces, func(i, j int) bool { return ifaces[i].Name < ifaces[j].Name })
	for _, ifc := range ifaces {
		if ifc.Flags&net.FlagUp == 0 || ifc.Flags&net.FlagLoopback != 0 {
			continue
		}
		addrs, _ := ifc.Addrs()
		for _, a := range addrs {
			ipn, ok := a.(*net.IPNet)
			if !ok || ipn.IP.To4() == nil {
				continue
			}
			// Container/VM bridges are never what a phone or laptop connects to.
			if strings.HasPrefix(ifc.Name, "docker") || strings.HasPrefix(ifc.Name, "br-") ||
				strings.HasPrefix(ifc.Name, "veth") || strings.HasPrefix(ifc.Name, "virbr") {
				continue
			}
			kind := "network interface"
			switch {
			case strings.HasPrefix(ifc.Name, "tailscale"), strings.HasPrefix(ifc.Name, "wg"),
				strings.HasPrefix(ifc.Name, "tun"), cgnat.Contains(ipn.IP):
				kind = "VPN"
			case ipn.IP.IsPrivate():
				kind = "LAN"
			}
			network := &net.IPNet{IP: ipn.IP.Mask(ipn.Mask), Mask: ipn.Mask}
			out = append(out, bindChoice{addr: ipn.IP.String(), label: fmt.Sprintf("%s, network %s (%s)", ifc.Name, network, kind),
				iface: ifc.Name, network: network})
		}
	}
	return append(out, bindChoice{addr: "0.0.0.0", label: "All interfaces: anyone who can reach this machine"})
}
