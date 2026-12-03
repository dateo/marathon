package main

import (
	"fmt"
	"os/exec"
	"strings"
	"testing"

	"github.com/vito/midterm"
)

const testBase = "http://10.0.0.4:8791"

func testLinkConfig() linkConfig {
	return linkConfig{Base: testBase, Ports: map[string]map[int]int{"claude-1": {3001: 8801}}}
}

func spanText(row string, s linkSpan) string { return string([]rune(row)[s.Start:s.End]) }

func TestAgentPortMap(t *testing.T) {
	m := agentPortMap(2, 1, 5, 8800)
	if m["claude-2"][3004] != 8814 || m["claude-local-1"][3000] != 9300 {
		t.Fatalf("got %v", m)
	}
	if len(agentPortMap(2, 1, 0, 8800)) != 0 {
		t.Fatal("count 0 must be empty")
	}
}

func TestLinkConfigFromEnv(t *testing.T) {
	e := ParseEnv("x", "BROKER_PUBLIC_URL=http://h:8791/\nAGENT_COUNT=1\nLOCAL_AGENT_COUNT=0\nAGENT_PORTS=3\nAGENT_PORT_BASE=9000\n")
	c := linkConfigFromEnv(e)
	if c.Base != "http://h:8791" || c.Ports["claude-1"][3002] != 9002 || len(c.Ports) != 1 {
		t.Fatalf("got %+v", c)
	}
	bad := linkConfigFromEnv(ParseEnv("x", "AGENT_PORTS=11\n"))
	if len(bad.Ports) != 0 {
		t.Fatalf("more than 10 ports must mean none: %v", bad.Ports)
	}
	def := linkConfigFromEnv(ParseEnv("x", "AGENT_PORTS=x\nAGENT_PORT_BASE=y\n"))
	if def.Ports["claude-1"][3000] != 8800 || len(def.Ports["claude-1"]) != 5 {
		t.Fatalf("bad numbers must give the defaults: %v", def.Ports)
	}
}

func TestFindLinksURL(t *testing.T) {
	cfg := testLinkConfig()
	for _, host := range []string{"localhost", "127.0.0.1", "0.0.0.0", "[::1]", "claude-1"} {
		u := "http://" + host + ":3001/a?b#c"
		row := "see " + u + "."
		got := findLinks(cfg, "claude-1", []rune(row))
		if len(got) != 1 || spanText(row, got[0]) != u || got[0].URL != "http://10.0.0.4:8801/a?b#c" {
			t.Fatalf("%s: %+v", host, got)
		}
	}
	for _, row := range []string{"http://localhost:5173/", "https://example.com/", "http://x/y/z"} {
		if got := findLinks(cfg, "claude-1", []rune(row)); len(got) != 0 {
			t.Fatalf("%q: %+v", row, got)
		}
	}
}

func TestFindLinksPath(t *testing.T) {
	cfg := testLinkConfig()
	row := "wrote /home/u/src/repos/app/main.go:42:7."
	got := findLinks(cfg, "claude-1", []rune(row))
	want := testBase + "/view.html?agent=claude-1&path=%2Fhome%2Fu%2Fsrc%2Frepos%2Fapp%2Fmain.go#L42"
	if len(got) != 1 || got[0].URL != want || spanText(row, got[0]) != "/home/u/src/repos/app/main.go:42:7" {
		t.Fatalf("%+v", got)
	}
	row = "(/tmp/out.html)"
	got = findLinks(cfg, "claude-1", []rune(row))
	if len(got) != 1 || spanText(row, got[0]) != "/tmp/out.html" {
		t.Fatalf("%+v", got)
	}
	if got := findLinks(cfg, "claude-1", []rune("a/b")); len(got) != 0 {
		t.Fatalf("%+v", got)
	}
}

func TestFindLinksURLBeatsPath(t *testing.T) {
	row := "http://localhost:3001/tmp/x and /tmp/y"
	got := findLinks(testLinkConfig(), "claude-1", []rune(row))
	if len(got) != 2 || got[0].End > got[1].Start || spanText(row, got[1]) != "/tmp/y" {
		t.Fatalf("%+v", got)
	}
}

// midterm stores one rune per cell and does not give a wide rune a second
// cell, so a span column is an index into Content[row].
func TestFindLinksAfterWideRune(t *testing.T) {
	vt := midterm.NewTerminal(2, 40)
	vt.Write([]byte("日本 /tmp/a"))
	row := vt.Content[0]
	got := findLinks(testLinkConfig(), "claude-1", row)
	if len(got) != 1 || got[0].Start != 3 || got[0].End != 9 || string(row[got[0].Start:got[0].End]) != "/tmp/a" {
		t.Fatalf("row %q: %+v", string(row), got)
	}
}

func TestLinkBaseTrailingSlash(t *testing.T) {
	cfg := linkConfigFromEnv(ParseEnv("x", "BROKER_PUBLIC_URL=http://h:8791/\n"))
	got := findLinks(cfg, "claude-1", []rune("/tmp/a"))
	if len(got) != 1 || !strings.HasPrefix(got[0].URL, "http://h:8791/view.html?") {
		t.Fatalf("%+v", got)
	}
}

func TestNoBaseNoLinks(t *testing.T) {
	cfg := linkConfig{Ports: map[string]map[int]int{"claude-1": {3001: 8801}}}
	for _, row := range []string{"/tmp/a", "http://localhost:3001/"} {
		if got := findLinks(cfg, "claude-1", []rune(row)); got != nil {
			t.Fatalf("%q: %+v", row, got)
		}
	}
}

// The port formula must give the same numbers as scripts/agents-config.py.
func TestAgentPortMapMatchesPython(t *testing.T) {
	py, err := exec.LookPath("python3")
	if err != nil {
		t.Skip("python3 is not installed")
	}
	code := `
import importlib.util, sys
spec = importlib.util.spec_from_file_location('agents_config', '../scripts/agents-config.py')
m = importlib.util.module_from_spec(spec)
try:
    spec.loader.exec_module(m)
except Exception as e:
    print('IMPORT-FAIL', e); sys.exit(3)
for a, c, h in m.port_map(3, 2, 5, 8800):
    print(a, c, h)
`
	out, err := exec.Command(py, "-c", code).CombinedOutput()
	if err != nil {
		t.Skipf("cannot load agents-config.py here: %v: %s", err, out)
	}
	want := map[string]map[int]int{}
	for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		var a string
		var c, h int
		if _, err := fmt.Sscanf(line, "%s %d %d", &a, &c, &h); err != nil {
			t.Fatalf("bad python line %q", line)
		}
		if want[a] == nil {
			want[a] = map[int]int{}
		}
		want[a][c] = h
	}
	got := agentPortMap(3, 2, 5, 8800)
	if len(got) != len(want) || len(want) != 5 {
		t.Fatalf("agents: go %v python %v", got, want)
	}
	for a, m := range want {
		for c, h := range m {
			if got[a][c] != h {
				t.Fatalf("%s %d: go %d python %d", a, c, got[a][c], h)
			}
		}
		if len(got[a]) != len(m) {
			t.Fatalf("%s: go %v python %v", a, got[a], m)
		}
	}
}

// The URL ends up in an OSC 8 sequence: anything but printable ASCII gets no link.
func TestFindLinksRejectsControlsAndNonASCII(t *testing.T) {
	cfg := testLinkConfig()
	for name, tail := range map[string]string{"ESC": "\x1b", "BEL": "\a", "ST": "\u009c", "NEL": "\u0085", "e-acute": "\u00e9"} {
		row := "http://localhost:3001/a" + tail + "b"
		for _, s := range findLinks(cfg, "claude-1", []rune(row)) {
			if strings.HasPrefix(s.URL, "http://10.0.0.4:8801") {
				t.Fatalf("%s: linked %+v", name, s)
			}
		}
	}
	if got := findLinks(cfg, "claude-1", []rune("http://LOCALHOST:3001/x")); len(got) != 1 {
		t.Fatalf("host case: %+v", got)
	}
	// a path link is percent-encoded, so it stays printable ASCII
	got := findLinks(cfg, "claude-1", []rune("/tmp/caf\u00e9\u009c"))
	for _, s := range got {
		for _, r := range s.URL {
			if r <= 0x20 || r >= 0x7f {
				t.Fatalf("non-ASCII in %q", s.URL)
			}
		}
	}
}

func TestLinkConfigDropsNonASCIIBase(t *testing.T) {
	for name, base := range map[string]string{"ESC": "http://h\x1b\\x:8791", "e-acute": "http://hé:8791", "ST": "http://h\u009c:8791"} {
		c := linkConfigFromEnv(ParseEnv("x", "BROKER_PUBLIC_URL="+base+"\n"))
		if c.Base != "" {
			t.Fatalf("%s: base %q kept", name, c.Base)
		}
		if got := findLinks(c, "claude-1", []rune("http://localhost:3001/")); len(got) != 0 {
			t.Fatalf("%s: linked %+v", name, got)
		}
	}
}
