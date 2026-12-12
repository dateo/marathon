package main

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// fakeDaemon stands in for dind: it records every request and keeps just
// enough container state for create, inspect, rename and remove.
type fakeDaemon struct {
	mu         sync.Mutex
	seen       []string
	bodies     map[string]string
	containers map[string]*fakeContainer    // by ID
	execs      map[string]string            // exec ID -> container ID
	networks   map[string]string            // name -> owner label
	volumes    map[string]map[string]string // name -> labels
	images     map[string]*fakeImage        // by ID
	grpcTag    string                       // a /grpc request makes an image with this tag
	n          int
}

type fakeImage struct {
	tags    []string
	digests []string
}

type fakeContainer struct {
	id, name    string
	user        string
	labels      map[string]string
	binds       []string
	mounts      []mount
	volumesFrom []string
	securityOpt []string
	pidMode     string
}

func newDaemon(t *testing.T) (*fakeDaemon, *httptest.Server) {
	t.Helper()
	d := &fakeDaemon{bodies: map[string]string{}, containers: map[string]*fakeContainer{},
		execs: map[string]string{}, networks: map[string]string{"bridge": ""},
		volumes: map[string]map[string]string{}, images: map[string]*fakeImage{}}
	srv := httptest.NewServer(d)
	t.Cleanup(srv.Close)
	return d, srv
}

func (d *fakeDaemon) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	line := r.Method + " " + r.URL.RequestURI()
	d.mu.Lock()
	defer d.mu.Unlock()
	d.seen = append(d.seen, line)
	d.bodies[line] = string(body)

	p := apiVersion.ReplaceAllString(r.URL.Path, "")
	segs := strings.Split(strings.Trim(p, "/"), "/")
	switch {
	case r.Method == http.MethodPost && p == "/containers/create":
		var c struct {
			User       string
			Labels     map[string]string
			HostConfig *hostConfig
		}
		_ = json.Unmarshal(body, &c)
		fc := d.addLocked(r.URL.Query().Get("name"))
		fc.user, fc.labels = c.User, c.Labels
		if h := c.HostConfig; h != nil {
			fc.binds, fc.mounts, fc.volumesFrom, fc.securityOpt, fc.pidMode = h.Binds, h.Mounts, h.VolumesFrom, h.SecurityOpt, h.PidMode
		}
		w.WriteHeader(http.StatusCreated)
		fmt.Fprintf(w, `{"Id":%q,"Warnings":[]}`, fc.id)
	case r.Method == http.MethodGet && len(segs) == 3 && segs[0] == "containers" && segs[2] == "json":
		c := d.findLocked(segs[1])
		if c == nil {
			w.WriteHeader(http.StatusNotFound)
			fmt.Fprintf(w, `{"message":"No such container: %s"}`, segs[1])
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"Id": c.id, "Name": "/" + c.name, "Config": map[string]any{"Image": "a", "User": c.user, "Labels": c.labels},
			"HostConfig": map[string]any{"Binds": c.binds, "Mounts": c.mounts,
				"VolumesFrom": c.volumesFrom, "SecurityOpt": c.securityOpt, "PidMode": c.pidMode},
		})
	case r.Method == http.MethodPost && len(segs) == 3 && segs[0] == "containers" && segs[2] == "exec":
		c := d.findLocked(segs[1])
		if c == nil {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		sum := sha256.Sum256([]byte("exec-" + c.id + fmt.Sprint(len(d.execs))))
		id := hex.EncodeToString(sum[:])
		d.execs[id] = c.id
		w.WriteHeader(http.StatusCreated)
		fmt.Fprintf(w, `{"Id":%q}`, id)
	case r.Method == http.MethodGet && len(segs) == 3 && segs[0] == "exec" && segs[2] == "json":
		cid, found := d.execs[segs[1]]
		if !found {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		fmt.Fprintf(w, `{"ID":%q,"ContainerID":%q}`, segs[1], cid)
	case r.Method == http.MethodPost && p == "/networks/create":
		var n struct {
			Name   string
			Labels map[string]string
		}
		_ = json.Unmarshal(body, &n)
		d.networks[n.Name] = n.Labels[agentLabel]
		w.WriteHeader(http.StatusCreated)
		io.WriteString(w, `{"Id":"n"}`)
	case r.Method == http.MethodGet && len(segs) == 2 && segs[0] == "networks":
		owner, found := d.networks[segs[1]]
		if !found {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"Name": segs[1], "Labels": map[string]string{agentLabel: owner}})
	case r.Method == http.MethodPost && p == "/volumes/create":
		var v struct {
			Name   string
			Labels map[string]string
		}
		_ = json.Unmarshal(body, &v)
		if v.Name == "" {
			d.n++
			v.Name = fmt.Sprintf("anon%d", d.n)
		}
		if _, found := d.volumes[v.Name]; !found {
			d.volumes[v.Name] = v.Labels
		}
		w.WriteHeader(http.StatusCreated)
		_ = json.NewEncoder(w).Encode(map[string]any{"Name": v.Name, "Labels": d.volumes[v.Name]})
	case len(segs) == 2 && segs[0] == "volumes" && (r.Method == http.MethodGet || r.Method == http.MethodDelete):
		labels, found := d.volumes[segs[1]]
		switch {
		case !found:
			w.WriteHeader(http.StatusNotFound)
		case r.Method == http.MethodDelete:
			delete(d.volumes, segs[1])
			w.WriteHeader(http.StatusNoContent)
		default:
			_ = json.NewEncoder(w).Encode(map[string]any{"Name": segs[1], "Labels": labels})
		}
	case r.Method == http.MethodGet && p == "/images/json":
		list := []map[string]any{}
		for id, img := range d.images {
			list = append(list, map[string]any{"Id": id, "RepoTags": img.tags})
		}
		_ = json.NewEncoder(w).Encode(list)
	case r.Method == http.MethodGet && len(segs) >= 3 && segs[0] == "images" && segs[len(segs)-1] == "json":
		id, img := d.findImageLocked(strings.Join(segs[1:len(segs)-1], "/"))
		if img == nil {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"Id": id, "RepoTags": img.tags, "RepoDigests": img.digests})
	case r.Method == http.MethodPost && p == "/images/create":
		q := r.URL.Query()
		if src := q.Get("fromSrc"); src != "" {
			d.addImageLocked(q.Get("repo"))
		} else {
			tag := q.Get("tag")
			if tag == "" {
				tag = "latest"
			}
			_, img := d.addImageLocked(q.Get("fromImage") + ":" + tag)
			img.digests = []string{q.Get("fromImage") + "@sha256:0"}
		}
		io.WriteString(w, `{"status":"done"}`)
	case r.Method == http.MethodPost && p == "/build":
		d.addImageLocked(r.URL.Query()["t"]...)
		io.WriteString(w, `{"stream":"built"}`)
	case r.Method == http.MethodPost && p == "/grpc":
		if d.grpcTag != "" {
			d.addImageLocked(d.grpcTag)
		}
		io.WriteString(w, `{}`)
	case r.Method == http.MethodPost && len(segs) >= 3 && segs[0] == "images" && segs[len(segs)-1] == "tag":
		_, img := d.findImageLocked(strings.Join(segs[1:len(segs)-1], "/"))
		if img == nil {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		tag := r.URL.Query().Get("repo") + ":" + r.URL.Query().Get("tag")
		d.untagLocked(tag)
		img.tags = append(img.tags, tag)
		w.WriteHeader(http.StatusCreated)
	case r.Method == http.MethodDelete && len(segs) >= 2 && segs[0] == "images":
		ref := strings.Join(segs[1:], "/")
		if id, img := d.findImageLocked(ref); img != nil {
			delete(d.images, id)
		}
		io.WriteString(w, `[]`)
	case r.Method == http.MethodDelete && len(segs) == 2 && segs[0] == "containers":
		if c := d.findLocked(segs[1]); c != nil {
			delete(d.containers, c.id)
		}
		w.WriteHeader(http.StatusNoContent)
	case r.Method == http.MethodPost && len(segs) == 3 && segs[0] == "containers" && segs[2] == "rename":
		if c := d.findLocked(segs[1]); c != nil {
			c.name = r.URL.Query().Get("name")
		}
		w.WriteHeader(http.StatusNoContent)
	default:
		io.WriteString(w, `{}`)
	}
}

// add creates a container of the test agent, claude-2, behind the gate's
// back, as if the gate had forgotten approving it (a gate restart).
func (d *fakeDaemon) add(name string) string {
	return d.addFor(name, "claude-2")
}

// addFor creates a container labelled as agent's ("" for no label).
func (d *fakeDaemon) addFor(name, agent string) string {
	d.mu.Lock()
	defer d.mu.Unlock()
	c := d.addLocked(name)
	c.labels = map[string]string{agentLabel: agent}
	if agent == "" {
		c.labels = nil
	}
	return c.id
}

func (d *fakeDaemon) addLocked(name string) *fakeContainer {
	d.n++
	sum := sha256.Sum256([]byte(fmt.Sprintf("%s-%d", name, d.n)))
	c := &fakeContainer{id: hex.EncodeToString(sum[:]), name: name, labels: map[string]string{agentLabel: "claude-2"}}
	d.containers[c.id] = c
	return c
}

func (d *fakeDaemon) findLocked(ref string) *fakeContainer {
	for _, c := range d.containers {
		if c.id == ref || c.name == ref || len(ref) == 12 && strings.HasPrefix(c.id, ref) {
			return c
		}
	}
	return nil
}

// addImage makes an image with tags behind the gate's back (before the gate
// started, or by a build the gate cannot see into) and returns its ID.
func (d *fakeDaemon) addImage(tags ...string) string {
	d.mu.Lock()
	defer d.mu.Unlock()
	id, _ := d.addImageLocked(tags...)
	return id
}

func (d *fakeDaemon) addImageLocked(tags ...string) (string, *fakeImage) {
	d.n++
	sum := sha256.Sum256([]byte(fmt.Sprintf("image-%d", d.n)))
	img := &fakeImage{}
	for _, t := range tags {
		if !strings.Contains(t[strings.LastIndex(t, "/")+1:], ":") {
			t += ":latest"
		}
		d.untagLocked(t)
		img.tags = append(img.tags, t)
	}
	id := "sha256:" + hex.EncodeToString(sum[:])
	d.images[id] = img
	return id, img
}

func (d *fakeDaemon) untagLocked(tag string) {
	for _, img := range d.images {
		for i, t := range img.tags {
			if t == tag {
				img.tags = append(img.tags[:i], img.tags[i+1:]...)
				break
			}
		}
	}
}

func (d *fakeDaemon) findImageLocked(ref string) (string, *fakeImage) {
	for id, img := range d.images {
		if id == ref || id == "sha256:"+ref {
			return id, img
		}
		for _, t := range img.tags {
			if t == ref || t == ref+":latest" {
				return id, img
			}
		}
	}
	return "", nil
}

// saw reports whether the daemon received a request whose "METHOD URI"
// starts with prefix.
func (d *fakeDaemon) saw(prefix string) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	for _, s := range d.seen {
		if strings.HasPrefix(s, prefix) {
			return true
		}
	}
	return false
}

func (d *fakeDaemon) count() int {
	d.mu.Lock()
	defer d.mu.Unlock()
	return len(d.seen)
}

// fakeAsker records the questions; answer decides them (nil allows).
type fakeAsker struct {
	mu     sync.Mutex
	asked  []Request
	answer func(ctx context.Context, q Request) (Decision, error)
}

func (a *fakeAsker) Ask(ctx context.Context, q Request) (Decision, error) {
	a.mu.Lock()
	a.asked = append(a.asked, q)
	a.mu.Unlock()
	if a.answer == nil {
		return Decision{Allow: true}, nil
	}
	return a.answer(ctx, q)
}

func (a *fakeAsker) count() int {
	a.mu.Lock()
	defer a.mu.Unlock()
	return len(a.asked)
}

func (a *fakeAsker) last() Request {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.asked[len(a.asked)-1]
}

func agentLookup(context.Context, string) ([]string, error) {
	return []string{"marathon-claude-2-1.marathon_docker-net."}, nil
}

// newGate puts a gate in front of upstream; roots are the bind roots.
func newGate(t *testing.T, upstream *httptest.Server, asker Asker, roots ...string) (*Gate, *httptest.Server) {
	t.Helper()
	u, err := url.Parse(upstream.URL)
	if err != nil {
		t.Fatal(err)
	}
	g := &Gate{Upstream: u, Transport: &http.Transport{}, Asker: asker,
		Policy: Policy{Roots: roots, User: "1000:1000"}, Wait: 5 * time.Second, Lookup: agentLookup}
	srv := httptest.NewServer(g)
	t.Cleanup(srv.Close)
	return g, srv
}

// send makes one request to the gate and returns the status and body.
func send(t *testing.T, srv *httptest.Server, method, uri, contentType, body string) (int, string) {
	t.Helper()
	req, err := http.NewRequest(method, srv.URL+uri, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	resp, err := srv.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, strings.TrimSpace(string(b))
}

// sendRaw writes a request line verbatim, so that no client cleans or
// re-encodes the path, and returns the status code.
func sendRaw(t *testing.T, srv *httptest.Server, requestLine string) int {
	t.Helper()
	conn, err := net.Dial("tcp", srv.Listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	fmt.Fprintf(conn, "%s\r\nHost: gate\r\nContent-Length: 0\r\n\r\n", requestLine)
	resp, err := http.ReadResponse(bufio.NewReader(conn), nil)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	return resp.StatusCode
}

func TestPassForwards(t *testing.T) {
	d, up := newDaemon(t)
	asker := &fakeAsker{}
	_, gate := newGate(t, up, asker)
	code, _ := send(t, gate, "GET", "/v1.47/containers/json?all=1", "", "")
	if code != http.StatusOK {
		t.Fatalf("status %d", code)
	}
	if !d.saw("GET /v1.47/containers/json?all=1") {
		t.Error("the upstream did not get the request unchanged")
	}
	if asker.count() != 0 {
		t.Error("a pass asked the user")
	}
}

func TestAskAllowForwards(t *testing.T) {
	d, up := newDaemon(t)
	asker := &fakeAsker{}
	_, gate := newGate(t, up, asker)
	code, _ := send(t, gate, "POST", "/images/create?fromImage=alpine&tag=3.20", "", "")
	if code != http.StatusOK {
		t.Fatalf("status %d", code)
	}
	q := asker.last()
	if q.Agent != "claude-2" || q.Action != "pull" || !strings.Contains(q.Summary, "alpine") {
		t.Errorf("asked %+v", q)
	}
	if !d.saw("POST /images/create?fromImage=alpine") {
		t.Error("the approved pull did not reach the upstream")
	}
}

func TestAskDenyRefuses(t *testing.T) {
	d, up := newDaemon(t)
	asker := &fakeAsker{answer: func(context.Context, Request) (Decision, error) {
		return Decision{Allow: false, Message: "not now"}, nil
	}}
	_, gate := newGate(t, up, asker)
	code, body := send(t, gate, "POST", "/images/create?fromImage=alpine", "", "")
	if code != http.StatusForbidden || body != `{"message":"denied: not now"}` {
		t.Errorf("got %d %s", code, body)
	}
	if d.count() != 0 {
		t.Error("a denied request reached the upstream")
	}
}

func TestRefuseWithoutAsking(t *testing.T) {
	d, up := newDaemon(t)
	asker := &fakeAsker{}
	_, gate := newGate(t, up, asker)
	code, body := send(t, gate, "POST", "/containers/create", "application/json", `{"Image":"a","HostConfig":{"Privileged":true}}`)
	if code != http.StatusForbidden || !strings.Contains(body, "Privileged") {
		t.Errorf("got %d %s", code, body)
	}
	code, _ = send(t, gate, "POST", "/plugins/pull", "", "")
	if code != http.StatusForbidden {
		t.Errorf("plugins/pull got %d", code)
	}
	if asker.count() != 0 || d.count() != 0 {
		t.Errorf("asked %d times, upstream saw %d requests", asker.count(), d.count())
	}
}

func TestStartOfApprovedCreatePasses(t *testing.T) {
	d, up := newDaemon(t)
	asker := &fakeAsker{}
	_, gate := newGate(t, up, asker)
	code, body := send(t, gate, "POST", "/v1.47/containers/create?name=web", "application/json", `{"Image":"nginx"}`)
	if code != http.StatusCreated {
		t.Fatalf("create: %d %s", code, body)
	}
	var created struct{ Id string }
	if err := json.Unmarshal([]byte(body), &created); err != nil || len(created.Id) != 64 {
		t.Fatalf("create body %q", body)
	}
	if q := asker.last(); q.Action != "create" || !strings.Contains(q.Summary, "web") {
		t.Errorf("asked %+v", q)
	}

	for _, r := range []struct{ method, uri, body, upstream string }{
		{"POST", "/v1.47/containers/web/start?x=1", "", "/v1.47/containers/" + created.Id + "/start?x=1"},
		{"POST", "/containers/" + created.Id[:12] + "/exec", `{"Cmd":["ls"]}`, "/containers/" + created.Id + "/exec"},
		{"PUT", "/containers/web/archive?path=/tmp", "tar", "/containers/" + created.Id + "/archive?path=/tmp"},
	} {
		if code, body := send(t, gate, r.method, r.uri, "", r.body); code >= 300 {
			t.Errorf("%s %s: %d %s", r.method, r.uri, code, body)
		}
		// A start, an exec and a copy go to the inspected full ID, not the
		// name.
		want := r.uri
		if r.upstream != "" {
			want = r.upstream
		}
		if !d.saw(r.method + " " + want) {
			t.Errorf("%s %s did not reach the upstream as %s", r.method, r.uri, want)
		}
	}
	if asker.count() != 1 {
		t.Errorf("asked %d times, want only the create", asker.count())
	}

	d.add("other")
	send(t, gate, "POST", "/containers/other/start", "", "")
	if asker.count() != 2 || asker.last().Action != "start" {
		t.Errorf("start of an unapproved container did not ask: %+v", asker.asked)
	}
	send(t, gate, "POST", "/containers/other/exec", "", `{"Cmd":["sh"]}`)
	if asker.count() != 3 || asker.last().Action != "exec" || !strings.Contains(asker.last().Summary, "other") {
		t.Errorf("exec into an unapproved container did not ask: %+v", asker.asked)
	}
}

func TestUnknownAgentRefusedWithoutAsking(t *testing.T) {
	lookups := map[string]func(context.Context, string) ([]string, error){
		"local agent": func(context.Context, string) ([]string, error) {
			return []string{"marathon-claude-local-1-1.x."}, nil
		},
		"lookup error": func(context.Context, string) ([]string, error) {
			return nil, errors.New("no such host")
		},
	}
	for name, lookup := range lookups {
		t.Run(name, func(t *testing.T) {
			d, up := newDaemon(t)
			asker := &fakeAsker{}
			g, gate := newGate(t, up, asker)
			g.Lookup = lookup
			for _, uri := range []string{"/containers/json", "/images/create?fromImage=alpine"} {
				method := "GET"
				if strings.HasPrefix(uri, "/images") {
					method = "POST"
				}
				if code, _ := send(t, gate, method, uri, "", ""); code != http.StatusForbidden {
					t.Errorf("%s: status %d", uri, code)
				}
			}
			if asker.count() != 0 || d.count() != 0 {
				t.Error("an unknown caller got through")
			}
		})
	}
}

func TestClientGoneCancelsAsk(t *testing.T) {
	d, up := newDaemon(t)
	started, done := make(chan struct{}), make(chan struct{})
	asker := &fakeAsker{answer: func(ctx context.Context, _ Request) (Decision, error) {
		close(started)
		<-ctx.Done()
		close(done)
		return Decision{}, ctx.Err()
	}}
	_, gate := newGate(t, up, asker)

	ctx, cancel := context.WithCancel(context.Background())
	req, _ := http.NewRequestWithContext(ctx, "POST", gate.URL+"/images/create?fromImage=alpine", nil)
	go func() {
		if resp, err := gate.Client().Do(req); err == nil {
			resp.Body.Close()
		}
	}()
	<-started
	cancel()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("the question was not cancelled when the client went away")
	}
	gate.Close() // waits for the handler to finish
	if d.count() != 0 {
		t.Error("the request reached the upstream after the client left")
	}
}

func TestTimeoutDenies(t *testing.T) {
	d, up := newDaemon(t)
	asker := &fakeAsker{answer: func(ctx context.Context, _ Request) (Decision, error) {
		<-ctx.Done()
		return Decision{}, ctx.Err()
	}}
	g, gate := newGate(t, up, asker)
	g.Wait = 50 * time.Millisecond
	code, body := send(t, gate, "POST", "/images/create?fromImage=alpine", "", "")
	if code != http.StatusForbidden || !strings.Contains(body, "not approved in time") {
		t.Errorf("got %d %s", code, body)
	}
	if d.count() != 0 {
		t.Error("a timed-out request reached the upstream")
	}
}

func TestUpgradeIsProxied(t *testing.T) {
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/grpc" || r.Header.Get("Upgrade") != "h2c" {
			http.Error(w, "want an h2c upgrade of /grpc", http.StatusBadRequest)
			return
		}
		conn, brw, err := w.(http.Hijacker).Hijack()
		if err != nil {
			return
		}
		defer conn.Close()
		brw.WriteString("HTTP/1.1 101 Switching Protocols\r\nConnection: Upgrade\r\nUpgrade: h2c\r\n\r\n")
		brw.Flush()
		buf := make([]byte, 4)
		if _, err := io.ReadFull(brw, buf); err == nil {
			conn.Write(buf)
		}
	}))
	t.Cleanup(up.Close)
	asker := &fakeAsker{}
	_, gate := newGate(t, up, asker)

	conn, err := net.Dial("tcp", gate.Listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	conn.SetDeadline(time.Now().Add(5 * time.Second))
	io.WriteString(conn, "POST /grpc HTTP/1.1\r\nHost: gate\r\nConnection: Upgrade\r\nUpgrade: h2c\r\nContent-Length: 0\r\n\r\n")
	br := bufio.NewReader(conn)
	resp, err := http.ReadResponse(br, nil)
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != http.StatusSwitchingProtocols {
		t.Fatalf("status %d", resp.StatusCode)
	}
	io.WriteString(conn, "ping")
	echo := make([]byte, 4)
	if _, err := io.ReadFull(br, echo); err != nil || string(echo) != "ping" {
		t.Errorf("echo %q, %v", echo, err)
	}
	if asker.count() != 1 || asker.last().Action != "buildkit" {
		t.Errorf("asked %+v", asker.asked)
	}
}

func TestBrokerAsker(t *testing.T) {
	var gotAuth string
	var gotBody map[string]string
	broker := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "POST" || r.URL.Path != "/hook/docker" {
			http.NotFound(w, r)
			return
		}
		gotAuth = r.Header.Get("Authorization")
		json.NewDecoder(r.Body).Decode(&gotBody)
		decision := map[string]any{"behavior": "allow"}
		if gotBody["action"] == "pull" {
			decision = map[string]any{"behavior": "deny", "message": "no"}
		}
		json.NewEncoder(w).Encode(map[string]any{"hookSpecificOutput": map[string]any{
			"hookEventName": "PermissionRequest", "decision": decision}})
	}))
	t.Cleanup(broker.Close)
	a := brokerAsker{URL: broker.URL, Token: "s3cret"}

	d, err := a.Ask(context.Background(), Request{Agent: "claude-2", Action: "create", Summary: "s", Detail: "d"})
	if err != nil || d != (Decision{Allow: true}) {
		t.Errorf("allow: %+v, %v", d, err)
	}
	if gotAuth != "Bearer s3cret" {
		t.Errorf("Authorization %q", gotAuth)
	}
	want := map[string]string{"agent": "claude-2", "action": "create", "summary": "s", "detail": "d"}
	for k, v := range want {
		if gotBody[k] != v {
			t.Errorf("body %s = %q, want %q", k, gotBody[k], v)
		}
	}
	d, err = a.Ask(context.Background(), Request{Agent: "claude-2", Action: "pull"})
	if err != nil || d != (Decision{Allow: false, Message: "no"}) {
		t.Errorf("deny: %+v, %v", d, err)
	}

	bad := brokerAsker{URL: broker.URL + "/nowhere", Token: "s3cret"}
	if _, err := bad.Ask(context.Background(), Request{Agent: "claude-2"}); err == nil {
		t.Error("a broker error was not reported")
	}
}

func TestFormBodyRefused(t *testing.T) {
	d, up := newDaemon(t)
	asker := &fakeAsker{}
	_, gate := newGate(t, up, asker)
	for _, ct := range []string{
		"application/x-www-form-urlencoded",
		"Application/X-WWW-Form-Urlencoded; charset=utf-8",
		"multipart/form-data; boundary=x",
	} {
		code, _ := send(t, gate, "POST", "/build?remote=x", ct, "networkmode=host")
		if code != http.StatusForbidden {
			t.Errorf("%s: status %d", ct, code)
		}
	}
	if asker.count() != 0 || d.count() != 0 {
		t.Error("a form body got through")
	}
}

func TestOddPathsRefused(t *testing.T) {
	d, up := newDaemon(t)
	asker := &fakeAsker{}
	_, gate := newGate(t, up, asker)
	for _, line := range []string{
		"GET /containers/a%2Fb/json HTTP/1.1",
		"GET /containers/%77eb/json HTTP/1.1",
		"GET /containers/../images/json HTTP/1.1",
		"POST /containers/web/../../build HTTP/1.1",
		"GET /containers//json HTTP/1.1",
		"GET //containers/json HTTP/1.1",
		"GET /containers/json/ HTTP/1.1",
		"GET /containers/./json HTTP/1.1",
		"GET / HTTP/1.1",
	} {
		if code := sendRaw(t, gate, line); code != http.StatusForbidden {
			t.Errorf("%s: status %d", line, code)
		}
	}
	if asker.count() != 0 || d.count() != 0 {
		t.Errorf("an odd path got through: %v", d.seen)
	}
	if code := sendRaw(t, gate, "GET /containers/json HTTP/1.1"); code != http.StatusOK {
		t.Errorf("a plain path got %d", code)
	}
}

func TestVolumeCreateRefusesBindOptions(t *testing.T) {
	d, up := newDaemon(t)
	asker := &fakeAsker{}
	_, gate := newGate(t, up, asker)
	for _, body := range []string{
		`{"Name":"v","Driver":"local","DriverOpts":{"type":"none","o":"bind","device":"/"}}`,
		`{"Name":"v","driveropts":{"Device":"/var/run"}}`,
		`{"Name":"v","DriverOpts":{}, "driverOpts":{"o":"rbind"}}`,
		`{"Name":`,
	} {
		if code, _ := send(t, gate, "POST", "/volumes/create", "application/json", body); code != http.StatusForbidden {
			t.Errorf("%s: status %d", body, code)
		}
	}
	if d.count() != 0 {
		t.Error("a disguised bind reached the upstream")
	}
	plain := `{"Name":"v","Driver":"local","DriverOpts":{"type":"tmpfs","o":"size=10m"}}`
	if code, _ := send(t, gate, "POST", "/volumes/create", "application/json", plain); code >= 300 {
		t.Errorf("a plain volume got %d", code)
	}
	d.mu.Lock()
	got := d.bodies["POST /volumes/create"]
	d.mu.Unlock()
	if want := `{"Driver":"local","DriverOpts":{"o":"size=10m","type":"tmpfs"},"Labels":{"marathon.agent":"claude-2"},"Name":"v"}`; got != want {
		t.Errorf("forwarded body %q, want %q", got, want)
	}
	if asker.count() != 0 {
		t.Error("a volume create asked")
	}
}

func TestSymlinkOutOfRootRefusedAtCreate(t *testing.T) {
	root, outside := realRoot(t), realRoot(t)
	if err := os.Symlink(outside, filepath.Join(root, "escape")); err != nil {
		t.Fatal(err)
	}
	d, up := newDaemon(t)
	asker := &fakeAsker{}
	_, gate := newGate(t, up, asker, root)
	body := `{"Image":"a","HostConfig":{"Binds":["` + root + `/escape:/src"]}}`
	if code, resp := send(t, gate, "POST", "/containers/create", "application/json", body); code != http.StatusForbidden {
		t.Errorf("got %d %s", code, resp)
	}
	if asker.count() != 0 || d.count() != 0 {
		t.Error("a bind through a link out of the root got through")
	}
}

func TestSymlinkSwappedBeforeStartRefused(t *testing.T) {
	root, outside := realRoot(t), realRoot(t)
	proj := filepath.Join(root, "proj")
	if err := os.Mkdir(proj, 0o755); err != nil {
		t.Fatal(err)
	}
	d, up := newDaemon(t)
	asker := &fakeAsker{}
	_, gate := newGate(t, up, asker, root)
	body := `{"Image":"a","HostConfig":{"Binds":["` + proj + `:/src"]}}`
	if code, resp := send(t, gate, "POST", "/containers/create?name=web", "application/json", body); code != http.StatusCreated {
		t.Fatalf("create: %d %s", code, resp)
	}

	if err := os.Remove(proj); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, proj); err != nil {
		t.Fatal(err)
	}
	code, resp := send(t, gate, "POST", "/containers/web/start", "", "")
	if code != http.StatusForbidden || !strings.Contains(resp, "symlink") {
		t.Errorf("start got %d %s", code, resp)
	}
	if d.saw("POST /containers/web/start") {
		t.Error("the start reached the upstream")
	}
	if asker.count() != 1 {
		t.Error("a refused start asked")
	}
}

func TestRemoveDropsApproval(t *testing.T) {
	d, up := newDaemon(t)
	asker := &fakeAsker{}
	_, gate := newGate(t, up, asker)
	send(t, gate, "POST", "/containers/create?name=web", "application/json", `{"Image":"a"}`)
	if code, _ := send(t, gate, "DELETE", "/containers/web?force=1", "", ""); code != http.StatusNoContent {
		t.Fatalf("remove got %d", code)
	}
	d.add("web") // a new container takes the name without the gate approving it
	asked := asker.count()
	send(t, gate, "POST", "/containers/web/exec", "", `{"Cmd":["sh"]}`)
	send(t, gate, "POST", "/containers/web/start", "", "")
	if asker.count() != asked+2 {
		t.Errorf("a new container named web inherited the approval: %+v", asker.asked)
	}
}

func TestRenameMovesApproval(t *testing.T) {
	d, up := newDaemon(t)
	asker := &fakeAsker{}
	_, gate := newGate(t, up, asker)
	send(t, gate, "POST", "/containers/create?name=web", "application/json", `{"Image":"a"}`)
	if code, _ := send(t, gate, "POST", "/containers/web/rename?name=api", "", ""); code != http.StatusNoContent {
		t.Fatalf("rename got %d", code)
	}
	asked := asker.count()
	send(t, gate, "POST", "/containers/api/exec", "", `{"Cmd":["sh"]}`)
	if asker.count() != asked {
		t.Error("the renamed container lost its approval")
	}
	d.add("web")
	send(t, gate, "POST", "/containers/web/exec", "", `{"Cmd":["sh"]}`)
	if asker.count() != asked+1 {
		t.Error("a new container named web inherited the old name's approval")
	}
}

func TestRestartRechecksBinds(t *testing.T) {
	root, outside := realRoot(t), realRoot(t)
	proj := filepath.Join(root, "proj")
	if err := os.Mkdir(proj, 0o755); err != nil {
		t.Fatal(err)
	}
	d, up := newDaemon(t)
	_, gate := newGate(t, up, &fakeAsker{}, root)
	body := `{"Image":"a","HostConfig":{"Mounts":[{"Type":"bind","Source":"` + proj + `","Target":"/src"}]}}`
	if code, resp := send(t, gate, "POST", "/containers/create?name=web", "application/json", body); code != http.StatusCreated {
		t.Fatalf("create: %d %s", code, resp)
	}
	if code, _ := send(t, gate, "POST", "/containers/web/restart", "", ""); code >= 300 {
		t.Fatalf("restart with an intact bind got %d", code)
	}
	if err := os.Remove(proj); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, proj); err != nil {
		t.Fatal(err)
	}
	if code, _ := send(t, gate, "POST", "/containers/web/restart?t=1", "", ""); code != http.StatusForbidden {
		t.Errorf("restart after the swap got %d", code)
	}
	if d.saw("POST /containers/web/restart?t=1") {
		t.Error("the restart reached the upstream")
	}
}

func TestStartGoesToTheContainerAskedAbout(t *testing.T) {
	d, up := newDaemon(t)
	original := d.add("web")
	var swapped string
	asker := &fakeAsker{answer: func(context.Context, Request) (Decision, error) {
		// While the user decides, the agent renames web away and creates
		// another container under the name.
		d.mu.Lock()
		d.findLocked("web").name = "old"
		swapped = d.addLocked("web").id
		d.mu.Unlock()
		return Decision{Allow: true}, nil
	}}
	_, gate := newGate(t, up, asker)
	code, body := send(t, gate, "POST", "/v1.47/containers/web/start", "", "")
	if code >= 300 {
		t.Fatalf("start got %d %s", code, body)
	}
	if !d.saw("POST /v1.47/containers/" + original + "/start") {
		t.Error("the start did not go to the container the user was asked about")
	}
	if d.saw("POST /v1.47/containers/web/start") || d.saw("POST /v1.47/containers/"+swapped+"/start") {
		t.Error("the start reached the container that took the name")
	}
}

func TestRestartGoesToTheInspectedID(t *testing.T) {
	d, up := newDaemon(t)
	id := d.add("web")
	_, gate := newGate(t, up, &fakeAsker{})
	if code, _ := send(t, gate, "POST", "/containers/web/restart?t=3", "", ""); code >= 300 {
		t.Fatalf("restart got %d", code)
	}
	if !d.saw("POST /containers/"+id+"/restart?t=3") || d.saw("POST /containers/web/restart") {
		t.Error("the restart was not forwarded by full ID")
	}
}

// echoUpgrade is a daemon that upgrades /grpc and echoes until the client closes.
func echoUpgrade(t *testing.T) *httptest.Server {
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, brw, err := w.(http.Hijacker).Hijack()
		if err != nil {
			return
		}
		defer conn.Close()
		brw.WriteString("HTTP/1.1 101 Switching Protocols\r\nConnection: Upgrade\r\nUpgrade: h2c\r\n\r\n")
		brw.Flush()
		io.Copy(conn, brw)
	}))
	t.Cleanup(up.Close)
	return up
}

// grpcConn opens a BuildKit connection through the gate and returns it
// upgraded, or fails the test.
func grpcConn(t *testing.T, gate *httptest.Server) net.Conn {
	t.Helper()
	conn, err := net.Dial("tcp", gate.Listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	conn.SetDeadline(time.Now().Add(5 * time.Second))
	io.WriteString(conn, "POST /grpc HTTP/1.1\r\nHost: gate\r\nConnection: Upgrade\r\nUpgrade: h2c\r\nContent-Length: 0\r\n\r\n")
	resp, err := http.ReadResponse(bufio.NewReader(conn), nil)
	if err != nil || resp.StatusCode != http.StatusSwitchingProtocols {
		t.Fatalf("upgrade: %v %v", resp, err)
	}
	return conn
}

// One docker build opens several /grpc connections one after another
// (workers, then the solve): the approval of the first covers the agent's
// next ones while one is open and for BuildGrace after the last closed.
func TestBuildKitAsksOncePerBuild(t *testing.T) {
	asker := &fakeAsker{}
	g, gate := newGate(t, echoUpgrade(t), asker)
	g.BuildGrace = 300 * time.Millisecond

	first := grpcConn(t, gate)
	first.Close()
	second := grpcConn(t, gate) // right after the first closed
	third := grpcConn(t, gate)  // while the second is open
	if n := asker.count(); n != 1 {
		t.Fatalf("asked %d times for one build, want 1", n)
	}
	second.Close()
	third.Close()
	time.Sleep(600 * time.Millisecond) // the build is over
	grpcConn(t, gate).Close()
	if n := asker.count(); n != 2 {
		t.Errorf("asked %d times, want a new question for the next build", n)
	}
}

// A denied build does not open the way for the next connections.
func TestBuildKitDenyGrantsNothing(t *testing.T) {
	asker := &fakeAsker{answer: func(context.Context, Request) (Decision, error) { return Decision{}, nil }}
	_, gate := newGate(t, echoUpgrade(t), asker)
	for i := 0; i < 2; i++ {
		if code := sendRaw(t, gate, "POST /grpc HTTP/1.1\r\nConnection: Upgrade\r\nUpgrade: h2c"); code != http.StatusForbidden {
			t.Fatalf("status %d", code)
		}
	}
	if n := asker.count(); n != 2 {
		t.Errorf("asked %d times, want 2", n)
	}
}

// get returns a copy of the container with the full ID id.
func (d *fakeDaemon) get(id string) fakeContainer {
	d.mu.Lock()
	defer d.mu.Unlock()
	if c := d.containers[id]; c != nil {
		return *c
	}
	return fakeContainer{}
}

// sawQuery returns the query of the first request the daemon received whose
// "METHOD path" is prefix, or nil.
func (d *fakeDaemon) sawQuery(method, path string) url.Values {
	d.mu.Lock()
	defer d.mu.Unlock()
	for _, s := range d.seen {
		m, uri, _ := strings.Cut(s, " ")
		p, q, _ := strings.Cut(uri, "?")
		if m == method && p == path {
			v, _ := url.ParseQuery(q)
			return v
		}
	}
	return nil
}

// createdID creates a container through the gate and returns its ID.
func createdID(t *testing.T, gate *httptest.Server, name, body string) string {
	t.Helper()
	code, resp := send(t, gate, "POST", "/containers/create?name="+name, "application/json", body)
	if code != http.StatusCreated {
		t.Fatalf("create %s: %d %s", name, code, resp)
	}
	var created struct{ Id string }
	if err := json.Unmarshal([]byte(resp), &created); err != nil {
		t.Fatal(err)
	}
	return created.Id
}

func TestRootNeverTouchesTheRepos(t *testing.T) {
	root := realRoot(t)
	proj := filepath.Join(root, "proj")
	if err := os.Mkdir(proj, 0o755); err != nil {
		t.Fatal(err)
	}
	d, up := newDaemon(t)
	asker := &fakeAsker{}
	_, gate := newGate(t, up, asker, root)

	// A create that names root is refused without asking.
	code, resp := send(t, gate, "POST", "/containers/create", "application/json",
		`{"Image":"a","User":"root","HostConfig":{"Binds":["`+proj+`:/src"]}}`)
	if code != http.StatusForbidden || !strings.Contains(resp, "root") || asker.count() != 0 || d.count() != 0 {
		t.Fatalf("create as root: %d %s, asked %d, upstream saw %d", code, resp, asker.count(), d.count())
	}

	web := createdID(t, gate, "web", `{"Image":"a","HostConfig":{"Binds":["`+proj+`:/src"]}}`)
	// The daemon got the host user and no-new-privileges.
	if c := d.get(web); c.user != "1000:1000" || strings.Join(c.securityOpt, ",") != "no-new-privileges:true" {
		t.Errorf("repo container created with user %q, SecurityOpt %v", c.user, c.securityOpt)
	}
	// So did a container that takes its volumes.
	box := createdID(t, gate, "box", `{"Image":"a","HostConfig":{"VolumesFrom":["web"]}}`)
	if c := d.get(box); c.user != "1000:1000" || strings.Join(c.securityOpt, ",") != "no-new-privileges:true" {
		t.Errorf("VolumesFrom container created with user %q, SecurityOpt %v", c.user, c.securityOpt)
	}
	asked := asker.count()

	for _, ref := range []string{"web", "box"} {
		for _, body := range []string{`{"Cmd":["id"],"User":"0"}`, `{"Cmd":["id"],"User":"root:root"}`, `{"Cmd":["id"],"User":"1001"}`} {
			code, resp := send(t, gate, "POST", "/containers/"+ref+"/exec", "application/json", body)
			if code != http.StatusForbidden {
				t.Errorf("exec %s into %s: %d %s", body, ref, code, resp)
			}
		}
	}
	if d.saw("POST /containers/web/exec") || d.saw("POST /containers/"+web+"/exec") {
		t.Error("an exec as another user reached the upstream")
	}
	for _, body := range []string{`{"Cmd":["id"]}`, `{"Cmd":["id"],"User":"1000:1000"}`} {
		if code, resp := send(t, gate, "POST", "/containers/web/exec", "application/json", body); code >= 300 {
			t.Errorf("exec %s: %d %s", body, code, resp)
		}
	}
	if !d.saw("POST /containers/" + web + "/exec") {
		t.Error("the exec was not forwarded to the inspected ID")
	}

	// File copies into a repo container are refused without asking, whatever
	// the path and copyUIDGID: the root daemon extracts the tar and would
	// create device nodes and security.capability xattrs in the host's
	// repository. The agent has the repositories mounted and copies there.
	for _, uri := range []string{
		"/containers/web/archive?path=/src&copyUIDGID=0",
		"/containers/web/archive?path=/tmp&copyUIDGID=1",
		"/v1.47/containers/box/archive?path=/src",
		"/containers/" + web[:12] + "/archive?path=/",
	} {
		code, resp := send(t, gate, "PUT", uri, "application/x-tar", "tar")
		if code != http.StatusForbidden || !strings.Contains(resp, "copy there directly") {
			t.Errorf("PUT %s into a repo container: %d %s", uri, code, resp)
		}
	}
	for _, id := range []string{web, box} {
		if d.sawQuery("PUT", "/containers/"+id+"/archive") != nil || d.sawQuery("PUT", "/v1.47/containers/"+id+"/archive") != nil {
			t.Errorf("a copy into repo container %s reached the upstream", id)
		}
	}
	if d.saw("PUT /containers/web/archive") || d.saw("PUT /v1.47/containers/box/archive") {
		t.Error("a copy into a repo container reached the upstream by name")
	}
	if asker.count() != asked {
		t.Errorf("exec or copy into approved containers asked: %+v", asker.asked[asked:])
	}

	// A repo container that predates these rules (made outside the gate,
	// running as the image's default user) neither starts nor takes an exec.
	d.mu.Lock()
	old := d.addLocked("old")
	old.binds = []string{proj + ":/src"}
	d.mu.Unlock()
	for _, r := range []struct{ method, uri, body string }{
		{"POST", "/containers/old/start", ""},
		{"POST", "/containers/old/restart", ""},
		{"POST", "/containers/old/exec", `{"Cmd":["id"]}`},
		{"PUT", "/containers/old/archive?path=/src", "tar"},
	} {
		if code, resp := send(t, gate, r.method, r.uri, "application/json", r.body); code != http.StatusForbidden {
			t.Errorf("%s %s into a legacy repo container: %d %s", r.method, r.uri, code, resp)
		}
	}
	if asker.count() != asked {
		t.Error("a refused legacy container asked")
	}
}

func TestContainersWithoutRepoKeepRootAndAnyExecUser(t *testing.T) {
	d, up := newDaemon(t)
	asker := &fakeAsker{}
	_, gate := newGate(t, up, asker, realRoot(t))
	id := createdID(t, gate, "plain", `{"Image":"a","User":"0","HostConfig":{"Binds":["data:/data"]}}`)
	if c := d.get(id); c.user != "0" || len(c.securityOpt) != 0 {
		t.Errorf("plain container created with user %q, SecurityOpt %v", c.user, c.securityOpt)
	}
	if code, resp := send(t, gate, "POST", "/containers/plain/exec", "application/json", `{"Cmd":["id"],"User":"root"}`); code >= 300 {
		t.Errorf("exec as root into a plain container: %d %s", code, resp)
	}
	if code, resp := send(t, gate, "PUT", "/containers/plain/archive?path=/tmp&copyUIDGID=0", "application/x-tar", "tar"); code >= 300 {
		t.Errorf("archive: %d %s", code, resp)
	}
	if q := d.sawQuery("PUT", "/containers/"+id+"/archive"); q.Get("copyUIDGID") != "0" {
		t.Errorf("archive into a plain container changed its query: %v", q)
	}
}

func TestNetworkCreateOnlyBridge(t *testing.T) {
	d, up := newDaemon(t)
	asker := &fakeAsker{}
	_, gate := newGate(t, up, asker)
	for _, body := range []string{
		`{"Name":"n","Driver":"macvlan","Options":{"parent":"eth0"}}`,
		`{"Name":"n","Driver":"ipvlan"}`,
		`{"Name":"n","Driver":"host"}`,
		`{"Name":"n","Driver":"overlay"}`,
		`{"Name":"n","driver":"Bridge"}`,
		`{"Name":"n","Driver":"bridge","driver":"macvlan"}`,
		`{"Name":`,
	} {
		if code, resp := send(t, gate, "POST", "/networks/create", "application/json", body); code != http.StatusForbidden {
			t.Errorf("%s: %d %s", body, code, resp)
		}
	}
	if d.count() != 0 {
		t.Error("a network with another driver reached the upstream")
	}
	for _, body := range []string{`{"Name":"n","Driver":"bridge"}`, `{"Name":"n"}`, `{"Name":"n","Driver":""}`} {
		if code, resp := send(t, gate, "POST", "/v1.47/networks/create", "application/json", body); code >= 300 {
			t.Errorf("%s: %d %s", body, code, resp)
		}
	}
	d.mu.Lock()
	got := d.bodies["POST /v1.47/networks/create"]
	d.mu.Unlock()
	if got != `{"Driver":"","Labels":{"marathon.agent":"claude-2"},"Name":"n"}` {
		t.Errorf("forwarded body %q", got)
	}
	if asker.count() != 0 {
		t.Error("a network create asked")
	}
}

// syncBuffer is a log destination the test reads while the gate writes.
type syncBuffer struct {
	mu sync.Mutex
	b  strings.Builder
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuffer) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

func TestBuildKitJoinIsLogged(t *testing.T) {
	var buf syncBuffer
	log.SetOutput(&buf)
	t.Cleanup(func() { log.SetOutput(os.Stderr) })
	_, gate := newGate(t, echoUpgrade(t), &fakeAsker{})
	first := grpcConn(t, gate)
	defer first.Close()
	if strings.Contains(buf.String(), "joins") {
		t.Fatalf("the approved connection was logged as a join: %s", buf.String())
	}
	grpcConn(t, gate).Close()
	if !strings.Contains(buf.String(), "claude-2: buildkit connection joins the approved build") {
		t.Errorf("the joining connection was not logged: %s", buf.String())
	}
}
