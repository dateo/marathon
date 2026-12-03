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
	// BuildGrace overrides defaultBuildGrace (tests).
	BuildGrace time.Duration

	once     sync.Once
	proxy    *httputil.ReverseProxy
	approved *approvals
	builds   *buildGrants
}

// afterKey is the context key of a func(*http.Response) the proxy runs on
// the daemon's response, to learn the outcome of a create, rename or remove.
type afterKey struct{}

func (g *Gate) init() {
	g.once.Do(func() {
		g.approved = newApprovals()
		grace := g.BuildGrace
		if grace <= 0 {
			grace = defaultBuildGrace
		}
		g.builds = &buildGrants{grace: grace, open: map[string]int{}, until: map[string]time.Time{}}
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
	switch route.Verdict {
	case Pass:
		g.pass(w, r, agent, route)
	case Ask:
		g.ask(w, r, agent, route)
	default:
		g.refuse(w, r, agent, fmt.Sprintf("%s %s is not allowed through docker-gate", r.Method, shown(r.URL.Path)))
	}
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
// for disguised binds, a network create for its driver; a restart starts the container again and gets the
// start's bind check; renames and removals keep the approvals in step.
func (g *Gate) pass(w http.ResponseWriter, r *http.Request, agent string, route Route) {
	action := containerAction(r)
	switch {
	case r.Method == http.MethodPost && apiPath(r) == "/volumes/create":
		body, err := readBody(r)
		if err == nil && len(body) > 0 {
			var v struct{ DriverOpts map[string]string }
			if err = json.Unmarshal(body, &v); err != nil {
				err = fmt.Errorf("unreadable volume create body: %v", err)
			} else if bindLikeOptions(v.DriverOpts) {
				err = errors.New("volume DriverOpts with device or bind options are not allowed")
			}
		}
		if err != nil {
			g.refuse(w, r, agent, err.Error())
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
		if err != nil {
			g.refuse(w, r, agent, err.Error())
			return
		}
		setBody(r, body)
	case r.Method == http.MethodPost && action == "restart":
		c, code, err := g.checkStart(r.Context(), route.Ref)
		if err != nil {
			g.fail(w, r, agent, code, err.Error())
			return
		}
		r = toID(r, c.Id, action)
	case r.Method == http.MethodPost && action == "rename":
		ref, name := route.Ref, r.URL.Query().Get("name")
		r = withAfter(r, func(resp *http.Response) error {
			if ok(resp) {
				g.approved.rename(ref, name)
			}
			return nil
		})
	case r.Method == http.MethodDelete && route.Ref != "":
		ref := route.Ref
		r = withAfter(r, func(resp *http.Response) error {
			if ok(resp) {
				g.approved.remove(ref)
			}
			return nil
		})
	}
	g.proxy.ServeHTTP(w, r)
}

// ask applies the policy to a request that needs the user's approval, skips
// the question for containers the user already approved, and otherwise asks
// and forwards only on allow.
func (g *Gate) ask(w http.ResponseWriter, r *http.Request, agent string, route Route) {
	q := Request{Agent: agent, Action: route.Kind}
	query := r.URL.Query()
	// recheck, when set, runs again right before an allowed request is
	// forwarded, since the user may take minutes to answer.
	var recheck func() (int, error)

	switch route.Kind {
	case "pull":
		q.Summary, q.Detail = describePull(query)
	case "load":
		q.Summary = "load images from an uploaded archive"
	case "buildkit":
		if release, ok := g.builds.join(agent); ok {
			defer release()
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
	case "create":
		body, err := readBody(r)
		if err != nil {
			g.refuse(w, r, agent, err.Error())
			return
		}
		name := query.Get("name")
		out, summary, detail, err := g.Policy.Create(body, name)
		if err == nil {
			// The live view lists the agents' containers by this label.
			out, err = labelAgent(out, agent)
		}
		if err != nil {
			g.refuse(w, r, agent, err.Error())
			return
		}
		setBody(r, out)
		q.Summary, q.Detail = summary, detail
		r = withAfter(r, func(resp *http.Response) error { return g.recordCreate(resp, name) })
	case "start":
		c, code, err := g.checkStart(r.Context(), route.Ref)
		if err != nil {
			g.fail(w, r, agent, code, err.Error())
			return
		}
		// The start goes to the ID that was checked (and asked about), so a
		// rename while the user decides cannot start another container.
		r = toID(r, c.Id, "start")
		if g.approved.hasID(c.Id) {
			g.proxy.ServeHTTP(w, r)
			return
		}
		q.Summary, q.Detail = "start container "+shown(route.Ref), c.describe()
		recheck = func() (int, error) {
			again, code, err := g.checkStart(r.Context(), c.Id)
			if err == nil && again.Id != c.Id {
				return http.StatusForbidden, fmt.Errorf("container %s changed while waiting for the answer", shown(route.Ref))
			}
			return code, err
		}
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
		c, code, err := g.inspect(r.Context(), route.Ref)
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
		if g.approved.hasID(c.Id) {
			g.proxy.ServeHTTP(w, r)
			return
		}
		q.Summary = summary + " in container " + shown(route.Ref)
	case "archive":
		c, code, err := g.inspect(r.Context(), route.Ref)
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
		if g.approved.hasID(c.Id) {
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
	if recheck != nil {
		if code, err := recheck(); err != nil {
			g.fail(w, r, agent, code, err.Error())
			return
		}
	}
	if route.Kind == "buildkit" {
		defer g.builds.hold(agent)()
	}
	g.proxy.ServeHTTP(w, r)
}

// buildGrants makes one approval cover one docker build. The CLI opens
// several BuildKit connections (/grpc) one after another for a single build
// (listing workers, then the solve), each a new request to the gate. An
// approved connection lets the same agent's next ones pass while one of them
// is open and for grace after the last closed; then the next build asks.
type buildGrants struct {
	mu    sync.Mutex
	grace time.Duration
	open  map[string]int
	until map[string]time.Time
}

// hold counts an approved connection of agent as open; the returned func
// closes it.
func (b *buildGrants) hold(agent string) func() {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.holdLocked(agent)
}

// join holds a connection of agent when an approved build of agent is still
// going on, and reports whether it did.
func (b *buildGrants) join(agent string) (func(), bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.open[agent] == 0 && !time.Now().Before(b.until[agent]) {
		return nil, false
	}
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

// recordCreate remembers the container of an approved create once the
// daemon created it. The body is read to find the ID and handed on intact.
func (g *Gate) recordCreate(resp *http.Response, name string) error {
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
		g.approved.add(created.Id, name)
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
