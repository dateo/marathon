package main

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

// TestMeteredWriterSSE: usage and the first token are read from the events
// as they pass, even when a line is split between writes.
func TestMeteredWriterSSE(t *testing.T) {
	rr := httptest.NewRecorder()
	m := newMeteredWriter(rr)
	m.Header().Set("Content-Type", "text/event-stream")
	m.WriteHeader(http.StatusOK)
	time.Sleep(5 * time.Millisecond)
	for _, part := range []string{
		"event: message_start\ndata: {\"type\":\"message_start\",\"message\":{\"usage\":{\"input_tokens\":1200,\"cache_read_input_tokens\":800,\"output_tokens\":1}}}\n\n",
		"event: content_block_delta\ndata: {\"type\":\"content_block_de", "lta\",\"delta\":{\"text\":\"Hi\"}}\n\n",
		"event: message_delta\ndata: {\"type\":\"message_delta\",\"usage\":{\"output_tokens\":42}}\n\n",
	} {
		if _, err := m.Write([]byte(part)); err != nil {
			t.Fatal(err)
		}
	}
	c := m.call("qwen")
	if !c.Stream || c.Input != 2000 || c.Cached != 800 || c.Output != 42 || c.FirstMs < 5 || c.TotalMs < c.FirstMs {
		t.Fatalf("measured: %+v", c)
	}
	if rr.Body.Len() == 0 {
		t.Fatal("the answer did not pass through")
	}
}

// TestMeteredWriterJSONAndSummary: a JSON answer counts as a whole; failed
// requests count apart; the summary gives medians and rates.
func TestMeteredWriterJSONAndSummary(t *testing.T) {
	m := newMeteredWriter(httptest.NewRecorder())
	m.Header().Set("Content-Type", "application/json")
	m.Write([]byte(`{"type":"message","usage":{"input_tokens":300,"output_tokens":20}}`))
	c := m.call("qwen")
	if c.Stream || c.Input != 300 || c.Output != 20 || c.FirstMs == 0 {
		t.Fatalf("json: %+v", c)
	}

	var s llmStats
	s.add("claude-local-1", llmRequestStat{Status: 200, FirstMs: 1000, TotalMs: 3000, Input: 4000, Cached: 3000, Output: 100})
	s.add("claude-local-1", llmRequestStat{Status: 200, FirstMs: 2000, TotalMs: 4000, Input: 6000, Output: 100})
	s.add("claude-local-1", llmRequestStat{Status: 502})
	for i := 0; i < llmStatsKeep; i++ {
		s.add("claude-local-2", llmRequestStat{Status: 200, TotalMs: 10})
	}
	sum := s.summary()
	if len(sum) != 2 || sum[1].Requests != llmStatsKeep {
		t.Fatalf("summary: %+v", sum)
	}
	o := sum[0]
	if o.Requests != 2 || o.Failed != 1 || o.FirstMs != 2000 || o.TotalMs != 4000 || o.Input != 6000 {
		t.Fatalf("agent 1: %+v", o)
	}
	// 200 answer tokens in 4 s after the first token; 7000 uncached prompt tokens in 3 s.
	if o.OutputPerSec != 50 || int(o.PromptPerSec) != 2333 || o.CachedShare != 0.3 {
		t.Fatalf("rates: %+v", o)
	}
}
