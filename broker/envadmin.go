package main

import (
	"encoding/json"
	"fmt"
	"log"
	"net/http"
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
}

type envReport struct {
	Path  string   `json:"path"`
	Error string   `json:"error,omitempty"` // e.g. no .env yet
	Rows  []envRow `json:"rows"`
}

const maxEnvValue = 4096

// handleEnv returns .env as the worker last reported it.
func (b *Broker) handleEnv(w http.ResponseWriter, r *http.Request) {
	b.host.mu.Lock()
	defer b.host.mu.Unlock()
	b.host.expire()
	var env any
	if len(b.host.env) > 0 {
		env = b.host.env
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"env":            env,
		"hostWorker":     b.host.workerConnected(),
		"workerOutdated": b.host.workerConnected() && !b.host.workerSupports("env_save"),
		"reportAt":       b.host.reportAt,
	})
}

// envSaveValues checks a change against the reported keys. Only keys the
// worker reported (in .env or .env.example) may be written, without line
// breaks or $ (envSafe), and nothing is sent for a secret left empty.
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
