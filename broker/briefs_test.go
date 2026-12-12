package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestBriefStoreKeepsTheNewestPerRepository(t *testing.T) {
	dir := t.TempDir()
	s := newBriefStore(dir)
	commit := func(i int) string { return strings.Repeat(string(rune('a'+i)), 40) }
	for i := 0; i < briefsPerRepo+2; i++ {
		if err := s.put("/src/app", repoBrief{Commit: commit(i), Written: time.Now(), Text: "v"}); err != nil {
			t.Fatal(err)
		}
	}
	_ = s.put("/src/app", repoBrief{Commit: commit(3), Written: time.Now(), Text: "again"}) // same commit: replaced, now newest
	got := newBriefStore(dir).get("/src/app")                                               // read back from disk
	if len(got) != briefsPerRepo || got[0].Commit != commit(3) || got[0].Text != "again" || got[1].Commit != commit(briefsPerRepo+1) {
		t.Fatalf("briefs: %+v", got)
	}
	for _, b := range got[1:] {
		if b.Commit == commit(3) {
			t.Fatal("the replaced brief is still there")
		}
	}
	var none *briefStore
	if none.get("/src/app") != nil || none.put("/src/app", repoBrief{}) == nil {
		t.Fatal("a nil store should keep nothing")
	}
}

func TestBriefHandlers(t *testing.T) {
	b := &Broker{briefs: newBriefStore("")}
	post := func(body any) *httptest.ResponseRecorder {
		raw, _ := json.Marshal(body)
		w := httptest.NewRecorder()
		b.handleRelayBriefSave(w, httptest.NewRequest("POST", "/relay/briefs", bytes.NewReader(raw)))
		return w
	}
	good := strings.Repeat("0f", 20)
	for _, bad := range []map[string]any{
		{"root": "src/app", "commit": good, "text": "x"},
		{"root": "/src/../etc", "commit": good, "text": "x"},
		{"root": "/src/app", "commit": "HEAD", "text": "x"},
		{"root": "/src/app", "commit": good, "text": "  "},
		{"root": "/src/app", "commit": good, "text": strings.Repeat("x", briefMaxBytes+1)},
	} {
		if w := post(bad); w.Code != http.StatusBadRequest {
			t.Fatalf("%v: %d", bad["root"], w.Code)
		}
	}
	if w := post(map[string]any{"root": "/src/app/", "commit": good, "text": "# app"}); w.Code != http.StatusOK {
		t.Fatalf("save: %d %s", w.Code, w.Body)
	}
	w := httptest.NewRecorder()
	b.handleRelayBriefs(w, httptest.NewRequest("GET", "/relay/briefs?root=/src/app", nil))
	var out struct {
		Root   string      `json:"root"`
		Briefs []repoBrief `json:"briefs"`
	}
	if err := json.NewDecoder(w.Body).Decode(&out); err != nil || out.Root != "/src/app" || len(out.Briefs) != 1 || out.Briefs[0].Text != "# app" {
		t.Fatalf("list: %v %+v", err, out)
	}
	if h := b.briefHint("claude-2", "/src/other"); !strings.Contains(h, "no brief yet") {
		t.Fatalf("hint without a brief: %q", h)
	}
	if h := b.briefHint("claude-local-1", "/src/app"); h != "" {
		t.Fatalf("a fenced local agent got a hint: %q", h)
	}
}

func TestWithBriefHint(t *testing.T) {
	if got := withBriefHint("Do it.", ""); got != "Do it." {
		t.Fatal(got)
	}
	if got := withBriefHint("Do it.", "Read the brief."); got != "Do it.\n\nRead the brief." {
		t.Fatal(got)
	}
	if got := withBriefHint("Do it.\nDone when: x", "Read the brief."); got != "Do it.\n\nRead the brief.\n\nDone when: x" {
		t.Fatalf("%q", got)
	}
}
