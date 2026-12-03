package main

// How fast the local models answer: for every /llm/v1/messages request the
// gateway notes the time to the first token, the whole time and the tokens
// (prompt, of it read from the server's prefix cache, and answer). It reads
// them from the Anthropic answer it passes on (SSE events or JSON), so the
// vLLM pass-through and the translated OpenAI path are measured alike. The
// last requests per agent are kept in memory for the Containers page
// (/api/llm, "stats") and each one goes to the log.

import (
	"bytes"
	"encoding/json"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"
)

const llmStatsKeep = 50 // requests kept per agent

type llmRequestStat struct {
	At      time.Time `json:"at"`
	Model   string    `json:"model"`
	Status  int       `json:"status"`
	Stream  bool      `json:"stream"`
	FirstMs int64     `json:"firstMs"` // to the first token; 0: none
	TotalMs int64     `json:"totalMs"`
	Input   int       `json:"input"`  // prompt tokens
	Cached  int       `json:"cached"` // of them from the prefix cache, when the server says
	Output  int       `json:"output"` // answer tokens
}

type llmStats struct {
	mu    sync.Mutex
	calls map[string][]llmRequestStat // agent -> newest last
}

func (s *llmStats) add(agent string, c llmRequestStat) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.calls == nil {
		s.calls = map[string][]llmRequestStat{}
	}
	list := append(s.calls[agent], c)
	if len(list) > llmStatsKeep {
		list = list[len(list)-llmStatsKeep:]
	}
	s.calls[agent] = list
}

// llmStatsOut sums up an agent's last requests.
type llmStatsOut struct {
	Agent        string          `json:"agent"`
	Requests     int             `json:"requests"`
	Failed       int             `json:"failed"`
	FirstMs      int64           `json:"firstMs"`      // median time to the first token
	TotalMs      int64           `json:"totalMs"`      // median whole time
	Input        int             `json:"input"`        // median prompt tokens
	CachedShare  float64         `json:"cachedShare"`  // prompt tokens from the cache, of all; -1: not reported
	OutputPerSec float64         `json:"outputPerSec"` // answer tokens per second after the first
	PromptPerSec float64         `json:"promptPerSec"` // prompt tokens per second to the first token
	Last         *llmRequestStat `json:"last,omitempty"`
	Since        time.Time       `json:"since"`
}

func (s *llmStats) summary() []llmStatsOut {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := []llmStatsOut{}
	for agent, list := range s.calls {
		o := llmStatsOut{Agent: agent, CachedShare: -1}
		var first, total []int64
		var input []int
		var outTok, inTok, cached int
		var genMs, promptMs int64
		cacheSeen := false
		for i := range list {
			c := list[i]
			if c.Status >= 400 || c.Status == 0 {
				o.Failed++
				continue
			}
			o.Requests++
			total = append(total, c.TotalMs)
			input = append(input, c.Input)
			if c.FirstMs > 0 {
				first = append(first, c.FirstMs)
				promptMs += c.FirstMs
				genMs += c.TotalMs - c.FirstMs
				outTok += c.Output
				inTok += c.Input - c.Cached
			}
			if c.Cached > 0 {
				cacheSeen = true
			}
			cached += c.Cached
		}
		if len(list) > 0 {
			o.Last = &list[len(list)-1]
			o.Since = list[0].At
		}
		o.FirstMs, o.TotalMs = median64(first), median64(total)
		if len(input) > 0 {
			sort.Ints(input)
			o.Input = input[len(input)/2]
		}
		if genMs > 0 {
			o.OutputPerSec = float64(outTok) * 1000 / float64(genMs)
		}
		if promptMs > 0 {
			o.PromptPerSec = float64(inTok) * 1000 / float64(promptMs)
		}
		if cacheSeen {
			all := 0
			for _, c := range list {
				if c.Status < 400 && c.Status != 0 {
					all += c.Input
				}
			}
			if all > 0 {
				o.CachedShare = float64(cached) / float64(all)
			}
		}
		out = append(out, o)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Agent < out[j].Agent })
	return out
}

func median64(v []int64) int64 {
	if len(v) == 0 {
		return 0
	}
	sort.Slice(v, func(i, j int) bool { return v[i] < v[j] })
	return v[len(v)/2]
}

// meteredWriter is the gateway's response writer: it keeps the status (for
// the log), passes flushes on (SSE) and reads the usage and the first token
// from what goes through.
type meteredWriter struct {
	http.ResponseWriter
	status  int
	start   time.Time
	first   time.Time
	stream  bool
	pending []byte // an SSE line not yet complete
	body    []byte // a JSON answer, up to 1 MiB
	input   int
	cached  int
	output  int
}

func newMeteredWriter(w http.ResponseWriter) *meteredWriter {
	return &meteredWriter{ResponseWriter: w, status: http.StatusOK, start: time.Now()}
}

func (m *meteredWriter) WriteHeader(code int) {
	m.status = code
	m.stream = strings.HasPrefix(m.Header().Get("Content-Type"), "text/event-stream")
	m.ResponseWriter.WriteHeader(code)
}

func (m *meteredWriter) Write(p []byte) (int, error) {
	if m.status < 400 {
		if m.stream || strings.HasPrefix(m.Header().Get("Content-Type"), "text/event-stream") {
			m.stream = true
			m.scan(p)
		} else if len(m.body)+len(p) <= 1<<20 {
			m.body = append(m.body, p...)
		}
	}
	return m.ResponseWriter.Write(p)
}

func (m *meteredWriter) Flush() {
	if f, ok := m.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}
func (m *meteredWriter) Unwrap() http.ResponseWriter { return m.ResponseWriter }

// llmUsage is the usage of an Anthropic answer; the OpenAI field names come in
// when a server passes them on.
type llmUsage struct {
	Input       int `json:"input_tokens"`
	Output      int `json:"output_tokens"`
	CacheRead   int `json:"cache_read_input_tokens"`
	PromptCache *struct {
		Cached int `json:"cached_tokens"`
	} `json:"prompt_tokens_details"`
}

func (m *meteredWriter) take(u *llmUsage) {
	if u == nil {
		return
	}
	m.input = max(m.input, u.Input+u.CacheRead)
	m.output = max(m.output, u.Output)
	m.cached = max(m.cached, u.CacheRead)
	if u.PromptCache != nil {
		m.cached = max(m.cached, u.PromptCache.Cached)
	}
}

func (m *meteredWriter) scan(p []byte) {
	m.pending = append(m.pending, p...)
	for {
		i := bytes.IndexByte(m.pending, '\n')
		if i < 0 {
			break
		}
		line := bytes.TrimSpace(m.pending[:i])
		m.pending = m.pending[i+1:]
		data, ok := bytes.CutPrefix(line, []byte("data:"))
		if !ok {
			continue
		}
		var ev struct {
			Type    string    `json:"type"`
			Usage   *llmUsage `json:"usage"`
			Message *struct {
				Usage *llmUsage `json:"usage"`
			} `json:"message"`
		}
		if json.Unmarshal(bytes.TrimSpace(data), &ev) != nil {
			continue
		}
		switch ev.Type {
		case "message_start":
			if ev.Message != nil {
				m.take(ev.Message.Usage)
			}
		case "content_block_delta", "content_block_start":
			if m.first.IsZero() && ev.Type == "content_block_delta" {
				m.first = time.Now()
			}
		case "message_delta":
			m.take(ev.Usage)
		}
	}
	if len(m.pending) > 1<<20 { // no newline in a MiB: not SSE as expected
		m.pending = nil
	}
}

// call is what was measured, once the answer has gone out.
func (m *meteredWriter) call(model string) llmRequestStat {
	c := llmRequestStat{At: m.start, Model: model, Status: m.status, Stream: m.stream, TotalMs: time.Since(m.start).Milliseconds()}
	if !m.stream && m.status < 400 && len(m.body) > 0 {
		var resp struct {
			Usage *llmUsage `json:"usage"`
		}
		if json.Unmarshal(m.body, &resp) == nil {
			m.take(resp.Usage)
		}
		m.first = time.Now() // a JSON answer arrives whole
	}
	if !m.first.IsZero() {
		c.FirstMs = max(1, m.first.Sub(m.start).Milliseconds())
	}
	c.Input, c.Cached, c.Output = m.input, m.cached, m.output
	return c
}
