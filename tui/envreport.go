package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"path/filepath"
	"sort"
	"strings"
)

// .env and the web inbox's address for the web UI's Settings page (admins
// only, broker/envadmin.go and broker/phone.go). The worker reports .env with
// every key of .env and .env.example, as the Env tab lists them, but never a
// secret's value; it writes a change from the page (operation env_save) after
// the same checks as the Env tab.

type hostEnvRow struct {
	Key         string `json:"key"`
	Value       string `json:"value,omitempty"`
	Secret      bool   `json:"secret,omitempty"`
	Set         bool   `json:"set"`
	Missing     bool   `json:"missing,omitempty"`
	Problem     string `json:"problem,omitempty"`
	Description string `json:"description,omitempty"`
	Group       string `json:"group,omitempty"`
	Default     string `json:"default,omitempty"`
	// Input: the field the Settings page draws (envinput.go); none: text.
	Input *envInput `json:"input,omitempty"`
}

type hostEnvReport struct {
	Path  string       `json:"path"`
	Error string       `json:"error,omitempty"`
	Rows  []hostEnvRow `json:"rows"`
}

type hostWebAddress struct {
	Address  string `json:"address"`
	Loopback bool   `json:"loopback"`
	Allow    string `json:"allow"`
}

// webAddressOf is the address a browser uses: BROKER_BIND, or for "all
// interfaces" the first VPN or LAN address of this machine.
func webAddressOf(get func(string) string) (base string, loopback bool) {
	host := firstNonEmpty(get("BROKER_BIND"), "127.0.0.1")
	if host == "0.0.0.0" || host == "::" {
		host = "127.0.0.1"
		for _, c := range bindChoices() {
			if c.addr != "127.0.0.1" && c.addr != "0.0.0.0" {
				host = c.addr
				break
			}
		}
	}
	ip := net.ParseIP(host)
	return "http://" + net.JoinHostPort(host, firstNonEmpty(get("BROKER_PORT"), "8791")) + "/",
		ip != nil && ip.IsLoopback()
}

// envReport lists .env for the web UI: keys of .env in file order, then keys
// only in .env.example.
func envReport(root string, env *EnvFile) hostEnvReport {
	r := hostEnvReport{Path: ".env", Rows: []hostEnvRow{}}
	if env == nil {
		r.Error = "there is no .env yet; run the setup guide in stackctl first"
		return r
	}
	meta, order := LoadMeta(filepath.Join(root, ".env.example"))
	add := func(k string, present bool) {
		v, _ := env.Get(k)
		row := hostEnvRow{Key: k, Secret: isSecret(k), Set: v != "", Missing: !present,
			Description: meta[k].Description, Group: meta[k].Group, Default: meta[k].Default,
			Input: envInputFor(k, meta[k].Default)}
		if present {
			row.Problem = Validate(root, k, v)
		}
		if row.Secret {
			row.Default = ""
		} else {
			row.Value = v
		}
		r.Rows = append(r.Rows, row)
	}
	have := map[string]bool{}
	for _, k := range env.Keys() {
		have[k] = true
		add(k, true)
	}
	for _, k := range order {
		if !have[k] {
			add(k, false)
		}
	}
	return r
}

// saveEnvChange writes the web UI's change (operation env_save): only keys of
// .env or .env.example, no line breaks or $, and every value must pass the
// Env tab's checks.
func saveEnvChange(root string, env *EnvFile, data json.RawMessage) (string, error) {
	var req struct {
		Set map[string]string `json:"set"`
	}
	if err := json.Unmarshal(data, &req); err != nil || len(req.Set) == 0 {
		return "", errors.New("the operation carried no values")
	}
	if env == nil {
		return "", errors.New("there is no .env; run the setup guide first")
	}
	meta, _ := LoadMeta(filepath.Join(root, ".env.example"))
	keys := make([]string, 0, len(req.Set))
	for k := range req.Set {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var problems []string
	for _, k := range keys {
		v := req.Set[k]
		_, inFile := env.Get(k)
		if _, known := meta[k]; !inFile && !known {
			return "", fmt.Errorf("%s is not in .env or .env.example", k)
		}
		if strings.ContainsAny(v, "\r\n\x00$") {
			return "", fmt.Errorf("%s must not contain line breaks or $", k)
		}
		if p := Validate(root, k, v); p != "" {
			problems = append(problems, k+": "+p)
		}
	}
	if len(problems) > 0 {
		return "", fmt.Errorf("nothing saved: %s", strings.Join(problems, "; "))
	}
	for _, k := range keys {
		env.Set(k, req.Set[k])
	}
	if err := env.Save(); err != nil {
		return "", fmt.Errorf("saving .env: %w", err)
	}
	return fmt.Sprintf("Saved %s to .env: %s.", plural(len(keys), "value"), strings.Join(keys, ", ")), nil
}
