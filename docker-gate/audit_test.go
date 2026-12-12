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
	"sync"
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
	if d.saw("POST") {
		t.Error("a denied tag reached the daemon")
	}
}

// switchAgent makes the gate take every request as coming from the agent
// last passed to the returned func (claude-2 at first).
func switchAgent(g *Gate) func(agent string) {
	var mu sync.Mutex
	who := "claude-2"
	g.Lookup = func(context.Context, string) ([]string, error) {
		mu.Lock()
		defer mu.Unlock()
		return []string{"marathon-" + who + "-1.marathon_docker-net."}, nil
	}
	return func(agent string) {
		mu.Lock()
		defer mu.Unlock()
		who = agent
	}
}

// V1: named volumes were shared: an agent mounted, inspected, removed or
// pruned another agent's volumes. They are now the creating agent's.
func TestAuditVolumesBelongToTheirAgent(t *testing.T) {
	d, up := newDaemon(t)
	asker := &fakeAsker{}
	_, gate := newGate(t, up, asker)
	d.mu.Lock()
	d.volumes["theirs"] = map[string]string{agentLabel: "claude-1"}
	d.volumes["theirs2"] = map[string]string{agentLabel: "claude-1"}
	d.volumes["nobodys"] = nil
	d.mu.Unlock()

	for _, c := range [][2]string{
		{"GET", "/volumes/theirs"},
		{"HEAD", "/v1.47/volumes/theirs"},
		{"DELETE", "/volumes/theirs?force=1"},
		{"GET", "/volumes/nobodys"},
		{"GET", "/volumes/missing"},
	} {
		if code, resp := send(t, gate, c[0], c[1], "", ""); code != http.StatusNotFound {
			t.Errorf("%s %s: %d %s", c[0], c[1], code, resp)
		}
	}
	if d.saw("DELETE") {
		t.Error("removing another agent's volume reached the daemon")
	}
	// A volume without an owner (anonymous, or from before the label) stays
	// removable; the daemon refuses while a container uses it.
	if code, resp := send(t, gate, "DELETE", "/volumes/nobodys", "", ""); code != http.StatusNoContent {
		t.Errorf("removing an unowned volume: %d %s", code, resp)
	}

	// A create takes another agent's name: the daemon would hand back theirs.
	if code, resp := send(t, gate, "POST", "/volumes/create", "application/json", `{"Name":"theirs"}`); code != http.StatusConflict {
		t.Errorf("create over another agent's volume: %d %s", code, resp)
	}
	// The label is the gate's, whatever the agent writes.
	send(t, gate, "POST", "/volumes/create", "application/json", `{"Name":"mine","Labels":{"marathon.agent":"claude-1"}}`)
	send(t, gate, "POST", "/volumes/create", "application/json", "")
	d.mu.Lock()
	if d.volumes["mine"][agentLabel] != "claude-2" {
		t.Errorf("volume created with labels %v", d.volumes["mine"])
	}
	for name, labels := range d.volumes {
		if strings.HasPrefix(name, "anon") && labels[agentLabel] != "claude-2" {
			t.Errorf("unnamed volume created with labels %v", labels)
		}
	}
	d.mu.Unlock()
	if code, _ := send(t, gate, "GET", "/volumes/mine", "", ""); code != http.StatusOK {
		t.Errorf("inspecting an own volume got %d", code)
	}

	// Container creates may not mount a volume that is not the agent's, nor
	// set the owner label on a volume.
	for _, hc := range []string{
		`{"Binds":["theirs:/data"]}`,
		`{"Binds":["theirs2:/data:ro"]}`,
		`{"Mounts":[{"Type":"volume","Source":"theirs","Target":"/data"}]}`,
		`{"Binds":["nobodys:/data"]}`,
		`{"Mounts":[{"Type":"volume","Target":"/data","VolumeOptions":{"Labels":{"marathon.agent":"claude-1"}}}]}`,
		`{"Binds":["../x:/data"]}`,
	} {
		d.mu.Lock()
		d.volumes["nobodys"] = nil
		d.mu.Unlock()
		if code, resp := send(t, gate, "POST", "/containers/create", "application/json", `{"Image":"a","HostConfig":`+hc+`}`); code < 400 {
			t.Errorf("%s: %d %s", hc, code, resp)
		}
	}
	if asker.count() != 0 || d.saw("POST /containers/create") {
		t.Error("a create with another agent's volume asked or got through")
	}

	// An own volume mounts; a missing one is created for the agent, labelled,
	// once the user allowed the create, and the prompt says so.
	createdID(t, gate, "a", `{"Image":"a","HostConfig":{"Binds":["mine:/data"]}}`)
	createdID(t, gate, "b", `{"Image":"a","HostConfig":{"Binds":["cache:/cache"],"Mounts":[{"Type":"volume","Source":"tmp","Target":"/tmp",
		"VolumeOptions":{"DriverConfig":{"Name":"local","Options":{"type":"tmpfs","o":"size=1m"}}}}]}}`)
	if code, resp := send(t, gate, "POST", "/containers/create", "application/json",
		`{"Image":"a","HostConfig":{"Mounts":[{"Type":"volume","Source":"x","Target":"/x","VolumeOptions":{"DriverConfig":{"Options":{"o":"bind","device":"/"}}}}]}}`); code != http.StatusForbidden {
		t.Errorf("a new volume with bind options: %d %s", code, resp)
	}
	if q := asker.last(); !strings.Contains(q.Detail, "new volume cache") {
		t.Errorf("the prompt does not show the new volume: %+v", q)
	}
	d.mu.Lock()
	if d.volumes["cache"][agentLabel] != "claude-2" {
		t.Errorf("implicit volume created with labels %v", d.volumes["cache"])
	}
	d.mu.Unlock()

	// A denied create makes no volume.
	asker.answer = func(context.Context, Request) (Decision, error) { return Decision{}, nil }
	send(t, gate, "POST", "/containers/create", "application/json", `{"Image":"a","HostConfig":{"Binds":["denied:/x"]}}`)
	// A volume another agent makes under the name while the user decides
	// is not mounted.
	asker.answer = func(context.Context, Request) (Decision, error) {
		d.mu.Lock()
		d.volumes["raced"] = map[string]string{agentLabel: "claude-1"}
		d.mu.Unlock()
		return Decision{Allow: true}, nil
	}
	if code, resp := send(t, gate, "POST", "/containers/create?name=raced", "application/json", `{"Image":"a","HostConfig":{"Binds":["raced:/x"]}}`); code != http.StatusConflict {
		t.Errorf("create with a volume taken meanwhile: %d %s", code, resp)
	}
	d.mu.Lock()
	_, denied := d.volumes["denied"]
	d.mu.Unlock()
	if denied || d.saw("POST /containers/create?name=raced") {
		t.Error("a denied create made its volume, or a raced one got through")
	}

	// List and prune see only the agent's own.
	for _, c := range [][2]string{{"GET", "/volumes"}, {"POST", "/volumes/prune"}} {
		if code, resp := send(t, gate, c[0], c[1]+"?filters="+url.QueryEscape(`{"dangling":["true"]}`), "", ""); code >= 300 {
			t.Fatalf("%s %s: %d %s", c[0], c[1], code, resp)
		}
		var f map[string][]string
		if err := json.Unmarshal([]byte(d.sawQuery(c[0], c[1]).Get("filters")), &f); err != nil {
			t.Fatal(err)
		}
		if strings.Join(f["label"], ",") != "marathon.agent=claude-2" || f["dangling"][0] != "true" {
			t.Errorf("%s %s forwarded filters %v", c[0], c[1], f)
		}
	}
}

// I1: images were shared: an agent deleted or tagged over another agent's
// images, and a locally built image could pass for another one in the
// create prompt. Now the gate records which agent's build made an image.
func TestAuditImagesBelongToTheirBuilder(t *testing.T) {
	d, up := newDaemon(t)
	asker := &fakeAsker{}
	g, gate := newGate(t, up, asker)
	as := switchAgent(g)
	// Made before the gate started: built here, and pulled.
	d.addImage("legacy")
	d.mu.Lock()
	_, old := d.addImageLocked("oldpull")
	old.digests = []string{"oldpull@sha256:1"}
	d.mu.Unlock()

	as("claude-1")
	if code, resp := send(t, gate, "POST", "/build?t=theirapp&labels="+url.QueryEscape(`{"marathon.agent":"claude-2","x":"y"}`), "application/x-tar", ""); code >= 300 {
		t.Fatalf("build: %d %s", code, resp)
	}
	var labels map[string]string
	_ = json.Unmarshal([]byte(d.sawQuery("POST", "/build").Get("labels")), &labels)
	if labels[agentLabel] != "claude-1" || labels["x"] != "y" {
		t.Errorf("classic build forwarded labels %v", labels)
	}
	d.mu.Lock()
	d.grpcTag = "bkapp"
	d.mu.Unlock()
	if code, resp := send(t, gate, "POST", "/grpc", "", ""); code >= 300 {
		t.Fatalf("buildkit: %d %s", code, resp)
	}
	d.mu.Lock()
	d.grpcTag = ""
	d.mu.Unlock()

	as("claude-2")
	if code, resp := send(t, gate, "POST", "/images/create?fromImage=alpine&tag=3.20", "", ""); code >= 300 {
		t.Fatalf("pull: %d %s", code, resp)
	}
	asked := asker.count()
	for _, c := range [][2]string{
		{"DELETE", "/images/theirapp"},
		{"DELETE", "/v1.47/images/bkapp:latest?force=1"},
		{"POST", "/images/theirapp/tag?repo=mine&tag=1"},
		{"POST", "/images/alpine:3.20/tag?repo=bkapp&tag=latest"},
		{"POST", "/images/theirapp/push"},
		{"POST", "/build?t=theirapp"},
	} {
		if code, resp := send(t, gate, c[0], c[1], "", ""); code != http.StatusForbidden {
			t.Errorf("%s %s: %d %s", c[0], c[1], code, resp)
		}
	}
	if asker.count() != asked || d.saw("DELETE") || d.saw("POST /images/theirapp") || d.saw("POST /images/alpine") {
		t.Errorf("a change of another agent's image asked or got through: %v", d.seen)
	}

	// Nobody knows who built an image from before the gate started: the
	// user decides about its removal.
	asker.answer = func(context.Context, Request) (Decision, error) { return Decision{}, nil }
	if code, resp := send(t, gate, "DELETE", "/images/legacy", "", ""); code != http.StatusForbidden {
		t.Errorf("deleting an image of unknown origin: %d %s", code, resp)
	}
	if q := asker.last(); q.Action != "rmi" || !strings.Contains(q.Detail, "unknown agent") || d.saw("DELETE") {
		t.Errorf("deleting an image of unknown origin asked %+v", q)
	}
	asker.answer = nil

	// Pulled images are shared; an own build is the agent's.
	if code, resp := send(t, gate, "POST", "/build?t=mine", "", ""); code >= 300 {
		t.Fatalf("own build: %d %s", code, resp)
	}
	if code, resp := send(t, gate, "POST", "/images/mine/tag?repo=mine&tag=2", "", ""); code >= 300 {
		t.Errorf("tagging an own image: %d %s", code, resp)
	}
	if q := asker.last(); q.Action != "tag" || !strings.Contains(q.Detail, "built by claude-2 (this agent)") {
		t.Errorf("tag asked %+v", q)
	}
	for _, ref := range []string{"mine:2", "alpine:3.20", "oldpull"} {
		if code, resp := send(t, gate, "DELETE", "/images/"+ref, "", ""); code >= 300 {
			t.Errorf("deleting %s: %d %s", ref, code, resp)
		}
	}

	// The create prompt says who built the image.
	createdID(t, gate, "c1", `{"Image":"bkapp"}`)
	if q := asker.last(); !strings.Contains(q.Summary, "built by claude-1 (another agent)") || !strings.Contains(q.Detail, "image bkapp (") {
		t.Errorf("create from another agent's image asked %+v", q)
	}
	createdID(t, gate, "c2", `{"Image":"legacy"}`)
	if q := asker.last(); !strings.Contains(q.Summary, "unknown agent") {
		t.Errorf("create from an image of unknown origin asked %+v", q)
	}
	// Another agent's BuildKit build can take the name of a pulled image (the
	// gate cannot see its tags), but not pass for it.
	send(t, gate, "POST", "/images/create?fromImage=alpine&tag=3.20", "", "")
	as("claude-1")
	d.mu.Lock()
	d.grpcTag = "alpine:3.20"
	d.mu.Unlock()
	send(t, gate, "POST", "/grpc", "", "")
	as("claude-2")
	createdID(t, gate, "c3", `{"Image":"alpine:3.20"}`)
	if q := asker.last(); !strings.Contains(q.Summary, "built by claude-1 (another agent)") {
		t.Errorf("create from a spoofed alpine asked %+v", q)
	}
	// A name that moves to another image while the user decides is refused.
	asker.answer = func(context.Context, Request) (Decision, error) {
		d.addImage("swapped")
		return Decision{Allow: true}, nil
	}
	d.addImage("swapped")
	if code, resp := send(t, gate, "POST", "/containers/create?name=c4", "application/json", `{"Image":"swapped"}`); code != http.StatusForbidden || !strings.Contains(resp, "changed") {
		t.Errorf("create whose image changed: %d %s", code, resp)
	}
	if d.saw("POST /containers/create?name=c4") {
		t.Error("the create went on with another image")
	}

	// An image prune is narrowed to the agent's label.
	send(t, gate, "POST", "/images/prune", "", "")
	var f map[string][]string
	_ = json.Unmarshal([]byte(d.sawQuery("POST", "/images/prune").Get("filters")), &f)
	if strings.Join(f["label"], ",") != "marathon.agent=claude-2" {
		t.Errorf("image prune forwarded filters %v", f)
	}
}
