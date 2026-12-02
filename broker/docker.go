package main

import (
	"encoding/json"
	"log"
	"net/http"
	"time"
)

// docker-gate asks here before an agent's Docker pulls or starts: the question
// lands in the inbox as a permission item and the call blocks until the user
// answers. Only docker-gate holds DOCKER_GATE_TOKEN; the agents' hook token
// would let any agent put questions in the inbox in the gate's name.

func (b *Broker) handleDockerHook(w http.ResponseWriter, r *http.Request) {
	if b.cfg.DockerGateToken == "" {
		fail(w, http.StatusNotFound, "docker questions are off: set DOCKER_GATE_TOKEN for docker-gate and the broker")
		return
	}
	if !bearer(r, b.cfg.DockerGateToken) {
		fail(w, http.StatusUnauthorized, "bad token")
		return
	}
	var in struct{ Agent, Action, Summary, Detail string }
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&in); err != nil {
		fail(w, http.StatusBadRequest, "send {agent, action, summary, detail}")
		return
	}
	if !agentRe.MatchString(in.Agent) {
		fail(w, http.StatusBadRequest, "agent is invalid")
		return
	}
	it := Item{ID: newID(), Agent: in.Agent, Kind: "permission", Tool: "Docker", Summary: in.Summary, Detail: in.Detail,
		Created: time.Now(), Status: "pending"}
	log.Printf("%s: docker %s", in.Agent, in.Action)
	b.block(w, r, &entry{Item: it, reply: make(chan any, 1)}, 0)
}
