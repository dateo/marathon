package main

import (
	"errors"
	"fmt"
	"net"
	"net/netip"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
)

// The VM an agent asks for, and the QEMU command line for it.

type Drive struct {
	Path     string `json:"path" jsonschema:"absolute path of the image (raw, qcow2 or ISO) in a shared repository"`
	As       string `json:"as,omitempty" jsonschema:"how the VM sees it: nvme, sata, virtio, usb (a USB stick) or cdrom; default virtio"`
	Format   string `json:"format,omitempty" jsonschema:"raw or qcow2; default by extension (.qcow2: qcow2, else raw)"`
	Snapshot bool   `json:"snapshot,omitempty" jsonschema:"discard the VM's writes to this image when it stops"`
	ReadOnly bool   `json:"readonly,omitempty" jsonschema:"attach read-only (a cdrom always is)"`
	Boot     int    `json:"boot,omitempty" jsonschema:"boot order, 1 first; 0 leaves it to the firmware"`
}

type Forward struct {
	Port  int    `json:"port" jsonschema:"port on qemu-mcp, reachable from the agents as qemu-mcp:<port>"`
	Guest string `json:"guest" jsonschema:"guest port, or ip:port inside this card's network (such as 192.168.1.1:443)"`
	UDP   bool   `json:"udp,omitempty"`
}

type NIC struct {
	Model    string    `json:"model,omitempty" jsonschema:"virtio or e1000e; default virtio"`
	Net      string    `json:"net,omitempty" jsonschema:"the card's network as CIDR, such as 192.168.1.0/24; default 10.0.2.0/24 with DHCP"`
	Restrict bool      `json:"restrict,omitempty" jsonschema:"no way out: the guest reaches nothing outside the VM, forwards still work"`
	Forwards []Forward `json:"forwards,omitempty"`
}

type Spec struct {
	Name     string  `json:"name" jsonschema:"a name for the VM: lowercase letters, digits and -"`
	MemoryMB int     `json:"memory_mb,omitempty" jsonschema:"memory in MiB, default 2048"`
	CPUs     int     `json:"cpus,omitempty" jsonschema:"virtual CPUs, default 2"`
	Firmware string  `json:"firmware,omitempty" jsonschema:"uefi (OVMF, Secure Boot off) or bios; default uefi"`
	EFIVars  string  `json:"efi_vars,omitempty" jsonschema:"optional path for the UEFI variables, kept across runs (made from the template if missing); default: fresh each start"`
	Drives   []Drive `json:"drives"`
	NICs     []NIC   `json:"nics,omitempty" jsonschema:"network cards in order (the guest's first, second…); default one card with NAT"`
}

var (
	nameRe = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,30}$`)
	keyRe  = regexp.MustCompile(`^[a-z0-9_]+(-[a-z0-9_]+)*$`)
)

var errInvalid = errors.New("invalid")

func invalid(format string, a ...any) error {
	return fmt.Errorf("%w: %s", errInvalid, fmt.Sprintf(format, a...))
}

// plan is a checked Spec: resolved paths and the ports it takes.
type plan struct {
	Spec
	Ports []int
}

// check validates s against the config and fills in the defaults.
func (c *config) check(s Spec) (*plan, error) {
	if !nameRe.MatchString(s.Name) {
		return nil, invalid("name %q: lowercase letters, digits and -, at most 31", s.Name)
	}
	if s.MemoryMB == 0 {
		s.MemoryMB = 2048
	}
	if s.MemoryMB < 128 || s.MemoryMB > c.MaxMemMB {
		return nil, invalid("memory_mb %d: 128 to %d", s.MemoryMB, c.MaxMemMB)
	}
	if s.CPUs == 0 {
		s.CPUs = 2
	}
	if s.CPUs < 1 || s.CPUs > c.MaxCPUs {
		return nil, invalid("cpus %d: 1 to %d", s.CPUs, c.MaxCPUs)
	}
	switch s.Firmware {
	case "":
		s.Firmware = "uefi"
	case "uefi", "bios":
	default:
		return nil, invalid("firmware %q: uefi or bios", s.Firmware)
	}
	if s.EFIVars != "" {
		if s.Firmware != "uefi" {
			return nil, invalid("efi_vars needs firmware uefi")
		}
		p, err := c.resolve(s.EFIVars, false)
		if err != nil {
			return nil, err
		}
		s.EFIVars = p
	}
	if len(s.Drives) == 0 || len(s.Drives) > 8 {
		return nil, invalid("drives: 1 to 8")
	}
	sata, boots := 0, map[int]bool{}
	drives := make([]Drive, len(s.Drives))
	for i, d := range s.Drives {
		p, err := c.resolve(d.Path, true)
		if err != nil {
			return nil, fmt.Errorf("drive %d: %w", i+1, err)
		}
		d.Path = p
		switch d.As {
		case "":
			d.As = "virtio"
		case "virtio", "nvme", "usb":
		case "sata", "cdrom":
			if sata++; sata > 6 {
				return nil, invalid("at most 6 sata and cdrom drives")
			}
		default:
			return nil, invalid("drive %d: as %q: nvme, sata, virtio, usb or cdrom", i+1, d.As)
		}
		switch d.Format {
		case "":
			d.Format = "raw"
			if strings.EqualFold(filepath.Ext(p), ".qcow2") {
				d.Format = "qcow2"
			}
		case "raw", "qcow2":
		default:
			return nil, invalid("drive %d: format %q: raw or qcow2", i+1, d.Format)
		}
		if err := c.checkImage(p, d.Format); err != nil {
			return nil, fmt.Errorf("drive %d: %w", i+1, err)
		}
		if d.As == "cdrom" {
			d.ReadOnly = true
		}
		if d.Boot < 0 || d.Boot > 16 || (d.Boot > 0 && boots[d.Boot]) {
			return nil, invalid("drive %d: boot %d: 1 to 16, each once", i+1, d.Boot)
		}
		boots[d.Boot] = true
		drives[i] = d
	}
	s.Drives = drives
	if s.NICs == nil {
		s.NICs = []NIC{{}}
	}
	if len(s.NICs) > 4 {
		return nil, invalid("nics: at most 4")
	}
	var ports []int
	nics := make([]NIC, len(s.NICs))
	for i, n := range s.NICs {
		switch n.Model {
		case "":
			n.Model = "virtio"
		case "virtio", "e1000e":
		default:
			return nil, invalid("nic %d: model %q: virtio or e1000e", i+1, n.Model)
		}
		var prefix netip.Prefix
		if n.Net != "" {
			pf, err := netip.ParsePrefix(n.Net)
			if err != nil || !pf.Addr().Is4() || pf.Bits() < 8 || pf.Bits() > 29 {
				return nil, invalid("nic %d: net %q: an IPv4 network such as 192.168.1.0/24", i+1, n.Net)
			}
			prefix = pf.Masked()
			n.Net = prefix.String()
		}
		fwds := make([]Forward, len(n.Forwards))
		for j, f := range n.Forwards {
			if f.Port < c.PortLow || f.Port > c.PortHigh {
				return nil, invalid("nic %d: forward port %d: %d to %d", i+1, f.Port, c.PortLow, c.PortHigh)
			}
			for _, p := range ports {
				if p == f.Port {
					return nil, invalid("port %d forwarded twice", f.Port)
				}
			}
			host, port, ok := strings.Cut(f.Guest, ":")
			if !ok {
				host, port = "", f.Guest
			}
			if pn, err := strconv.Atoi(port); err != nil || pn < 1 || pn > 65535 {
				return nil, invalid("nic %d: forward guest %q: a port or ip:port", i+1, f.Guest)
			}
			if host != "" {
				a, err := netip.ParseAddr(host)
				if err != nil || !a.Is4() || (prefix.IsValid() && !prefix.Contains(a)) {
					return nil, invalid("nic %d: forward guest %q: the IPv4 address must be in the card's network", i+1, f.Guest)
				}
			}
			ports = append(ports, f.Port)
			fwds[j] = f
		}
		n.Forwards = fwds
		nics[i] = n
	}
	s.NICs = nics
	return &plan{Spec: s, Ports: ports}, nil
}

// args is QEMU's command line for p, with its sockets and firmware vars in dir.
func (c *config) args(p *plan, dir, vars string) []string {
	accel, cpu := "tcg", "max"
	if c.KVM {
		accel, cpu = "kvm", "host"
	}
	a := []string{
		"-name", p.Name, "-nodefaults", "-no-user-config",
		"-machine", "q35,accel=" + accel, "-cpu", cpu,
		"-m", strconv.Itoa(p.MemoryMB), "-smp", strconv.Itoa(p.CPUs),
		"-display", "none", "-vga", "std",
		"-chardev", "socket,id=ser0,path=" + qemuEscape(filepath.Join(dir, "serial.sock")) + ",server=on,wait=on",
		"-serial", "chardev:ser0",
		"-qmp", "unix:" + qemuEscape(filepath.Join(dir, "qmp.sock")) + ",server=on,wait=off",
	}
	if p.Firmware == "uefi" {
		a = append(a,
			"-drive", "if=pflash,format=raw,unit=0,readonly=on,file="+qemuEscape(c.OVMFCode),
			"-drive", "if=pflash,format=raw,unit=1,file="+qemuEscape(vars))
	}
	usb, sata := false, 0
	for i, d := range p.Drives {
		id := fmt.Sprintf("d%d", i)
		drv := "id=" + id + ",if=none,file=" + qemuEscape(d.Path) + ",format=" + d.Format
		if d.As == "cdrom" {
			drv += ",media=cdrom"
		}
		if d.Snapshot {
			drv += ",snapshot=on"
		}
		if d.ReadOnly {
			drv += ",readonly=on"
		}
		var dev string
		switch d.As {
		case "virtio":
			dev = "virtio-blk-pci,drive=" + id
		case "nvme":
			dev = fmt.Sprintf("nvme,drive=%s,serial=nvme%d", id, i)
		case "usb":
			if !usb {
				a = append(a, "-device", "qemu-xhci,id=xhci")
				usb = true
			}
			dev = "usb-storage,bus=xhci.0,removable=on,drive=" + id
		case "sata":
			dev = fmt.Sprintf("ide-hd,bus=ide.%d,drive=%s", sata, id)
			sata++
		case "cdrom":
			dev = fmt.Sprintf("ide-cd,bus=ide.%d,drive=%s", sata, id)
			sata++
		}
		if d.Boot > 0 {
			dev += ",bootindex=" + strconv.Itoa(d.Boot)
		}
		a = append(a, "-drive", drv, "-device", dev)
	}
	for i, n := range p.NICs {
		id := fmt.Sprintf("n%d", i)
		nd := "user,id=" + id
		if n.Net != "" {
			nd += ",net=" + n.Net
		}
		if n.Restrict {
			nd += ",restrict=on"
		}
		for _, f := range n.Forwards {
			proto := "tcp"
			if f.UDP {
				proto = "udp"
			}
			host, port, ok := strings.Cut(f.Guest, ":")
			if !ok {
				host, port = "", f.Guest
			}
			nd += fmt.Sprintf(",hostfwd=%s::%d-%s:%s", proto, f.Port, host, port)
		}
		model := "virtio-net-pci"
		if n.Model == "e1000e" {
			model = "e1000e"
		}
		a = append(a, "-netdev", nd, "-device", fmt.Sprintf("%s,netdev=%s,mac=52:54:00:12:34:%02x", model, id, 0x56+i))
	}
	// An absolute pointer, so a click in the web UI's live view lands where it
	// was made (live.go). Last on the line: the drives and NICs keep their PCI
	// slots, and so the guest's interface names.
	if !usb {
		a = append(a, "-device", "qemu-xhci,id=xhci")
	}
	a = append(a, "-device", "usb-tablet,bus=xhci.0")
	return a
}

// freePort reports whether nothing listens on port here (another program
// than our VMs could hold it).
func freePort(port int) bool {
	l, err := net.Listen("tcp", ":"+strconv.Itoa(port))
	if err != nil {
		return false
	}
	l.Close()
	return true
}
