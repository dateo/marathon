// qemu-mcp runs QEMU VMs for the stack's agents as MCP tools, so an agent
// can boot and test a Linux image without QEMU, KVM or privileges in its own
// container. It listens on mcp-net (streamable HTTP, /mcp) and accepts only
// the agents' gateway key. See docs/how-to/test-images-in-vms.md.
package main

import (
	"crypto/subtle"
	"log"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func main() {
	cfg, err := loadConfig()
	if err != nil {
		log.Fatalf("qemu-mcp: %v", err)
	}
	g := newManager(cfg)
	accel := "tcg (no /dev/kvm: emulated, slow)"
	if cfg.KVM {
		accel = "kvm"
	}
	log.Printf("qemu-mcp: %s, images in %s, at most %d VMs", accel, strings.Join(cfg.Roots, ":"), cfg.MaxVMs)

	srv := g.server()
	h := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return srv }, &mcp.StreamableHTTPOptions{SessionTimeout: 2 * time.Hour})
	mux := http.NewServeMux()
	mux.Handle("/mcp", authed(cfg.Key, h))
	mux.Handle("/live/", authed(cfg.Key, g.liveMux())) // the web UI's live view, through the broker (live.go)
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("ok\n")) })

	sig := make(chan os.Signal, 1)
	signal.Notify(sig, syscall.SIGTERM, syscall.SIGINT)
	go func() {
		<-sig
		g.stopAll()
		os.Exit(0)
	}()
	hs := &http.Server{Addr: cfg.Listen, Handler: mux, ReadHeaderTimeout: 10 * time.Second}
	log.Fatal(hs.ListenAndServe())
}

// authed lets through only requests with the gateway key as bearer token.
func authed(key string, next http.Handler) http.Handler {
	want := []byte("Bearer " + key)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if subtle.ConstantTimeCompare([]byte(r.Header.Get("Authorization")), want) != 1 {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		next.ServeHTTP(w, r)
	})
}
