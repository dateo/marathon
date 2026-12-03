package main

import (
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

func TestLabelAgentOverwritesTheAgentsOwn(t *testing.T) {
	for _, body := range []string{
		`{"Image":"a"}`,
		`{"Image":"a","Labels":null}`,
		`{"Image":"a","labels":{"x":"1","marathon.agent":"claude-9"}}`,
	} {
		out, err := labelAgent([]byte(body), "claude-2")
		if err != nil {
			t.Fatalf("%s: %v", body, err)
		}
		var m map[string]json.RawMessage
		_ = json.Unmarshal(out, &m)
		if _, ok := m["labels"]; ok {
			t.Errorf("%s: the old spelling stayed: %s", body, out)
		}
		var labels map[string]string
		if err := json.Unmarshal(m["Labels"], &labels); err != nil || labels[agentLabel] != "claude-2" {
			t.Errorf("%s: labels %s", body, m["Labels"])
		}
		if strings.Contains(body, `"x"`) && labels["x"] != "1" {
			t.Errorf("%s: lost the agent's own label: %s", body, out)
		}
	}
	for _, body := range []string{`{"Labels":{},"labels":{}}`, `{"Labels":"x"}`} {
		if _, err := labelAgent([]byte(body), "claude-2"); err == nil {
			t.Errorf("%s: no error", body)
		}
	}
}

func TestCreateThroughTheGateCarriesTheLabel(t *testing.T) {
	d, up := newDaemon(t)
	_, gate := newGate(t, up, &fakeAsker{})
	if code, body := send(t, gate, "POST", "/v1.47/containers/create?name=web", "application/json",
		`{"Image":"nginx","Labels":{"marathon.agent":"claude-1"}}`); code != http.StatusCreated {
		t.Fatalf("create: %d %s", code, body)
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	body := d.bodies["POST /v1.47/containers/create?name=web"]
	if !strings.Contains(body, `"marathon.agent":"claude-2"`) || strings.Contains(body, "claude-1") {
		t.Errorf("daemon got %s", body)
	}
}

func frame(stream byte, s string) []byte {
	h := make([]byte, 8)
	h[0] = stream
	binary.BigEndian.PutUint32(h[4:], uint32(len(s)))
	return append(h, s...)
}

func TestDemux(t *testing.T) {
	raw := append(frame(1, "out\n"), frame(2, "err\n")...)
	if got := string(demux(raw)); got != "out\nerr\n" {
		t.Errorf("demux = %q", got)
	}
	if got := string(demux([]byte("plain tty text"))); got != "plain tty text" {
		t.Errorf("tty text = %q", got)
	}
}

// liveDaemon answers the three calls the live view makes.
func liveDaemon(t *testing.T, seen *[]string) *url.URL {
	id := strings.Repeat("a", 64)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		*seen = append(*seen, r.Method+" "+r.URL.Path+"?"+r.URL.RawQuery)
		switch {
		case r.URL.Path == "/containers/json":
			fmt.Fprintf(w, `[{"Id":"%s","Names":["/old"],"Image":"redis","State":"exited","Status":"Exited (0)","Created":100,"Labels":{"marathon.agent":"claude-2"}},
			{"Id":"%s","Names":["/web"],"Image":"nginx","State":"running","Status":"Up 3 minutes","Created":50,"Labels":{"marathon.agent":"claude-2"},
			 "Ports":[{"PrivatePort":80,"PublicPort":8080,"Type":"tcp"},{"PrivatePort":80,"PublicPort":8080,"Type":"tcp"}]}]`, strings.Repeat("b", 64), id)
		case r.URL.Path == "/containers/"+id+"/json":
			fmt.Fprintf(w, `{"Id":"%s","Config":{"Tty":false,"Labels":{"marathon.agent":"claude-2"}},"State":{"Running":true}}`, id)
		case r.URL.Path == "/containers/"+strings.Repeat("c", 64)+"/json":
			fmt.Fprintf(w, `{"Id":"%s","Config":{"Labels":{}}}`, strings.Repeat("c", 64))
		case r.URL.Path == "/containers/"+id+"/logs":
			_, _ = w.Write(append(frame(1, "\x1b[32mready\x1b[0m\r\n"), frame(2, "warn\n")...))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	u, _ := url.Parse(srv.URL)
	return u
}

func TestLiveView(t *testing.T) {
	var seen []string
	g := &Gate{Upstream: liveDaemon(t, &seen), Transport: &http.Transport{}}
	srv := httptest.NewServer(g.LiveHandler("live-token"))
	defer srv.Close()
	get := func(path, token string) (int, string) {
		req, _ := http.NewRequest(http.MethodGet, srv.URL+path, nil)
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, string(b)
	}

	if code, _ := get("/live/containers", ""); code != http.StatusUnauthorized {
		t.Errorf("without token: %d", code)
	}
	if code, _ := get("/live/containers", "wrong"); code != http.StatusUnauthorized {
		t.Errorf("wrong token: %d", code)
	}
	if code, _ := get("/containers/json", "live-token"); code != http.StatusNotFound {
		t.Errorf("the Docker API through the live port: %d", code)
	}

	code, body := get("/live/containers?agent=claude-2", "live-token")
	if code != http.StatusOK {
		t.Fatalf("containers: %d %s", code, body)
	}
	var list struct{ Containers []liveContainer }
	_ = json.Unmarshal([]byte(body), &list)
	if len(list.Containers) != 2 || list.Containers[0].Name != "web" || list.Containers[0].Agent != "claude-2" {
		t.Fatalf("running first: %+v", list.Containers)
	}
	if p := list.Containers[0].Ports; len(p) != 1 || p[0] != "8080->80/tcp" {
		t.Errorf("ports %v", p)
	}
	if !strings.Contains(seen[len(seen)-1], url.QueryEscape(`{"label":["marathon.agent=claude-2"]}`)) {
		t.Errorf("filter: %s", seen[len(seen)-1])
	}
	if code, _ := get("/live/containers?agent=claude-2%22,%22x", "live-token"); code != http.StatusBadRequest {
		t.Errorf("odd agent: %d", code)
	}

	code, body = get("/live/logs?id="+strings.Repeat("a", 64), "live-token")
	var logs struct {
		Text    string
		Running bool
	}
	_ = json.Unmarshal([]byte(body), &logs)
	if code != http.StatusOK || logs.Text != "ready\nwarn\n" || !logs.Running {
		t.Errorf("logs: %d %s", code, body)
	}
	if code, _ := get("/live/logs?id="+strings.Repeat("c", 64), "live-token"); code != http.StatusNotFound {
		t.Errorf("a container the gate did not create: %d", code)
	}
	if code, _ := get("/live/logs?id=../../info", "live-token"); code != http.StatusBadRequest {
		t.Errorf("odd id: %d", code)
	}
}
