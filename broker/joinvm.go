package main

// Joining a VM (join.go): pictures from qemu-mcp's /live/screen, input to its
// /live/input as USB HID usages. A character key is typed the way the VM's
// keyboard layout (the viewer's choice) produces it, whatever layout the
// viewer's own keyboard has: bmc-console's keyboard map says which key and
// which shift or AltGr that takes there.

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/dateo/bmc-console/pkg/bridge"
	"github.com/dateo/bmc-console/pkg/keyboardmap"
)

const joinVMEvery = 500 * time.Millisecond

func qemuMCPURL() string {
	if base := os.Getenv("QEMU_MCP_URL"); base != "" {
		return strings.TrimRight(base, "/")
	}
	return "http://qemu-mcp:8000"
}

// qemuLive calls qemu-mcp's /live/<what> with the gateway key.
func (b *Broker) qemuLive(ctx context.Context, method, what string, q url.Values, body any) ([]byte, error) {
	var rd io.Reader
	if body != nil {
		raw, _ := json.Marshal(body)
		rd = bytes.NewReader(raw)
	}
	u := qemuMCPURL() + "/live/" + what
	if len(q) > 0 {
		u += "?" + q.Encode()
	}
	req, _ := http.NewRequestWithContext(ctx, method, u, rd)
	req.Header.Set("Authorization", "Bearer "+b.cfg.GatewayKey)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := b.browsers.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("qemu-mcp did not answer: %w", err)
	}
	defer resp.Body.Close()
	out, err := io.ReadAll(io.LimitReader(resp.Body, 32<<20))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode >= 300 {
		return nil, fmt.Errorf("qemu-mcp: %s", strings.TrimSpace(string(out)))
	}
	return out, nil
}

// vmKey and vmInput are qemu-mcp's input (qemu-mcp input.go).
type vmKey struct {
	Usage byte `json:"usage"`
	Down  bool `json:"down"`
}

type vmPointer struct {
	X       int      `json:"x"`
	Y       int      `json:"y"`
	W       int      `json:"w"`
	H       int      `json:"h"`
	Press   []string `json:"press,omitempty"`
	Release []string `json:"release,omitempty"`
}

type vmInput struct {
	Name    string     `json:"name"`
	Keys    []vmKey    `json:"keys,omitempty"`
	Pointer *vmPointer `json:"pointer,omitempty"`
}

func (b *Broker) vmInput(ctx context.Context, in vmInput) error {
	_, err := b.qemuLive(ctx, http.MethodPost, "input", nil, in)
	return err
}

// HID modifier bits: the layout decides shift (1, 5) and AltGr (6); control,
// left alt and the GUI keys stay as the viewer holds them.
const (
	modShifts  = 1<<1 | 1<<5
	modAltGr   = 1 << 6
	modViewers = 0xff &^ (modShifts | modAltGr)
)

// modKeys: the key events that take the modifiers from `from` to `to`.
func modKeys(from, to byte) []vmKey {
	var out []vmKey
	for i := range 8 {
		bit := byte(1 << i)
		if from&bit != to&bit {
			out = append(out, vmKey{Usage: byte(0xe0 + i), Down: to&bit != 0})
		}
	}
	return out
}

// runeOfKeysym: the character a keysym types, if it is one.
func runeOfKeysym(sym uint32) (rune, bool) {
	switch {
	case sym >= 0x20 && sym <= 0x7e, sym >= 0xa0 && sym <= 0xff:
		return rune(sym), true
	case sym&0xff000000 == 0x01000000:
		return rune(sym & 0xffffff), true
	}
	return 0, false
}

// keyStroke: how a character is typed on the layout, \n and \t included.
func keyStroke(t *keyboardmap.Target, r rune) (keyboardmap.Stroke, bool) {
	switch r {
	case '\n':
		return keyboardmap.Stroke{Key: 0x28}, true
	case '\t':
		return keyboardmap.Stroke{Key: 0x2b}, true
	}
	return t.Stroke(r)
}

type vmJoin struct {
	*screenFeed
	b      *Broker
	name   string
	layout *keyboardmap.Target
	q      *inputQueue
	cancel context.CancelFunc

	// The bridge calls Key and Pointer from its one loop: no lock needed.
	held    byte            // modifiers the viewer holds
	sent    byte            // modifiers pressed in the VM
	down    map[uint32]byte // keysym → the usage pressed for it
	buttons byte            // the viewer's RFB button mask
}

func (b *Broker) openVMJoin(ctx context.Context, name, layout string) (bridge.Backend, error) {
	t, _ := keyboardmap.TargetByID(layout)
	ctx, cancel := context.WithCancel(context.WithoutCancel(ctx))
	v := &vmJoin{b: b, name: name, layout: t, cancel: cancel, down: map[uint32]byte{}}
	v.screenFeed = startFeed(ctx, joinVMEvery, func(ctx context.Context) ([]byte, error) {
		return b.qemuLive(ctx, http.MethodGet, "screen", url.Values{"name": {name}}, nil)
	})
	v.q = startQueue(ctx, "vm "+name, nil)
	wctx, wcancel := context.WithTimeout(ctx, 20*time.Second)
	defer wcancel()
	if err := v.wait(wctx); err != nil {
		cancel()
		return nil, err
	}
	return v, nil
}

func (v *vmJoin) send(keys []vmKey) {
	if len(keys) == 0 {
		return
	}
	in := vmInput{Name: v.name, Keys: keys}
	v.q.add(func(ctx context.Context) error { return v.b.vmInput(ctx, in) })
}

func (v *vmJoin) setMods(to byte) []vmKey {
	keys := modKeys(v.sent, to)
	v.sent = to
	return keys
}

func (v *vmJoin) Key(sym uint32, down bool) error {
	if u := bridge.HIDUsage(sym); u >= 0xe0 {
		bit := byte(1 << (u - 0xe0))
		if down {
			v.held |= bit
		} else {
			v.held &^= bit
		}
		if len(v.down) == 0 {
			v.send(v.setMods(v.held))
		}
		return nil
	}
	if !down {
		u, ok := v.down[sym]
		if !ok {
			return nil
		}
		delete(v.down, sym)
		keys := []vmKey{{Usage: u}}
		if len(v.down) == 0 {
			keys = append(keys, v.setMods(v.held)...)
		}
		v.send(keys)
		return nil
	}
	mods, usage := v.held, bridge.HIDUsage(sym)
	if r, ok := runeOfKeysym(sym); ok {
		if st, ok := keyStroke(v.layout, r); ok {
			mods, usage = v.held&modViewers|st.Modifiers, st.Key
		}
	}
	if usage == 0 {
		return nil
	}
	v.down[sym] = usage
	v.send(append(v.setMods(mods), vmKey{Usage: usage, Down: true}))
	return nil
}

// rfbButtons: the RFB button mask bits and qemu-mcp's names for them.
var rfbButtons = []struct {
	bit  byte
	name string
}{{1, "left"}, {2, "middle"}, {4, "right"}, {8, "wheel-up"}, {16, "wheel-down"}}

func buttonChanges(from, to byte) (press, release []string) {
	for _, b := range rfbButtons {
		switch {
		case to&b.bit != 0 && from&b.bit == 0:
			press = append(press, b.name)
		case to&b.bit == 0 && from&b.bit != 0:
			release = append(release, b.name)
		}
	}
	return press, release
}

func (v *vmJoin) Pointer(x, y int, mask byte) error {
	w, h := v.size()
	if w == 0 {
		return nil
	}
	press, release := buttonChanges(v.buttons, mask)
	v.buttons = mask
	in := vmInput{Name: v.name, Pointer: &vmPointer{X: x, Y: y, W: w, H: h, Press: press, Release: release}}
	job := func(ctx context.Context) error { return v.b.vmInput(ctx, in) }
	if press == nil && release == nil {
		v.q.setMove(job)
	} else {
		v.q.add(job)
	}
	return nil
}

// Close lets go of what the viewer still held, then stops.
func (v *vmJoin) Close() {
	var keys []vmKey
	for _, u := range v.down {
		keys = append(keys, vmKey{Usage: u})
	}
	keys = append(keys, modKeys(v.sent, 0)...)
	_, release := buttonChanges(v.buttons, 0)
	in := vmInput{Name: v.name, Keys: keys}
	if w, h := v.size(); w > 0 && release != nil {
		in.Pointer = &vmPointer{W: w, H: h, Release: release}
	}
	if len(in.Keys) > 0 || in.Pointer != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		_ = v.b.vmInput(ctx, in)
		cancel()
	}
	v.cancel()
}

// pasteVM types text on the VM's keyboard in the layout; it returns the
// characters the layout has no key for, which it left out.
func (b *Broker) pasteVM(ctx context.Context, name, layout, text string) ([]rune, error) {
	t, _ := keyboardmap.TargetByID(layout)
	var skipped []rune
	text = strings.ReplaceAll(text, "\r\n", "\n")
	for _, r := range text {
		st, ok := keyStroke(t, r)
		if !ok {
			skipped = append(skipped, r)
			continue
		}
		keys := append(modKeys(0, st.Modifiers), vmKey{Usage: st.Key, Down: true}, vmKey{Usage: st.Key})
		keys = append(keys, modKeys(st.Modifiers, 0)...)
		if err := b.vmInput(ctx, vmInput{Name: name, Keys: keys}); err != nil {
			return skipped, err
		}
		select {
		case <-ctx.Done():
			return skipped, ctx.Err()
		case <-time.After(5 * time.Millisecond):
		}
	}
	return skipped, nil
}
