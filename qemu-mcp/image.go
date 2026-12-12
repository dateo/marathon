package main

// A qcow2 image names other files in its header: a backing file (which may
// have one of its own) and an external data file. QEMU opens them when it
// opens the image, so each one must pass resolve() like the image itself,
// or an image in the roots reads (and with a data file writes) any file
// qemu-mcp can, or talks to a host through a protocol name (nbd:, http:,
// json:). The headers are read here rather than through qemu-img info
// --backing-chain, which would open each backing file, protocol ones
// included, to describe it.

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

const (
	qcow2Magic       = 0x514649fb // "QFI\xfb"
	extEnd           = 0x00000000
	extBackingFormat = 0xe2792aca
	extDataFile      = 0x44415441
	maxChain         = 16
)

// imageFormat returns "qcow2" for a file with the qcow2 magic and "raw" for
// any other, so qemu-img gets the format named instead of probing it (a
// probed vmdk descriptor can name extents anywhere).
func imageFormat(p string) (string, error) {
	f, err := os.Open(p)
	if err != nil {
		return "", err
	}
	defer f.Close()
	var magic uint32
	if err := binary.Read(f, binary.BigEndian, &magic); err != nil || magic != qcow2Magic {
		return "raw", nil
	}
	return "qcow2", nil
}

// checkImage refuses an image of format whose backing chain or data file
// leaves the roots, names a protocol, or leaves the backing format to
// QEMU's probing for a file that is not qcow2. p is resolved already.
func (c *config) checkImage(p, format string) error {
	for depth := 0; format == "qcow2"; depth++ {
		if depth == maxChain {
			return fmt.Errorf("%w: %s: backing chain longer than %d", errPath, p, maxChain)
		}
		h, err := readQcow2(p)
		if err != nil {
			return fmt.Errorf("%w: %s: %v", errPath, p, err)
		}
		if h.dataFile != "" {
			if _, err := c.named(p, h.dataFile); err != nil {
				return fmt.Errorf("data file of %s: %w", p, err)
			}
		}
		if h.backing == "" {
			return nil
		}
		next, err := c.named(p, h.backing)
		if err != nil {
			return fmt.Errorf("backing file of %s: %w", p, err)
		}
		switch h.backingFormat {
		case "raw", "qcow2":
			format = h.backingFormat
		case "":
			// QEMU probes the backing file: only a qcow2 one is safe to probe.
			if format, err = imageFormat(next); err != nil {
				return fmt.Errorf("%w: %v", errPath, err)
			}
			if format != "qcow2" {
				return fmt.Errorf("%w: backing file %s of %s has no backing format; recreate the overlay with -F raw or -F qcow2", errPath, next, p)
			}
		default:
			return fmt.Errorf("%w: backing format %q of %s: raw or qcow2", errPath, h.backingFormat, p)
		}
		p = next
	}
	return nil
}

// named resolves a file name taken from the header of image as QEMU would
// open it: relative to the image's folder, never as a protocol.
func (c *config) named(image, name string) (string, error) {
	if !filepath.IsAbs(name) && strings.Contains(name, ":") {
		return "", fmt.Errorf("%w: %q names a protocol or an option string", errPath, name)
	}
	if !filepath.IsAbs(name) {
		name = filepath.Join(filepath.Dir(image), name)
	}
	return c.resolve(name, true)
}

type qcow2Header struct {
	backing, backingFormat, dataFile string
}

// readQcow2 reads the file names of a qcow2 header.
func readQcow2(p string) (qcow2Header, error) {
	var h qcow2Header
	f, err := os.Open(p)
	if err != nil {
		return h, err
	}
	defer f.Close()
	head := make([]byte, 104)
	if _, err := io.ReadFull(f, head); err != nil {
		return h, errors.New("not a qcow2 image")
	}
	be := binary.BigEndian
	if be.Uint32(head) != qcow2Magic {
		return h, errors.New("not a qcow2 image")
	}
	version := be.Uint32(head[4:])
	offset, size := be.Uint64(head[8:]), be.Uint32(head[16:])
	headerLen := uint32(72)
	switch version {
	case 2:
	case 3:
		headerLen = be.Uint32(head[100:])
		if headerLen < 104 || headerLen > 1<<16 {
			return h, fmt.Errorf("qcow2 header length %d", headerLen)
		}
	default:
		return h, fmt.Errorf("qcow2 version %d", version)
	}
	if size > 0 {
		if size > 1023 {
			return h, errors.New("backing file name too long")
		}
		name := make([]byte, size)
		if _, err := f.ReadAt(name, int64(offset)); err != nil {
			return h, fmt.Errorf("reading the backing file name: %v", err)
		}
		h.backing = string(name)
	}
	// Header extensions follow the header, up to the first cluster.
	r := io.NewSectionReader(f, int64(headerLen), 1<<16)
	for {
		var ext struct{ Type, Len uint32 }
		if err := binary.Read(r, be, &ext); err != nil {
			return h, fmt.Errorf("reading the header extensions: %v", err)
		}
		if ext.Type == extEnd {
			return h, nil
		}
		if ext.Len > 1<<16 {
			return h, errors.New("header extension too long")
		}
		data := make([]byte, (ext.Len+7)&^7)
		if _, err := io.ReadFull(r, data); err != nil {
			return h, fmt.Errorf("reading the header extensions: %v", err)
		}
		value := string(bytes.TrimRight(data[:ext.Len], "\x00"))
		switch ext.Type {
		case extBackingFormat:
			h.backingFormat = value
		case extDataFile:
			h.dataFile = value
		}
	}
}
