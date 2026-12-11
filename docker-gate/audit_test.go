package main

// Regression tests for the attacks of the docker-gate security audit: each
// one was accepted before and must now be refused (or asked about).

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// H3: a container joining the PID or IPC namespace of a repo container
// reached its files through /proc/<pid>/root as root. It now gets the repo
// rules (host user, no-new-privileges), and the prompt shows the modes.
func TestAuditPidModeJoinRepoContainer(t *testing.T) {
	p := Policy{Roots: []string{"/repos"}, User: "1000:1000", Resolve: func(s string) (string, error) { return s, nil }}
	for _, hc := range []string{
		`{"PidMode":"container:repoctr"}`,
		`{"IpcMode":"container:repoctr"}`,
		`{"PidMode":"container:repoctr","IpcMode":"container:repoctr","NetworkMode":"container:repoctr"}`,
	} {
		out, _, detail, err := p.Create([]byte(`{"Image":"alpine","Cmd":["sh"],"HostConfig":`+hc+`}`), "")
		if err != nil {
			t.Fatalf("%s: %v", hc, err)
		}
		var c createRequest
		if err := json.Unmarshal(out, &c); err != nil {
			t.Fatal(err)
		}
		if c.User != "1000:1000" || !hasNoNewPrivileges(c.HostConfig.SecurityOpt) {
			t.Errorf("%s: forwarded with user %q, SecurityOpt %v", hc, c.User, c.HostConfig.SecurityOpt)
		}
		if !strings.Contains(detail, "namespace container:repoctr") {
			t.Errorf("%s: the prompt does not show the namespace: %s", hc, detail)
		}
	}
	if _, _, _, err := p.Create([]byte(`{"Image":"a","User":"0","HostConfig":{"PidMode":"container:x"}}`), ""); err == nil {
		t.Error("root in a shared PID namespace was allowed")
	}
	// A shared network namespace reaches no files: it keeps its user.
	out, _, detail, err := p.Create([]byte(`{"Image":"a","User":"0","HostConfig":{"NetworkMode":"container:x"}}`), "")
	if err != nil || strings.Contains(string(out), "no-new-privileges") || !strings.Contains(detail, "network namespace container:x") {
		t.Errorf("NetworkMode container: got %v, %s, %s", err, out, detail)
	}
}

// H3, at start: a container that shares a PID namespace and runs as root
// (made outside these rules) does not start.
func TestAuditLegacyPidSharerDoesNotStart(t *testing.T) {
	d, up := newDaemon(t)
	asker := &fakeAsker{}
	_, gate := newGate(t, up, asker, realRoot(t))
	d.mu.Lock()
	c := d.addLocked("joiner")
	c.pidMode = "container:repo"
	d.mu.Unlock()
	if code, resp := send(t, gate, "POST", "/containers/joiner/start", "", ""); code != http.StatusForbidden {
		t.Errorf("start got %d %s", code, resp)
	}
	if asker.count() != 0 {
		t.Error("a refused start asked")
	}
}

// M1: one agent acted on the containers of another (read files, attach,
// kill, remove, restart, join its network) and used its approvals.
func TestAuditRoutes(t *testing.T) {
	if r := classify("POST", "/images/evil/tag"); r.Verdict != Ask {
		t.Errorf("tag: %+v", r)
	}
	d, up := newDaemon(t)
	asker := &fakeAsker{}
	_, gate := newGate(t, up, asker)
	other := d.addFor("other", "claude-1")
	legacy := d.addFor("legacy", "")
	send(t, gate, "POST", "/networks/create", "application/json", `{"Name":"mine"}`)
	d.mu.Lock()
	d.networks["theirs"] = "claude-1"
	d.mu.Unlock()
	asked, seen := asker.count(), d.count()

	for _, c := range [][2]string{
		{"GET", "/containers/other/archive?path=/"},
		{"HEAD", "/containers/other/archive?path=/"},
		{"GET", "/containers/other/export"},
		{"GET", "/containers/other/json"},
		{"GET", "/v1.47/containers/" + other[:12] + "/logs"},
		{"POST", "/containers/other/attach"},
		{"POST", "/containers/other/kill"},
		{"POST", "/containers/other/stop"},
		{"POST", "/containers/other/restart"},
		{"POST", "/containers/other/start"},
		{"POST", "/containers/other/rename?name=x"},
		{"POST", "/containers/other/exec"},
		{"PUT", "/containers/other/archive?path=/tmp"},
		{"DELETE", "/containers/other?force=1"},
		{"DELETE", "/containers/" + other},
		{"POST", "/containers/legacy/kill"},
		{"GET", "/containers/legacy/archive?path=/"},
	} {
		if code, resp := send(t, gate, c[0], c[1], "application/json", `{"Cmd":["sh"]}`); code != http.StatusNotFound {
			t.Errorf("%s %s: %d %s", c[0], c[1], code, resp)
		}
	}
	for _, c := range []struct{ uri, body string }{
		{"/v1.47/networks/mine/connect", `{"Container":"other"}`},
		{"/networks/mine/disconnect", `{"Container":"other"}`},
		{"/networks/theirs/connect", `{"Container":"x"}`},
		{"/networks/mine/connect", `{"Container":"../../x"}`},
	} {
		if code, resp := send(t, gate, "POST", c.uri, "application/json", c.body); code < 400 {
			t.Errorf("POST %s %s: %d %s", c.uri, c.body, code, resp)
		}
	}
	if code, _ := send(t, gate, "DELETE", "/networks/theirs", "", ""); code != http.StatusNotFound {
		t.Errorf("removing another agent's network got %d", code)
	}
	if asker.count() != asked {
		t.Errorf("a request about another agent's container asked: %+v", asker.asked[asked:])
	}
	d.mu.Lock()
	for _, line := range d.seen[seen:] {
		m, uri, _ := strings.Cut(line, " ")
		if m != "GET" || !strings.HasSuffix(strings.Split(uri, "?")[0], "/json") && !strings.HasPrefix(uri, "/networks/") {
			t.Errorf("reached the daemon: %s", line)
		}
	}
	d.mu.Unlock()

	// Containers without an owner (from before the label) stay removable.
	if code, resp := send(t, gate, "DELETE", "/containers/legacy", "", ""); code != http.StatusNoContent {
		t.Errorf("removing a legacy container: %d %s", code, resp)
	}
	if !d.saw("DELETE /containers/" + legacy) {
		t.Error("the removal did not go to the inspected ID")
	}
	// The agent's own network takes the agent's own container.
	d.add("mine")
	if code, resp := send(t, gate, "POST", "/networks/mine/connect", "application/json", `{"Container":"mine"}`); code >= 300 {
		t.Errorf("connecting an own container: %d %s", code, resp)
	}
}

// M1: a create could take the volumes, the PID namespace or a network of
// another agent's container.
func TestAuditCreateCannotJoinAnotherAgent(t *testing.T) {
	d, up := newDaemon(t)
	asker := &fakeAsker{}
	_, gate := newGate(t, up, asker)
	d.addFor("other", "claude-1")
	d.add("mine")
	d.mu.Lock()
	d.networks["theirs"] = "claude-1"
	d.mu.Unlock()
	for _, hc := range []string{
		`{"VolumesFrom":["other:ro"]}`,
		`{"PidMode":"container:other"}`,
		`{"IpcMode":"container:other"}`,
		`{"NetworkMode":"container:other"}`,
		`{"NetworkMode":"theirs"}`,
		`{"VolumesFrom":["../x"]}`,
	} {
		code, resp := send(t, gate, "POST", "/containers/create", "application/json", `{"Image":"a","HostConfig":`+hc+`}`)
		if code < 400 {
			t.Errorf("%s: %d %s", hc, code, resp)
		}
	}
	code, resp := send(t, gate, "POST", "/containers/create", "application/json",
		`{"Image":"a","NetworkingConfig":{"EndpointsConfig":{"theirs":{}}}}`)
	if code < 400 {
		t.Errorf("NetworkingConfig with another agent's network: %d %s", code, resp)
	}
	if asker.count() != 0 || d.saw("POST /containers/create") {
		t.Error("a create that joins another agent got through")
	}
	for _, hc := range []string{`{"VolumesFrom":["mine"]}`, `{"PidMode":"container:mine"}`, `{"NetworkMode":"bridge"}`} {
		if code, resp := send(t, gate, "POST", "/containers/create", "application/json", `{"Image":"a","HostConfig":`+hc+`}`); code != http.StatusCreated {
			t.Errorf("%s with an own container: %d %s", hc, code, resp)
		}
	}
}

// M1: an exec instance of another agent's container could be started.
func TestAuditExecOfAnotherAgent(t *testing.T) {
	d, up := newDaemon(t)
	_, gate := newGate(t, up, &fakeAsker{})
	other := d.addFor("other", "claude-1")
	d.mu.Lock()
	d.execs["e0e0e0e0e0e0e0e0e0e0e0e0e0e0e0e0e0e0e0e0e0e0e0e0e0e0e0e0e0e0e0e0"] = other
	d.mu.Unlock()
	for _, uri := range []string{
		"/exec/e0e0e0e0e0e0e0e0e0e0e0e0e0e0e0e0e0e0e0e0e0e0e0e0e0e0e0e0e0e0e0e0/start",
		"/exec/e0e0e0e0e0e0e0e0e0e0e0e0e0e0e0e0e0e0e0e0e0e0e0e0e0e0e0e0e0e0e0e0/resize",
	} {
		if code, resp := send(t, gate, "POST", uri, "application/json", `{}`); code != http.StatusNotFound {
			t.Errorf("%s: %d %s", uri, code, resp)
		}
		if d.saw("POST " + uri) {
			t.Errorf("%s reached the daemon", uri)
		}
	}
	createdID(t, gate, "mine", `{"Image":"a"}`)
	code, resp := send(t, gate, "POST", "/containers/mine/exec", "application/json", `{"Cmd":["id"]}`)
	if code != http.StatusCreated {
		t.Fatalf("exec create: %d %s", code, resp)
	}
	var e struct{ Id string }
	_ = json.Unmarshal([]byte(resp), &e)
	if code, resp := send(t, gate, "POST", "/exec/"+e.Id+"/start", "application/json", `{}`); code >= 300 {
		t.Errorf("starting an own exec: %d %s", code, resp)
	}
}

// M1: a prune removed every agent's stopped containers.
func TestAuditPruneOnlyOwnContainers(t *testing.T) {
	d, up := newDaemon(t)
	_, gate := newGate(t, up, &fakeAsker{})
	for _, raw := range []string{"", `{"until":{"24h":true}}`, `{"label":["x=y"]}`} {
		uri := "/containers/prune"
		if raw != "" {
			uri += "?filters=" + url.QueryEscape(raw)
		}
		if code, resp := send(t, gate, "POST", uri, "", ""); code >= 300 {
			t.Fatalf("%s: %d %s", uri, code, resp)
		}
		var f map[string][]string
		q := d.sawQuery("POST", "/containers/prune")
		if err := json.Unmarshal([]byte(q.Get("filters")), &f); err != nil {
			t.Fatalf("forwarded filters %q: %v", q.Get("filters"), err)
		}
		if !strings.Contains(strings.Join(f["label"], ","), "marathon.agent=claude-2") {
			t.Errorf("%s: forwarded filters %v", raw, f)
		}
		d.mu.Lock()
		d.seen = nil
		d.mu.Unlock()
	}
}

// M2: one approved BuildKit connection, held open, let every later build of
// the agent through. Now a grant ends at its deadline and after its joins.
func TestAuditBuildGrantHeldOpen(t *testing.T) {
	b := newBuildGrants(time.Millisecond, 50*time.Millisecond, 3)
	release := b.grant("claude-1") // the one approved /grpc connection, kept idle
	defer release()
	for i := 0; i < 3; i++ {
		rel, ok := b.join("claude-1")
		if !ok {
			t.Fatalf("join %d of the approved build refused", i)
		}
		rel()
	}
	if _, ok := b.join("claude-1"); ok {
		t.Error("a join past the count got through")
	}
	if _, ok := b.join("claude-2"); ok {
		t.Error("another agent joined the grant")
	}

	b = newBuildGrants(time.Hour, 20*time.Millisecond, 100)
	defer b.grant("claude-1")()
	time.Sleep(40 * time.Millisecond)
	if _, ok := b.join("claude-1"); ok {
		t.Error("a join after the deadline got through while a connection is held open")
	}
}

// M2, through the gate: a held connection does not stretch the approval.
func TestAuditBuildKitDeadline(t *testing.T) {
	asker := &fakeAsker{}
	g, gate := newGate(t, echoUpgrade(t), asker)
	g.BuildWindow = 100 * time.Millisecond
	held := grpcConn(t, gate)
	defer held.Close()
	grpcConn(t, gate).Close()
	if asker.count() != 1 {
		t.Fatalf("asked %d times within the window", asker.count())
	}
	time.Sleep(200 * time.Millisecond)
	grpcConn(t, gate).Close()
	if asker.count() != 2 {
		t.Errorf("asked %d times, want a new question after the deadline", asker.count())
	}
}

// C2(c): starts and restarts of an approved container were free, so a
// symlink race could be retried at will. Past the limit the gate asks.
func TestAuditStartsAreLimited(t *testing.T) {
	d, up := newDaemon(t)
	asker := &fakeAsker{}
	_, gate2 := newGate(t, up, asker)
	id := createdID(t, gate2, "web", `{"Image":"a"}`)
	asker.answer = func(context.Context, Request) (Decision, error) { return Decision{Message: "slow down"}, nil }
	asked := asker.count()
	for i := 0; i < startsPerMinute; i++ {
		action := []string{"start", "restart"}[i%2]
		if code, resp := send(t, gate2, "POST", "/containers/web/"+action, "", ""); code >= 300 {
			t.Fatalf("%s %d: %d %s", action, i, code, resp)
		}
	}
	if asker.count() != asked {
		t.Fatalf("starts within the limit asked")
	}
	for _, action := range []string{"start", "restart"} {
		code, resp := send(t, gate2, "POST", "/containers/web/"+action, "", "")
		if code != http.StatusForbidden || !strings.Contains(resp, "slow down") {
			t.Errorf("%s past the limit: %d %s", action, code, resp)
		}
	}
	if q := asker.last(); !strings.Contains(q.Summary, "more than") {
		t.Errorf("asked %+v", q)
	}
	d.mu.Lock()
	n := 0
	for _, s := range d.seen {
		if strings.HasPrefix(s, "POST /containers/"+id+"/") {
			n++
		}
	}
	d.mu.Unlock()
	if n != startsPerMinute {
		t.Errorf("the daemon got %d starts, want %d", n, startsPerMinute)
	}
}

// C2(c): a restart of a container the gate does not know as approved (made
// before a gate restart) asks like a start does.
func TestAuditRestartOfUnapprovedAsks(t *testing.T) {
	d, up := newDaemon(t)
	asker := &fakeAsker{}
	_, gate := newGate(t, up, asker)
	d.add("web")
	if code, _ := send(t, gate, "POST", "/containers/web/restart", "", ""); code >= 300 {
		t.Fatalf("restart got %d", code)
	}
	if asker.count() != 1 || asker.last().Action != "restart" {
		t.Errorf("asked %+v", asker.asked)
	}
}

// C2(b): a bind source below a directory that became a symlink, pointing
// inside or outside the roots, is refused at create and at start.
func TestAuditBindThroughSymlinkComponent(t *testing.T) {
	root, outside := realRoot(t), realRoot(t)
	proj := filepath.Join(root, "proj")
	if err := os.MkdirAll(filepath.Join(proj, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(outside, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	d, up := newDaemon(t)
	asker := &fakeAsker{}
	_, gate := newGate(t, up, asker, root)
	createdID(t, gate, "web", `{"Image":"a","HostConfig":{"Binds":["`+proj+`/sub:/src"]}}`)
	// The agent swaps the parent directory, not the source itself.
	if err := os.Rename(proj, proj+".old"); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, proj); err != nil {
		t.Fatal(err)
	}
	for _, action := range []string{"start", "restart"} {
		code, resp := send(t, gate, "POST", "/containers/web/"+action, "", "")
		if code != http.StatusForbidden || !strings.Contains(resp, "symlink") {
			t.Errorf("%s: %d %s", action, code, resp)
		}
	}
	// A link that stays inside the root is refused too.
	if err := os.Remove(proj); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(proj+".old", proj); err != nil {
		t.Fatal(err)
	}
	code, resp := send(t, gate, "POST", "/containers/create", "application/json", `{"Image":"a","HostConfig":{"Binds":["`+proj+`/sub:/src"]}}`)
	if code != http.StatusForbidden || !strings.Contains(resp, "symlink") {
		t.Errorf("create through a link inside the root: %d %s", code, resp)
	}
	if d.saw("POST /containers/web/start") || d.saw("POST /containers/web/restart") {
		t.Error("a start reached the daemon")
	}
}

// L1: what the prompts left out.
func TestAuditPromptsShowEverything(t *testing.T) {
	_, _, detail, err := testPolicy.Create([]byte(`{"Image":"a","Env":["LD_PRELOAD=/x.so","TOKEN=secret"],
		"NetworkingConfig":{"EndpointsConfig":{"backend":{}}},
		"HostConfig":{"CgroupParent":"/evil","Sysctls":{"net.ipv4.ip_forward":"1"},"UTSMode":"container:x"}}`), "")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"env LD_PRELOAD TOKEN", "network backend", "cgroup parent /evil", "sysctl net.ipv4.ip_forward=1", "uts namespace container:x"} {
		if !strings.Contains(detail, want) {
			t.Errorf("create detail lacks %q:\n%s", want, detail)
		}
	}
	if strings.Contains(detail, "secret") {
		t.Errorf("create detail shows an env value:\n%s", detail)
	}
	q := url.Values{"remote": {"https://example.org/ctx.git"}, "networkmode": {"bridge"}, "buildargs": {`{"BASE":"evil/image","X":null}`}}
	_, detail, err = testPolicy.Build(q, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"remote context https://example.org/ctx.git", "network bridge", "build arg BASE=evil/image", "build arg X="} {
		if !strings.Contains(detail, want) {
			t.Errorf("build detail lacks %q:\n%s", want, detail)
		}
	}
	if got := shown("alpine" + strings.Repeat(" ", 200) + "evil"); got != "alpine [200 spaces] evil" {
		t.Errorf("shown kept a long run of spaces: %q", got)
	}
	if got := shown("alpine\u00a0\u2003evil\u200b"); !strings.HasPrefix(got, `"`) {
		t.Errorf("shown kept non-ASCII spaces: %q", got)
	}
	if got := shown("a b  c"); got != "a b  c" {
		t.Errorf("shown changed short spaces: %q", got)
	}
}

// L1: a tag asks, and says what becomes what.
func TestAuditTagAsks(t *testing.T) {
	d, up := newDaemon(t)
	asker := &fakeAsker{answer: func(context.Context, Request) (Decision, error) { return Decision{}, nil }}
	_, gate := newGate(t, up, asker)
	if code, _ := send(t, gate, "POST", "/v1.47/images/myorg/evil:1/tag?repo=alpine&tag=3.20", "", ""); code != http.StatusForbidden {
		t.Errorf("denied tag got %d", code)
	}
	if q := asker.last(); q.Action != "tag" || q.Summary != "tag image myorg/evil:1 as alpine:3.20" {
		t.Errorf("asked %+v", q)
	}
	if d.count() != 0 {
		t.Error("a denied tag reached the daemon")
	}
}
