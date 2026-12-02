package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// config is qemu-mcp's environment.
type config struct {
	Key       string   // MCP_GATEWAY_KEY: the agents' bearer token
	Listen    string   // LISTEN, default :8000
	Roots     []string // QEMU_ROOTS: the only folders images and disks may be in (colon-separated)
	StateDir  string   // QEMU_STATE_DIR: sockets, logs and screenshots of the VMs
	Binary    string   // QEMU_BINARY, default qemu-system-x86_64
	ImgBinary string   // QEMU_IMG, default qemu-img
	OVMFCode  string   // OVMF_CODE: UEFI firmware, without Secure Boot
	OVMFVars  string   // OVMF_VARS: the template of a VM's UEFI variables
	MaxVMs    int      // QEMU_MAX_VMS: running at once
	MaxMemMB  int      // QEMU_MAX_MEMORY_MB: per VM
	MaxCPUs   int      // QEMU_MAX_CPUS: per VM
	PortLow   int      // QEMU_FORWARD_PORTS low-high: ports a VM may forward from
	PortHigh  int
	KVM       bool // /dev/kvm can be opened
}

func envOr(k, def string) string {
	if v := strings.TrimSpace(os.Getenv(k)); v != "" {
		return v
	}
	return def
}

func envInt(k string, def, lo, hi int) (int, error) {
	v := os.Getenv(k)
	if v == "" {
		return def, nil
	}
	n, err := strconv.Atoi(strings.TrimSpace(v))
	if err != nil || n < lo || n > hi {
		return 0, fmt.Errorf("%s=%q: want a number from %d to %d", k, v, lo, hi)
	}
	return n, nil
}

func loadConfig() (*config, error) {
	c := &config{
		Key:       os.Getenv("MCP_GATEWAY_KEY"),
		Listen:    envOr("LISTEN", ":8000"),
		StateDir:  envOr("QEMU_STATE_DIR", "/tmp/qemu-mcp"),
		Binary:    envOr("QEMU_BINARY", "qemu-system-x86_64"),
		ImgBinary: envOr("QEMU_IMG", "qemu-img"),
		OVMFCode:  envOr("OVMF_CODE", "/usr/share/OVMF/OVMF_CODE_4M.fd"),
		OVMFVars:  envOr("OVMF_VARS", "/usr/share/OVMF/OVMF_VARS_4M.fd"),
	}
	if c.Key == "" {
		return nil, errors.New("MCP_GATEWAY_KEY is not set")
	}
	var err error
	if c.MaxVMs, err = envInt("QEMU_MAX_VMS", 2, 1, 16); err != nil {
		return nil, err
	}
	if c.MaxMemMB, err = envInt("QEMU_MAX_MEMORY_MB", 8192, 256, 262144); err != nil {
		return nil, err
	}
	if c.MaxCPUs, err = envInt("QEMU_MAX_CPUS", 4, 1, 64); err != nil {
		return nil, err
	}
	if c.PortLow, c.PortHigh, err = portRange(envOr("QEMU_FORWARD_PORTS", "20000-20099")); err != nil {
		return nil, err
	}
	for _, r := range strings.Split(os.Getenv("QEMU_ROOTS"), ":") {
		if r = strings.TrimSpace(r); r == "" {
			continue
		}
		if !filepath.IsAbs(r) {
			return nil, fmt.Errorf("QEMU_ROOTS: %q is not an absolute path", r)
		}
		if real, err := filepath.EvalSymlinks(r); err == nil {
			r = real
		}
		c.Roots = append(c.Roots, filepath.Clean(r))
	}
	if len(c.Roots) == 0 {
		return nil, errors.New("QEMU_ROOTS is empty: name the folders the VMs' images may be in")
	}
	if f, err := os.OpenFile("/dev/kvm", os.O_RDWR, 0); err == nil {
		f.Close()
		c.KVM = true
	}
	return c, os.MkdirAll(c.StateDir, 0o700)
}

func portRange(s string) (int, int, error) {
	lo, hi, ok := strings.Cut(s, "-")
	a, err1 := strconv.Atoi(strings.TrimSpace(lo))
	b, err2 := strconv.Atoi(strings.TrimSpace(hi))
	if !ok || err1 != nil || err2 != nil || a < 1024 || b > 65535 || a > b {
		return 0, 0, fmt.Errorf("QEMU_FORWARD_PORTS=%q: want low-high, 1024 to 65535", s)
	}
	return a, b, nil
}

// errPath is a path outside QEMU_ROOTS, relative or otherwise unusable.
var errPath = errors.New("path not allowed")

// resolve checks that p is an absolute path inside one of the roots, after
// symlinks. A path that must exist is resolved whole; a new one by its folder.
func (c *config) resolve(p string, mustExist bool) (string, error) {
	if p == "" || !filepath.IsAbs(p) {
		return "", fmt.Errorf("%w: %q is not an absolute path", errPath, p)
	}
	p = filepath.Clean(p)
	real, err := filepath.EvalSymlinks(p)
	switch {
	case err == nil:
	case mustExist || !errors.Is(err, os.ErrNotExist):
		return "", fmt.Errorf("%w: %v", errPath, err)
	default:
		dir, err := filepath.EvalSymlinks(filepath.Dir(p))
		if err != nil {
			return "", fmt.Errorf("%w: %v", errPath, err)
		}
		real = filepath.Join(dir, filepath.Base(p))
	}
	for _, r := range c.Roots {
		if real == r || strings.HasPrefix(real, r+string(filepath.Separator)) {
			return real, nil
		}
	}
	return "", fmt.Errorf("%w: %s is not inside %s", errPath, p, strings.Join(c.Roots, ", "))
}

// qemuEscape doubles commas: QEMU's option syntax splits on them.
func qemuEscape(s string) string { return strings.ReplaceAll(s, ",", ",,") }
