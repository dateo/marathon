package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// A broker restart (a fresh MCP handler that knows no sessions) is invisible
// to a connected agent: its next call revives the session under the same id.
func TestMCPSessionSurvivesRestart(t *testing.T) {
	b := &Broker{store: NewStore()}
	var cur atomic.Value
	cur.Store(b.mcpHandler())
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		cur.Load().(http.Handler).ServeHTTP(w, r)
	}))
	defer srv.Close()

	hc := &http.Client{Transport: headerRT{map[string]string{"X-Agent": "claude-1"}, http.DefaultTransport}}
	c := mcp.NewClient(&mcp.Implementation{Name: "test-agent", Version: "1"}, nil)
	cs, err := c.Connect(context.Background(), &mcp.StreamableClientTransport{Endpoint: srv.URL, HTTPClient: hc, MaxRetries: -1}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer cs.Close()
	before := cs.ID()
	run := func() {
		res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{Name: "notify_start", Arguments: map[string]any{"title": "Job"}})
		if err != nil || res.IsError {
			t.Fatalf("notify_start: %v %+v", err, res)
		}
	}
	run()

	cur.Store(b.mcpHandler()) // the restart
	run()
	if cs.ID() != before {
		t.Fatalf("session id changed: %s → %s", before, cs.ID())
	}

}
