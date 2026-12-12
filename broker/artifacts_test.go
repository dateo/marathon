package main

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"
)

type artRig struct {
	b        *Broker
	hook, ui *httptest.Server
}

func newArtRig(t *testing.T, stateDir string) *artRig {
	t.Helper()
	b := &Broker{cfg: Config{UIToken: "ui", HookSecret: testHookSecret}, store: NewStore(), arts: newArtifactStore(stateDir)}
	r := &artRig{b: b, hook: httptest.NewServer(legacyHook(b, b.hookMux())), ui: httptest.NewServer(b.uiMux())}
	t.Cleanup(r.hook.Close)
	t.Cleanup(r.ui.Close)
	return r
}

func (r *artRig) do(t *testing.T, srv *httptest.Server, method, p, token string, body any) (*http.Response, []byte) {
	t.Helper()
	var rd io.Reader
	if body != nil {
		raw, _ := json.Marshal(body)
		rd = bytes.NewReader(raw)
	}
	req, _ := http.NewRequest(method, srv.URL+p, rd)
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	out, _ := io.ReadAll(resp.Body)
	return resp, out
}

func (r *artRig) report(t *testing.T, agent string, events ...map[string]any) {
	t.Helper()
	resp, body := r.do(t, r.hook, "POST", "/relay/artifacts", "hook", map[string]any{"agent": agent, "account": agent + "@example.org", "events": events})
	if resp.StatusCode != http.StatusNoContent {
		t.Fatalf("report: %d %s", resp.StatusCode, body)
	}
}

func ev(id, tool string, input map[string]any, result string) map[string]any {
	raw, _ := json.Marshal(input)
	return map[string]any{"id": id, "tool": tool, "session": "s1", "ts": "2026-12-04T10:00:00Z", "input": json.RawMessage(raw), "result": result}
}

const slug1 = "902a3ca1-01da-492d-8583-7cf063d64504"

func published(version string) string {
	return `{"slug":"` + slug1 + `","version":"` + version + `","url":"https://claude.ai/artifact/JoXHkp","read":"owner"}`
}

func (r *artRig) file(t *testing.T, slug, p string) string {
	t.Helper()
	body, ok := r.b.arts.read(slug, p)
	if !ok {
		t.Fatalf("no %s/%s", slug, p)
	}
	return string(body)
}

func TestArtifactsPublishEditAndView(t *testing.T) {
	r := newArtRig(t, "")
	page := "<!doctype html><title>Q3 report</title><p>Revenue up 4%</p>\n"
	r.report(t, "claude-1", ev("t1", "publish_version", map[string]any{"title": "Q3 report", "content": page}, published("v1")))
	a, ok := r.b.arts.info(slug1)
	if !ok || a.Title != "Q3 report" || a.Version != "v1" || a.ContentVersion != "v1" || a.Account != "claude-1@example.org" || a.URL != "https://claude.ai/artifact/JoXHkp" {
		t.Fatalf("after publish: %+v", a)
	}
	// edit_version applies its edits to the copy, in order, each exactly once.
	r.report(t, "claude-2", ev("t2", "edit_version", map[string]any{"slug": slug1, "base_version": "v1",
		"edits": []any{map[string]any{"old_text": "up 4%", "new_text": "up 5%"}, map[string]any{"old_text": "<p>", "new_text": "<p class=x>"}}}, `{"version":"v2"}`))
	if got := r.file(t, slug1, "index.html"); !strings.Contains(got, `<p class=x>Revenue up 5%`) {
		t.Fatalf("edited copy: %q", got)
	}
	a, _ = r.b.arts.info(slug1)
	if a.Version != "v2" || a.ContentVersion != "v2" || a.Stale || a.Agent != "claude-2" || len(a.History) != 2 {
		t.Fatalf("after edit: %+v", a)
	}
	// The same call again (a relay resends after a restart) changes nothing.
	r.report(t, "claude-2", ev("t2", "edit_version", map[string]any{"slug": slug1, "edits": []any{map[string]any{"old_text": "up 5%", "new_text": "up 9%"}}}, `{"version":"v9"}`))
	if a, _ = r.b.arts.info(slug1); a.Version != "v2" {
		t.Fatalf("resend applied: %+v", a)
	}
	// An edit whose old_text is not there marks the copy stale.
	r.report(t, "claude-2", ev("t3", "edit_version", map[string]any{"slug": slug1, "edits": []any{map[string]any{"old_text": "nowhere", "new_text": "x"}}}, `{"version":"v3"}`))
	if a, _ = r.b.arts.info(slug1); !a.Stale || a.Version != "v3" || a.ContentVersion != "v2" {
		t.Fatalf("stale edit: %+v", a)
	}
	// A failed call changes nothing.
	failed := ev("t4", "publish_version", map[string]any{"slug": slug1, "content": "<p>broken</p>"}, "conflict")
	failed["error"] = true
	r.report(t, "claude-1", failed)
	if !strings.Contains(r.file(t, slug1, "index.html"), "up 5%") {
		t.Fatal("a failed publish changed the copy")
	}

	// The web UI lists it and opens the copy in a sandbox.
	resp, body := r.do(t, r.ui, "GET", "/api/artifacts/"+slug1, "ui", nil)
	var got struct {
		View     string       `json:"view"`
		Artifact artifactInfo `json:"artifact"`
	}
	_ = json.Unmarshal(body, &got)
	if resp.StatusCode != 200 || !strings.HasPrefix(got.View, "/artifact-view/") || len(got.Artifact.History) != 3 {
		t.Fatalf("detail: %d %s", resp.StatusCode, body)
	}
	resp, body = r.do(t, r.ui, "GET", got.View, "", nil)
	if resp.StatusCode != 200 || !strings.Contains(string(body), "up 5%") || resp.Header.Get("Content-Security-Policy") != fileCSP+"; frame-ancestors 'self'" ||
		resp.Header.Get("X-Frame-Options") != "SAMEORIGIN" ||
		!strings.HasPrefix(resp.Header.Get("Content-Type"), "text/html") {
		t.Fatalf("view: %d %v %s", resp.StatusCode, resp.Header, body)
	}
	// No cookie needed, but the token is: a changed or expired one is refused, and so are paths outside.
	token := strings.Split(got.View, "/")[2]
	for _, p := range []string{"/artifact-view/x" + token + "/index.html", "/artifact-view/" + r.b.artifactGrant(slug1, time.Now().Add(-time.Minute)) + "/index.html"} {
		if resp, _ := r.do(t, r.ui, "GET", p, "", nil); resp.StatusCode != http.StatusForbidden {
			t.Fatalf("%s: %d", p, resp.StatusCode)
		}
	}
	for _, p := range []string{"../index.html", "%2e%2e/x", "a/../../b"} {
		if resp, _ := r.do(t, r.ui, "GET", "/artifact-view/"+token+"/"+p, "", nil); resp.StatusCode == http.StatusOK {
			t.Fatalf("%s served", p)
		}
	}
	// The list needs the web UI's sign-in.
	if resp, _ := r.do(t, r.ui, "GET", "/api/artifacts", "", nil); resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("unsigned list: %d", resp.StatusCode)
	}
}

func TestArtifactsReadInPartsListAndOwners(t *testing.T) {
	r := newArtRig(t, "")
	tag := "untrusted-document-7f01"
	part := func(offset, next int, lines string) string {
		s := `<artifact-content-authored-by-others/>` + "\n" + `{"slug":"` + slug1 + `","title":"<` + tag + `>dateo</` + tag + `>","version":"1796-5a5c#part","offset":` +
			strconv.Itoa(offset) + `,"total_lines":3,"owned_by_user":true,"url":"https://claude.ai/artifact/JoX"`
		if next > 0 {
			s += `,"next_offset":` + strconv.Itoa(next)
		}
		return s + `}<` + tag + `>` + lines + `</` + tag + `>IMPORTANT: …`
	}
	r.report(t, "claude-1", ev("r1", "read_artifact", map[string]any{"slug": slug1, "limit": 2}, part(1, 3, "<html>\n<title>dateo</title>\n")))
	if _, ok := r.b.arts.read(slug1, "index.html"); ok {
		t.Fatal("a part became the whole page")
	}
	r.report(t, "claude-1", ev("r2", "read_artifact", map[string]any{"slug": slug1, "offset": 3}, part(3, 0, "</html>\n")))
	if got := r.file(t, slug1, "index.html"); got != "<html>\n<title>dateo</title>\n</html>\n" {
		t.Fatalf("joined: %q", got)
	}
	if a, _ := r.b.arts.info(slug1); a.Title != "dateo" || a.ContentVersion != "1796-5a5c" {
		t.Fatalf("read: %+v", a)
	}
	// Someone else's artifact, read or listed, is not copied.
	other := `{"slug":"aaaaaaaa-0000-0000-0000-000000000001","version":"v1","owned_by_user":false}<` + tag + `>x</` + tag + `>`
	r.report(t, "claude-1", ev("r3", "read_artifact", map[string]any{}, other))
	list := `<artifact-content-authored-by-others/>` + "\n" + `{"artifacts":[` +
		`{"slug":"bbbbbbbb-0000-0000-0000-000000000002","title":"Mine","version":"v5","rel":"mine","updated_at":"2026-12-01T10:00:00Z","url":"https://claude.ai/artifact/B"},` +
		`{"slug":"cccccccc-0000-0000-0000-000000000003","title":"Theirs","rel":"shared"},` +
		`{"slug":"dddddddd-0000-0000-0000-000000000004","title":"Gone","rel":"mine","soft_deleted":true}]}`
	r.report(t, "claude-2", ev("l1", "list_artifacts", map[string]any{}, list))
	var slugs []string
	for _, a := range r.b.arts.list() {
		slugs = append(slugs, a.Slug+"="+a.Title)
	}
	if strings.Join(slugs, ",") != slug1+"=dateo,bbbbbbbb-0000-0000-0000-000000000002=Mine" {
		t.Fatalf("list: %v", slugs)
	}
	if a, _ := r.b.arts.info("bbbbbbbb-0000-0000-0000-000000000002"); a.Account != "claude-2@example.org" || len(a.Files) != 0 || a.Updated.Year() != 2026 {
		t.Fatalf("listed: %+v", a)
	}
}

func TestArtifactsPublishFilesAndAgentReads(t *testing.T) {
	r := newArtRig(t, t.TempDir())
	b64 := func(s string) string { return base64.StdEncoding.EncodeToString([]byte(s)) }
	files := ev("f1", "publish_files", map[string]any{"title": "Site", "files": []any{
		map[string]any{"as": "index.html", "path": "/w/site/index.html"}, map[string]any{"as": "css/site.css", "path": "/w/site/site.css"}}}, published("v1"))
	files["files"] = []any{map[string]any{"as": "index.html", "data": b64("a\nb\nc\nd\n")}, map[string]any{"as": "css/site.css", "data": b64("p{}")},
		map[string]any{"as": "../escape", "data": b64("x")}}
	r.report(t, "claude-3", files)
	again := ev("f2", "publish_files", map[string]any{"mode": "replace", "files": []any{map[string]any{"as": "index.html"}, map[string]any{"as": "img/logo.png"}}}, published("v2"))
	again["files"] = []any{map[string]any{"as": "index.html", "data": b64("one\ntwo\n")}, map[string]any{"as": "img/logo.png", "error": "too large"}}
	r.report(t, "claude-3", again)
	a, _ := r.b.arts.info(slug1)
	if len(a.Files) != 1 || a.Files[0].Path != "index.html" || !a.Stale || a.Title != "Site" {
		t.Fatalf("replace: %+v", a)
	}

	// Kept across a restart of the broker.
	r2 := newArtRig(t, r.b.arts.dir[:len(r.b.arts.dir)-len("/artifacts")])
	if got := r2.file(t, slug1, "index.html"); got != "one\ntwo\n" {
		t.Fatalf("after restart: %q", got)
	}
	r2.report(t, "claude-3", ev("f2", "publish_version", map[string]any{"content": "resent"}, published("v3")))
	if got := r2.file(t, slug1, "index.html"); got != "one\ntwo\n" {
		t.Fatal("an id seen before the restart was applied again")
	}

	// An agent reads the library with the gateway key, in lines.
	resp, body := r2.do(t, r2.hook, "GET", "/relay/artifacts?q=site", "hook", nil)
	if resp.StatusCode != 200 || !strings.Contains(string(body), `"slug":"`+slug1+`"`) || !strings.Contains(string(body), `"account":"claude-3@example.org"`) {
		t.Fatalf("agent list: %d %s", resp.StatusCode, body)
	}
	resp, body = r2.do(t, r2.hook, "GET", "/relay/artifacts/"+slug1+"?offset=2&limit=1", "hook", nil)
	var read map[string]any
	_ = json.Unmarshal(body, &read)
	if resp.StatusCode != 200 || read["text"] != "two\n" || read["total_lines"] != 2.0 || read["next_offset"] != nil {
		t.Fatalf("agent read: %d %s", resp.StatusCode, body)
	}
	if resp, _ := r2.do(t, r2.hook, "GET", "/relay/artifacts", "", nil); resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("no key: %d", resp.StatusCode)
	}
	if resp, _ := r2.do(t, r2.hook, "GET", "/relay/artifacts/"+slug1+"?path=css/site.css", "hook", nil); resp.StatusCode != http.StatusNotFound {
		t.Fatalf("removed file: %d", resp.StatusCode)
	}
}

func TestArtifactImportNeedsARelayThatReports(t *testing.T) {
	r := newArtRig(t, "")
	r.b.activity.agents = map[string]*Activity{"claude-1": {Agent: "claude-1", Updated: time.Now()}}
	resp, body := r.do(t, r.ui, "POST", "/api/artifacts/import", "ui", map[string]string{"agent": "claude-1"})
	if resp.StatusCode != http.StatusConflict || !strings.Contains(string(body), "recreate the agent") {
		t.Fatalf("old relay: %d %s", resp.StatusCode, body)
	}
	if resp, _ := r.do(t, r.ui, "POST", "/api/artifacts/import", "ui", map[string]string{"agent": "x; rm"}); resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("bad agent: %d", resp.StatusCode)
	}
	r.b.activity.agents["claude-1"].Features = []string{"artifacts"}
	r.b.activity.agents["claude-1"].Identity = map[string]string{"email": "alice@example.org"}
	// The agent's relay picks the start up and answers, as inbox-relay.py does.
	go func() {
		resp, body := r.do(t, r.hook, "GET", "/relay/next?agent=claude-1", "hook", nil)
		var d struct{ ID, Kind, Text string }
		_ = json.Unmarshal(body, &d)
		if resp.StatusCode != 200 || d.Kind != "start" || !strings.Contains(d.Text, "list_artifacts") {
			t.Errorf("delivery: %d %s", resp.StatusCode, body)
		}
		r.do(t, r.hook, "POST", "/relay/done", "hook", map[string]any{"id": d.ID, "ok": true, "pane": "%7"})
	}()
	resp, body = r.do(t, r.ui, "POST", "/api/artifacts/import", "ui", map[string]string{"agent": "claude-1"})
	if resp.StatusCode != 200 || !strings.Contains(string(body), `"pane":"%7"`) {
		t.Fatalf("import: %d %s", resp.StatusCode, body)
	}
	_, body = r.do(t, r.ui, "GET", "/api/artifacts", "ui", nil)
	if !strings.Contains(string(body), `"agents":[{"agent":"claude-1","account":"alice@example.org","ready":true}]`) {
		t.Fatalf("agents: %s", body)
	}
}
