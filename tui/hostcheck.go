package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Checks of done team tasks (broker/checks.go): the broker hands the worker a
// task's done_when command, the agent and repository it worked in and its
// commit. The worker clones that repository at the commit into a temporary
// directory (git clone --shared: the agent's repository is only read) and
// runs the command there in a throwaway container of the agent image, with
// the network but no secrets and no other mounts, as the user's uid, within
// time, CPU, memory and process limits. It posts the exit code and the end
// of the output back.

const (
	checkImageDefault = "local/claude-tmux:latest" // the agents' image (compose.yaml)
	checkOutputMax    = 64 << 10
	checkTailMax      = 2000
)

var commitRe = regexp.MustCompile(`^[0-9a-fA-F]{7,64}$`)

type checkReq struct {
	ID      string `json:"id"`
	Task    string `json:"task"`
	Agent   string `json:"agent"`
	Root    string `json:"root"`
	Commit  string `json:"commit"`
	Command string `json:"command"`
	Timeout int    `json:"timeout"`
}

type checkOutcome struct {
	State string `json:"state"`
	Exit  int    `json:"exit"`
	Tail  string `json:"tail,omitempty"`
	Error string `json:"error,omitempty"`
}

func (w *hostWorker) checkLoop(ctx context.Context) {
	for ctx.Err() == nil {
		c, _ := newBrokerClient(w.env())
		if c == nil {
			sleepCtx(ctx, 30*time.Second)
			continue
		}
		var req checkReq
		pctx, cancel := context.WithTimeout(ctx, 35*time.Second)
		err := c.do(pctx, http.MethodGet, "/host/check-next?wait=25", nil, &req)
		cancel()
		if err != nil {
			if ctx.Err() == nil && !strings.Contains(err.Error(), "EOF") {
				sleepCtx(ctx, 5*time.Second)
			}
			continue
		}
		if req.ID == "" {
			continue
		}
		out := w.runCheck(ctx, req) // one at a time: checks can be heavy
		rctx, cancel := context.WithTimeout(ctx, 20*time.Second)
		if err := c.do(rctx, http.MethodPost, "/host/check?id="+req.ID, out, nil); err != nil {
			w.logf("check %s: posting the result: %v", req.Task, err)
		}
		cancel()
	}
}

// runCheck runs one check and says how it went; it never leaves the clone behind.
func (w *hostWorker) runCheck(ctx context.Context, req checkReq) checkOutcome {
	fail := func(format string, args ...any) checkOutcome {
		return checkOutcome{State: "error", Exit: -1, Error: fmt.Sprintf(format, args...)}
	}
	if !termAgentRe.MatchString(req.Agent) || !filepath.IsAbs(req.Root) || filepath.Clean(req.Root) != req.Root || !commitRe.MatchString(req.Commit) ||
		strings.TrimSpace(req.Command) == "" || strings.ContainsRune(req.Command, 0) {
		return fail("the check request is not valid")
	}
	binds, err := agentBinds(ctx, w.root, req.Agent)
	if err != nil {
		return fail("finding %s's mounts: %v", req.Agent, err)
	}
	src, rel, ok := resolveFile(binds, req.Root)
	if !ok {
		return fail("%s is not under a bind mount of %s", req.Root, req.Agent)
	}
	repo := filepath.Join(src, rel)
	tmp, err := os.MkdirTemp("", "stack-check-")
	if err != nil {
		return fail("temporary directory: %v", err)
	}
	defer os.RemoveAll(tmp)
	work := filepath.Join(tmp, "work")
	if err := checkout(ctx, repo, req.Commit, work); err != nil {
		return fail("checking out %s: %v", req.Commit, err)
	}
	timeout := time.Duration(req.Timeout) * time.Second
	if timeout <= 0 || timeout > time.Hour {
		timeout = 10 * time.Minute
	}
	image := w.envValue("TEAM_CHECK_IMAGE")
	if image == "" {
		image = checkImageDefault
	}
	name := "stack-check-" + req.ID
	rctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	cmd := exec.CommandContext(rctx, "docker", checkDockerArgs(name, image, work, req.Command, os.Getuid(), os.Getgid())...)
	var buf tailBuffer
	cmd.Stdout, cmd.Stderr = &buf, &buf
	cmd.WaitDelay = 10 * time.Second
	err = cmd.Run()
	if rctx.Err() != nil {
		_ = exec.Command("docker", "rm", "-f", name).Run() // --rm does not run when the client is killed
		return checkOutcome{State: "error", Exit: -1, Tail: buf.tail(), Error: fmt.Sprintf("it did not finish in %s", timeout)}
	}
	var exit *exec.ExitError
	switch {
	case err == nil:
		return checkOutcome{State: "pass", Exit: 0, Tail: buf.tail()}
	case errors.As(err, &exit) && exit.ExitCode() == 125: // docker itself failed
		return checkOutcome{State: "error", Exit: 125, Tail: buf.tail(), Error: "the container did not start"}
	case errors.As(err, &exit):
		return checkOutcome{State: "fail", Exit: exit.ExitCode(), Tail: buf.tail()}
	default:
		return fail("running docker: %v", err)
	}
}

// checkout clones repo at commit into dir without touching repo: --shared
// borrows its objects, so a commit only a deleted worktree branch held is
// there as long as git has not collected it.
func checkout(ctx context.Context, repo, commit, dir string) error {
	steps := [][]string{
		{"clone", "--quiet", "--shared", "--no-checkout", repo, dir},
		{"-C", dir, "-c", "advice.detachedHead=false", "checkout", "--quiet", "--detach", commit},
	}
	for _, s := range steps {
		out, err := exec.CommandContext(ctx, "git", s...).CombinedOutput()
		if err != nil {
			return fmt.Errorf("git %s: %v: %s", s[0], err, strings.TrimSpace(string(out)))
		}
	}
	return nil
}

// checkDockerArgs is the container a check runs in: the clone as its only
// mount, the user's uid, no environment from the host, and limits.
func checkDockerArgs(name, image, work, command string, uid, gid int) []string {
	return []string{"run", "--rm", "--name", name,
		"--user", strconv.Itoa(uid) + ":" + strconv.Itoa(gid),
		"--cpus", "2", "--memory", "4g", "--pids-limit", "512",
		"--security-opt", "no-new-privileges", "--cap-drop", "ALL",
		"-e", "HOME=/tmp", "-v", work + ":/work", "-w", "/work",
		"--entrypoint", "sh", image, "-c", command}
}

// tailBuffer keeps the last checkOutputMax bytes written to it.
type tailBuffer struct{ b []byte }

func (t *tailBuffer) Write(p []byte) (int, error) {
	t.b = append(t.b, p...)
	if over := len(t.b) - checkOutputMax; over > 0 {
		t.b = t.b[over:]
	}
	return len(p), nil
}

func (t *tailBuffer) tail() string {
	b := bytes.TrimSpace(t.b)
	if len(b) > checkTailMax {
		b = b[len(b)-checkTailMax:]
	}
	return strings.ToValidUTF8(string(b), "")
}
