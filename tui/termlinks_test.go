package main

import (
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
	"github.com/vito/midterm"
)

const (
	osc8Open  = "\x1b]8;;http://10.0.0.4:8800/\x1b\\"
	osc8Close = "\x1b]8;;\x1b\\"
)

func plainLine(s string, f midterm.Format) midterm.Line {
	c := []rune(s)
	fm := make([]midterm.Format, len(c))
	for i := range fm {
		fm[i] = f
	}
	return midterm.Line{Content: c, Format: fm}
}

func TestRenderLinkedWrapsSpan(t *testing.T) {
	row := "go http://localhost:3000/ now"
	l := plainLine(row, midterm.Format{})
	got := renderLinked(l.Content, l.Format, []linkSpan{{3, 25, "http://10.0.0.4:8800/"}})
	if !strings.Contains(got, osc8Open+"http://localhost:3000/"+osc8Close) {
		t.Fatalf("got %q", got)
	}
	if ansi.Strip(got) != row {
		t.Fatalf("strip: %q", ansi.Strip(got))
	}
	if ansi.StringWidth(got) != len(row) {
		t.Fatalf("width %d, want %d", ansi.StringWidth(got), len(row))
	}
}

func TestRenderLinkedClosesAtRowEnd(t *testing.T) {
	row := "see http://localhost:3000/"
	l := plainLine(row, midterm.Format{Properties: midterm.BoldBit})
	got := renderLinked(l.Content, l.Format, []linkSpan{{4, len(row), "http://10.0.0.4:8800/"}})
	if !strings.HasSuffix(got, osc8Close) {
		t.Fatalf("got %q", got)
	}
}

func TestRenderLinkedNoSpans(t *testing.T) {
	l := plainLine("plain row", midterm.Format{Properties: midterm.BoldBit})
	if got := renderLinked(l.Content, l.Format, nil); got != l.Display() {
		t.Fatalf("got %q want %q", got, l.Display())
	}
}

func TestRenderLinkedWideRune(t *testing.T) {
	row := "世 http://localhost:3000/"
	l := plainLine(row, midterm.Format{})
	got := renderLinked(l.Content, l.Format, []linkSpan{{2, len([]rune(row)), "http://10.0.0.4:8800/"}})
	if !strings.Contains(got, "世 "+osc8Open+"http://localhost:3000/"+osc8Close) {
		t.Fatalf("got %q", got)
	}
}

func paneWith(t *testing.T, cfg linkConfig, text string) *termPane {
	t.Helper()
	vt := midterm.NewTerminal(5, 60)
	vt.Raw = true
	_, _ = vt.Write([]byte(text))
	return &termPane{Agent: "claude-1", vt: vt, links: cfg}
}

func TestPaneRendersLinks(t *testing.T) {
	text := "open http://localhost:3001/x now\r\n"
	p := paneWith(t, testLinkConfig(), text)
	got := p.View()
	if !strings.Contains(got, "\x1b]8;;http://10.0.0.4:8801/x\x1b\\http://localhost:3001/x\x1b]8;;\x1b\\") {
		t.Fatalf("no link in %q", got)
	}
	off := paneWith(t, linkConfig{}, text)
	if strings.Contains(off.View(), "]8;;") {
		t.Fatal("link drawn without a base URL")
	}
	// with links off the pane draws what it always did
	if ansi.Strip(got) != ansi.Strip(off.View()) {
		t.Fatal("text differs")
	}
}

// the cursor is drawn with reverse video; links must not disturb it
func TestPaneLinkKeepsCursor(t *testing.T) {
	p := paneWith(t, testLinkConfig(), "http://localhost:3001/x")
	if got := p.View(); !strings.Contains(got, "]8;;http://10.0.0.4:8801/x") || ansi.Strip(got) != ansi.Strip(paneWith(t, linkConfig{}, "http://localhost:3001/x").View()) {
		t.Fatalf("got %q", got)
	}
}
