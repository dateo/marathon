package main

import (
	"encoding/json"
	"net"
	"regexp"
	"strings"
	"testing"
)

func TestWebAccessTexts(t *testing.T) {
	_, wg, _ := net.ParseCIDR("10.208.1.2/24")
	binds := []bindChoice{
		{addr: "127.0.0.1", label: "Loopback"},
		{addr: "10.208.1.2", label: "wg0, network 10.208.1.0/24 (VPN)", iface: "wg0", network: wg},
		{addr: "0.0.0.0", label: "All interfaces"},
	}
	hint := allowHint(binds, "10.208.1.2")
	if !strings.Contains(hint, "10.208.1.11 or 10.208.1.0/24 (all of wg0)") {
		t.Errorf("hint: %s", hint)
	}
	v := &wizardValues{BrokerBind: "10.208.1.2", BrokerPort: "8791", BrokerAllow: "10.208.1.11,  192.168.5.0/24"}
	sum := accessSummary(binds, v)
	for _, want := range []string{"http://10.208.1.2:8791/ on wg0", "this machine and 10.208.1.11, 192.168.5.0/24", "192.168.5.0/24 is outside wg0's network"} {
		if !strings.Contains(sum, want) {
			t.Errorf("summary lacks %q:\n%s", want, sum)
		}
	}
	t.Logf("\n%s\n\n%s", hint, sum)
	v.BrokerAllow = ""
	if !strings.Contains(accessSummary(binds, v), "Anyone who can reach it") {
		t.Error("no warning for an open address")
	}
	v.BrokerBind, v.BrokerAllow = "127.0.0.1", "10.208.1.11"
	if !strings.Contains(accessSummary(binds, v), "no effect") {
		t.Error("no note that loopback ignores the list")
	}
	if normAllow(" 10.208.1.11 ;10.208.1.0/24") != "10.208.1.11, 10.208.1.0/24" {
		t.Errorf("normAllow: %q", normAllow(" 10.208.1.11 ;10.208.1.0/24"))
	}
	for k, v := range map[string]string{"BROKER_ALLOW": "10.208.1", "BROKER_PORT": "70000", "BROKER_BIND": "10.9.9.9"} {
		if Validate("/", k, v) == "" {
			t.Errorf("%s=%s accepted", k, v)
		}
	}
}

func TestActionButtonFromSurface(t *testing.T) {
	var it InboxItem
	raw := `{"id":"a1","kind":"ask","a2ui":[{"version":"1.0","createSurface":{"surfaceId":"a1","components":[
		{"id":"yes","component":"Button","action":{"event":{"name":"ask.answer","context":{"value":true}}}},
		{"id":"no","component":"Button","action":{"event":{"name":"ask.answer","context":{"value":false}}}},
		{"id":"send","component":"Button","action":{"event":{"name":"ask.answer","context":{"value":{"@path":"/text"}}}}}]}}]}`
	if err := json.Unmarshal([]byte(raw), &it); err != nil {
		t.Fatal(err)
	}
	if ev, id := it.button("answer", map[string]any{"value": false}); ev != "ask.answer" || id != "no" {
		t.Errorf("No: %s %s", ev, id)
	}
	if ev, id := it.button("answer", map[string]any{"value": true}); ev != "ask.answer" || id != "yes" {
		t.Errorf("Yes: %s %s", ev, id)
	}
	if ev, id := (InboxItem{Kind: "idle"}).button("dismiss", nil); ev != "dismiss" || id != "dismiss" {
		t.Errorf("no surface: %s %s", ev, id)
	}
}

func TestWebPanelShowsQR(t *testing.T) {
	m := &model{w: 120, h: 50}
	m.env = ParseEnv("/x/.env", "BROKER_TOKEN=uitest-0123456789abcdef\nBROKER_BIND=10.208.1.2\nBROKER_PORT=8791\nBROKER_ALLOW=10.208.1.11\n")
	out := m.viewWebPanel()
	plain := regexp.MustCompile("\x1b\\[[0-9;]*m").ReplaceAllString(out, "")
	for _, want := range []string{"http://10.208.1.2:8791/", "this machine and 10.208.1.11", "Scan with your phone"} {
		if !strings.Contains(plain, want) {
			t.Errorf("panel lacks %q", want)
		}
	}
	if !strings.ContainsAny(plain, "▀▄█") {
		t.Error("no QR code in the panel")
	}
	if strings.Contains(plain, "uitest-0123456789abcdef") {
		t.Error("the panel prints the token in clear")
	}
}
