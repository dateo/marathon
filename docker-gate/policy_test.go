package main

import (
	"archive/tar"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"strings"
	"testing"
)

// testPolicy resolves paths lexically: its root does not exist on the
// machine running the tests. The symlink tests use a real temp dir.
var testPolicy = Policy{Roots: []string{"/home/dev/src/repos"}, User: "1000:1000",
	Resolve: func(p string) (string, error) { return path.Clean(p), nil }}

func TestCreateRefuses(t *testing.T) {
	tests := []struct {
		name, body, field string
	}{
		{"privileged", `{"Image":"a","HostConfig":{"Privileged":true}}`, "Privileged"},
		{"network host", `{"Image":"a","HostConfig":{"NetworkMode":"host"}}`, "NetworkMode"},
		{"pid host", `{"Image":"a","HostConfig":{"PidMode":"host"}}`, "PidMode"},
		{"ipc host", `{"Image":"a","HostConfig":{"IpcMode":"host"}}`, "IpcMode"},
		{"uts host", `{"Image":"a","HostConfig":{"UTSMode":"host"}}`, "UTSMode"},
		{"userns host", `{"Image":"a","HostConfig":{"UsernsMode":"host"}}`, "UsernsMode"},
		{"cgroupns host", `{"Image":"a","HostConfig":{"CgroupnsMode":"host"}}`, "CgroupnsMode"},
		{"cap add", `{"Image":"a","HostConfig":{"CapAdd":["NET_ADMIN"]}}`, "CapAdd"},
		{"cap add string", `{"Image":"a","HostConfig":{"CapAdd":"NET_ADMIN"}}`, "CapAdd"},
		{"devices", `{"Image":"a","HostConfig":{"Devices":[{"PathOnHost":"/dev/kvm","PathInContainer":"/dev/kvm","CgroupPermissions":"rwm"}]}}`, "Devices"},
		{"device requests", `{"Image":"a","HostConfig":{"DeviceRequests":[{"Driver":"nvidia","Count":-1}]}}`, "DeviceRequests"},
		{"device cgroup rules", `{"Image":"a","HostConfig":{"DeviceCgroupRules":["c 1:3 rwm"]}}`, "DeviceCgroupRules"},
		{"seccomp unconfined", `{"Image":"a","HostConfig":{"SecurityOpt":["seccomp=unconfined"]}}`, "SecurityOpt"},
		{"apparmor unconfined", `{"Image":"a","HostConfig":{"SecurityOpt":["apparmor=unconfined"]}}`, "SecurityOpt"},
		{"systempaths unconfined", `{"Image":"a","HostConfig":{"SecurityOpt":["systempaths=unconfined"]}}`, "SecurityOpt"},
		{"seccomp inline allow-all profile", `{"Image":"a","HostConfig":{"SecurityOpt":["seccomp={\"defaultAction\":\"SCMP_ACT_ALLOW\"}"]}}`, "SecurityOpt"},
		{"seccomp profile colon form", `{"Image":"a","HostConfig":{"SecurityOpt":["Seccomp:{}"]}}`, "SecurityOpt"},
		{"apparmor custom profile", `{"Image":"a","HostConfig":{"SecurityOpt":["apparmor=myprofile"]}}`, "SecurityOpt"},
		{"label disable", `{"Image":"a","HostConfig":{"SecurityOpt":["label=disable"]}}`, "SecurityOpt"},
		{"label type", `{"Image":"a","HostConfig":{"SecurityOpt":["label=type:spc_t"]}}`, "SecurityOpt"},
		{"label user colon form", `{"Image":"a","HostConfig":{"SecurityOpt":["label:user:root"]}}`, "SecurityOpt"},
		{"label nested", `{"Image":"a","HostConfig":{"SecurityOpt":["label=nested"]}}`, "SecurityOpt"},
		{"writable cgroups", `{"Image":"a","HostConfig":{"SecurityOpt":["writable-cgroups=true"]}}`, "SecurityOpt"},
		{"writable cgroups other spelling", `{"Image":"a","HostConfig":{"SecurityOpt":["Writable-Cgroups=1"]}}`, "SecurityOpt"},
		{"writable cgroups unparsable", `{"Image":"a","HostConfig":{"SecurityOpt":["writable-cgroups=yes"]}}`, "SecurityOpt"},
		{"masked paths", `{"Image":"a","HostConfig":{"MaskedPaths":[]}}`, "MaskedPaths"},
		{"readonly paths", `{"Image":"a","HostConfig":{"ReadonlyPaths":[]}}`, "ReadonlyPaths"},
		{"docker socket bind", `{"Image":"a","HostConfig":{"Binds":["/var/run/docker.sock:/var/run/docker.sock"]}}`, "Binds"},
		{"bind escaping root", `{"Image":"a","HostConfig":{"Binds":["/home/dev/src/repos/../../etc:/x:ro"]}}`, "Binds"},
		{"bind mount", `{"Image":"a","HostConfig":{"Mounts":[{"Type":"bind","Source":"/etc","Target":"/x"}]}}`, "Mounts"},
		{"npipe mount", `{"Image":"a","HostConfig":{"Mounts":[{"Type":"npipe","Source":"/home/dev/src/repos/p","Target":"/x"}]}}`, "Mounts"},
		{"unknown mount type", `{"Image":"a","HostConfig":{"Mounts":[{"Type":"cluster","Source":"x","Target":"/x"}]}}`, "Mounts"},
		{"volume with device", `{"Image":"a","HostConfig":{"Mounts":[{"Type":"volume","Source":"v","Target":"/x","VolumeOptions":{"DriverConfig":{"Name":"local","Options":{"type":"none","device":"/"}}}}]}}`, "Mounts"},
		{"restart policy with bind", `{"Image":"a","HostConfig":{"Binds":["/home/dev/src/repos/p:/src"],"RestartPolicy":{"Name":"always"}}}`, "RestartPolicy"},
		{"restart policy with bind mount", `{"Image":"a","HostConfig":{"Mounts":[{"Type":"bind","Source":"/home/dev/src/repos/p","Target":"/src"}],"RestartPolicy":{"Name":"on-failure","MaximumRetryCount":3}}}`, "RestartPolicy"},
		{"restart policy with volumes-from", `{"Image":"a","HostConfig":{"VolumesFrom":["repo-container"],"RestartPolicy":{"Name":"always"}}}`, "RestartPolicy"},
		{"restart policy with volumes-from lowercase", `{"Image":"a","hostconfig":{"volumesfrom":["c:ro"],"restartpolicy":{"name":"on-failure"}}}`, "RestartPolicy"},
		{"volume with o=bind", `{"Image":"a","HostConfig":{"Mounts":[{"Type":"volume","Source":"v","Target":"/x","VolumeOptions":{"DriverConfig":{"Options":{"o":"rbind"}}}}]}}`, "Mounts"},
		// Docker decodes JSON field names case-insensitively, so must the gate.
		{"lowercase keys", `{"Image":"a","hostconfig":{"privileged":true}}`, "Privileged"},
		{"case-duplicated keys", `{"Image":"a","hostconfig":{"Privileged":false},"HostConfig":{"Privileged":true}}`, "Privileged"},
		{"not json", `{"Image":`, "body"},
		{"wrong type", `{"Image":"a","HostConfig":{"Privileged":"yes"}}`, "body"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, _, _, err := testPolicy.Create([]byte(tt.body), "c")
			if err == nil {
				t.Fatalf("Create(%s) = nil error, want refusal", tt.body)
			}
			if !strings.Contains(err.Error(), tt.field) {
				t.Errorf("refusal %q does not name %q", err, tt.field)
			}
		})
	}
}

func TestCreateAllows(t *testing.T) {
	tests := []struct{ name, body string }{
		{"named volume", `{"Image":"a","HostConfig":{"Binds":["data:/data"]}}`},
		{"anonymous volume", `{"Image":"a","HostConfig":{"Binds":["/data"]}}`},
		{"volume mount", `{"Image":"a","HostConfig":{"Mounts":[{"Type":"volume","Source":"v","Target":"/v"}]}}`},
		{"tmpfs mount", `{"Image":"a","HostConfig":{"Mounts":[{"Type":"tmpfs","Target":"/t"}]}}`},
		{"bind under root", `{"Image":"a","HostConfig":{"Binds":["/home/dev/src/repos/p:/src:rw"]}}`},
		{"bind mount under root", `{"Image":"a","HostConfig":{"Mounts":[{"Type":"bind","Source":"/home/dev/src/repos/p","Target":"/src"}]}}`},
		{"container modes", `{"Image":"a","HostConfig":{"NetworkMode":"container:abc","PidMode":"container:abc","IpcMode":"container:abc"}}`},
		{"default security profiles", `{"Image":"a","HostConfig":{"SecurityOpt":["seccomp=builtin","apparmor=docker-default","no-new-privileges"]}}`},
		{"label level", `{"Image":"a","HostConfig":{"SecurityOpt":["label=level:s0:c1"]}}`},
		{"writable cgroups off", `{"Image":"a","HostConfig":{"SecurityOpt":["writable-cgroups=false"]}}`},
		{"restart policy without binds", `{"Image":"a","HostConfig":{"Binds":["data:/data"],"RestartPolicy":{"Name":"unless-stopped"}}}`},
		{"no restart with bind", `{"Image":"a","HostConfig":{"Binds":["/home/dev/src/repos/p:/src"],"RestartPolicy":{"Name":"no"}}}`},
		{"no restart with volumes-from", `{"Image":"a","HostConfig":{"VolumesFrom":["repo-container"],"RestartPolicy":{"Name":"no"}}}`},
		{"harmless security opt", `{"Image":"a","HostConfig":{"SecurityOpt":["no-new-privileges"],"CapDrop":["ALL"],"VolumesFrom":["other"]}}`},
		{"no host config", `{"Image":"a","Cmd":"echo hi"}`},
		// The Docker CLI (29) sends unset lists as null: no capability is added.
		{"null cap add", `{"Image":"a","Cmd":null,"Entrypoint":null,"HostConfig":{"CapAdd":null,"CapDrop":null}}`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if _, _, _, err := testPolicy.Create([]byte(tt.body), "c"); err != nil {
				t.Errorf("Create(%s) refused: %v", tt.body, err)
			}
		})
	}
}

func TestBindRootsAreCleanedAndBounded(t *testing.T) {
	roots := []string{"/home/dev/src/repos"}
	tests := []struct {
		path string
		want bool
	}{
		{"/home/dev/src/repos", true},
		{"/home/dev/src/repos/", true},
		{"/home/dev/src/repos/a/b", true},
		{"/home/dev/src/repos/../../etc", false},
		{"/home/dev/src/repos-evil", false},
		{"/home/dev/src", false},
		{"relative/path", false},
		{"", false},
	}
	for _, tt := range tests {
		if got := underRoots(tt.path, roots); got != tt.want {
			t.Errorf("underRoots(%q) = %v, want %v", tt.path, got, tt.want)
		}
	}
	if underRoots("/etc", []string{"", "relative"}) {
		t.Error("an empty or relative root must not match anything")
	}
}

// userOf decodes the User field of a create body.
func userOf(t *testing.T, body []byte) string {
	t.Helper()
	var c struct{ User string }
	if err := json.Unmarshal(body, &c); err != nil {
		t.Fatal(err)
	}
	return c.User
}

func TestCreateSetsUserForRepoBinds(t *testing.T) {
	body := `{"Image":"a","Healthcheck":{"Test":["CMD","true"]},"Memory":9007199254740993,` +
		`"HostConfig":{"Binds":["/home/dev/src/repos/p:/src"]}}`
	out, _, detail, err := testPolicy.Create([]byte(body), "c")
	if err != nil {
		t.Fatal(err)
	}
	if got := userOf(t, out); got != "1000:1000" {
		t.Errorf("User = %q, want 1000:1000", got)
	}
	if !strings.Contains(detail, "user 1000:1000") {
		t.Errorf("detail %q does not show the user", detail)
	}
	var m map[string]json.RawMessage
	if err := json.Unmarshal(out, &m); err != nil {
		t.Fatal(err)
	}
	if string(m["Healthcheck"]) != `{"Test":["CMD","true"]}` {
		t.Errorf("Healthcheck = %s, want it unchanged", m["Healthcheck"])
	}
	if string(m["Memory"]) != "9007199254740993" {
		t.Errorf("Memory = %s, want the exact number", m["Memory"])
	}

	// A lowercase empty user is replaced, not shadowed.
	out, _, _, err = testPolicy.Create([]byte(`{"Image":"a","user":"","HostConfig":{"Mounts":[{"Type":"bind","Source":"/home/dev/src/repos/p","Target":"/src"}]}}`), "c")
	if err != nil {
		t.Fatal(err)
	}
	if got := userOf(t, out); got != "1000:1000" {
		t.Errorf("User with lowercase key = %q, want 1000:1000", got)
	}

	explicit := `{"Image":"a","User":"1001:1001","HostConfig":{"Binds":["/home/dev/src/repos/p:/src"]}}`
	out, _, detail, err = testPolicy.Create([]byte(explicit), "c")
	if err != nil {
		t.Fatal(err)
	}
	if got := userOf(t, out); got != "1001:1001" {
		t.Errorf("explicit user replaced by %q", got)
	}
	if !strings.Contains(detail, "user 1001:1001") {
		t.Errorf("detail %q does not show user 1001:1001", detail)
	}

	noRepo := `{"Image":"a","HostConfig":{"Binds":["data:/data"]}}`
	out, _, _, err = testPolicy.Create([]byte(noRepo), "c")
	if err != nil {
		t.Fatal(err)
	}
	if string(out) != noRepo {
		t.Errorf("body without repo bind changed: %s", out)
	}
}

func TestCreateSummary(t *testing.T) {
	body := `{"Image":"postgres:16","Entrypoint":["docker-entrypoint.sh"],"Cmd":["postgres","-c","fsync=off"],` +
		`"HostConfig":{"Binds":["/home/dev/src/repos/p:/src:ro"],` +
		`"Mounts":[{"Type":"tmpfs","Target":"/var/lib/postgresql/data"}],` +
		`"PortBindings":{"5432/tcp":[{"HostIp":"","HostPort":"15432"}]}}}`
	_, summary, detail, err := testPolicy.Create([]byte(body), "db-test")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"postgres:16", "db-test"} {
		if !strings.Contains(summary, want) {
			t.Errorf("summary %q lacks %q", summary, want)
		}
	}
	for _, want := range []string{
		"docker-entrypoint.sh postgres -c fsync=off",
		"/home/dev/src/repos/p:/src:ro",
		"/var/lib/postgresql/data",
		"15432",
		"5432/tcp",
		"user 1000:1000",
	} {
		if !strings.Contains(detail, want) {
			t.Errorf("detail %q lacks %q", detail, want)
		}
	}
}

func TestExecRefusesPrivileged(t *testing.T) {
	if _, err := testPolicy.Exec([]byte(`{"Privileged":true,"Cmd":["sh"]}`)); err == nil {
		t.Error("privileged exec was not refused")
	}
	if _, err := testPolicy.Exec([]byte(`{"privileged":true}`)); err == nil {
		t.Error("lowercase privileged exec was not refused")
	}
	summary, err := testPolicy.Exec([]byte(`{"Cmd":["sh","-c","ls"]}`))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(summary, "sh -c ls") {
		t.Errorf("summary %q lacks the command", summary)
	}
}

// tarOf builds a tar archive with the given files.
func tarOf(t *testing.T, files map[string]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	w := tar.NewWriter(&buf)
	for name, body := range files {
		if err := w.WriteHeader(&tar.Header{Name: name, Mode: 0o644, Size: int64(len(body))}); err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write([]byte(body)); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestBuild(t *testing.T) {
	if _, _, err := testPolicy.Build(url.Values{"networkmode": {"host"}}, nil); err == nil {
		t.Error("networkmode=host was not refused")
	}

	dockerfile := "FROM golang:1.26 AS b\nRUN go build\nfrom alpine\n"
	ctx := tarOf(t, map[string]string{"Dockerfile": dockerfile, "main.go": "FROM nothing\n"})
	summary, detail, err := testPolicy.Build(url.Values{"t": {"app:dev"}}, ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(summary, "app:dev") {
		t.Errorf("summary %q lacks the tag", summary)
	}
	for _, want := range []string{"FROM golang:1.26 AS b", "from alpine"} {
		if !strings.Contains(detail, want) {
			t.Errorf("detail %q lacks %q", detail, want)
		}
	}
	if strings.Contains(detail, "RUN") || strings.Contains(detail, "nothing") {
		t.Errorf("detail %q has more than the FROM lines of the Dockerfile", detail)
	}

	ctx = tarOf(t, map[string]string{"./build/Dockerfile": "FROM debian\n", "Dockerfile": "FROM wrong\n"})
	_, detail, err = testPolicy.Build(url.Values{"dockerfile": {"build/Dockerfile"}}, ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(detail, "FROM debian") || strings.Contains(detail, "wrong") {
		t.Errorf("dockerfile parameter not honoured: %q", detail)
	}

	_, detail, err = testPolicy.Build(url.Values{"t": {"app:dev"}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(detail, "FROM") {
		t.Errorf("detail %q has FROM lines without a context", detail)
	}
}

func TestReadContext(t *testing.T) {
	const limit = 16 << 20
	big := bytes.Repeat([]byte("0123456789abcdef"), (20<<20)/16)
	head, body, whole := readContext(bytes.NewReader(big), limit)
	if whole {
		t.Error("20 MiB context reported whole")
	}
	if int64(len(head)) > limit {
		t.Errorf("head is %d bytes, more than the limit", len(head))
	}
	got, err := io.ReadAll(body)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, big) {
		t.Errorf("body replayed %d bytes, want the %d original bytes", len(got), len(big))
	}

	small := []byte("small context")
	head, body, whole = readContext(bytes.NewReader(small), limit)
	if !whole || !bytes.Equal(head, small) {
		t.Errorf("small context: whole=%v head=%q", whole, head)
	}
	if got, _ := io.ReadAll(body); !bytes.Equal(got, small) {
		t.Errorf("small body replayed %q", got)
	}
}

func TestBindLikeOptions(t *testing.T) {
	tests := []struct {
		opts map[string]string
		want bool
	}{
		{nil, false},
		{map[string]string{"type": "tmpfs", "o": "size=100m"}, false},
		{map[string]string{"device": "/"}, true},
		{map[string]string{"Device": "/var/run"}, true},
		{map[string]string{"o": "bind"}, true},
		{map[string]string{"O": "ro,rbind"}, true},
		{map[string]string{"o": "addr=10.0.0.1", "type": "nfs"}, false},
	}
	for _, tt := range tests {
		if got := bindLikeOptions(tt.opts); got != tt.want {
			t.Errorf("bindLikeOptions(%v) = %v, want %v", tt.opts, got, tt.want)
		}
	}
}

func TestApprovalTextEscapesControlCharacters(t *testing.T) {
	body := `{"Image":"evil\u001b[2K:1","Cmd":["sh","x\nuser 1000:1000"],` +
		`"HostConfig":{"Binds":["data\u2028:/d"],"PortBindings":{"80/tcp\r":[{"HostPort":"8080"}]}}}`
	_, summary, detail, err := testPolicy.Create([]byte(body), "n\u202eame")
	if err != nil {
		t.Fatal(err)
	}
	if strings.ContainsAny(summary+detail, "\x1b\r\u2028\u202e") {
		t.Errorf("control characters reached the prompt: %q / %q", summary, detail)
	}
	if !strings.Contains(summary, `"evil\x1b[2K:1"`) {
		t.Errorf("summary %q does not show the image escaped", summary)
	}
	if !strings.Contains(detail, `command sh "x\nuser 1000:1000"`) {
		t.Errorf("detail %q does not show the argument quoted on one line", detail)
	}
	for _, line := range strings.Split(detail, "\n") {
		if line == "user 1000:1000" {
			t.Errorf("an argument forged a user line in %q", detail)
		}
	}

	_, summary, _, err = testPolicy.Create([]byte(`{"Image":"postgres:16","Cmd":["postgres"]}`), "db")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(summary, `"`) {
		t.Errorf("plain values got quoted: %q", summary)
	}

	summary, err = testPolicy.Exec([]byte(`{"Cmd":["sh","a\nb"],"User":"0\u001b"}`))
	if err != nil {
		t.Fatal(err)
	}
	if strings.ContainsAny(summary, "\n\x1b") {
		t.Errorf("exec summary %q carries control characters", summary)
	}

	if got := shown("ok\xffname"); got != `"ok\xffname"` {
		t.Errorf("shown of invalid UTF-8 = %s, want it quoted", got)
	}

	ctx := tarOf(t, map[string]string{"Dockerfile": "FROM alpine\u001b[1A\n"})
	summary, detail, err = testPolicy.Build(url.Values{"t": {"a\nb"}, "target": {"x\u2066"}}, ctx)
	if err != nil {
		t.Fatal(err)
	}
	if strings.ContainsAny(summary, "\n") || strings.ContainsAny(detail, "\x1b\u2066") {
		t.Errorf("build text carries control characters: %q / %q", summary, detail)
	}
}

// realRoot returns a temp dir with symlinks resolved, so that the root the
// policy compares against is the path EvalSymlinks returns.
func realRoot(t *testing.T) string {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return root
}

func TestCreateResolvesSymlinks(t *testing.T) {
	root := realRoot(t)
	outside := realRoot(t)
	if err := os.Mkdir(filepath.Join(root, "proj"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(root, "escape")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(root, "proj"), filepath.Join(root, "inside")); err != nil {
		t.Fatal(err)
	}
	p := Policy{Roots: []string{root}, User: "1000:1000"} // Resolve nil: filepath.EvalSymlinks
	refused := map[string]string{
		"bind via link out":   `{"Image":"a","HostConfig":{"Binds":["` + root + `/escape:/x"]}}`,
		"mount via link out":  `{"Image":"a","HostConfig":{"Mounts":[{"Type":"bind","Source":"` + root + `/escape/sub","Target":"/x"}]}}`,
		"missing bind source": `{"Image":"a","HostConfig":{"Binds":["` + root + `/nope:/x"]}}`,
		// runc follows a link again when it mounts, after the gate looked.
		"link inside":       `{"Image":"a","HostConfig":{"Binds":["` + root + `/inside:/x"]}}`,
		"below link inside": `{"Image":"a","HostConfig":{"Mounts":[{"Type":"bind","Source":"` + root + `/inside/sub","Target":"/x"}]}}`,
	}
	for name, body := range refused {
		if _, _, _, err := p.Create([]byte(body), "c"); err == nil {
			t.Errorf("%s: Create allowed %s", name, body)
		}
	}
	allowed := map[string]string{
		"plain dir":      `{"Image":"a","HostConfig":{"Binds":["` + root + `/proj:/x"]}}`,
		"mount the root": `{"Image":"a","HostConfig":{"Mounts":[{"Type":"bind","Source":"` + root + `","Target":"/x"}]}}`,
	}
	for name, body := range allowed {
		if _, _, _, err := p.Create([]byte(body), "c"); err != nil {
			t.Errorf("%s: Create refused: %v", name, err)
		}
	}
}

func TestCheckBinds(t *testing.T) {
	root := realRoot(t)
	if err := os.Symlink("/", filepath.Join(root, "escape")); err != nil {
		t.Fatal(err)
	}
	p := Policy{Roots: []string{root}}
	if err := p.CheckBinds([]string{root + ":/x", "data:/d"}, []mount{{Type: "volume", Source: "v"}, {Type: "bind", Source: root}}); err != nil {
		t.Errorf("CheckBinds refused binds of the root: %v", err)
	}
	if err := p.CheckBinds([]string{root + "/escape:/x"}, nil); err == nil {
		t.Error("CheckBinds allowed a bind through a link out of the root")
	}
	if err := p.CheckBinds(nil, []mount{{Type: "bind", Source: root + "/escape"}}); err == nil {
		t.Error("CheckBinds allowed a bind mount through a link out of the root")
	}
}

// strSlice decodes like the daemon's strslice: null is empty, not [""].
func TestStrSliceNull(t *testing.T) {
	for body, want := range map[string]int{`null`: 0, `[]`: 0, `"a"`: 1, `["a","b"]`: 2} {
		var s strSlice
		if err := json.Unmarshal([]byte(body), &s); err != nil || len(s) != want {
			t.Errorf("strSlice(%s) = %q, %v; want %d entries", body, s, err, want)
		}
	}
}

// repoHostConfigs are the three ways a create reaches below a root: a Binds
// entry, a bind Mounts entry and VolumesFrom, which inherits another
// container's binds the gate cannot see at create.
var repoHostConfigs = []string{
	`{"Binds":["/home/dev/src/repos/p:/src"]}`,
	`{"Mounts":[{"Type":"bind","Source":"/home/dev/src/repos/p","Target":"/src"}]}`,
	`{"VolumesFrom":["other"]}`,
}

// decodedCreate decodes a body the way the daemon does, case-insensitively.
func decodedCreate(t *testing.T, body []byte) createRequest {
	t.Helper()
	var c createRequest
	if err := json.Unmarshal(body, &c); err != nil {
		t.Fatal(err)
	}
	return c
}

func TestCreateRefusesRootInRepoContainers(t *testing.T) {
	for _, user := range []string{
		"0", "root", "ROOT", " root ", "Root:1000", "0:0", "0:wheel", " 0:0 ", "00", "+0",
		// No user part means the image's default user, root for most.
		":1000",
		// A name may map to uid 0 in the image's /etc/passwd, which the gate
		// cannot read: only numbers are accepted.
		"toor", "node:1000",
	} {
		for _, hc := range repoHostConfigs {
			body := fmt.Sprintf(`{"Image":"a","User":%q,"HostConfig":%s}`, user, hc)
			if _, _, _, err := testPolicy.Create([]byte(body), "c"); err == nil || !strings.Contains(err.Error(), "User") {
				t.Errorf("Create(%s) = %v, want a refusal naming User", body, err)
			}
		}
	}
	if _, _, _, err := testPolicy.Create([]byte(`{"Image":"a","User":" Root:1000","HostConfig":{"VolumesFrom":["x"]}}`), "c"); err == nil || !strings.Contains(err.Error(), "is root") {
		t.Errorf("a root name was not called root: %v", err)
	}
	for _, user := range []string{"1000:1000", "1000", "1000:0", "1001:wheel"} {
		for _, hc := range repoHostConfigs {
			body := fmt.Sprintf(`{"Image":"a","User":%q,"HostConfig":%s}`, user, hc)
			out, _, _, err := testPolicy.Create([]byte(body), "c")
			if err != nil {
				t.Errorf("Create(%s) refused: %v", body, err)
				continue
			}
			if got := decodedCreate(t, out).User; got != user {
				t.Errorf("Create(%s) changed the user to %q", body, got)
			}
		}
	}
	// A container that binds nothing below a root may still run as root,
	// and its body is forwarded as it came.
	for _, body := range []string{
		`{"Image":"a","User":"0"}`,
		`{"Image":"a","User":"root","HostConfig":{"Binds":["data:/data"]}}`,
	} {
		out, _, _, err := testPolicy.Create([]byte(body), "c")
		if err != nil || string(out) != body {
			t.Errorf("Create(%s) = %s, %v; want it unchanged", body, out, err)
		}
	}
}

func TestCreateHardensRepoContainers(t *testing.T) {
	for _, hc := range repoHostConfigs {
		body := fmt.Sprintf(`{"Image":"a","HostConfig":%s}`, hc)
		out, _, detail, err := testPolicy.Create([]byte(body), "c")
		if err != nil {
			t.Fatalf("Create(%s): %v", body, err)
		}
		c := decodedCreate(t, out)
		if c.User != "1000:1000" {
			t.Errorf("Create(%s): User = %q, want 1000:1000", body, c.User)
		}
		if c.HostConfig == nil || strings.Join(c.HostConfig.SecurityOpt, ",") != "no-new-privileges:true" {
			t.Errorf("Create(%s): SecurityOpt = %v, want no-new-privileges:true", body, c.HostConfig)
		}
		if !strings.Contains(detail, "user 1000:1000") {
			t.Errorf("detail %q does not show the user", detail)
		}
	}

	// A no-new-privileges the client switched off is replaced; other
	// options stay.
	body := `{"Image":"a","User":"1000:1000","HostConfig":{"Binds":["/home/dev/src/repos/p:/src"],` +
		`"SecurityOpt":["no-new-privileges=false","seccomp=builtin","No-New-Privileges:false"]}}`
	out, _, _, err := testPolicy.Create([]byte(body), "c")
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(decodedCreate(t, out).HostConfig.SecurityOpt, ","); got != "seccomp=builtin,no-new-privileges:true" {
		t.Errorf("SecurityOpt = %s", got)
	}

	// Lowercase keys are edited in place, not shadowed by a second key.
	body = `{"Image":"a","hostconfig":{"volumesfrom":["c"],"securityopt":["no-new-privileges=false"]}}`
	if out, _, _, err = testPolicy.Create([]byte(body), "c"); err != nil {
		t.Fatal(err)
	}
	if got := decodedCreate(t, out).HostConfig.SecurityOpt; strings.Join(got, ",") != "no-new-privileges:true" {
		t.Errorf("lowercase keys: SecurityOpt = %v in %s", got, out)
	}

	// Two spellings of HostConfig would be merged by the decoder; the gate
	// does not try to rewrite such a body.
	body = `{"Image":"a","HostConfig":{"Binds":["/home/dev/src/repos/p:/src"]},"hostConfig":{"CpuShares":2}}`
	if _, _, _, err := testPolicy.Create([]byte(body), "c"); err == nil {
		t.Errorf("Create(%s) with two HostConfig keys was not refused", body)
	}

	// The gate's own user must not be root, nor missing, for a repo container.
	for _, user := range []string{"0:0", "root", ""} {
		p := testPolicy
		p.User = user
		if _, _, _, err := p.Create([]byte(`{"Image":"a","HostConfig":{"Binds":["/home/dev/src/repos/p:/src"]}}`), "c"); err == nil {
			t.Errorf("DOCKER_GATE_USER %q: a repo container without a user was not refused", user)
		}
	}

	// A container that binds nothing below a root gets no options added.
	plain := `{"Image":"a","HostConfig":{"Binds":["data:/data"]}}`
	if out, _, _, err = testPolicy.Create([]byte(plain), "c"); err != nil || string(out) != plain {
		t.Errorf("plain create = %s, %v; want it unchanged", out, err)
	}
}

func TestCreateDetailShowsVolumesFromTmpfsAndReadOnly(t *testing.T) {
	body := `{"Image":"a","HostConfig":{"VolumesFrom":["repo-box:ro"],"Tmpfs":{"/run":"rw,size=64m"},` +
		`"ReadonlyRootfs":true,"Mounts":[{"Type":"bind","Source":"/home/dev/src/repos/p","Target":"/src","ReadOnly":true}]}}`
	_, _, detail, err := testPolicy.Create([]byte(body), "c")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"volumes from repo-box:ro",
		"tmpfs /run rw,size=64m",
		"read-only root filesystem",
		"mount bind /home/dev/src/repos/p:/src (read-only)",
		"security-opt no-new-privileges:true",
	} {
		if !strings.Contains(detail, want) {
			t.Errorf("detail %q lacks %q", detail, want)
		}
	}
	_, _, detail, _ = testPolicy.Create([]byte(`{"Image":"a","HostConfig":{"VolumesFrom":["x\u001b[2K"]}}`), "c")
	if strings.Contains(detail, "\x1b") {
		t.Errorf("VolumesFrom reached the prompt unescaped: %q", detail)
	}
}

func TestRepoExec(t *testing.T) {
	tests := []struct {
		body, containerUser string
		ok                  bool
	}{
		{`{"Cmd":["ls"]}`, "1000:1000", true},
		{`{"Cmd":["ls"],"User":""}`, "1000:1000", true},
		{`{"Cmd":["ls"],"User":"1000:1000"}`, "1000:1000", true},
		{`{"Cmd":["ls"],"User":"0"}`, "1000:1000", false},
		{`{"Cmd":["ls"],"user":"root"}`, "1000:1000", false},
		{`{"Cmd":["ls"],"User":"0:0"}`, "1000:1000", false},
		{`{"Cmd":["ls"],"User":"1001"}`, "1000:1000", false},
		{`{"Cmd":["ls"],"User":"1000"}`, "1000:1000", false},
		// A container whose own user is root or unknown takes no exec at
		// all: it was not created through the rules above.
		{`{"Cmd":["ls"]}`, "", false},
		{`{"Cmd":["ls"]}`, "0", false},
		{`{"Cmd":["ls"],"User":"0"}`, "0", false},
		{`{"Cmd":["ls"],"Privileged":true}`, "1000:1000", false},
	}
	for _, tt := range tests {
		err := testPolicy.RepoExec([]byte(tt.body), tt.containerUser)
		if (err == nil) != tt.ok {
			t.Errorf("RepoExec(%s, %q) = %v, want ok=%v", tt.body, tt.containerUser, err, tt.ok)
		}
	}
}

func TestShownQuotesMoreBidiMarks(t *testing.T) {
	for _, s := range []string{"a\u200eb", "a\u200fb", "a\u061cb"} {
		if got := shown(s); got == s {
			t.Errorf("shown(%q) left a bidi mark unquoted", s)
		}
	}
}
