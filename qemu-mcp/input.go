package main

// Keyboard and pointer input for the web UI's joined live view (through the
// session-broker's VNC bridge, broker join.go). Keys come as USB HID usages,
// the language of bmc-console's keyboard maps, and go to QEMU as qcodes; the
// pointer is absolute and lands on the VM's usb-tablet (vm.go).

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"time"
)

// hidQcode: USB HID keyboard usage → QEMU qcode.
var hidQcode = func() map[byte]string {
	m := map[byte]string{
		0x28: "ret", 0x29: "esc", 0x2a: "backspace", 0x2b: "tab", 0x2c: "spc",
		0x2d: "minus", 0x2e: "equal", 0x2f: "bracket_left", 0x30: "bracket_right",
		0x31: "backslash", 0x32: "backslash", 0x33: "semicolon", 0x34: "apostrophe",
		0x35: "grave_accent", 0x36: "comma", 0x37: "dot", 0x38: "slash", 0x39: "caps_lock",
		0x46: "print", 0x47: "scroll_lock", 0x48: "pause", 0x49: "insert", 0x4a: "home",
		0x4b: "pgup", 0x4c: "delete", 0x4d: "end", 0x4e: "pgdn", 0x4f: "right",
		0x50: "left", 0x51: "down", 0x52: "up", 0x53: "num_lock", 0x54: "kp_divide",
		0x55: "kp_multiply", 0x56: "kp_subtract", 0x57: "kp_add", 0x58: "kp_enter",
		0x62: "kp_0", 0x63: "kp_decimal", 0x64: "less", 0x65: "compose", 0x67: "kp_equals",
		0xe0: "ctrl", 0xe1: "shift", 0xe2: "alt", 0xe3: "meta_l",
		0xe4: "ctrl_r", 0xe5: "shift_r", 0xe6: "alt_r", 0xe7: "meta_r",
	}
	for i := range byte(26) {
		m[0x04+i] = string(rune('a' + i))
	}
	for i := range byte(9) {
		m[0x1e+i] = string(rune('1' + i))
		m[0x59+i] = fmt.Sprintf("kp_%d", i+1)
	}
	m[0x27] = "0"
	for i := range byte(12) {
		m[0x3a+i] = fmt.Sprintf("f%d", i+1)
	}
	return m
}()

// InputIn is one batch of input, applied in order: keys first, then the
// pointer. W and H are the size of the picture the viewer clicked on, so the
// position does not depend on the screen's resolution at QEMU's end.
type InputIn struct {
	Name    string       `json:"name"`
	Keys    []KeyEvent   `json:"keys,omitempty"`
	Pointer *PointerMove `json:"pointer,omitempty"`
}

type KeyEvent struct {
	Usage byte `json:"usage"`
	Down  bool `json:"down"`
}

type PointerMove struct {
	X       int      `json:"x"`
	Y       int      `json:"y"`
	W       int      `json:"w"`
	H       int      `json:"h"`
	Press   []string `json:"press,omitempty"`   // buttons pressed now
	Release []string `json:"release,omitempty"` // buttons released now
}

var buttons = map[string]bool{"left": true, "middle": true, "right": true, "wheel-up": true, "wheel-down": true}

// inputEvents: in as the events of QMP's input-send-event.
func inputEvents(in InputIn) ([]map[string]any, error) {
	if len(in.Keys) > 256 {
		return nil, errors.New("keys: 256 at most")
	}
	var ev []map[string]any
	for _, k := range in.Keys {
		q, ok := hidQcode[k.Usage]
		if !ok {
			return nil, fmt.Errorf("key usage %#x: no QEMU key", k.Usage)
		}
		ev = append(ev, map[string]any{"type": "key", "data": map[string]any{
			"down": k.Down, "key": map[string]any{"type": "qcode", "data": q}}})
	}
	if p := in.Pointer; p != nil {
		if p.W <= 0 || p.H <= 0 || p.W > 1<<15 || p.H > 1<<15 {
			return nil, errors.New("pointer: w and h are the picture's size")
		}
		abs := func(v, n int) int { return min(max(v, 0), n-1) * 0x7fff / max(n-1, 1) }
		ev = append(ev,
			map[string]any{"type": "abs", "data": map[string]any{"axis": "x", "value": abs(p.X, p.W)}},
			map[string]any{"type": "abs", "data": map[string]any{"axis": "y", "value": abs(p.Y, p.H)}})
		for _, set := range []struct {
			names []string
			down  bool
		}{{p.Press, true}, {p.Release, false}} {
			for _, b := range set.names {
				if !buttons[b] {
					return nil, fmt.Errorf("button %q: left, middle, right, wheel-up or wheel-down", b)
				}
				ev = append(ev, map[string]any{"type": "btn", "data": map[string]any{"down": set.down, "button": b}})
			}
		}
	}
	return ev, nil
}

// handleInput: POST /live/input with an InputIn.
func (g *manager) handleInput(w http.ResponseWriter, r *http.Request) {
	var in InputIn
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&in); err != nil {
		http.Error(w, "bad input: "+err.Error(), http.StatusBadRequest)
		return
	}
	ev, err := inputEvents(in)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	m, err := g.get(in.Name)
	if err != nil {
		http.Error(w, err.Error(), http.StatusNotFound)
		return
	}
	if !m.running() {
		http.Error(w, "the VM has ended", http.StatusConflict)
		return
	}
	if len(ev) > 0 {
		if _, err := m.qmp.run("input-send-event", map[string]any{"events": ev}, 5*time.Second); err != nil {
			http.Error(w, err.Error(), http.StatusBadGateway)
			return
		}
	}
	w.WriteHeader(http.StatusNoContent)
}
