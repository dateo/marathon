package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
)

// Request is one question to the user: which agent wants what. Summary is
// one line; Detail may hold more lines.
type Request struct {
	Agent, Action, Summary, Detail string
}

// Decision is the user's answer. Message is the reason given with a deny.
type Decision struct {
	Allow   bool
	Message string
}

// Asker puts a question to the user and waits for the answer. It must give
// up when ctx is done.
type Asker interface {
	Ask(ctx context.Context, q Request) (Decision, error)
}

// brokerAsker asks through the session broker's POST /hook/docker, which
// holds the request open until the user answers in the inbox. Cancelling
// the request makes the broker drop the question.
type brokerAsker struct {
	URL, Token string
	Client     *http.Client
}

func (b brokerAsker) Ask(ctx context.Context, q Request) (Decision, error) {
	body, err := json.Marshal(map[string]string{
		"agent": q.Agent, "action": q.Action, "summary": q.Summary, "detail": q.Detail})
	if err != nil {
		return Decision{}, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimSuffix(b.URL, "/")+"/hook/docker", bytes.NewReader(body))
	if err != nil {
		return Decision{}, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+b.Token)
	client := b.Client
	if client == nil {
		client = http.DefaultClient
	}
	resp, err := client.Do(req)
	if err != nil {
		return Decision{}, err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	if err != nil {
		return Decision{}, err
	}
	if resp.StatusCode != http.StatusOK {
		return Decision{}, fmt.Errorf("broker answered %d: %s", resp.StatusCode, strings.TrimSpace(string(raw)))
	}
	var reply struct {
		HookSpecificOutput struct {
			Decision struct {
				Behavior string `json:"behavior"`
				Message  string `json:"message"`
			} `json:"decision"`
		} `json:"hookSpecificOutput"`
	}
	if err := json.Unmarshal(raw, &reply); err != nil {
		return Decision{}, fmt.Errorf("unreadable broker answer: %v", err)
	}
	d := reply.HookSpecificOutput.Decision
	// Only an explicit allow allows; anything else is a deny.
	return Decision{Allow: d.Behavior == "allow", Message: d.Message}, nil
}
