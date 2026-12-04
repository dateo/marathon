package main

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

// /api/inbox names each item's session: the relay's title or first prompt
// while it runs, the host's session list once it has ended.
func TestInboxItemsNameTheirSession(t *testing.T) {
	r := newArtRig(t, "")
	r.b.activity.agents = map[string]*Activity{"claude-1": {Agent: "claude-1", Updated: time.Now(), Sessions: []SessionActivity{
		{SessionID: "live-titled", Title: "Checkout payment retries"},
		{SessionID: "live-prompt", Prompt: "Fix the cart badge\nrounding in every locale"},
	}}}
	r.b.host.sessions = json.RawMessage(`{"sessions":[{"agent":"claude-1","id":"ended","title":"","firstPrompt":"Export the nightly feed"}]}`)
	for _, id := range []string{"live-titled", "live-prompt", "ended", "unknown"} {
		r.b.store.Add(&entry{Item: Item{ID: "i-" + id, Kind: "idle", Agent: "claude-1", SessionID: id, Summary: "Done"}, quiet: true})
	}
	_, body := r.do(t, r.ui, "GET", "/api/inbox", "ui", nil)
	var got struct{ Items []Item }
	if err := json.Unmarshal(body, &got); err != nil {
		t.Fatal(err)
	}
	titles := map[string]string{}
	for _, it := range got.Items {
		titles[it.SessionID] = it.SessionTitle
	}
	want := map[string]string{"live-titled": "Checkout payment retries", "live-prompt": "Fix the cart badge",
		"ended": "Export the nightly feed", "unknown": ""}
	for id, w := range want {
		if titles[id] != w {
			t.Errorf("%s: %q, want %q", id, titles[id], w)
		}
	}
	if long := sessionLabel(strings.Repeat("a", 200)); len([]rune(long)) != 120 || !strings.HasSuffix(long, "…") {
		t.Errorf("long title: %q", long)
	}
}
