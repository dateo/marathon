package main

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
)

const testHookSecret = "test-hook-secret"

// legacyHook lets tests that are not about authentication keep sending the
// token "hook": it becomes the hook token of the agent the request names
// (X-Agent, ?agent=, the body's "agent", for /relay/done the delivery's,
// else claude-1). hookauth_test.go tests the tokens themselves, without it.
func legacyHook(b *Broker, h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") == "Bearer hook" {
			agent := firstNonEmptyStr(r.Header.Get("X-Agent"), r.URL.Query().Get("agent"))
			if agent == "" && r.Body != nil {
				raw, _ := io.ReadAll(r.Body)
				r.Body = io.NopCloser(bytes.NewReader(raw))
				var body struct{ Agent, ID string }
				_ = json.Unmarshal(raw, &body)
				agent = body.Agent
				if r.URL.Path == "/relay/done" {
					b.store.mu.Lock()
					if d := b.store.inflight[body.ID]; d != nil {
						agent = d.Agent
					}
					b.store.mu.Unlock()
				}
			}
			r.Header.Set("Authorization", "Bearer "+hookToken(testHookSecret, firstNonEmptyStr(agent, "claude-1")))
		}
		h.ServeHTTP(w, r)
	})
}
