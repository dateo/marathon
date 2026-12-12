package main

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"net/http"
	"strings"
)

// Agents authenticate on the hook listener with their own token,
// BROKER_HOOK_TOKEN in the agent container:
//
//	<agent>.<hex(HMAC-SHA256(BROKER_HOOK_SECRET, "marathon-hook:"+agent))>
//
// The token names the agent and proves it, so the broker needs only the secret
// (scripts/agents-config.py writes the secret and every agent's token into .env).
// No agent holds the secret: unlike MCP_GATEWAY_KEY, which the Claude agents
// need for the MCP bridges, it cannot be used to make another agent's token.
// Every handler behind hookAuth takes the agent from the token (hookAgent),
// never from X-Agent, ?agent= or a body field.

// hookToken is agent's token for the hook listener.
func hookToken(secret, agent string) string {
	m := hmac.New(sha256.New, []byte(secret))
	m.Write([]byte("marathon-hook:" + agent))
	return agent + "." + hex.EncodeToString(m.Sum(nil))
}

// hookTokenAgent is the agent token proves, or "" when it proves none.
func hookTokenAgent(secret, token string) string {
	i := strings.LastIndexByte(token, '.')
	if secret == "" || i < 0 || !agentRe.MatchString(token[:i]) {
		return ""
	}
	agent := token[:i]
	if subtle.ConstantTimeCompare([]byte(token), []byte(hookToken(secret, agent))) != 1 {
		return ""
	}
	return agent
}

type hookAgentKey struct{}

// hookAgent is the agent that authenticated the request (hookAuth).
func hookAgent(r *http.Request) string {
	a, _ := r.Context().Value(hookAgentKey{}).(string)
	return a
}

// hookAuth lets a request through with the agent its token proves. An X-Agent
// header or ?agent= naming another agent is refused; X-Agent is set to the
// agent, for handlers (the MCP server) that read it.
func (b *Broker) hookAuth(h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		agent := hookTokenAgent(b.cfg.HookSecret, strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer "))
		if agent == "" {
			fail(w, http.StatusUnauthorized, "bad token")
			return
		}
		if a := r.Header.Get("X-Agent"); a != "" && a != agent {
			fail(w, http.StatusForbidden, "X-Agent does not match the token")
			return
		}
		if a := r.URL.Query().Get("agent"); a != "" && a != agent {
			fail(w, http.StatusForbidden, "agent does not match the token")
			return
		}
		r.Header.Set("X-Agent", agent)
		h(w, r.WithContext(context.WithValue(r.Context(), hookAgentKey{}, agent)))
	}
}

// notFenced refuses what a fenced local-model agent (claude-local-N without
// LOCAL_AGENT_ACCESS=shared) must not reach: it has no internet and no MCP
// bridges, and the browsers would give it both.
func (b *Broker) notFenced(h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if b.fenced(hookAgent(r)) {
			fail(w, http.StatusForbidden, "not for local-model agents")
			return
		}
		h(w, r)
	}
}

func (b *Broker) fenced(agent string) bool {
	return !b.cfg.LocalShared && (strings.HasPrefix(agent, "claude-local-") || b.llm.IsLocal(agent))
}

// claimedAgent checks the agent a report names against the one that sent it:
// empty means the sender, another agent is refused (403).
func claimedAgent(w http.ResponseWriter, r *http.Request, claimed string) (string, bool) {
	agent := hookAgent(r)
	if claimed != "" && claimed != agent {
		fail(w, http.StatusForbidden, "agent does not match the token")
		return "", false
	}
	return agent, true
}
