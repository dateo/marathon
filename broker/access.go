package main

import (
	"bufio"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"
)

// Who may reach the UI listener (web UI, stackctl, the host worker).
//
// BROKER_ALLOW lists IP addresses and CIDR networks, separated by commas or
// spaces, e.g. "10.8.0.11" or "10.8.0.0/24". Empty means everyone who can
// reach the published address. This machine is always allowed: Docker's
// published port keeps the source address of other hosts, but a connection from
// this machine arrives from the network's gateway (through 127.0.0.1) or from the
// bound address itself (BROKER_BIND), so both count as local.

type accessList struct {
	nets  []*net.IPNet
	local []net.IP // the gateway(s) and the bound address: this machine
}

// parseAllow reads BROKER_ALLOW. Plain addresses become /32 (/128) networks.
func parseAllow(s string) ([]*net.IPNet, error) {
	var out []*net.IPNet
	for _, f := range strings.FieldsFunc(s, func(r rune) bool { return r == ',' || r == ' ' || r == ';' || r == '\n' || r == '\t' }) {
		if !strings.Contains(f, "/") {
			ip := net.ParseIP(f)
			if ip == nil {
				return nil, fmt.Errorf("%q is neither an IP address nor a network like 10.0.0.0/24", f)
			}
			bits := 32
			if ip.To4() == nil {
				bits = 128
			}
			f = fmt.Sprintf("%s/%d", ip, bits)
		}
		_, n, err := net.ParseCIDR(f)
		if err != nil {
			return nil, fmt.Errorf("%q is neither an IP address nor a network like 10.0.0.0/24", f)
		}
		out = append(out, n)
	}
	return out, nil
}

// defaultGateways reads the container's default routes from /proc/net/route.
func defaultGateways() []net.IP {
	f, err := os.Open("/proc/net/route")
	if err != nil {
		return nil
	}
	defer f.Close()
	var out []net.IP
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		fields := strings.Fields(sc.Text())
		if len(fields) < 3 || fields[1] != "00000000" {
			continue
		}
		raw, err := hex.DecodeString(fields[2])
		if err != nil || len(raw) != 4 {
			continue
		}
		ip := make(net.IP, 4)
		binary.BigEndian.PutUint32(ip, binary.LittleEndian.Uint32(raw))
		out = append(out, ip)
	}
	return out
}

func (a *accessList) allows(ip net.IP) bool {
	if len(a.nets) == 0 || ip.IsLoopback() {
		return true
	}
	for _, l := range a.local {
		if l.Equal(ip) {
			return true
		}
	}
	for _, n := range a.nets {
		if n.Contains(ip) {
			return true
		}
	}
	return false
}

var refusedLog sync.Map // ip -> time of the last log line, so a scanner does not flood the log

// restrict guards the UI listener with the access list.
func (b *Broker) restrict(h http.Handler) http.Handler { return b.restrictWith(h, true) }

// restrictAll is restrict without the error page's public assets: on an agent
// port those paths belong to the agent's app.
func (b *Broker) restrictAll(h http.Handler) http.Handler { return b.restrictWith(h, false) }

func (b *Broker) restrictWith(h http.Handler, assets bool) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		host, _, err := net.SplitHostPort(r.RemoteAddr)
		ip := net.ParseIP(host)
		if err != nil || ip == nil || !b.access.allows(ip) {
			if assets && publicAsset(r) { // the error page's styles and fonts, nothing else
				h.ServeHTTP(w, r)
				return
			}
			if last, ok := refusedLog.Load(host); !ok || time.Since(last.(time.Time)) > time.Minute {
				refusedLog.Store(host, time.Now())
				log.Printf("refused %s: not in BROKER_ALLOW", host)
			}
			writeError(w, r, notAllowedPage(host))
			return
		}
		h.ServeHTTP(w, r)
	})
}
