package main

// Volume ownership: a named volume belongs to the agent whose create the
// gate labelled (agentLabel), whether the agent created it with docker
// volume create or a container create named it. Only that agent may mount,
// inspect or remove it, and lists and prunes show it only that agent.
// Volumes without the label (anonymous volumes, ones from before the label)
// may only be removed, which the daemon refuses while a container uses them.

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strings"
	"time"
)

// volumeName matches the daemon's rule for a named volume.
var volumeName = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]*$`)

// volumeOwner returns the agentLabel of the volume name; found is false when
// the volume does not exist.
func (g *Gate) volumeOwner(ctx context.Context, name string) (owner string, found bool, code int, err error) {
	if !volumeName.MatchString(name) {
		return "", false, http.StatusForbidden, fmt.Errorf("volume %s is not a volume name", shown(name))
	}
	resp, err := g.daemon(ctx, "/volumes/"+name, nil)
	if err == errNotFound {
		return "", false, 0, nil
	}
	if err != nil {
		return "", false, http.StatusBadGateway, fmt.Errorf("cannot inspect volume %s: %v", shown(name), err)
	}
	defer resp.Body.Close()
	var v struct{ Labels map[string]string }
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxBody)).Decode(&v); err != nil {
		return "", false, http.StatusForbidden, fmt.Errorf("cannot inspect volume %s: unreadable answer", shown(name))
	}
	return v.Labels[agentLabel], true, 0, nil
}

// volumeUsable refuses a volume that is not agent's with the daemon's answer
// for a missing one. allowUnowned lets a volume without the label through
// (only a removal).
func (g *Gate) volumeUsable(ctx context.Context, agent, name string, allowUnowned bool) (int, error) {
	owner, found, code, err := g.volumeOwner(ctx, name)
	if err != nil {
		return code, err
	}
	if found && (owner == agent || owner == "" && allowUnowned) {
		return 0, nil
	}
	msg := fmt.Sprintf("get %s: no such volume", shown(name))
	if found {
		msg += " (docker-gate: only volumes you created are yours to use)"
	}
	return http.StatusNotFound, errors.New(msg)
}

// newVolume is a named volume a container create mounts that does not exist
// yet: the gate creates it, labelled, before the container.
type newVolume struct {
	Name       string
	Driver     string            `json:",omitempty"`
	DriverOpts map[string]string `json:",omitempty"`
}

// createVolumes checks the named volumes of a container create: an existing
// one must be agent's, a missing one is returned to be created for agent
// once the user allowed the create. A create may not set agentLabel on a
// volume itself.
func (g *Gate) createVolumes(ctx context.Context, agent string, h *hostConfig) ([]newVolume, int, error) {
	if h == nil {
		return nil, 0, nil
	}
	wanted := map[string]newVolume{}
	var order []string
	want := func(v newVolume) {
		if _, ok := wanted[v.Name]; !ok {
			order = append(order, v.Name)
			wanted[v.Name] = v
		}
	}
	for _, b := range h.Binds {
		src, _, ok := strings.Cut(b, ":")
		if ok && !strings.HasPrefix(src, "/") {
			want(newVolume{Name: src})
		}
	}
	for _, m := range h.Mounts {
		if m.Type != "volume" {
			continue
		}
		v := newVolume{Name: m.Source}
		if o := m.VolumeOptions; o != nil {
			for k := range o.Labels {
				if strings.EqualFold(k, agentLabel) {
					return nil, http.StatusForbidden, fmt.Errorf("HostConfig.Mounts volume label %s is set by docker-gate, not by you", agentLabel)
				}
			}
			if o.DriverConfig != nil {
				v.Driver, v.DriverOpts = o.DriverConfig.Name, o.DriverConfig.Options
			}
		}
		if m.Source != "" {
			want(v)
		}
	}
	var missing []newVolume
	for _, name := range order {
		owner, found, code, err := g.volumeOwner(ctx, name)
		switch {
		case err != nil:
			return nil, code, err
		case !found:
			missing = append(missing, wanted[name])
		case owner == "":
			return nil, http.StatusForbidden, fmt.Errorf("volume %s is not yours to mount (docker-gate: it has no owner; only volumes you created are yours)", shown(name))
		case owner != agent:
			return nil, http.StatusNotFound, fmt.Errorf("get %s: no such volume (docker-gate: only volumes you created are yours to use)", shown(name))
		}
	}
	return missing, 0, nil
}

// makeVolumes creates the volumes for agent, labelled, and checks that each
// is agent's afterwards: a volume of the same name another agent made in the
// meantime is what the daemon would hand back.
func (g *Gate) makeVolumes(ctx context.Context, agent string, vols []newVolume) (int, error) {
	for _, v := range vols {
		body, err := json.Marshal(struct {
			newVolume
			Labels map[string]string
		}{v, map[string]string{agentLabel: agent}})
		if err != nil {
			return http.StatusForbidden, err
		}
		if err := g.daemonPost(ctx, "/volumes/create", body); err != nil {
			return http.StatusBadGateway, fmt.Errorf("cannot create volume %s: %v", shown(v.Name), err)
		}
		if owner, _, code, err := g.volumeOwner(ctx, v.Name); err != nil {
			return code, err
		} else if owner != agent {
			return http.StatusConflict, fmt.Errorf("volume %s was created by another agent meanwhile", shown(v.Name))
		}
	}
	return 0, nil
}

// daemonPost sends a JSON POST to dind and fails unless it answers 2xx.
func (g *Gate) daemonPost(ctx context.Context, path string, body []byte) error {
	u := *g.Upstream
	u.Path = strings.TrimSuffix(u.Path, "/") + path
	u.RawPath, u.RawQuery = "", ""
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, u.String(), bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := g.transport().RoundTrip(req)
	if err != nil {
		return errors.New("the daemon did not answer")
	}
	defer resp.Body.Close()
	if !ok(resp) {
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 1024))
		return fmt.Errorf("the daemon answered %d %s", resp.StatusCode, shown(strings.TrimSpace(string(b))))
	}
	return nil
}

// volumeCreate checks a POST /volumes/create body and returns it labelled
// as agent's. A name that another agent's (or no one's) volume holds is
// refused: the daemon would hand that volume back as created.
func (g *Gate) volumeCreate(ctx context.Context, agent string, body []byte) ([]byte, int, error) {
	if len(bytes.TrimSpace(body)) == 0 {
		body = []byte("{}")
	}
	var v struct {
		Name       string
		DriverOpts map[string]string
	}
	if err := json.Unmarshal(body, &v); err != nil {
		return nil, http.StatusForbidden, fmt.Errorf("unreadable volume create body: %v", err)
	}
	if bindLikeOptions(v.DriverOpts) {
		return nil, http.StatusForbidden, errors.New("volume DriverOpts with device or bind options are not allowed")
	}
	if v.Name != "" {
		owner, found, code, err := g.volumeOwner(ctx, v.Name)
		if err != nil {
			return nil, code, err
		}
		if found && owner != agent {
			return nil, http.StatusConflict, fmt.Errorf("volume name %s is taken (docker-gate: by a volume that is not yours)", shown(v.Name))
		}
	}
	out, err := labelAgent(body, agent)
	if err != nil {
		return nil, http.StatusForbidden, err
	}
	return out, 0, nil
}
