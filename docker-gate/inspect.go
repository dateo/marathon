package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strings"
)

// fullID matches a container's full ID as the daemon reports it.
var fullID = regexp.MustCompile(`^[0-9a-f]{64}$`)

// inspected is the part of GET /containers/{id}/json the start check reads.
type inspected struct {
	Id     string
	Config struct {
		Image, User string
		Labels      map[string]string
	}
	// HostConfig holds the binds as created; Mounts the daemon's view of
	// them. Both are checked.
	HostConfig struct {
		Binds       []string
		Mounts      []mount
		VolumesFrom []string
		SecurityOpt []string
		PidMode     string
		IpcMode     string
	}
	Mounts []struct{ Type, Source string }
}

// mounts returns the bind and other mounts of a container as created and as
// the daemon reports them, the ones inherited through VolumesFrom included.
func (c inspected) mounts() []mount {
	mounts := append([]mount{}, c.HostConfig.Mounts...)
	for _, m := range c.Mounts {
		mounts = append(mounts, mount{Type: m.Type, Source: m.Source})
	}
	return mounts
}

// inspectedReachesRepo reports whether an inspected container bind-mounts below a
// root, directly or through VolumesFrom, so that root inside it would be
// root on the host's repository files.
func (p Policy) inspectedReachesRepo(c inspected) bool {
	h := &hostConfig{Binds: c.HostConfig.Binds, Mounts: c.mounts(), VolumesFrom: c.HostConfig.VolumesFrom,
		PidMode: c.HostConfig.PidMode, IpcMode: c.HostConfig.IpcMode}
	return p.reachesRepo(h)
}

// checkStart re-reads a container from the daemon and refuses its start
// when a bind source no longer resolves under a root: a directory that was
// fine at create may have been swapped for a symlink since. It also refuses
// a container that reaches the repositories without the root rule's user and
// no-new-privileges. On error, code is the status to answer with.
func (g *Gate) checkStart(ctx context.Context, ref string) (c inspected, code int, err error) {
	if c, code, err = g.inspect(ctx, ref); err != nil {
		return c, code, err
	}
	if err := g.Policy.CheckBinds(c.HostConfig.Binds, c.mounts()); err != nil {
		return c, http.StatusForbidden, err
	}
	// A container that reaches the repositories but was not created under
	// the root rule (one from before it) is not started: it may run as root
	// or without no-new-privileges.
	if g.Policy.inspectedReachesRepo(c) {
		if repoUser(c.Config.User) != nil || !hasNoNewPrivileges(c.HostConfig.SecurityOpt) {
			return c, http.StatusForbidden, fmt.Errorf("container %s mounts the repositories but runs as %s or without no-new-privileges; remove it and create it again",
				shown(ref), shown(orDefault(c.Config.User)))
		}
	}
	return c, 0, nil
}

// inspect fetches a container from the daemon. ref is a single path segment
// that passed oddRequest, or a reference that passed validRef.
func (g *Gate) inspect(ctx context.Context, ref string) (c inspected, code int, err error) {
	if !validRef(ref) {
		return c, http.StatusForbidden, fmt.Errorf("container reference %s is not a name or an ID", shown(ref))
	}
	u := *g.Upstream
	u.Path = strings.TrimSuffix(u.Path, "/") + "/containers/" + ref + "/json"
	u.RawPath, u.RawQuery = "", ""
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return c, http.StatusForbidden, err
	}
	resp, err := g.transport().RoundTrip(req)
	if err != nil {
		return c, http.StatusBadGateway, fmt.Errorf("cannot inspect container %s: the daemon did not answer", shown(ref))
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound {
		return c, http.StatusNotFound, fmt.Errorf("No such container: %s", shown(ref))
	}
	if resp.StatusCode != http.StatusOK {
		return c, http.StatusForbidden, fmt.Errorf("cannot inspect container %s: daemon answered %d", shown(ref), resp.StatusCode)
	}
	// The ID goes into the path of the forwarded start, so it must be one.
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxBody)).Decode(&c); err != nil || !fullID.MatchString(c.Id) {
		return c, http.StatusForbidden, fmt.Errorf("cannot inspect container %s: unreadable answer", shown(ref))
	}
	return c, 0, nil
}

// describe renders a container for the start prompt.
func (c inspected) describe() string {
	lines := []string{"image " + shown(c.Config.Image)}
	if c.HostConfig.PidMode != "" {
		lines = append(lines, "pid namespace "+shown(c.HostConfig.PidMode))
	}
	if c.HostConfig.IpcMode != "" {
		lines = append(lines, "ipc namespace "+shown(c.HostConfig.IpcMode))
	}
	for _, b := range c.HostConfig.Binds {
		lines = append(lines, "mount "+shown(b))
	}
	for _, m := range c.HostConfig.Mounts {
		lines = append(lines, fmt.Sprintf("mount %s %s:%s", shown(m.Type), shown(m.Source), shown(m.Target)))
	}
	return strings.Join(lines, "\n")
}
