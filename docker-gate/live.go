package main

// The live view for the web UI (through the session broker): the agents'
// containers and the end of their logs. A separate listener from the agents'
// API, for the broker only, with DOCKER_GATE_TOKEN. It only reads: it lists
// the containers the gate labelled at create (agentLabel) and the logs of
// one of them, and never forwards anything else to dind.

import (
	"bytes"
	"context"
	"crypto/subtle"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

// agentLabel names the agent that created a container. The gate sets it on
// every create it forwards, over whatever the agent wrote there.
const agentLabel = "marathon.agent"

// labelAgent returns a create body with Labels[agentLabel] set to agent.
func labelAgent(body []byte, agent string) ([]byte, error) {
	m, err := decodeMap(body)
	if err != nil {
		return nil, err
	}
	key := ""
	for k := range m {
		if strings.EqualFold(k, "Labels") {
			if key != "" {
				return nil, errors.New("Labels is given twice in different spellings")
			}
			key = k
		}
	}
	labels := map[string]any{}
	if key != "" {
		switch v := m[key].(type) {
		case map[string]any:
			labels = v
		case nil:
		default:
			return nil, errors.New("Labels must be an object")
		}
		delete(m, key)
	}
	labels[agentLabel] = agent
	m["Labels"] = labels
	return json.Marshal(m)
}

// liveContainer is a container as the web UI shows it.
type liveContainer struct {
	ID      string    `json:"id"`
	Name    string    `json:"name"`
	Image   string    `json:"image"`
	State   string    `json:"state"`
	Status  string    `json:"status"`
	Agent   string    `json:"agent"`
	Created time.Time `json:"created"`
	Ports   []string  `json:"ports,omitempty"`
}

var (
	liveRef   = regexp.MustCompile(`^[0-9a-f]{12,64}$`)
	liveAgent = regexp.MustCompile(`^claude-\d{1,4}$`)
)

// ansi matches terminal escapes, which the logs view shows as plain text.
var ansi = regexp.MustCompile(`\x1b\[[0-9;?]*[ -/]*[@-~]|\x1b\][^\x07\x1b]*(\x07|\x1b\\)|\x1b[@-Z\\-_]`)

// LiveHandler serves /live/containers and /live/logs to the holder of token.
func (g *Gate) LiveHandler(token string) http.Handler {
	g.init()
	mux := http.NewServeMux()
	mux.HandleFunc("GET /live/containers", g.liveContainers)
	mux.HandleFunc("GET /live/logs", g.liveLogs)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
		if token == "" || !ok || subtle.ConstantTimeCompare([]byte(got), []byte(token)) != 1 {
			writeError(w, http.StatusUnauthorized, "bad token")
			return
		}
		mux.ServeHTTP(w, r)
	})
}

// daemon sends a GET to dind and returns its answer when it is 200.
func (g *Gate) daemon(ctx context.Context, path string, q url.Values) (*http.Response, error) {
	u := *g.Upstream
	u.Path = strings.TrimSuffix(u.Path, "/") + path
	u.RawPath, u.RawQuery = "", q.Encode()
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		cancel()
		return nil, err
	}
	resp, err := g.transport().RoundTrip(req)
	if err != nil {
		cancel()
		return nil, errors.New("the daemon did not answer")
	}
	if resp.StatusCode != http.StatusOK {
		resp.Body.Close()
		cancel()
		if resp.StatusCode == http.StatusNotFound {
			return nil, errNotFound
		}
		return nil, fmt.Errorf("the daemon answered %d", resp.StatusCode)
	}
	resp.Body = cancelOnClose{resp.Body, cancel}
	return resp, nil
}

var errNotFound = errors.New("no such container")

type cancelOnClose struct {
	io.ReadCloser
	cancel context.CancelFunc
}

func (c cancelOnClose) Close() error { err := c.ReadCloser.Close(); c.cancel(); return err }

// liveContainers: GET /live/containers[?agent=claude-2], the containers the
// gate created for the agents (or for one), running ones first.
func (g *Gate) liveContainers(w http.ResponseWriter, r *http.Request) {
	filter := agentLabel
	if a := r.URL.Query().Get("agent"); a != "" {
		if !liveAgent.MatchString(a) {
			writeError(w, http.StatusBadRequest, "agent is invalid")
			return
		}
		filter += "=" + a
	}
	f, _ := json.Marshal(map[string][]string{"label": {filter}})
	resp, err := g.daemon(r.Context(), "/containers/json", url.Values{"all": {"1"}, "filters": {string(f)}})
	if err != nil {
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	defer resp.Body.Close()
	var list []struct {
		Id, Image, State, Status string
		Names                    []string
		Created                  int64
		Labels                   map[string]string
		Ports                    []struct {
			PrivatePort, PublicPort int
			Type                    string
		}
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxBody)).Decode(&list); err != nil {
		writeError(w, http.StatusBadGateway, "unreadable answer from the daemon")
		return
	}
	out := make([]liveContainer, 0, len(list))
	for _, c := range list {
		lc := liveContainer{ID: c.Id, Image: c.Image, State: c.State, Status: c.Status, Agent: c.Labels[agentLabel],
			Created: time.Unix(c.Created, 0).UTC()}
		if len(c.Names) > 0 {
			lc.Name = strings.TrimPrefix(c.Names[0], "/")
		}
		seen := map[string]bool{}
		for _, p := range c.Ports {
			s := fmt.Sprintf("%d/%s", p.PrivatePort, p.Type)
			if p.PublicPort != 0 {
				s = fmt.Sprintf("%d->%s", p.PublicPort, s)
			}
			if !seen[s] {
				seen[s] = true
				lc.Ports = append(lc.Ports, s)
			}
		}
		out = append(out, lc)
	}
	sort.SliceStable(out, func(i, j int) bool {
		if (out[i].State == "running") != (out[j].State == "running") {
			return out[i].State == "running"
		}
		return out[i].Created.After(out[j].Created)
	})
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	_ = json.NewEncoder(w).Encode(map[string]any{"containers": out})
}

// liveLogs: GET /live/logs?id=<id>&lines=200, the end of a container's
// output (stdout and stderr), cleaned of terminal escapes. Only containers
// the gate labelled: the gate does not show what it did not create.
func (g *Gate) liveLogs(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	id := q.Get("id")
	if !liveRef.MatchString(id) {
		writeError(w, http.StatusBadRequest, "id must be a container ID")
		return
	}
	lines, _ := strconv.Atoi(q.Get("lines"))
	if lines <= 0 || lines > 2000 {
		lines = 200
	}
	resp, err := g.daemon(r.Context(), "/containers/"+id+"/json", nil)
	if err != nil {
		code := http.StatusBadGateway
		if errors.Is(err, errNotFound) {
			code = http.StatusNotFound
		}
		writeError(w, code, err.Error())
		return
	}
	var c struct {
		Id     string
		Config struct {
			Tty    bool
			Labels map[string]string
		}
		State struct{ Running bool }
	}
	err = json.NewDecoder(io.LimitReader(resp.Body, maxBody)).Decode(&c)
	resp.Body.Close()
	if err != nil || !fullID.MatchString(c.Id) {
		writeError(w, http.StatusBadGateway, "unreadable answer from the daemon")
		return
	}
	if c.Config.Labels[agentLabel] == "" {
		writeError(w, http.StatusNotFound, "no such container")
		return
	}
	resp, err = g.daemon(r.Context(), "/containers/"+c.Id+"/logs",
		url.Values{"stdout": {"1"}, "stderr": {"1"}, "tail": {strconv.Itoa(lines)}})
	if err != nil {
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if !c.Config.Tty {
		raw = demux(raw)
	}
	text := ansi.ReplaceAllString(strings.ToValidUTF8(string(raw), "�"), "")
	text = strings.ReplaceAll(text, "\r\n", "\n")
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	_ = json.NewEncoder(w).Encode(map[string]any{"text": text, "running": c.State.Running, "agent": c.Config.Labels[agentLabel]})
}

// demux joins the frames of Docker's multiplexed log stream (an 8-byte
// header: stream, 3 zero bytes, big-endian length). A stream that does not
// look like one is returned as it is.
func demux(raw []byte) []byte {
	var out bytes.Buffer
	for rest := raw; len(rest) > 0; {
		if len(rest) < 8 || rest[0] > 2 || rest[1] != 0 || rest[2] != 0 || rest[3] != 0 {
			if out.Len() == 0 {
				return raw
			}
			out.Write(rest)
			break
		}
		n := int(binary.BigEndian.Uint32(rest[4:8]))
		rest = rest[8:]
		if n > len(rest) {
			n = len(rest)
		}
		out.Write(rest[:n])
		rest = rest[n:]
	}
	return out.Bytes()
}
