package main

// Ownership between agents: a container belongs to the agent whose create
// the gate forwarded (the agentLabel it set), and only that agent may act
// on it, read it, or join it. An approval one agent got is never another
// agent's way in.

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
)

// containerRef matches what the daemon accepts as a container name or ID,
// with the optional leading slash of a name. A reference taken from a body
// (VolumesFrom, NetworkMode, a network connect) goes into an inspect path,
// so it must not carry "/", "?" or "..".
var containerRef = regexp.MustCompile(`^/?[a-zA-Z0-9][a-zA-Z0-9_.-]*$`)

func validRef(ref string) bool { return containerRef.MatchString(ref) }

// owned inspects the container ref names and refuses it unless agent made
// it. allowUnowned lets a container without the label through (only a
// removal: containers made before the label existed must stay removable).
func (g *Gate) owned(ctx context.Context, agent, ref string, allowUnowned bool) (inspected, int, error) {
	c, code, err := g.inspect(ctx, ref)
	if err != nil {
		return c, code, err
	}
	owner := c.Config.Labels[agentLabel]
	if owner == agent || owner == "" && allowUnowned {
		return c, 0, nil
	}
	// The same answer as for a missing container: an agent learns nothing
	// about the containers of the others.
	return c, http.StatusNotFound, fmt.Errorf("No such container: %s (docker-gate: only containers you created are yours to use)", shown(ref))
}

// ownedExec checks that the exec instance id runs in a container of agent.
func (g *Gate) ownedExec(ctx context.Context, agent, id string) (int, error) {
	if !validRef(id) {
		return http.StatusForbidden, fmt.Errorf("exec ID %s is not an ID", shown(id))
	}
	resp, err := g.daemon(ctx, "/exec/"+id+"/json", nil)
	if err != nil {
		if err == errNotFound {
			return http.StatusNotFound, fmt.Errorf("No such exec instance: %s", shown(id))
		}
		return http.StatusBadGateway, fmt.Errorf("cannot inspect exec %s: %v", shown(id), err)
	}
	defer resp.Body.Close()
	var e struct{ ContainerID string }
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxBody)).Decode(&e); err != nil || !fullID.MatchString(e.ContainerID) {
		return http.StatusForbidden, fmt.Errorf("cannot inspect exec %s: unreadable answer", shown(id))
	}
	if _, code, err := g.owned(ctx, agent, e.ContainerID, false); err != nil {
		if code == http.StatusNotFound {
			return code, fmt.Errorf("No such exec instance: %s", shown(id))
		}
		return code, err
	}
	return 0, nil
}

// networkUsable refuses a network another agent created. Networks without
// the label (bridge, none, and the ones from before it) are open to all.
func (g *Gate) networkUsable(ctx context.Context, agent, name string) (int, error) {
	if !validRef(name) {
		return http.StatusForbidden, fmt.Errorf("network %s is not a name or an ID", shown(name))
	}
	resp, err := g.daemon(ctx, "/networks/"+strings.TrimPrefix(name, "/"), nil)
	if err != nil {
		if err == errNotFound {
			return http.StatusNotFound, fmt.Errorf("network %s not found", shown(name))
		}
		return http.StatusBadGateway, fmt.Errorf("cannot inspect network %s: %v", shown(name), err)
	}
	defer resp.Body.Close()
	var n struct{ Labels map[string]string }
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxBody)).Decode(&n); err != nil {
		return http.StatusForbidden, fmt.Errorf("cannot inspect network %s: unreadable answer", shown(name))
	}
	if owner := n.Labels[agentLabel]; owner != "" && owner != agent {
		return http.StatusNotFound, fmt.Errorf("network %s not found (docker-gate: it belongs to another agent)", shown(name))
	}
	return 0, nil
}

// checkCreateRefs checks what a create names outside itself: the containers
// of VolumesFrom and of container:<ref> namespace modes must be the agent's,
// and so must the networks it joins.
func (g *Gate) checkCreateRefs(ctx context.Context, agent string, body []byte) (int, error) {
	var c createRequest
	if err := json.Unmarshal(body, &c); err != nil {
		return http.StatusForbidden, fmt.Errorf("unreadable create body: %v", err)
	}
	var refs, nets []string
	if h := c.HostConfig; h != nil {
		for _, v := range h.VolumesFrom {
			ref, _, _ := strings.Cut(v, ":")
			refs = append(refs, ref)
		}
		refs = append(refs, containerModeTargets(h)...)
		switch m := strings.ToLower(h.NetworkMode); {
		case m == "", m == "default", m == "bridge", m == "none", isContainerMode(m):
		default:
			nets = append(nets, h.NetworkMode)
		}
	}
	if c.NetworkingConfig != nil {
		for n := range c.NetworkingConfig.EndpointsConfig {
			nets = append(nets, n)
		}
	}
	for _, ref := range refs {
		if _, code, err := g.owned(ctx, agent, ref, false); err != nil {
			return code, err
		}
	}
	for _, n := range nets {
		if code, err := g.networkUsable(ctx, agent, n); err != nil {
			return code, err
		}
	}
	return 0, nil
}

// withRefID returns r with the container reference in its path (the second
// segment after the API version) replaced by id, so the daemon acts on the
// container whose owner was checked.
func withRefID(r *http.Request, id string) *http.Request {
	r = r.WithContext(r.Context())
	u := *r.URL
	prefix := apiVersion.FindString(u.Path)
	segs := strings.Split(strings.TrimPrefix(u.Path[len(prefix):], "/"), "/")
	if len(segs) >= 2 && segs[0] == "containers" {
		segs[1] = id
	}
	u.Path = prefix + "/" + strings.Join(segs, "/")
	u.RawPath = ""
	r.URL = &u
	return r
}

// agentFilters returns a prune's filters query with the agent's label added,
// so a prune removes only the agent's own containers. The daemon takes both
// {"label":["a=b"]} and {"label":{"a=b":true}}; several labels must all match.
func agentFilters(raw, agent string) (string, error) {
	filters := map[string][]string{}
	if raw != "" {
		if err := json.Unmarshal([]byte(raw), &filters); err != nil {
			var sets map[string]map[string]bool
			if err := json.Unmarshal([]byte(raw), &sets); err != nil {
				return "", fmt.Errorf("unreadable filters %s", shown(raw))
			}
			filters = map[string][]string{}
			for k, set := range sets {
				for v, on := range set {
					if on {
						filters[k] = append(filters[k], v)
					}
				}
			}
		}
	}
	filters["label"] = append(filters["label"], agentLabel+"="+agent)
	b, err := json.Marshal(filters)
	return string(b), err
}

// withQuery returns r with its query replaced by q.
func withQuery(r *http.Request, q url.Values) *http.Request {
	r = r.WithContext(r.Context())
	u := *r.URL
	u.RawQuery = q.Encode()
	r.URL = &u
	return r
}
