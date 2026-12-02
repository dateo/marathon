package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"strings"
)

// Translation for OpenAI-compatible model servers (type "openai": LM Studio,
// llama.cpp's server, TGI, LiteLLM, …): Claude Code speaks Anthropic's
// Messages API, these servers speak Chat Completions. A request is translated
// to /v1/chat/completions and the answer back, streamed (SSE) or whole, with
// text and tool calls. Thinking, images in tool results and server tools have
// no counterpart and are dropped. count_tokens is answered with an estimate.

// openAIRequest turns an Anthropic Messages request into a Chat Completions one.
func openAIRequest(body map[string]json.RawMessage) (map[string]any, error) {
	out := map[string]any{}
	var model string
	_ = json.Unmarshal(body["model"], &model)
	out["model"] = model
	var n int
	if json.Unmarshal(body["max_tokens"], &n) == nil && n > 0 {
		out["max_tokens"] = n
	}
	for _, k := range []string{"temperature", "top_p"} {
		if v, ok := body[k]; ok {
			out[k] = v
		}
	}
	if v, ok := body["stop_sequences"]; ok {
		out["stop"] = v
	}
	var stream bool
	_ = json.Unmarshal(body["stream"], &stream)
	if stream {
		out["stream"] = true
		out["stream_options"] = map[string]any{"include_usage": true}
	}

	var msgs []map[string]any
	if sys := strings.Join(textOf(body["system"]), "\n\n"); sys != "" {
		msgs = append(msgs, map[string]any{"role": "system", "content": sys})
	}
	var in []struct {
		Role    string          `json:"role"`
		Content json.RawMessage `json:"content"`
	}
	if err := json.Unmarshal(body["messages"], &in); err != nil {
		return nil, fmt.Errorf("messages: %w", err)
	}
	for _, m := range in {
		var str string
		if json.Unmarshal(m.Content, &str) == nil {
			msgs = append(msgs, map[string]any{"role": m.Role, "content": str})
			continue
		}
		var blocks []struct {
			Type      string          `json:"type"`
			Text      string          `json:"text"`
			ID        string          `json:"id"`
			Name      string          `json:"name"`
			Input     json.RawMessage `json:"input"`
			ToolUseID string          `json:"tool_use_id"`
			Content   json.RawMessage `json:"content"`
			IsError   bool            `json:"is_error"`
			Source    struct {
				Type      string `json:"type"`
				MediaType string `json:"media_type"`
				Data      string `json:"data"`
				URL       string `json:"url"`
			} `json:"source"`
		}
		if err := json.Unmarshal(m.Content, &blocks); err != nil {
			return nil, fmt.Errorf("content: %w", err)
		}
		var parts []map[string]any
		var calls []map[string]any
		for _, b := range blocks {
			switch b.Type {
			case "text":
				parts = append(parts, map[string]any{"type": "text", "text": b.Text})
			case "image":
				u := b.Source.URL
				if b.Source.Type == "base64" {
					u = "data:" + b.Source.MediaType + ";base64," + b.Source.Data
				}
				if u != "" {
					parts = append(parts, map[string]any{"type": "image_url", "image_url": map[string]any{"url": u}})
				}
			case "tool_use":
				args := string(b.Input)
				if args == "" || args == "null" {
					args = "{}"
				}
				calls = append(calls, map[string]any{"id": b.ID, "type": "function",
					"function": map[string]any{"name": b.Name, "arguments": args}})
			case "tool_result":
				// A tool's answer is a message of its own, before the user's text.
				text := strings.Join(textOf(b.Content), "\n")
				if b.IsError {
					text = "Error: " + text
				}
				msgs = append(msgs, map[string]any{"role": "tool", "tool_call_id": b.ToolUseID, "content": text})
			}
			// thinking, redacted_thinking, server tools: no counterpart
		}
		msg := map[string]any{"role": m.Role}
		switch {
		case m.Role == "assistant":
			var text []string
			for _, p := range parts {
				if t, ok := p["text"].(string); ok {
					text = append(text, t)
				}
			}
			msg["content"] = strings.Join(text, "")
			if len(calls) > 0 {
				msg["tool_calls"] = calls
			}
			if len(text) == 0 && len(calls) == 0 {
				continue
			}
		case len(parts) == 0:
			continue // only tool results
		case len(parts) == 1 && parts[0]["type"] == "text":
			msg["content"] = parts[0]["text"]
		default:
			msg["content"] = parts
		}
		msgs = append(msgs, msg)
	}
	out["messages"] = msgs

	var tools []struct {
		Name        string          `json:"name"`
		Description string          `json:"description"`
		InputSchema json.RawMessage `json:"input_schema"`
	}
	_ = json.Unmarshal(body["tools"], &tools)
	var fns []map[string]any
	for _, t := range tools {
		if len(t.InputSchema) == 0 {
			continue // a server tool (web search, …)
		}
		fns = append(fns, map[string]any{"type": "function", "function": map[string]any{
			"name": t.Name, "description": t.Description, "parameters": t.InputSchema}})
	}
	if len(fns) > 0 {
		out["tools"] = fns
		var choice struct{ Type, Name string }
		if json.Unmarshal(body["tool_choice"], &choice) == nil {
			switch choice.Type {
			case "auto":
				out["tool_choice"] = "auto"
			case "any":
				out["tool_choice"] = "required"
			case "none":
				out["tool_choice"] = "none"
			case "tool":
				out["tool_choice"] = map[string]any{"type": "function", "function": map[string]any{"name": choice.Name}}
			}
		}
	}
	return out, nil
}

// anthropicStop maps a Chat Completions finish reason to a Messages stop reason.
func anthropicStop(finish string) string {
	switch finish {
	case "length":
		return "max_tokens"
	case "tool_calls", "function_call":
		return "tool_use"
	default:
		return "end_turn"
	}
}

type openAIUsage struct {
	PromptTokens     int `json:"prompt_tokens"`
	CompletionTokens int `json:"completion_tokens"`
}

type openAIToolCall struct {
	Index    int    `json:"index"`
	ID       string `json:"id"`
	Function struct {
		Name      string `json:"name"`
		Arguments string `json:"arguments"`
	} `json:"function"`
}

// anthropicMessage turns a whole Chat Completions answer into a Messages one.
func anthropicMessage(raw []byte, model string) (map[string]any, error) {
	var resp struct {
		ID      string `json:"id"`
		Choices []struct {
			Message struct {
				Content   *string          `json:"content"`
				ToolCalls []openAIToolCall `json:"tool_calls"`
			} `json:"message"`
			FinishReason string `json:"finish_reason"`
		} `json:"choices"`
		Usage openAIUsage `json:"usage"`
	}
	if err := json.Unmarshal(raw, &resp); err != nil {
		return nil, err
	}
	if len(resp.Choices) == 0 {
		return nil, fmt.Errorf("the answer has no choices")
	}
	c := resp.Choices[0]
	content := []map[string]any{}
	if c.Message.Content != nil && *c.Message.Content != "" {
		content = append(content, map[string]any{"type": "text", "text": *c.Message.Content})
	}
	for _, tc := range c.Message.ToolCalls {
		content = append(content, map[string]any{"type": "tool_use", "id": tc.ID, "name": tc.Function.Name, "input": toolInput(tc.Function.Arguments)})
	}
	stop := anthropicStop(c.FinishReason)
	if len(c.Message.ToolCalls) > 0 {
		stop = "tool_use"
	}
	return map[string]any{"id": messageID(resp.ID), "type": "message", "role": "assistant", "model": model,
		"content": content, "stop_reason": stop, "stop_sequence": nil,
		"usage": map[string]any{"input_tokens": resp.Usage.PromptTokens, "output_tokens": resp.Usage.CompletionTokens}}, nil
}

func toolInput(args string) json.RawMessage {
	if strings.TrimSpace(args) == "" {
		return json.RawMessage("{}")
	}
	var v map[string]any
	if json.Unmarshal([]byte(args), &v) != nil {
		raw, _ := json.Marshal(map[string]any{"_raw": args}) // not JSON: keep it visible
		return raw
	}
	return json.RawMessage(args)
}

func messageID(id string) string {
	if id == "" {
		return "msg_local"
	}
	return "msg_" + strings.TrimPrefix(id, "chatcmpl-")
}

// anthropicStream reads a Chat Completions SSE stream and writes Messages
// events: message_start, a content block per text run and tool call (with
// their deltas), message_delta with the stop reason and usage, message_stop.
type anthropicStream struct {
	w       io.Writer
	flush   func()
	model   string
	started bool
	block   int    // index of the open block, -1 none
	kind    string // "text" or "tool_use"
	next    int    // index of the next block
	tools   map[int]int
	stop    string
	usage   openAIUsage
}

func (s *anthropicStream) event(name string, data map[string]any) {
	raw, _ := json.Marshal(data)
	fmt.Fprintf(s.w, "event: %s\ndata: %s\n\n", name, raw)
	s.flush()
}

func (s *anthropicStream) start(id string) {
	if s.started {
		return
	}
	s.started = true
	s.event("message_start", map[string]any{"type": "message_start", "message": map[string]any{
		"id": messageID(id), "type": "message", "role": "assistant", "model": s.model, "content": []any{},
		"stop_reason": nil, "stop_sequence": nil, "usage": map[string]any{"input_tokens": 0, "output_tokens": 0}}})
}

func (s *anthropicStream) closeBlock() {
	if s.block >= 0 {
		s.event("content_block_stop", map[string]any{"type": "content_block_stop", "index": s.block})
		s.block, s.kind = -1, ""
	}
}

func (s *anthropicStream) openBlock(kind string, block map[string]any) {
	s.closeBlock()
	s.block, s.kind = s.next, kind
	s.next++
	s.event("content_block_start", map[string]any{"type": "content_block_start", "index": s.block, "content_block": block})
}

func (s *anthropicStream) chunk(raw []byte) {
	var c struct {
		ID      string `json:"id"`
		Choices []struct {
			Delta struct {
				Content   string           `json:"content"`
				ToolCalls []openAIToolCall `json:"tool_calls"`
			} `json:"delta"`
			FinishReason *string `json:"finish_reason"`
		} `json:"choices"`
		Usage *openAIUsage `json:"usage"`
	}
	if json.Unmarshal(raw, &c) != nil {
		return
	}
	s.start(c.ID)
	if c.Usage != nil {
		s.usage = *c.Usage
	}
	for _, ch := range c.Choices {
		if ch.Delta.Content != "" {
			if s.kind != "text" {
				s.openBlock("text", map[string]any{"type": "text", "text": ""})
			}
			s.event("content_block_delta", map[string]any{"type": "content_block_delta", "index": s.block,
				"delta": map[string]any{"type": "text_delta", "text": ch.Delta.Content}})
		}
		for _, tc := range ch.Delta.ToolCalls {
			idx, known := s.tools[tc.Index]
			if !known || (tc.ID != "" && s.kind != "tool_use") {
				id := tc.ID
				if id == "" {
					id = fmt.Sprintf("toolu_local_%d", tc.Index)
				}
				s.openBlock("tool_use", map[string]any{"type": "tool_use", "id": id, "name": tc.Function.Name, "input": map[string]any{}})
				s.tools[tc.Index] = s.block
				idx = s.block
			}
			if tc.Function.Arguments != "" && idx == s.block {
				s.event("content_block_delta", map[string]any{"type": "content_block_delta", "index": s.block,
					"delta": map[string]any{"type": "input_json_delta", "partial_json": tc.Function.Arguments}})
			}
		}
		if ch.FinishReason != nil && *ch.FinishReason != "" {
			s.stop = anthropicStop(*ch.FinishReason)
			if len(s.tools) > 0 {
				s.stop = "tool_use"
			}
		}
	}
}

func (s *anthropicStream) finish() {
	s.start("")
	s.closeBlock()
	if s.stop == "" {
		s.stop = "end_turn"
	}
	s.event("message_delta", map[string]any{"type": "message_delta",
		"delta": map[string]any{"stop_reason": s.stop, "stop_sequence": nil},
		"usage": map[string]any{"input_tokens": s.usage.PromptTokens, "output_tokens": s.usage.CompletionTokens}})
	s.event("message_stop", map[string]any{"type": "message_stop"})
}

// anthropicError answers in the Messages API's error shape.
func anthropicError(w http.ResponseWriter, status int, msg string) {
	kind := "api_error"
	switch {
	case status == http.StatusBadRequest:
		kind = "invalid_request_error"
	case status == http.StatusUnauthorized || status == http.StatusForbidden:
		kind = "authentication_error"
	case status == http.StatusTooManyRequests:
		kind = "rate_limit_error"
	case status == http.StatusServiceUnavailable:
		kind = "overloaded_error"
	}
	writeJSON(w, status, map[string]any{"type": "error", "error": map[string]any{"type": kind, "message": msg}})
}

// serveOpenAI answers a Messages request from an OpenAI-compatible server.
func (g *llmGateway) serveOpenAI(w http.ResponseWriter, r *http.Request, srv *llmServer, body map[string]json.RawMessage) {
	var model string
	_ = json.Unmarshal(body["model"], &model)
	if strings.HasSuffix(r.URL.Path, "/count_tokens") {
		// No counterpart: about four characters a token, enough for Claude Code's budget.
		raw, _ := json.Marshal(map[string]any{"system": body["system"], "messages": body["messages"], "tools": body["tools"]})
		writeJSON(w, http.StatusOK, map[string]any{"input_tokens": len(raw)/4 + 1})
		return
	}
	req, err := openAIRequest(body)
	if err != nil {
		anthropicError(w, http.StatusBadRequest, "cannot translate the request: "+err.Error())
		return
	}
	raw, _ := json.Marshal(req)
	up, _ := http.NewRequestWithContext(r.Context(), http.MethodPost, srv.base.String()+"/v1/chat/completions", bytes.NewReader(raw))
	up.Header.Set("Content-Type", "application/json")
	if srv.Key != "" {
		up.Header.Set("Authorization", "Bearer "+srv.Key)
	}
	resp, err := g.stream.Do(up)
	if err != nil {
		if r.Context().Err() == nil {
			log.Printf("llm: %s: %v", srv.ID, err)
		}
		anthropicError(w, http.StatusBadGateway, "the local model server did not answer: "+err.Error())
		return
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		head, _ := io.ReadAll(io.LimitReader(resp.Body, 2048))
		msg := strings.TrimSpace(string(head))
		log.Printf("llm: the model server answered /v1/chat/completions %s: %s", resp.Status, msg)
		var e struct {
			Error struct{ Message string } `json:"error"`
		}
		if json.Unmarshal(head, &e) == nil && e.Error.Message != "" {
			msg = e.Error.Message
		}
		anthropicError(w, resp.StatusCode, msg)
		return
	}
	if req["stream"] != true {
		all, err := io.ReadAll(io.LimitReader(resp.Body, llmMaxBody))
		var msg map[string]any
		if err == nil {
			msg, err = anthropicMessage(all, model)
		}
		if err != nil {
			anthropicError(w, http.StatusBadGateway, "cannot read the model server's answer: "+err.Error())
			return
		}
		writeJSON(w, http.StatusOK, msg)
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.WriteHeader(http.StatusOK)
	flusher, _ := w.(http.Flusher)
	s := &anthropicStream{w: w, model: model, block: -1, tools: map[int]int{}, flush: func() {
		if flusher != nil {
			flusher.Flush()
		}
	}}
	sc := bufio.NewScanner(resp.Body)
	sc.Buffer(make([]byte, 64<<10), 8<<20)
	for sc.Scan() {
		data, ok := strings.CutPrefix(sc.Text(), "data:")
		if !ok {
			continue
		}
		data = strings.TrimSpace(data)
		if data == "[DONE]" {
			break
		}
		s.chunk([]byte(data))
	}
	if err := sc.Err(); err != nil && r.Context().Err() == nil {
		log.Printf("llm: %s stream: %v", srv.ID, err)
	}
	if r.Context().Err() == nil {
		s.finish()
	}
}
