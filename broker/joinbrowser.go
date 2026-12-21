package main

// Joining a session's browser (join.go): pictures are the server's own
// screenshots of the session's browser (live.go), input goes through the
// same MCP session as tool calls. Playwright runs it as Playwright code (real
// mouse and keyboard events); Chrome DevTools has no tool for a position, so
// a click there is dispatched on the element under the pointer and keys go
// through press_key.
//
// The code sent to Playwright is built here from numbers and JSON strings
// only, never from text as it came.

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/dateo/bmc-console/pkg/bridge"
)

const joinShotEvery = 400 * time.Millisecond

const playwrightRunCode = "browser_run_code_unsafe"

// keyNames: X11 keysyms that are not characters, as Playwright and Puppeteer
// name the keys.
var keyNames = func() map[uint32]string {
	m := map[uint32]string{
		0xff08: "Backspace", 0xff09: "Tab", 0xff0d: "Enter", 0xff8d: "Enter", 0xff1b: "Escape",
		0xffff: "Delete", 0xff50: "Home", 0xff51: "ArrowLeft", 0xff52: "ArrowUp", 0xff53: "ArrowRight",
		0xff54: "ArrowDown", 0xff55: "PageUp", 0xff56: "PageDown", 0xff57: "End", 0xff63: "Insert",
		0xffe1: "Shift", 0xffe2: "Shift", 0xffe3: "Control", 0xffe4: "Control",
		0xffe9: "Alt", 0xffea: "Alt", 0xffe7: "Meta", 0xffe8: "Meta", 0xffeb: "Meta", 0xffec: "Meta",
		0xfe03: "AltGraph",
	}
	for i := range uint32(12) {
		m[0xffbe+i] = fmt.Sprintf("F%d", i+1)
	}
	return m
}()

// keyName: the browser's name for a keysym, or "".
func keyName(sym uint32) string {
	if n, ok := keyNames[sym]; ok {
		return n
	}
	if r, ok := runeOfKeysym(sym); ok {
		return string(r)
	}
	return ""
}

var modifierKeys = map[string]bool{"Shift": true, "Control": true, "Alt": true, "Meta": true, "AltGraph": true}

// jsString: s as a JavaScript string literal (JSON escapes U+2028/U+2029 too).
func jsString(s string) string {
	raw, _ := json.Marshal(s)
	return string(raw)
}

type browserJoin struct {
	*screenFeed
	b      *Broker
	agent  string
	sess   string
	q      *inputQueue
	cancel context.CancelFunc

	// From the bridge's one loop only.
	buttons byte
	mods    []string // modifiers held, in the order pressed (Chrome DevTools)
	down    map[uint32]string
	moved   time.Time
}

func (b *Broker) openBrowserJoin(ctx context.Context, agent, session string) (bridge.Backend, error) {
	ctx, cancel := context.WithCancel(context.WithoutCancel(ctx))
	j := &browserJoin{b: b, agent: agent, sess: session, cancel: cancel, down: map[uint32]string{}}
	j.screenFeed = startFeed(ctx, joinShotEvery, func(ctx context.Context) ([]byte, error) {
		s, err := b.browserFor(agent, session)
		if err != nil {
			return nil, err
		}
		img, _, err := b.browsers.screenshotEvery(ctx, s, b.cfg.GatewayKey, joinShotEvery)
		return img, err
	})
	j.q = startQueue(ctx, "browser "+agent, func() {
		if s, err := b.browserFor(agent, session); err == nil {
			s.staleShot()
		}
	})
	wctx, wcancel := context.WithTimeout(ctx, 20*time.Second)
	defer wcancel()
	if err := j.wait(wctx); err != nil {
		cancel()
		return nil, err
	}
	return j, nil
}

// run calls a tool on the session's browser from the input queue.
func (j *browserJoin) run(tool func(be string) (string, map[string]any)) {
	j.q.add(func(ctx context.Context) error { return j.call(ctx, tool) })
}

func (j *browserJoin) call(ctx context.Context, tool func(be string) (string, map[string]any)) error {
	s, err := j.b.browserFor(j.agent, j.sess)
	if err != nil {
		return err
	}
	name, args := tool(s.Backend)
	if name == "" {
		return nil
	}
	_, err = j.b.browsers.call(ctx, s, j.b.cfg.GatewayKey, name, args)
	return err
}

func playwrightCode(body string) (string, map[string]any) {
	return playwrightRunCode, map[string]any{"code": "async (page) => { " + body + " }"}
}

func (j *browserJoin) Key(sym uint32, down bool) error {
	name := keyName(sym)
	if name == "" {
		return nil
	}
	if modifierKeys[name] {
		j.mods = slicesWithout(j.mods, name)
		if down {
			j.mods = append(j.mods, name)
		}
	}
	if down {
		j.down[sym] = name
	} else if _, ok := j.down[sym]; !ok {
		return nil
	} else {
		delete(j.down, sym)
	}
	combo := devtoolsCombo(j.mods, name)
	j.run(func(be string) (string, map[string]any) {
		if be == "playwright" {
			op := "up"
			if down {
				op = "down"
			}
			return playwrightCode(fmt.Sprintf("await page.keyboard.%s(%s);", op, jsString(name)))
		}
		// Chrome DevTools presses a whole key: on the way down, with the
		// modifiers held.
		if !down || modifierKeys[name] {
			return "", nil
		}
		return "press_key", map[string]any{"key": combo}
	})
	return nil
}

// devtoolsCombo: press_key's name for name with the modifiers held. A
// character has Shift and AltGr in it already.
func devtoolsCombo(mods []string, name string) string {
	drop := []string{"AltGraph", name}
	if utf8.RuneCountInString(name) == 1 {
		drop = append(drop, "Shift")
	}
	return strings.Join(append(slicesWithout(mods, drop...), name), "+")
}

func slicesWithout(list []string, drop ...string) []string {
	var out []string
	for _, s := range list {
		keep := true
		for _, d := range drop {
			keep = keep && s != d
		}
		if keep {
			out = append(out, s)
		}
	}
	return out
}

func (j *browserJoin) Pointer(x, y int, mask byte) error {
	w, h := j.size()
	if w == 0 {
		return nil
	}
	press, release := buttonChanges(j.buttons, mask)
	j.buttons = mask
	fx, fy := float64(min(max(x, 0), w-1))/float64(w), float64(min(max(y, 0), h-1))/float64(h)
	if press == nil && release == nil {
		// Moves matter to Playwright only (hover, drag); at most 10 a second.
		if time.Since(j.moved) < 100*time.Millisecond {
			return nil
		}
		j.moved = time.Now()
		j.q.setMove(func(ctx context.Context) error {
			return j.call(ctx, func(be string) (string, map[string]any) {
				if be != "playwright" {
					return "", nil
				}
				return playwrightCode(fmt.Sprintf("%s await page.mouse.move(x, y);", viewportJS(fx, fy)))
			})
		})
		return nil
	}
	j.run(func(be string) (string, map[string]any) {
		if be == "playwright" {
			var ops []string
			for _, b := range press {
				ops = append(ops, playwrightButton(b, true))
			}
			for _, b := range release {
				ops = append(ops, playwrightButton(b, false))
			}
			return playwrightCode(fmt.Sprintf("%s await page.mouse.move(x, y); %s", viewportJS(fx, fy), strings.Join(ops, " ")))
		}
		return devtoolsPointer(fx, fy, press, release)
	})
	return nil
}

// viewportJS: Playwright code that sets x and y to the fraction (fx, fy) of
// the page's viewport, which is what the screenshot shows.
func viewportJS(fx, fy float64) string {
	return fmt.Sprintf("const v = page.viewportSize() || await page.evaluate(() => ({ width: innerWidth, height: innerHeight })); const x = %g * v.width, y = %g * v.height;", fx, fy)
}

func playwrightButton(name string, down bool) string {
	switch name {
	case "wheel-up":
		if down {
			return "await page.mouse.wheel(0, -120);"
		}
		return ""
	case "wheel-down":
		if down {
			return "await page.mouse.wheel(0, 120);"
		}
		return ""
	}
	op := "up"
	if down {
		op = "down"
	}
	return fmt.Sprintf("await page.mouse.%s({ button: %s });", op, jsString(name))
}

// devtoolsPointer: Chrome DevTools' stand-in for a click or a wheel turn at
// (fx, fy) of the page: a click when the left button goes up, a scroll of
// the nearest scrollable element on a wheel turn.
func devtoolsPointer(fx, fy float64, press, release []string) (string, map[string]any) {
	at := fmt.Sprintf("const x = %g * innerWidth, y = %g * innerHeight; const el = document.elementFromPoint(x, y);", fx, fy)
	for _, b := range press {
		if b == "wheel-up" || b == "wheel-down" {
			d := 120
			if b == "wheel-up" {
				d = -120
			}
			return "evaluate_script", map[string]any{"function": fmt.Sprintf(
				"() => { %s let e = el; while (e && e.scrollHeight <= e.clientHeight) e = e.parentElement; (e || document.scrollingElement).scrollBy(0, %d); }", at, d)}
		}
	}
	for _, b := range release {
		if b == "left" {
			return "evaluate_script", map[string]any{"function": fmt.Sprintf(
				"() => { %s if (!el) return; const o = { bubbles: true, cancelable: true, clientX: x, clientY: y, view: window }; "+
					"for (const t of ['pointerdown', 'mousedown']) el.dispatchEvent(new MouseEvent(t, o)); el.focus?.(); "+
					"for (const t of ['pointerup', 'mouseup']) el.dispatchEvent(new MouseEvent(t, o)); el.click(); }", at)}
		}
	}
	return "", nil
}

func (j *browserJoin) Close() {
	// Let go of what the viewer held, so the agent's next input is not shifted.
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	var keys []string
	for _, k := range j.down {
		keys = append(keys, fmt.Sprintf("await page.keyboard.up(%s);", jsString(k)))
	}
	_, release := buttonChanges(j.buttons, 0)
	for _, b := range release {
		keys = append(keys, playwrightButton(b, false))
	}
	if len(keys) > 0 {
		_ = j.call(ctx, func(be string) (string, map[string]any) {
			if be != "playwright" {
				return "", nil
			}
			return playwrightCode(strings.Join(keys, " "))
		})
	}
	j.cancel()
}

// paste types text into the focused element of the session's browser.
func (l *browserLive) paste(ctx context.Context, s *browserSession, key, text string) error {
	defer s.staleShot()
	if s.Backend == "playwright" {
		name, args := playwrightCode(fmt.Sprintf("await page.keyboard.insertText(%s);", jsString(text)))
		_, err := l.call(ctx, s, key, name, args)
		return err
	}
	_, err := l.call(ctx, s, key, "type_text", map[string]any{"text": text})
	return err
}

// selectionJS returns the page's selected text (in a text field too) as
// base64 between markers: the tools wrap their answer in text of their own.
const selectionJS = `() => { const a = document.activeElement; let s = String(getSelection()); ` +
	`if (a && typeof a.selectionStart === 'number' && a.selectionEnd > a.selectionStart) s = a.value.slice(a.selectionStart, a.selectionEnd); ` +
	`return 'mcopy:' + btoa(unescape(encodeURIComponent(s))) + ':mcopy'; }`

var selectionRe = regexp.MustCompile(`mcopy:([A-Za-z0-9+/=]*):mcopy`)

// selection: the text selected in the session's browser.
func (l *browserLive) selection(ctx context.Context, s *browserSession, key string) (string, error) {
	var content []toolContent
	var err error
	if s.Backend == "playwright" {
		name, args := playwrightCode(fmt.Sprintf("return await page.evaluate(%s);", selectionJS))
		content, err = l.call(ctx, s, key, name, args)
	} else {
		content, err = l.call(ctx, s, key, "evaluate_script", map[string]any{"function": selectionJS})
	}
	if err != nil {
		return "", err
	}
	for _, c := range content {
		if m := selectionRe.FindStringSubmatch(c.Text); m != nil {
			raw, err := base64.StdEncoding.DecodeString(m[1])
			return string(raw), err
		}
	}
	return "", errors.New("the browser did not say what is selected")
}
