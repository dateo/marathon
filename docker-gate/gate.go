package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	// defaultWait is how long the gate waits for the user's answer when
	// Gate.Wait is not set.
	defaultWait = 600 * time.Second
	// maxBody bounds the JSON bodies the gate reads (create, exec, volume).
	maxBody = 4 << 20
	// maxContext bounds how much of a build context the gate buffers to show
	// the Dockerfile's FROM lines.
	maxContext = 16 << 20
	// defaultBuildGrace is how long after an approved build's last BuildKit
	// connection closed the agent's next one still counts as the same build.
	defaultBuildGrace = 10 * time.Second
	// defaultBuildWindow is how long after the approval the agent's further
	// BuildKit connections may join it at all, however long one stays open.
	defaultBuildWindow = 2 * time.Minute
	// buildJoins is how many further connections one approval covers.
	buildJoins = 8
	// startsPerMinute is how often a container may be started or restarted
	// in a minute before the gate asks again. Each start mounts the bind
	// sources anew, and a free retry is what a symlink race needs.
	startsPerMinute = 5
)

// Gate is the proxy between the agents and dind. Every request is
// classified; passes are forwarded, refusals answered with 403, and the rest
// forwarded only after the user allowed them through Asker. Lookup reverse-
// resolves the caller's IP to container names, from which the agent is
// taken.
type Gate struct {
	Upstream  *url.URL
	Transport http.RoundTripper
	Asker     Asker
	Policy    Policy
	Wait      time.Duration
	Lookup    func(ctx context.Context, ip string) ([]string, error)
	// BuildGrace and BuildWindow override defaultBuildGrace and
	// defaultBuildWindow (tests).
	BuildGrace  time.Duration
	BuildWindow time.Duration

	once     sync.Once
	proxy    *httputil.ReverseProxy
	approved *approvals
	builds   *buildGrants
	starts   *startLimit
	origins  *imageOrigins
}

// afterKey is the context key of a func(*http.Response) the proxy runs on
// the daemon's response, to learn the outcome of a create or a remove.
type afterKey struct{}

func (g *Gate) init() {
	g.once.Do(func() {
		g.approved = newApprovals()
		g.origins = newImageOrigins()
		grace := g.BuildGrace
		if grace <= 0 {
			grace = defaultBuildGrace
		}
		window := g.BuildWindow
		if window <= 0 {
			window = defaultBuildWindow
		}
		g.builds = newBuildGrants(grace, window, buildJoins)
		g.starts = &startLimit{max: startsPerMinute, per: time.Minute, seen: map[string][]time.Time{}}
		g.proxy = &httputil.ReverseProxy{
			Rewrite:       func(pr *httputil.ProxyRequest) { pr.SetURL(g.Upstream) },
			Transport:     g.transport(),
			FlushInterval: -1, // logs, events and pull progress stream
			ModifyResponse: func(resp *http.Response) error {
				if after, ok := resp.Request.Context().Value(afterKey{}).(func(*http.Response) error); ok {
					return after(resp)
				}
				return nil
			},
			ErrorHandler: func(w http.ResponseWriter, r *http.Request, err error) {
				if r.Context().Err() != nil {
					return // the client left
				}
				log.Printf("upstream %s %s: %v", r.Method, r.URL.Path, err)
				writeError(w, http.StatusBadGateway, "docker-gate: the daemon did not answer")
			},
		}
	})
}

func (g *Gate) transport() http.RoundTripper {
	if g.Transport != nil {
		return g.Transport
	}
	return http.DefaultTransport
}

func (g *Gate) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	g.init()
	if msg := oddRequest(r); msg != "" {
		g.refuse(w, r, "", msg)
		return
	}
	agent := g.agent(r)
	if agent == "" {
		g.refuse(w, r, "", "docker-gate only serves the numbered agents")
		return
	}
	route := classify(r.Method, r.URL.Path)
	if route.Verdict != Refuse {
		var ok bool
		if r, route, ok = g.checkOwner(w, r, agent, route); !ok {
			return
		}
	}
	switch route.Verdict {
	case Pass:
		g.pass(w, r, agent, route)
	case Ask:
		g.ask(w, r, agent, route)
	default:
		g.refuse(w, r, agent, fmt.Sprintf("%s %s is not allowed through docker-gate", r.Method, shown(r.URL.Path)))
	}
}

// checkOwner refuses a request about a container, an exec instance, a
// network connection, a volume or an image deletion that is not the agent's
// own. A container path goes on
// to the full ID that was checked. On false it has answered the client.
func (g *Gate) checkOwner(w http.ResponseWriter, r *http.Request, agent string, route Route) (*http.Request, Route, bool) {
	ctx := r.Context()
	segs := strings.Split(strings.Trim(apiPath(r), "/"), "/")
	switch {
	case route.Ref != "":
		c, code, err := g.owned(ctx, agent, route.Ref, r.Method == http.MethodDelete && len(segs) == 2)
		if err != nil {
			g.fail(w, r, agent, code, err.Error())
			return r, route, false
		}
		route.ID = c.Id
		r = withRefID(r, c.Id)
	case segs[0] == "volumes" && len(segs) == 2 && segs[1] != "create" && segs[1] != "prune":
		if code, err := g.volumeUsable(ctx, agent, segs[1], r.Method == http.MethodDelete); err != nil {
			g.fail(w, r, agent, code, err.Error())
			return r, route, false
		}
	case segs[0] == "images" && r.Method == http.MethodDelete && len(segs) >= 2:
		img, code, err := g.checkImageChange(ctx, agent, strings.Join(segs[1:], "/"), "delete")
		if err != nil {
			g.fail(w, r, agent, code, err.Error())
			return r, route, false
		}
		// Nobody knows who built it: the user decides.
		if img.unknown() {
			route = Route{Verdict: Ask, Kind: "rmi"}
		}
	case segs[0] == "exec" && len(segs) >= 2:
		if code, err := g.ownedExec(ctx, agent, segs[1]); err != nil {
			g.fail(w, r, agent, code, err.Error())
			return r, route, false
		}
	case segs[0] == "networks" && len(segs) >= 2 && segs[1] != "create" && segs[1] != "prune" && r.Method != http.MethodGet && r.Method != http.MethodHead:
		if code, err := g.networkUsable(ctx, agent, segs[1]); err != nil {
			g.fail(w, r, agent, code, err.Error())
			return r, route, false
		}
		if len(segs) == 3 && (segs[2] == "connect" || segs[2] == "disconnect") {
			body, err := readBody(r)
			var b struct{ Container string }
			if err == nil {
				if err = json.Unmarshal(body, &b); err != nil {
					err = fmt.Errorf("unreadable network %s body: %v", segs[2], err)
				}
			}
			if err != nil {
				g.refuse(w, r, agent, err.Error())
				return r, route, false
			}
			_, code, err := g.owned(ctx, agent, b.Container, false)
			if err != nil {
				g.fail(w, r, agent, code, err.Error())
				return r, route, false
			}
			setBody(r, body)
		}
	}
	return r, route, true
}

// agent returns the agent the request comes from, or "".
func (g *Gate) agent(r *http.Request) string {
	if g.Lookup == nil {
		return ""
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	names, err := g.Lookup(r.Context(), host)
	if err != nil {
		return ""
	}
	return agentFrom(names)
}

// pass forwards a request that needs no question. A volume create is checked
// for disguised binds and a taken name, a network create for its driver, and
// both are labelled as the agent's; a prune (but the build cache's) and the
// volume list are narrowed to the agent's own label; a
// restart starts the container again and gets the start's checks (and may
// ask); a removal drops the container's approval.
func (g *Gate) pass(w http.ResponseWriter, r *http.Request, agent string, route Route) {
	action := containerAction(r)
	switch {
	case r.Method == http.MethodPost && apiPath(r) == "/volumes/create":
		body, err := readBody(r)
		if err != nil {
			g.refuse(w, r, agent, err.Error())
			return
		}
		body, code, err := g.volumeCreate(r.Context(), agent, body)
		if err != nil {
			g.fail(w, r, agent, code, err.Error())
			return
		}
		setBody(r, body)
	case r.Method == http.MethodPost && apiPath(r) == "/networks/create":
		// Only bridge networks stay inside dind: macvlan and ipvlan put
		// containers on the host's LAN segment, and other drivers are not
		// needed by anything the agents run.
		body, err := readBody(r)
		if err == nil {
			var n struct{ Driver string }
			if err = json.Unmarshal(body, &n); err != nil {
				err = fmt.Errorf("unreadable network create body: %v", err)
			} else if n.Driver != "" && n.Driver != "bridge" {
				err = fmt.Errorf("network driver %s is not allowed, only bridge", shown(n.Driver))
			}
		}
		if err == nil {
			// The network is the agent's: no other agent connects to it.
			body, err = labelAgent(body, agent)
		}
		if err != nil {
			g.refuse(w, r, agent, err.Error())
			return
		}
		setBody(r, body)
	case r.Method == http.MethodPost && labelPrunes[apiPath(r)],
		(r.Method == http.MethodGet || r.Method == http.MethodHead) && apiPath(r) == "/volumes":
		q := r.URL.Query()
		filters, err := agentFilters(q.Get("filters"), agent)
		if err != nil {
			g.refuse(w, r, agent, err.Error())
			return
		}
		q.Set("filters", filters)
		r = withQuery(r, q)
	case r.Method == http.MethodPost && action == "restart":
		if !g.startChecked(w, r, agent, route, "restart") {
			return
		}
	case r.Method == http.MethodDelete && route.ID != "":
		id := route.ID
		r = withAfter(r, func(resp *http.Response) error {
			if ok(resp) {
				g.approved.remove(id)
			}
			return nil
		})
	}
	g.proxy.ServeHTTP(w, r)
}

// labelPrunes are the prunes narrowed to the agent's label. The build cache
// has no owner and is pruned as a whole. Image labels can be inherited from
// a base image, so an image prune can reach an image another agent built
// from the caller's; it never reaches one that has no such label.
var labelPrunes = map[string]bool{
	"/containers/prune": true, "/networks/prune": true, "/volumes/prune": true, "/images/prune": true,
}

// startChecked runs the start check on a start or restart, rewrites r to
// the checked ID and asks the user unless the container is approved and has
// not been started too often in the last minute. On false it has answered
// the client. A start the user approves resets the count.
func (g *Gate) startChecked(w http.ResponseWriter, r *http.Request, agent string, route Route, action string) bool {
	c, code, err := g.checkStart(r.Context(), route.ID)
	if err != nil {
		g.fail(w, r, agent, code, err.Error())
		return false
	}
	key := agent + "/" + c.Id
	if g.approved.has(agent, c.Id) && g.starts.allow(key) {
		return true
	}
	q := Request{Agent: agent, Action: action, Summary: action + " container " + shown(route.Ref), Detail: c.describe()}
	if g.approved.has(agent, c.Id) {
		q.Summary += fmt.Sprintf(" (started more than %d times in a minute)", g.starts.max)
	}
	if !g.decide(w, r, q) {
		return false
	}
	// The user may take minutes: check again what will be mounted.
	again, code, err := g.checkStart(r.Context(), c.Id)
	if err == nil && again.Id != c.Id {
		code, err = http.StatusForbidden, fmt.Errorf("container %s changed while waiting for the answer", shown(route.Ref))
	}
	if err != nil {
		g.fail(w, r, agent, code, err.Error())
		return false
	}
	g.starts.reset(key)
	return true
}

// startLimit counts the starts of each container in a sliding window.
type startLimit struct {
	mu   sync.Mutex
	max  int
	per  time.Duration
	seen map[string][]time.Time
}

// allow records a start of key and reports whether it is within the limit.
func (l *startLimit) allow(key string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := time.Now()
	kept := l.seen[key][:0]
	for _, t := range l.seen[key] {
		if now.Sub(t) < l.per {
			kept = append(kept, t)
		}
	}
	if len(kept) >= l.max {
		l.seen[key] = kept
		return false
	}
	l.seen[key] = append(kept, now)
	return true
}

// reset starts the count of key over, with the start just approved.
func (l *startLimit) reset(key string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.seen[key] = []time.Time{time.Now()}
}

// ask applies the policy to a request that needs the user's approval, skips
// the question for containers the user already approved, and otherwise asks
// and forwards only on allow.
func (g *Gate) ask(w http.ResponseWriter, r *http.Request, agent string, route Route) {
	q := Request{Agent: agent, Action: route.Kind}
	query := r.URL.Query()
	ctx := r.Context()
	// approved runs after the user allowed the request, before it goes on.
	var approved func() (int, error)

	switch route.Kind {
	case "pull":
		q.Summary, q.Detail = describePull(query)
	case "load":
		q.Summary = "load images from an uploaded archive"
	case "buildkit":
		if release, ok := g.builds.join(agent); ok {
			defer release()
			defer g.produce(ctx, agent, false)()
			log.Printf("%s: buildkit connection joins the approved build", agent)
			g.proxy.ServeHTTP(w, r)
			return
		}
		q.Summary = "BuildKit build"
	case "build":
		head, body, whole := readContext(r.Body, maxContext)
		r.Body = io.NopCloser(body)
		if !whole {
			head = nil
		}
		var err error
		if q.Summary, q.Detail, err = g.Policy.Build(query, head); err != nil {
			g.refuse(w, r, agent, err.Error())
			return
		}
		// A tag the build gives must not take the name of another
		// agent's image.
		for _, t := range query["t"] {
			if _, code, err := g.checkImageChange(ctx, agent, t, "replace"); err != nil {
				g.fail(w, r, agent, code, err.Error())
				return
			}
		}
		labels, err := buildLabels(query.Get("labels"), agent)
		if err != nil {
			g.refuse(w, r, agent, err.Error())
			return
		}
		query.Set("labels", labels)
		r = withQuery(r, query)
	case "create":
		body, err := readBody(r)
		if err != nil {
			g.refuse(w, r, agent, err.Error())
			return
		}
		name := query.Get("name")
		out, summary, detail, err := g.Policy.Create(body, name)
		if err == nil {
			// The label makes the container the agent's: the live view
			// lists it, and no other agent may use it.
			out, err = labelAgent(out, agent)
		}
		if err != nil {
			g.refuse(w, r, agent, err.Error())
			return
		}
		if code, err := g.checkCreateRefs(ctx, agent, out); err != nil {
			g.fail(w, r, agent, code, err.Error())
			return
		}
		var c createRequest
		_ = json.Unmarshal(out, &c) // checked by Policy.Create
		vols, code, err := g.createVolumes(ctx, agent, c.HostConfig)
		if err != nil {
			g.fail(w, r, agent, code, err.Error())
			return
		}
		var img imageInfo
		if c.Image != "" {
			if img, code, err = g.image(ctx, c.Image); err != nil {
				g.fail(w, r, agent, code, err.Error())
				return
			}
		}
		var lines []string
		if img.id != "" {
			lines = append(lines, img.line(agent))
			if img.builtByOther(agent) || img.unknown() {
				summary += " (image " + img.describe(agent) + ")"
			}
		}
		for _, v := range vols {
			lines = append(lines, "new volume "+shown(v.Name))
		}
		setBody(r, out)
		q.Summary, q.Detail = summary, strings.Join(append(lines, detail), "\n")
		approved = func() (int, error) {
			// The name may point at another image by now.
			if c.Image != "" {
				again, code, err := g.image(ctx, c.Image)
				if err != nil {
					return code, err
				}
				if again.id != img.id {
					return http.StatusForbidden, fmt.Errorf("image %s changed while waiting for the answer", shown(c.Image))
				}
			}
			return g.makeVolumes(ctx, agent, vols)
		}
		r = withAfter(r, func(resp *http.Response) error { return g.recordCreate(resp, agent) })
	case "start":
		// The start goes to the ID that was checked (and asked about), so a
		// rename while the user decides cannot start another container.
		if g.startChecked(w, r, agent, route, "start") {
			g.proxy.ServeHTTP(w, r)
		}
		return
	case "tag":
		segs := strings.Split(strings.Trim(apiPath(r), "/"), "/")
		source := strings.Join(segs[1:len(segs)-1], "/")
		target := query.Get("repo")
		if tag := query.Get("tag"); tag != "" {
			target += ":" + tag
		}
		src, code, err := g.checkImageChange(ctx, agent, source, "tag")
		if err != nil {
			g.fail(w, r, agent, code, err.Error())
			return
		}
		old, code, err := g.checkImageChange(ctx, agent, target, "replace")
		if err != nil {
			g.fail(w, r, agent, code, err.Error())
			return
		}
		q.Summary = fmt.Sprintf("tag image %s as %s", shown(source), shown(target))
		var lines []string
		if src.id != "" {
			lines = append(lines, src.line(agent))
		}
		if old.id != "" && old.id != src.id {
			lines = append(lines, "replaces "+old.line(agent))
		}
		q.Detail = strings.Join(lines, "\n")
	case "rmi":
		segs := strings.Split(strings.Trim(apiPath(r), "/"), "/")
		img, code, err := g.image(ctx, strings.Join(segs[1:], "/"))
		if err != nil {
			g.fail(w, r, agent, code, err.Error())
			return
		}
		q.Summary, q.Detail = "delete image "+shown(img.ref), img.line(agent)
	case "exec":
		body, err := readBody(r)
		if err != nil {
			g.refuse(w, r, agent, err.Error())
			return
		}
		summary, err := g.Policy.Exec(body)
		if err != nil {
			g.refuse(w, r, agent, err.Error())
			return
		}
		// The exec goes to the container whose user was checked, by ID, so
		// a rename cannot point it at another one.
		c, code, err := g.inspect(r.Context(), route.ID)
		if err != nil {
			g.fail(w, r, agent, code, err.Error())
			return
		}
		if g.Policy.inspectedReachesRepo(c) {
			if err := g.Policy.RepoExec(body, c.Config.User); err != nil {
				g.refuse(w, r, agent, err.Error())
				return
			}
		}
		setBody(r, body)
		r = toID(r, c.Id, "exec")
		if g.approved.has(agent, c.Id) {
			g.proxy.ServeHTTP(w, r)
			return
		}
		q.Summary = summary + " in container " + shown(route.Ref)
	case "archive":
		c, code, err := g.inspect(r.Context(), route.ID)
		if err != nil {
			g.fail(w, r, agent, code, err.Error())
			return
		}
		// The root daemon extracts the tar itself. copyUIDGID only changes
		// the owner: device nodes and security.capability xattrs in the
		// archive would still land in the host's repository when the copy
		// goes through a bind or VolumesFrom. The agent has the
		// repositories mounted, so it copies there directly instead.
		if g.Policy.inspectedReachesRepo(c) {
			g.refuse(w, r, agent, fmt.Sprintf("copying files into container %s is not allowed: it mounts the repositories, which you have mounted too; copy there directly", shown(route.Ref)))
			return
		}
		r = toID(r, c.Id, "archive")
		if g.approved.has(agent, c.Id) {
			g.proxy.ServeHTTP(w, r)
			return
		}
		q.Summary = fmt.Sprintf("copy files into container %s at %s", shown(route.Ref), shown(query.Get("path")))
	default:
		g.refuse(w, r, agent, "docker-gate cannot ask about "+shown(route.Kind))
		return
	}

	if !g.decide(w, r, q) {
		return
	}
	if approved != nil {
		if code, err := approved(); err != nil {
			g.fail(w, r, agent, code, err.Error())
			return
		}
	}
	switch route.Kind {
	case "buildkit":
		defer g.builds.grant(agent)()
		defer g.produce(ctx, agent, false)()
	case "build", "load":
		defer g.produce(ctx, agent, false)()
	case "pull":
		// An import (fromSrc) brings the agent's own content, not a pull.
		defer g.produce(ctx, agent, query.Get("fromSrc") == "")()
	}
	g.proxy.ServeHTTP(w, r)
}

// buildGrants makes one approval cover one docker build. The CLI opens
// several BuildKit connections (/grpc) one after another for a single build
// (listing workers, then the solve), each a new request to the gate. An
// approved connection lets at most joins further connections of the same
// agent pass, and only within window of the approval; inside that, only
// while one of them is open or for grace after the last closed. Keeping a
// connection open therefore no longer stretches one approval over later
// builds. The /grpc requests carry no BuildKit session ID the gate could
// tie them to, so a count and a deadline are what bounds a grant.
type buildGrants struct {
	mu            sync.Mutex
	grace, window time.Duration
	joins         int
	open          map[string]int
	until         map[string]time.Time // grace end after the last close
	deadline      map[string]time.Time // no joins after this
	left          map[string]int       // joins left
}

func newBuildGrants(grace, window time.Duration, joins int) *buildGrants {
	return &buildGrants{grace: grace, window: window, joins: joins, open: map[string]int{},
		until: map[string]time.Time{}, deadline: map[string]time.Time{}, left: map[string]int{}}
}

// grant starts a new grant for agent with the connection the user approved
// and counts it as open; the returned func closes it.
func (b *buildGrants) grant(agent string) func() {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.deadline[agent] = time.Now().Add(b.window)
	b.left[agent] = b.joins
	return b.holdLocked(agent)
}

// join holds a connection of agent when an approved build of agent is still
// going on and has joins left, and reports whether it did.
func (b *buildGrants) join(agent string) (func(), bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	now := time.Now()
	if b.left[agent] <= 0 || !now.Before(b.deadline[agent]) ||
		b.open[agent] == 0 && !now.Before(b.until[agent]) {
		return nil, false
	}
	b.left[agent]--
	return b.holdLocked(agent), true
}

func (b *buildGrants) holdLocked(agent string) func() {
	b.open[agent]++
	return func() {
		b.mu.Lock()
		defer b.mu.Unlock()
		if b.open[agent]--; b.open[agent] <= 0 {
			delete(b.open, agent)
			b.until[agent] = time.Now().Add(b.grace)
		}
	}
}

// decide asks the user and reports whether the request may go on. On false
// it has answered the client, unless the client already left.
func (g *Gate) decide(w http.ResponseWriter, r *http.Request, q Request) bool {
	wait := g.Wait
	if wait <= 0 {
		wait = defaultWait
	}
	ctx, cancel := context.WithTimeout(r.Context(), wait)
	defer cancel()
	log.Printf("%s: asking %s: %s", q.Agent, q.Action, q.Summary)
	d, err := g.Asker.Ask(ctx, q)
	switch {
	case r.Context().Err() != nil:
		log.Printf("%s: %s: the client left before the answer", q.Agent, q.Action)
		return false
	case err == nil && d.Allow:
		log.Printf("%s: %s allowed", q.Agent, q.Action)
		return true
	case err == nil:
		msg := "denied"
		if d.Message != "" {
			msg += ": " + d.Message
		}
		g.refuse(w, r, q.Agent, msg)
	case errors.Is(ctx.Err(), context.DeadlineExceeded):
		g.refuse(w, r, q.Agent, "not approved in time")
	default:
		log.Printf("%s: asking failed: %v", q.Agent, err)
		g.refuse(w, r, q.Agent, "could not ask the user")
	}
	return false
}

// recordCreate remembers the container of an approved create for agent once
// the daemon created it. The body is read to find the ID and handed on intact.
func (g *Gate) recordCreate(resp *http.Response, agent string) error {
	if resp.StatusCode != http.StatusCreated {
		return nil
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, maxBody))
	resp.Body.Close()
	if err != nil {
		return err
	}
	var created struct{ Id string }
	if json.Unmarshal(b, &created) == nil {
		g.approved.add(agent, created.Id)
	}
	resp.Body = io.NopCloser(bytes.NewReader(b))
	resp.ContentLength = int64(len(b))
	resp.TransferEncoding = nil
	resp.Header.Set("Content-Length", strconv.Itoa(len(b)))
	return nil
}

// describePull renders an image pull, or an import, for the prompt.
func describePull(q url.Values) (summary, detail string) {
	if src := q.Get("fromSrc"); src != "" {
		summary = "import an image from " + shown(src)
		if repo := q.Get("repo"); repo != "" {
			summary += " as " + shown(repo)
		}
	} else {
		image := q.Get("fromImage")
		if tag := q.Get("tag"); tag != "" {
			image += ":" + tag
		}
		summary = "pull " + shown(image)
	}
	if platform := q.Get("platform"); platform != "" {
		detail = "platform " + shown(platform)
	}
	return summary, detail
}

// toID returns r with its path rewritten to /containers/{id}/{action},
// keeping the API version prefix and the query, so the daemon acts on the
// container the gate checked and not on whatever holds the name by then.
func toID(r *http.Request, id, action string) *http.Request {
	r = r.WithContext(r.Context())
	u := *r.URL
	u.Path = apiVersion.FindString(u.Path) + "/containers/" + id + "/" + action
	u.RawPath = ""
	r.URL = &u
	return r
}

// withAfter returns r carrying after, run on the daemon's response.
func withAfter(r *http.Request, after func(*http.Response) error) *http.Request {
	return r.WithContext(context.WithValue(r.Context(), afterKey{}, after))
}

func ok(resp *http.Response) bool { return resp.StatusCode >= 200 && resp.StatusCode < 300 }

// refuse answers 403 with msg in Docker's error shape and logs it.
func (g *Gate) refuse(w http.ResponseWriter, r *http.Request, agent, msg string) {
	g.fail(w, r, agent, http.StatusForbidden, msg)
}

func (g *Gate) fail(w http.ResponseWriter, r *http.Request, agent string, code int, msg string) {
	if agent == "" {
		agent = r.RemoteAddr
	}
	log.Printf("%s: refused %s %s: %s", agent, r.Method, shown(r.URL.Path), msg)
	writeError(w, code, msg)
}

func writeError(w http.ResponseWriter, code int, msg string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(map[string]string{"message": msg})
}
