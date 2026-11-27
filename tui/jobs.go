package main

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
)

// Step is one shell command of a Job. Env entries are added to the process
// environment (Compose lets them override .env).
type Step struct {
	Label string // what the step does, for progress ("Pulling images")
	Args  []string
	Env   []string
}

func step(args ...string) Step { return Step{Args: args} }

// Job runs steps one after another and streams combined output into the UI.
type Job struct {
	Title   string
	Labels  []string // step labels, for progress
	Index   int      // the step running now
	Inline  bool     // shown inside the Setup step instead of the output view
	Lines   []string
	Running bool
	Err     error
	cancel  context.CancelFunc
	ch      chan tea.Msg
	OnDone  func(m *model) tea.Cmd
}

type jobLineMsg string
type jobStepMsg int
type jobDoneMsg struct{ err error }

const maxJobLines = 5000

func startJob(root, title string, steps []Step) (*Job, tea.Cmd) {
	ctx, cancel := context.WithCancel(context.Background())
	j := &Job{Title: title, Running: true, cancel: cancel, ch: make(chan tea.Msg, 256)}
	for _, s := range steps {
		j.Labels = append(j.Labels, s.Label)
	}
	go func() {
		var err error
		for i, s := range steps {
			j.ch <- jobStepMsg(i)
			j.ch <- jobLineMsg("$ " + strings.Join(append(append([]string{}, s.Env...), s.Args...), " "))
			if err = runStep(ctx, root, s, j.ch); err != nil {
				break
			}
		}
		j.ch <- jobDoneMsg{err: err}
		close(j.ch)
	}()
	return j, j.wait()
}

func (j *Job) wait() tea.Cmd {
	return func() tea.Msg {
		msg, ok := <-j.ch
		if !ok {
			return nil
		}
		return msg
	}
}

func runStep(ctx context.Context, root string, s Step, ch chan<- tea.Msg) error {
	c := exec.CommandContext(ctx, s.Args[0], s.Args[1:]...)
	c.Dir = root
	c.Env = append(os.Environ(), "BUILDKIT_PROGRESS=plain", "COMPOSE_ANSI=never")
	c.Env = append(c.Env, s.Env...)
	pr, pw := io.Pipe()
	c.Stdout, c.Stderr = pw, pw
	if err := c.Start(); err != nil {
		return err
	}
	done := make(chan struct{})
	go func() {
		sc := bufio.NewScanner(pr)
		sc.Buffer(make([]byte, 64*1024), 1024*1024)
		sc.Split(scanLinesCR)
		for sc.Scan() {
			if line := strings.TrimRight(sc.Text(), " "); line != "" {
				ch <- jobLineMsg(line)
			}
		}
		close(done)
	}()
	err := c.Wait()
	pw.Close()
	<-done
	if err != nil {
		return fmt.Errorf("%s: %w", strings.Join(s.Args, " "), err)
	}
	return nil
}

// scanLinesCR splits on \n and \r so progress output becomes separate lines.
func scanLinesCR(data []byte, atEOF bool) (int, []byte, error) {
	for i, b := range data {
		if b == '\n' || b == '\r' {
			return i + 1, data[:i], nil
		}
	}
	if atEOF && len(data) > 0 {
		return len(data), data, nil
	}
	return 0, nil, nil
}
