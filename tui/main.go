// stackctl is a terminal UI for marathon: container and
// update status, .env editing, a first-run setup guide, and an overview of
// each agent's Claude account and usage.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"

	tea "github.com/charmbracelet/bubbletea"
)

func findRoot(start string) (string, error) {
	dir, _ := filepath.Abs(start)
	for {
		if fileExists(filepath.Join(dir, "compose.yaml")) && fileExists(filepath.Join(dir, "scripts/up.sh")) {
			return dir, nil
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return "", errors.New("compose.yaml not found; run inside the stack checkout or pass -C <dir>")
		}
		dir = parent
	}
}

func main() {
	dir := flag.String("C", "", "stack directory (default: search upwards from cwd, then next to the binary)")
	flag.Usage = func() {
		fmt.Fprintln(os.Stderr, "usage: stackctl [-C dir]          terminal UI")
		fmt.Fprintln(os.Stderr, "       stackctl [-C dir] serve    host worker for the web UI's Containers page (no UI)")
		flag.PrintDefaults()
	}
	flag.Parse()

	var root string
	var err error
	if *dir != "" {
		root, err = findRoot(*dir)
	} else if root, err = findRoot("."); err != nil {
		if exe, e := os.Executable(); e == nil {
			root, err = findRoot(filepath.Dir(exe))
		}
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "stackctl:", err)
		os.Exit(2)
	}

	if err := ensureAgentsFile(root); err != nil {
		fmt.Fprintln(os.Stderr, "stackctl:", err)
	}

	switch flag.Arg(0) {
	case "serve":
		// Headless host worker: container status and operations for the web UI.
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		defer stop()
		logger := log.New(os.Stderr, "stackctl serve: ", log.LstdFlags)
		logger.Printf("stack %s", root)
		newHostWorker(root, "serve", logger.Printf).Run(ctx)
		return
	case "":
	default:
		flag.Usage()
		os.Exit(2)
	}

	// While the TUI is open it also serves the web UI's Containers page.
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go newHostWorker(root, "tui", nil).Run(ctx)

	if _, err := tea.NewProgram(newModel(root), tea.WithAltScreen()).Run(); err != nil {
		fmt.Fprintln(os.Stderr, "stackctl:", err)
		os.Exit(1)
	}
}
