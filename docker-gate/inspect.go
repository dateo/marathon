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
	Config struct{ Image string }
	// HostConfig holds the binds as created; Mounts the daemon's view of
	// them. Both are checked.
	HostConfig struct {
		Binds  []string
		Mounts []mount
	}
	Mounts []struct{ Type, Source string }
}

// checkStart re-reads a container from the daemon and refuses its start
// when a bind source no longer resolves under a root: a directory that was
// fine at create may have been swapped for a symlink since. On error, code
// is the status to answer with.
func (g *Gate) checkStart(ctx context.Context, ref string) (c inspected, code int, err error) {
	if c, code, err = g.inspect(ctx, ref); err != nil {
		return c, code, err
	}
	mounts := append([]mount{}, c.HostConfig.Mounts...)
	for _, m := range c.Mounts {
		mounts = append(mounts, mount{Type: m.Type, Source: m.Source})
	}
	if err := g.Policy.CheckBinds(c.HostConfig.Binds, mounts); err != nil {
		return c, http.StatusForbidden, err
	}
	return c, 0, nil
}

// inspect fetches a container from the daemon. ref is a single path segment
// that passed oddRequest.
func (g *Gate) inspect(ctx context.Context, ref string) (c inspected, code int, err error) {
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
	for _, b := range c.HostConfig.Binds {
		lines = append(lines, "mount "+shown(b))
	}
	for _, m := range c.HostConfig.Mounts {
		lines = append(lines, fmt.Sprintf("mount %s %s:%s", shown(m.Type), shown(m.Source), shown(m.Target)))
	}
	return strings.Join(lines, "\n")
}
