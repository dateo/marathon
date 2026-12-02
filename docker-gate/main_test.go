package main

import (
	"strings"
	"testing"
	"time"
)

func TestLoadConfig(t *testing.T) {
	base := map[string]string{"DOCKER_GATE_TOKEN": "t", "DOCKER_BIND_ROOTS": "/home/dev/src/repos:/srv/data"}
	env := func(over map[string]string) func(string) string {
		return func(k string) string {
			if v, ok := over[k]; ok {
				return v
			}
			return base[k]
		}
	}

	c, err := loadConfig(env(nil))
	if err != nil {
		t.Fatal(err)
	}
	if c.Listen != ":2375" || c.DindURL != "https://dind:2376" || c.CertPath != "/certs/client" ||
		c.BrokerURL != "http://session-broker:8790" || c.Wait != 600*time.Second {
		t.Errorf("defaults %+v", c)
	}
	if strings.Join(c.Roots, ",") != "/home/dev/src/repos,/srv/data" {
		t.Errorf("roots %q", c.Roots)
	}

	if c, err := loadConfig(env(map[string]string{"DOCKER_BIND_ROOTS": ""})); err != nil || len(c.Roots) != 0 {
		t.Errorf("no roots: %v, %q", err, c.Roots)
	}

	bad := map[string]map[string]string{
		"missing token":  {"DOCKER_GATE_TOKEN": ""},
		"root slash":     {"DOCKER_BIND_ROOTS": "/home/dev:/"},
		"root slash-dot": {"DOCKER_BIND_ROOTS": "/home/.."},
		"empty entry":    {"DOCKER_BIND_ROOTS": "/home/dev::/srv"},
		"trailing colon": {"DOCKER_BIND_ROOTS": "/home/dev:"},
		"relative root":  {"DOCKER_BIND_ROOTS": "home/dev"},
		"bad wait":       {"DOCKER_GATE_WAIT": "soon"},
		"zero wait":      {"DOCKER_GATE_WAIT": "0"},
	}
	for name, over := range bad {
		if _, err := loadConfig(env(over)); err == nil {
			t.Errorf("%s: loadConfig accepted %v", name, over)
		}
	}
}
