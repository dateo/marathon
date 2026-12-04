package main

import (
	"encoding/base64"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"
)

// A file for a chat message goes to the agent's relay, which saves it and
// answers the path.
func TestChatUploadGoesThroughTheRelay(t *testing.T) {
	r := newArtRig(t, "")
	r.b.activity.agents = map[string]*Activity{"claude-1": {Agent: "claude-1", Updated: time.Now()}}
	sid := "5b8f2a52-1111-2222-3333-444455556666"
	photo := base64.StdEncoding.EncodeToString([]byte("\x89PNG not really"))
	up := func(body map[string]string) (*http.Response, []byte) {
		return r.do(t, r.ui, "POST", "/api/chat/upload", "ui", body)
	}

	for name, c := range map[string]struct {
		body map[string]string
		code int
		says string
	}{
		"bad agent":   {map[string]string{"agent": "x; rm", "session": sid, "name": "a.png", "data": photo}, 400, "required"},
		"bad session": {map[string]string{"agent": "claude-1", "session": "../x", "name": "a.png", "data": photo}, 400, "required"},
		"no name":     {map[string]string{"agent": "claude-1", "session": sid, "name": " ", "data": photo}, 400, "required"},
		"not base64":  {map[string]string{"agent": "claude-1", "session": sid, "name": "a.png", "data": "%%%"}, 400, "base64"},
		"empty":       {map[string]string{"agent": "claude-1", "session": sid, "name": "a.png", "data": ""}, 400, "empty"},
		"old relay":   {map[string]string{"agent": "claude-1", "session": sid, "name": "a.png", "data": photo}, 409, "Rebuild the agent image"},
	} {
		if resp, body := up(c.body); resp.StatusCode != c.code || !strings.Contains(string(body), c.says) {
			t.Errorf("%s: %d %s", name, resp.StatusCode, body)
		}
	}
	big := base64.StdEncoding.EncodeToString(make([]byte, chatUploadMax+1))
	if resp, body := up(map[string]string{"agent": "claude-1", "session": sid, "name": "big.bin", "data": big}); resp.StatusCode != http.StatusRequestEntityTooLarge {
		t.Errorf("too large: %d %s", resp.StatusCode, body)
	}

	r.b.activity.agents["claude-1"].Features = []string{"uploads"}
	r.b.store.mu.Lock()
	r.b.store.relaySeen["claude-1"] = time.Now()
	r.b.store.mu.Unlock()
	go func() {
		resp, body := r.do(t, r.hook, "GET", "/relay/next?agent=claude-1", "hook", nil)
		var d struct{ ID, Kind, Session, Text, Data string }
		_ = json.Unmarshal(body, &d)
		if resp.StatusCode != 200 || d.Kind != "upload" || d.Session != sid || d.Text != "IMG 1.png" || d.Data != photo {
			t.Errorf("delivery: %d %s", resp.StatusCode, body)
		}
		r.do(t, r.hook, "POST", "/relay/done", "hook", map[string]any{"id": d.ID, "ok": true,
			"data": map[string]any{"path": "/home/dev/chat-uploads/" + sid + "/IMG_1.png", "bytes": 15}})
	}()
	resp, body := up(map[string]string{"agent": "claude-1", "session": sid, "name": "IMG 1.png", "data": photo})
	var got struct {
		Path, Name string
		Bytes      int
	}
	_ = json.Unmarshal(body, &got)
	if resp.StatusCode != 200 || got.Path != "/home/dev/chat-uploads/"+sid+"/IMG_1.png" || got.Name != "IMG_1.png" || got.Bytes != 15 {
		t.Fatalf("upload: %d %s", resp.StatusCode, body)
	}
}
