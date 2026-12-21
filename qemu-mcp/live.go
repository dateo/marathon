package main

// The live view for the web UI (through the session-broker): which VMs run,
// the current picture of a VM's screen and the end of its serial console,
// and input for a viewer who joined the VM (input.go).
// Plain HTTP beside /mcp with the same gateway key; the broker asks for a
// picture only while someone watches, at most every second or so.

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"sync/atomic"
	"time"
)

var screenSeq atomic.Int64

// screen is a PNG of the VM's screen, as vm_screenshot takes it. Each call
// uses its own file, so the agent's screenshot and the live view can run at
// once.
func (m *machine) screen() ([]byte, error) {
	if !m.running() {
		return nil, fmt.Errorf("the VM has ended")
	}
	file := filepath.Join(m.dir, fmt.Sprintf("screen-%d.png", screenSeq.Add(1)))
	defer os.Remove(file)
	if _, err := m.qmp.run("screendump", map[string]any{"filename": file, "format": "png"}, 15*time.Second); err != nil {
		return nil, err
	}
	return os.ReadFile(file)
}

type liveVM struct {
	Name    string    `json:"name"`
	Running bool      `json:"running"`
	Started time.Time `json:"started"`
}

func (g *manager) liveMux() *http.ServeMux {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /live/vms", func(w http.ResponseWriter, _ *http.Request) {
		g.mu.Lock()
		list := make([]liveVM, 0, len(g.vms))
		for name, m := range g.vms {
			list = append(list, liveVM{Name: name, Running: m.running(), Started: m.started})
		}
		g.mu.Unlock()
		sort.Slice(list, func(i, j int) bool { return list[i].Name < list[j].Name })
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"vms": list})
	})
	mux.HandleFunc("GET /live/screen", func(w http.ResponseWriter, r *http.Request) {
		m, err := g.get(r.URL.Query().Get("name"))
		if err != nil {
			http.Error(w, err.Error(), http.StatusNotFound)
			return
		}
		png, err := m.screen()
		if err != nil {
			http.Error(w, err.Error(), http.StatusConflict)
			return
		}
		w.Header().Set("Content-Type", "image/png")
		w.Header().Set("Cache-Control", "no-store")
		_, _ = w.Write(png)
	})
	// The console's last bytes (64 KiB at most), cleaned of terminal escapes.
	mux.HandleFunc("GET /live/console", func(w http.ResponseWriter, r *http.Request) {
		m, err := g.get(r.URL.Query().Get("name"))
		if err != nil {
			http.Error(w, err.Error(), http.StatusNotFound)
			return
		}
		n, _ := strconv.ParseInt(r.URL.Query().Get("bytes"), 10, 64)
		if n <= 0 || n > 64<<10 {
			n = 16 << 10
		}
		text, _, end, _, _ := m.console.since(m.console.end() - n)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"text": clean(text), "end": end, "running": m.running()})
	})
	mux.HandleFunc("POST /live/input", g.handleInput) // input.go
	return mux
}
