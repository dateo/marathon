package main

import (
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"regexp"
	"sort"
	"strings"
)

// The .env editor in the web UI (Settings page), for admins (admin.go): the same
// values stackctl's Configuration step edits. The broker cannot read or write
// .env; the host worker reports its values in every report, secrets as set or
// not set only, and writes a change (operation env_save). Secrets are
// write-only: an empty field keeps the value. A save changes the file only;
// the containers pick it up when the configuration is applied (Containers page,
// Apply), as in stackctl.

// envRow is one key as the host worker reports it (tui/hostworker.go).
type envRow struct {
	Key         string `json:"key"`
	Value       string `json:"value,omitempty"` // never for a secret
	Secret      bool   `json:"secret,omitempty"`
	Set         bool   `json:"set"`               // has a non-empty value
	Missing     bool   `json:"missing,omitempty"` // not in .env (only in .env.example)
	Problem     string `json:"problem,omitempty"`
	Description string `json:"description,omitempty"`
	Group       string `json:"group,omitempty"`
	Default     string `json:"default,omitempty"`
	// Input: the field the Settings page draws (switch, choice, number, url;
	// tui/envinput.go), passed through as the worker sends it.
	Input json.RawMessage `json:"input,omitempty"`
	// Locked: the web UI shows the key but may not change it (webEditable).
	Locked bool `json:"locked,omitempty"`
}

type envReport struct {
	Path  string   `json:"path"`
	Error string   `json:"error,omitempty"` // e.g. no .env yet
	Rows  []envRow `json:"rows"`
}

const maxEnvValue = 4096

// webEditableKeys are the .env keys the web UI may change. Every other key
// decides what the host mounts, builds or runs (COMPOSE_*, host paths and
// folders, the image registry and versions, Docker for the agents, the iPhone's
// usbmuxd socket, the local agents' access, CA certificates, phei's source) or
// is a secret the stack generates itself: those stay with stackctl on the host,
// so a web admin cannot turn the web UI into a way onto the host. The host
// worker refuses the same keys (tui/envreport.go, webEditableKeys); keep the
// two lists equal (tests/test_stack.py checks).
var webEditableKeys = map[string]bool{
	"AGENT_COUNT": true, "LOCAL_AGENT_COUNT": true, "AGENT_DISPLAY_MODE": true,
	"AGENT_PORTS": true, "AGENT_PORT_BASE": true,
	"DOCKER_GATE_WAIT": true,
	"SPEECH_TO_TEXT":   true, "SPEECH_TO_TEXT_APP": true, "WHISPER_MODEL": true, "WHISPER_THREADS": true,
	"UP_WAIT": true, "UP_SHELL_AGE": true, "UP_RESUME": true,
	"STACK_PLUGINS": true, "PSTACK_SESSION_HOOK": true,
	"GITLAB_API_URL": true, "GITLAB_PERSONAL_ACCESS_TOKEN": true,
	"SENTRY_BASE_URL": true, "SENTRY_AUTH_TOKEN": true, "SENTRY_ORG_SLUG": true,
	"SONARQUBE_URL": true, "SONARQUBE_TOKEN": true, "SONARQUBE_TOOLSETS": true,
	"GITHUB_PERSONAL_ACCESS_TOKEN": true, "GITHUB_TOOLSETS": true, "GITHUB_HOST": true,
	"MEGALINTER_TIMEOUT": true, "MEGALINTER_CLIENT_TIMEOUT": true, "BROWSER_SHM_SIZE": true,
	"QEMU_MAX_VMS": true, "QEMU_MAX_MEMORY_MB": true, "QEMU_MAX_CPUS": true, "QEMU_FORWARD_PORTS": true,
	"BROKER_TOKEN": true, "BROKER_BIND": true, "BROKER_PORT": true, "BROKER_ALLOW": true,
	"BROKER_QUESTION_WAIT": true, "BROKER_PUBLIC_URL": true,
	"BROKER_APNS_KEY_ID": true, "BROKER_APNS_TEAM_ID": true, "BROKER_APNS_TOPIC": true, "BROKER_WEBPUSH_SUBJECT": true,
	"PHEI_PUBLIC_URL": true,
	"VLLM_URL":        true, "VLLM_API_KEY": true,
}

var webEditablePattern = regexp.MustCompile(`^(AGENT_[0-9]+_LABEL|BROKER_OIDC_[A-Z0-9_]+)$`)

func webEditable(key string) bool {
	return webEditableKeys[key] || webEditablePattern.MatchString(key)
}

// handleEnv returns .env as the worker last reported it.
func (b *Broker) handleEnv(w http.ResponseWriter, r *http.Request) {
	b.host.mu.Lock()
	defer b.host.mu.Unlock()
	b.host.expire()
	var env any
	if len(b.host.env) > 0 {
		env = b.host.env
		var rep envReport
		if json.Unmarshal(b.host.env, &rep) == nil {
			for i := range rep.Rows {
				rep.Rows[i].Locked = !webEditable(rep.Rows[i].Key)
			}
			env = rep
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"env":            env,
		"hostWorker":     b.host.workerConnected(),
		"workerOutdated": b.host.workerConnected() && !b.host.workerSupports("env_save"),
		"reportAt":       b.host.reportAt,
	})
}

// envSaveValues checks a change against the reported keys. Only keys the
// worker reported (in .env or .env.example) and the web UI may change
// (webEditable) may be written, without line breaks or $ (envSafe), and
// nothing is sent for a secret left empty.
func envSaveValues(rep envReport, set map[string]string) (map[string]string, error) {
	known := map[string]envRow{}
	for _, r := range rep.Rows {
		known[r.Key] = r
	}
	out := map[string]string{}
	for k, v := range set {
		row, ok := known[k]
		if !ok {
			return nil, fmt.Errorf("%s is not a setting of this stack", k)
		}
		if !webEditable(k) {
			return nil, fmt.Errorf("%s decides what the host mounts or runs: change it in stackctl on the host", k)
		}
		v = strings.TrimSpace(v)
		if row.Secret && v == "" {
			continue // write-only: empty keeps the secret
		}
		if len(v) > maxEnvValue {
			return nil, fmt.Errorf("%s is longer than %d characters", k, maxEnvValue)
		}
		if err := envSafe(k, v); err != nil {
			return nil, err
		}
		if !row.Secret && !row.Missing && v == row.Value {
			continue // unchanged
		}
		out[k] = v
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("nothing changed")
	}
	return out, nil
}

// handleEnvSave hands the changed values to the host worker, which checks them
// as stackctl does and writes .env.
func (b *Broker) handleEnvSave(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Set map[string]string `json:"set"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 256<<10)).Decode(&req); err != nil || len(req.Set) == 0 {
		fail(w, http.StatusBadRequest, "expected {set: {KEY: value}}")
		return
	}
	b.host.mu.Lock()
	defer b.host.mu.Unlock()
	b.host.expire()
	if !b.host.workerConnected() {
		fail(w, http.StatusConflict, "No host worker is connected, so .env cannot be saved. Start stackctl, or stackctl serve, on the host.")
		return
	}
	if !b.host.workerSupports("env_save") {
		fail(w, http.StatusConflict, outdatedWorker+".")
		return
	}
	var rep envReport
	if len(b.host.env) == 0 || json.Unmarshal(b.host.env, &rep) != nil || rep.Error != "" {
		fail(w, http.StatusConflict, "The host worker has not reported .env yet. "+capitalizeFirst(rep.Error))
		return
	}
	set, err := envSaveValues(rep, req.Set)
	if err != nil {
		fail(w, http.StatusUnprocessableEntity, capitalizeFirst(err.Error())+".")
		return
	}
	data, _ := json.Marshal(map[string]any{"set": set})
	j, err := b.host.queue(&hostJob{Action: "env_save", Title: hostOps["env_save"].title, Data: data})
	if err != nil {
		fail(w, http.StatusConflict, err.Error())
		return
	}
	keys := make([]string, 0, len(set))
	for k := range set {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	who, _ := b.sessionUser(r)
	log.Printf("web UI: %s asked to save .env: %s", firstNonEmptyStr(who, "a token session"), strings.Join(keys, ", "))
	writeJSON(w, http.StatusAccepted, j)
}
