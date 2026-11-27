package main

import (
	"encoding/base64"
	"net"
	"os/exec"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"rsc.io/qr"
)

// The web inbox panel (Inbox tab, w): address, sign-in link and a QR code for
// phones. The link carries the token in its fragment, which browsers do not
// send to the server; the page exchanges it for a session cookie.

var qrStyle = lipgloss.NewStyle().Foreground(lipgloss.Color("#121823")).Background(lipgloss.Color("#ffffff")) // figure-ink on qr-ground

// webAddress is the address a browser uses: BROKER_BIND, or for "all
// interfaces" the first VPN or LAN address of this machine.
func (m *model) webAddress() (base string, loopback bool) {
	host := firstNonEmpty(m.envValue("BROKER_BIND"), "127.0.0.1")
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
	return "http://" + net.JoinHostPort(host, firstNonEmpty(m.envValue("BROKER_PORT"), "8791")) + "/",
		ip != nil && ip.IsLoopback()
}

func (m *model) signInLink() string {
	base, _ := m.webAddress()
	return base + "#token=" + m.envValue("BROKER_TOKEN")
}

func (m *model) handleWebKey(key string) (tea.Model, tea.Cmd) {
	switch key {
	case "esc", "q", "w":
		m.webPanel = false
	case "o":
		if err := exec.Command("xdg-open", m.signInLink()).Start(); err != nil {
			m.setFlash("Could not open a browser on this machine: "+err.Error()+". Copy the link with c instead.", true)
		} else {
			m.setFlash("Opened the inbox in your browser.", false)
		}
	case "c":
		link := m.signInLink()
		copyToTerminal(base64.StdEncoding.EncodeToString([]byte(link)))
		go copyToHost(link)
		m.setFlash("Sign-in link copied. It contains the inbox token: share it only with your own devices.", false)
	}
	return m, nil
}

func renderQR(text string) string {
	code, err := qr.Encode(text, qr.M)
	if err != nil {
		return errStyle.Render("Could not draw a QR code: " + err.Error())
	}
	const quiet = 2
	black := func(x, y int) bool {
		x, y = x-quiet, y-quiet
		return x >= 0 && y >= 0 && x < code.Size && y < code.Size && code.Black(x, y)
	}
	size := code.Size + 2*quiet
	var b strings.Builder
	for y := 0; y < size; y += 2 {
		var line strings.Builder
		for x := 0; x < size; x++ {
			top, bottom := black(x, y), y+1 < size && black(x, y+1)
			switch {
			case top && bottom:
				line.WriteString("█")
			case top:
				line.WriteString("▀")
			case bottom:
				line.WriteString("▄")
			default:
				line.WriteString(" ")
			}
		}
		b.WriteString(qrStyle.Render(line.String()))
		if y+2 < size {
			b.WriteByte('\n')
		}
	}
	return b.String()
}

func (m *model) viewWebPanel() string {
	var b strings.Builder
	b.WriteString(boldStyle.Render("Web inbox") + "\n")
	if m.envValue("BROKER_TOKEN") == "" || isPlaceholder(m.envValue("BROKER_TOKEN")) {
		b.WriteString(mutedStyle.Render("There is no inbox token yet. Press b to choose an interface; that creates the token and starts the broker.") + "\n")
		return b.String()
	}
	base, loopback := m.webAddress()
	b.WriteString(mutedStyle.Render("Answer permission prompts, questions and open points from a browser.") + "\n\n")
	b.WriteString("Address      " + brandStyle.Render(base) + "\n")
	b.WriteString("Sign-in link " + brandStyle.Render(base+"#token=") + dimStyle.Render("•••••• (c copies it, o opens it here)") + "\n")
	if !loopback {
		if allow := m.envValue("BROKER_ALLOW"); allow != "" {
			b.WriteString("Allowed      this machine and " + allow + "\n")
		} else {
			b.WriteString("Allowed      " + warnStyle.Render("anyone who reaches the address") + dimStyle.Render(" (limit it: Setup, Web inbox access)") + "\n")
		}
	}
	b.WriteString("\n")
	if loopback {
		b.WriteString(warnStyle.Render("Only this machine can open it.") + mutedStyle.Render(" To use a phone, press b and choose a VPN interface (wg0, Tailscale) or your LAN.") + "\n\n")
	} else {
		b.WriteString(mutedStyle.Render("Scan with your phone to sign in. Anyone who sees this code can approve commands in your agents.") + "\n\n")
		b.WriteString(renderQR(m.signInLink()) + "\n\n")
	}
	b.WriteString(help("o", "open in this browser", "c", "copy sign-in link", "b", "change interface", "esc", "close"))
	return b.String()
}
