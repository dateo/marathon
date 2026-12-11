package main

// Image provenance. An image's labels cannot say who made it: a Dockerfile
// sets any label it likes, base images pass theirs on, and the gate cannot
// add one to a BuildKit build (the /grpc stream is opaque to it). So the
// gate keeps its own record, by image ID: every request that can make an
// image (a pull, an import, a load, a classic build, a BuildKit connection)
// is a producer while it runs, and an image ID the gate sees for the first
// time belongs to the producers that were running since it last looked.
// Images that were there when the gate started, or that appeared while it
// could not look, have no known origin.
//
// The record decides who may delete or tag an image, and the create prompt
// shows it. Pulled images are shared: anyone may pull them again.

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
)

// imageRef matches an image name, name:tag, name@digest or ID as it goes
// into an /images/{ref}/json path: no "..", no "//", no query.
var imageRef = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._:@/-]*$`)

func validImageRef(ref string) bool {
	return imageRef.MatchString(ref) && !strings.Contains(ref, "..") && !strings.Contains(ref, "//")
}

// imageOrigin is what the gate knows about where an image came from. Both
// empty means unknown.
type imageOrigin struct {
	builders map[string]bool // agents whose build, load or import ran when it appeared
	pulled   bool            // a pull ran when it appeared
}

// producer is one running request that can make images.
type producer struct {
	agent string
	pull  bool
}

// imageOrigins is the record. mu is held across the daemon call of a
// refresh, so that a refresh and the start or end of a producer never
// interleave: an image is only ever credited to producers that were
// running when it could have appeared.
type imageOrigins struct {
	mu     sync.Mutex
	byID   map[string]imageOrigin
	active map[*producer]bool
	// blind is set when a refresh failed: images the next refresh finds may
	// have appeared while other producers ran, so they get no origin.
	blind bool
}

func newImageOrigins() *imageOrigins {
	return &imageOrigins{byID: map[string]imageOrigin{}, active: map[*producer]bool{}}
}

// refreshLocked lists the daemon's images and records the new ones with the
// running producers as their origin. IDs that are gone are forgotten, so an
// ID made again later gets the origin of that time.
func (g *Gate) refreshLocked(ctx context.Context) error {
	o := g.origins
	resp, err := g.daemon(ctx, "/images/json", nil)
	if err != nil {
		o.blind = true
		return err
	}
	defer resp.Body.Close()
	var list []struct{ Id string }
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxBody)).Decode(&list); err != nil {
		o.blind = true
		return fmt.Errorf("unreadable image list: %v", err)
	}
	now := imageOrigin{builders: map[string]bool{}}
	if !o.blind {
		for p := range o.active {
			if p.pull {
				now.pulled = true
			} else {
				now.builders[p.agent] = true
			}
		}
	}
	seen := map[string]bool{}
	for _, img := range list {
		seen[img.Id] = true
		if _, ok := o.byID[img.Id]; !ok {
			o.byID[img.Id] = now
		}
	}
	for id := range o.byID {
		if !seen[id] {
			delete(o.byID, id)
		}
	}
	o.blind = false
	return nil
}

// produce registers a running request of agent that can make images (pull:
// it can only pull). The returned func ends it, after crediting what it made.
func (g *Gate) produce(ctx context.Context, agent string, pull bool) func() {
	o := g.origins
	o.mu.Lock()
	defer o.mu.Unlock()
	// What exists now was not made by this producer.
	if err := g.refreshLocked(ctx); err != nil {
		log.Printf("%s: cannot list images before a build or pull: %v", agent, err)
	}
	p := &producer{agent: agent, pull: pull}
	o.active[p] = true
	return func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		o.mu.Lock()
		defer o.mu.Unlock()
		if err := g.refreshLocked(ctx); err != nil {
			log.Printf("%s: cannot list images after a build or pull: %v", agent, err)
		}
		delete(o.active, p)
	}
}

// imageInfo is an image as the gate judges it.
type imageInfo struct {
	ref     string
	id      string
	digests bool // RepoDigests: it came from (or went to) a registry
	origin  imageOrigin
}

// image inspects ref and looks up its origin. A missing image is not an
// error: id is then "".
func (g *Gate) image(ctx context.Context, ref string) (imageInfo, int, error) {
	info := imageInfo{ref: ref}
	if !validImageRef(ref) {
		return info, http.StatusForbidden, fmt.Errorf("image %s is not an image reference", shown(ref))
	}
	resp, err := g.daemon(ctx, "/images/"+ref+"/json", nil)
	if err == errNotFound {
		return info, 0, nil
	}
	if err != nil {
		return info, http.StatusBadGateway, fmt.Errorf("cannot inspect image %s: %v", shown(ref), err)
	}
	defer resp.Body.Close()
	var img struct {
		Id          string
		RepoDigests []string
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxBody)).Decode(&img); err != nil || img.Id == "" {
		return info, http.StatusForbidden, fmt.Errorf("cannot inspect image %s: unreadable answer", shown(ref))
	}
	info.id, info.digests = img.Id, len(img.RepoDigests) > 0
	o := g.origins
	o.mu.Lock()
	defer o.mu.Unlock()
	origin, ok := o.byID[img.Id]
	if !ok {
		if err := g.refreshLocked(ctx); err != nil {
			return info, http.StatusBadGateway, fmt.Errorf("cannot list images: %v", err)
		}
		origin = o.byID[img.Id]
	}
	info.origin = origin
	return info, 0, nil
}

// shared reports whether an image is everyone's: it was pulled, or it came
// from a registry before the gate knew it, and no agent built it.
func (i imageInfo) shared() bool {
	return len(i.origin.builders) == 0 && (i.origin.pulled || i.digests)
}

// unknown reports whether nobody knows who made the image: it was built
// locally before the gate started, or appeared while the gate could not
// look. Only the user may decide about it.
func (i imageInfo) unknown() bool {
	return i.id != "" && len(i.origin.builders) == 0 && !i.shared()
}

// builtByOther reports whether another agent built the image, alone or at
// the same time as agent: agent may not delete or tag it, nor give its name
// to another image.
func (i imageInfo) builtByOther(agent string) bool {
	b := i.origin.builders
	return len(b) > 0 && !(len(b) == 1 && b[agent])
}

// describe renders the image's origin for a question to the user about a
// request of agent.
func (i imageInfo) describe(agent string) string {
	var builders []string
	for b := range i.origin.builders {
		who := b
		if b == agent {
			who += " (this agent)"
		} else {
			who += " (another agent)"
		}
		builders = append(builders, who)
	}
	sort.Strings(builders)
	switch {
	case len(builders) > 0 && i.origin.pulled:
		return "pulled, or built by " + strings.Join(builders, " or ")
	case len(builders) > 0:
		return "built by " + strings.Join(builders, " or ")
	case i.origin.pulled:
		return "pulled"
	case i.digests:
		return "from a registry, origin unknown to docker-gate"
	default:
		return "made locally by an unknown agent (before docker-gate started)"
	}
}

// line renders the image for a prompt's detail: its short ID and origin.
func (i imageInfo) line(agent string) string {
	return fmt.Sprintf("image %s (%s): %s", shown(i.ref), shortID(i.id), i.describe(agent))
}

func shortID(id string) string {
	id = strings.TrimPrefix(id, "sha256:")
	if len(id) > 12 {
		id = id[:12]
	}
	return id
}

// errImageNotYours is the refusal for an image another agent built.
func errImageNotYours(i imageInfo, agent, what string) error {
	return fmt.Errorf("docker-gate: image %s is not yours to %s: %s; only images you built, and pulled ones, are", shown(i.ref), what, i.describe(agent))
}

// checkImageChange refuses to delete, tag from or tag over an image another
// agent built. A missing image passes.
func (g *Gate) checkImageChange(ctx context.Context, agent, ref, what string) (imageInfo, int, error) {
	info, code, err := g.image(ctx, ref)
	if err != nil {
		return info, code, err
	}
	if info.builtByOther(agent) {
		return info, http.StatusForbidden, errImageNotYours(info, agent, what)
	}
	return info, 0, nil
}

// buildLabels returns a classic build's labels query with the agent's label
// set over whatever the agent wrote. The label lets an agent's image prune
// find its classic builds; it decides nothing else.
func buildLabels(raw, agent string) (string, error) {
	labels := map[string]string{}
	if raw != "" {
		if err := json.Unmarshal([]byte(raw), &labels); err != nil {
			return "", fmt.Errorf("unreadable build labels: %v", err)
		}
	}
	labels[agentLabel] = agent
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(labels); err != nil {
		return "", err
	}
	return strings.TrimSpace(b.String()), nil
}
