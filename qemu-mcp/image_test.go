package main

import (
	"context"
	"encoding/binary"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// qcow2Image returns the start of a qcow2 image of version 2 or 3 with the
// given backing file, backing format and external data file ("" for none).
func qcow2Image(version uint32, backing, backingFormat, dataFile string) []byte {
	be := binary.BigEndian
	headerLen := uint32(72)
	if version == 3 {
		headerLen = 104
	}
	b := make([]byte, headerLen)
	be.PutUint32(b, qcow2Magic)
	be.PutUint32(b[4:], version)
	if version == 3 {
		be.PutUint32(b[100:], headerLen)
	}
	ext := func(typ uint32, value string) {
		var h [8]byte
		be.PutUint32(h[:], typ)
		be.PutUint32(h[4:], uint32(len(value)))
		b = append(b, h[:]...)
		b = append(b, value...)
		b = append(b, make([]byte, (8-len(value)%8)%8)...)
	}
	if backingFormat != "" {
		ext(extBackingFormat, backingFormat)
	}
	if dataFile != "" {
		ext(extDataFile, dataFile)
	}
	b = append(b, make([]byte, 8)...) // end of extensions
	if backing != "" {
		be.PutUint64(b[8:], uint64(len(b)))
		be.PutUint32(b[16:], uint32(len(backing)))
		b = append(b, backing...)
	}
	return append(b, make([]byte, 512)...)
}

// L2: only the top image was resolved; its backing chain and data file
// could point outside QEMU_ROOTS or name a protocol.
func TestBackingChainStaysInRoots(t *testing.T) {
	c, root := testConfig(t)
	outside := t.TempDir()
	write := func(dir, name string, b []byte) string {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, b, 0o644); err != nil {
			t.Fatal(err)
		}
		return p
	}
	write(outside, "host.qcow2", qcow2Image(3, "", "", ""))
	write(root, "base.raw", []byte("raw"))
	write(root, "mid.qcow2", qcow2Image(2, "base.raw", "raw", ""))
	if err := os.Symlink(filepath.Join(outside, "host.qcow2"), filepath.Join(root, "link.qcow2")); err != nil {
		t.Fatal(err)
	}
	refused := map[string][]byte{
		"absolute outside":    qcow2Image(3, filepath.Join(outside, "host.qcow2"), "qcow2", ""),
		"relative outside":    qcow2Image(3, "../"+filepath.Base(outside)+"/host.qcow2", "qcow2", ""),
		"link outside":        qcow2Image(3, "link.qcow2", "qcow2", ""),
		"nbd":                 qcow2Image(3, "nbd:evil:10809", "raw", ""),
		"http":                qcow2Image(3, "http://evil/x.img", "raw", ""),
		"json":                qcow2Image(3, `json:{"file":{"driver":"file","filename":"/etc/shadow"}}`, "", ""),
		"probed raw":          qcow2Image(3, "base.raw", "", ""),
		"vmdk format":         qcow2Image(3, "base.raw", "vmdk", ""),
		"data file outside":   qcow2Image(3, "", "", "/etc/shadow"),
		"data file protocol":  qcow2Image(3, "", "", "nbd:evil:1"),
		"deeper link outside": qcow2Image(3, "deep.qcow2", "qcow2", ""),
		"missing backing":     qcow2Image(3, "nope.qcow2", "qcow2", ""),
		"loop":                qcow2Image(3, "refused-loop.qcow2", "qcow2", ""),
	}
	write(root, "deep.qcow2", qcow2Image(3, "link.qcow2", "qcow2", ""))
	ctx := context.Background()
	t.Setenv("FAKE_QEMU_IMG", "1")
	g := newManager(c)
	for name, img := range refused {
		p := write(root, "refused-"+strings.ReplaceAll(name, " ", "-")+".qcow2", img)
		if _, err := c.check(Spec{Name: "a", Drives: []Drive{{Path: p}}}); err == nil {
			t.Errorf("%s: vm_start accepted the image", name)
		}
		if _, _, err := g.toolDiskInfo(ctx, nil, DiskPathIn{Path: p}); err == nil {
			t.Errorf("%s: disk_info accepted the image", name)
		}
		if _, _, err := g.toolDiskConvert(ctx, nil, DiskConvertIn{From: p, To: filepath.Join(root, "out-"+filepath.Base(p))}); err == nil {
			t.Errorf("%s: disk_convert accepted the image", name)
		}
		if _, _, err := g.toolDiskCreate(ctx, nil, DiskCreateIn{Path: filepath.Join(root, "over-"+filepath.Base(p)), Backing: p}); err == nil {
			t.Errorf("%s: disk_create accepted it as backing", name)
		}
	}
	allowed := map[string][]byte{
		"no backing":       qcow2Image(3, "", "", ""),
		"relative raw":     qcow2Image(3, "base.raw", "raw", ""),
		"chain":            qcow2Image(3, "mid.qcow2", "qcow2", ""),
		"probed qcow2":     qcow2Image(2, filepath.Join(root, "mid.qcow2"), "", ""),
		"data file inside": qcow2Image(3, "", "", "base.raw"),
	}
	for name, img := range allowed {
		p := write(root, "ok-"+strings.ReplaceAll(name, " ", "-")+".qcow2", img)
		if _, err := c.check(Spec{Name: "a", Drives: []Drive{{Path: p}}}); err != nil {
			t.Errorf("%s: vm_start refused: %v", name, err)
		}
	}
	// A qcow2 image used as raw opens no backing file.
	p := filepath.Join(root, "refused-absolute-outside.qcow2")
	if _, err := c.check(Spec{Name: "a", Drives: []Drive{{Path: p, Format: "raw"}}}); err != nil {
		t.Errorf("as raw: %v", err)
	}
	// qemu-img is told the format: a raw file is never probed.
	if _, out, err := g.toolDiskInfo(ctx, nil, DiskPathIn{Path: filepath.Join(root, "base.raw")}); err != nil || !strings.Contains(out.Result, "-f raw") {
		t.Errorf("info of a raw file: %q %v", out.Result, err)
	}
}
