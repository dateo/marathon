package main

import (
	"archive/tar"
	"bufio"
	"bytes"
	"compress/gzip"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Policy holds the rules applied to a container create, an exec and a build
// before the user is asked. Roots are the absolute paths a container may
// bind-mount (DOCKER_BIND_ROOTS); User is "UID:GID", set on containers that
// bind-mount below a root without naming a user of their own.
//
// Root never touches the repositories: dind is privileged and has no user
// namespace, so uid 0 in a container is uid 0 on the host's files, and a
// setuid binary or a git hook it writes there is host root. A container that
// reaches below a root therefore never runs as root and always runs with
// no-new-privileges.
//
// Resolve turns a bind source into the real path it names; nil means
// filepath.EvalSymlinks. The gate has the roots mounted read-only at the same
// paths as dind, so a symlink inside a repo resolves for the gate the way it
// will for the daemon, and a missing path fails to resolve.
type Policy struct {
	Roots   []string
	User    string
	Resolve func(string) (string, error)
}

// strSlice is a JSON value Docker accepts as a single string or as an array
// of strings, as in Cmd, Entrypoint and CapAdd. It decodes in the daemon's
// order (array first), so null is empty: the CLI sends unset lists as null.
type strSlice []string

func (s *strSlice) UnmarshalJSON(b []byte) error {
	var many []string
	if err := json.Unmarshal(b, &many); err == nil {
		*s = many
		return nil
	}
	var one string
	if err := json.Unmarshal(b, &one); err != nil {
		return err
	}
	*s = strSlice{one}
	return nil
}

// createRequest is the part of a container create body the policy reads.
// It is decoded with encoding/json like the daemon decodes it, so field
// names match case-insensitively and the last of duplicated keys wins, and
// the gate sees the same values the daemon will act on.
type createRequest struct {
	Image      string
	Cmd        strSlice
	Entrypoint strSlice
	User       string
	HostConfig *hostConfig
}

type hostConfig struct {
	Privileged        bool
	NetworkMode       string
	PidMode           string
	IpcMode           string
	UTSMode           string
	UsernsMode        string
	CgroupnsMode      string
	CapAdd            strSlice
	Devices           []json.RawMessage
	DeviceRequests    []json.RawMessage
	DeviceCgroupRules []string
	SecurityOpt       []string
	MaskedPaths       []string
	ReadonlyPaths     []string
	Binds             []string
	Mounts            []mount
	PortBindings      map[string][]portBinding
	VolumesFrom       []string
	Tmpfs             map[string]string
	ReadonlyRootfs    bool
	RestartPolicy     struct{ Name string }
}

type mount struct {
	Type          string
	Source        string
	Target        string
	ReadOnly      bool
	VolumeOptions *struct {
		DriverConfig *struct {
			Options map[string]string
		}
	}
}

type portBinding struct {
	HostIP   string `json:"HostIp"`
	HostPort string
}

// hostModes are the HostConfig namespace modes that leave dind when set to
// "host". Values like "container:<id>" stay inside dind and are allowed.
var hostModes = []struct {
	name string
	get  func(*hostConfig) string
}{
	{"NetworkMode", func(h *hostConfig) string { return h.NetworkMode }},
	{"PidMode", func(h *hostConfig) string { return h.PidMode }},
	{"IpcMode", func(h *hostConfig) string { return h.IpcMode }},
	{"UTSMode", func(h *hostConfig) string { return h.UTSMode }},
	{"UsernsMode", func(h *hostConfig) string { return h.UsernsMode }},
	{"CgroupnsMode", func(h *hostConfig) string { return h.CgroupnsMode }},
}

// Create checks a container create body. A non-nil error is a refusal and
// its text is the reason given to the agent. When the container reaches below
// a root (bind mounts or VolumesFrom), out is the body with no-new-privileges
// added and, when it names no user, User set to p.User; otherwise out is body
// unchanged. summary and detail describe the container for the approval
// prompt.
func (p Policy) Create(body []byte, name string) (out []byte, summary, detail string, err error) {
	c, err := p.checkCreate(body)
	if err != nil {
		return nil, "", "", err
	}
	out = body
	if p.reachesRepo(c.HostConfig) {
		user := ""
		if c.User == "" {
			if p.User == "" {
				return nil, "", "", errors.New("a container that mounts the repositories needs a User, and DOCKER_GATE_USER is not set")
			}
			user = p.User
		}
		if out, err = hardenRepo(body, user, c.HostConfig.SecurityOpt); err != nil {
			return nil, "", "", err
		}
		// The rewritten body is what the daemon gets, so it is what counts:
		// it is checked again, its user included, which also catches a
		// DOCKER_GATE_USER that names root.
		if c, err = p.checkCreate(out); err != nil {
			return nil, "", "", err
		}
		if !hasNoNewPrivileges(c.HostConfig.SecurityOpt) {
			return nil, "", "", errors.New("docker-gate could not add no-new-privileges")
		}
	}
	summary, detail = describeCreate(c, name)
	return out, summary, detail, nil
}

// reachesRepo reports whether a checked create bind-mounts below a root or
// takes volumes from another container. VolumesFrom is treated as reaching
// the repositories whatever it names: the gate would have to inspect the
// named containers, and a container created later under the same name could
// bring other mounts by the time this one starts.
func (p Policy) reachesRepo(h *hostConfig) bool {
	return h != nil && (p.bindsRepo(h) || len(h.VolumesFrom) > 0)
}

// repoUser refuses a User for a container that reaches the repositories
// unless it names a user by a number other than 0. A name is refused too:
// the image's /etc/passwd, which the gate cannot read, may give it uid 0, and
// an empty user part (":1000") is the image's default user. The group may be
// anything, root included, as the group alone gives no root.
func repoUser(user string) error {
	u, _, _ := strings.Cut(strings.TrimSpace(user), ":")
	n, err := strconv.ParseUint(u, 10, 32)
	switch {
	case strings.EqualFold(u, "root") || err == nil && n == 0:
		return fmt.Errorf("User %s is root, which is not allowed for a container that mounts the repositories", shown(user))
	case err != nil:
		return fmt.Errorf("User %s is not allowed for a container that mounts the repositories: name the user by a number other than 0, or leave it out to run as the host user", shown(user))
	}
	return nil
}

// hasNoNewPrivileges reports whether the daemon, reading opts in order,
// ends up with no-new-privileges switched on. Later entries win.
func hasNoNewPrivileges(opts []string) bool {
	on := false
	for _, opt := range opts {
		if key, val, ok := noNewPrivileges(opt); ok {
			on = key == "no-new-privileges" && (val == "" || val == "true" || val == "1")
		}
	}
	return on
}

// noNewPrivileges splits a SecurityOpt entry that sets no-new-privileges, in
// any case and with "=", ":" or no value; ok is false for other entries.
func noNewPrivileges(opt string) (key, val string, ok bool) {
	key, val, found := strings.Cut(opt, "=")
	if !found {
		key, val, _ = strings.Cut(opt, ":")
	}
	key = strings.ToLower(strings.TrimSpace(key))
	if !strings.EqualFold(key, "no-new-privileges") {
		return "", "", false
	}
	return key, strings.ToLower(strings.TrimSpace(val)), true
}

// checkCreate decodes a create body and refuses everything that would reach
// past dind.
func (p Policy) checkCreate(body []byte) (createRequest, error) {
	var c createRequest
	if err := json.Unmarshal(body, &c); err != nil {
		return c, fmt.Errorf("unreadable create body: %v", err)
	}
	h := c.HostConfig
	if h == nil {
		return c, nil
	}
	if h.Privileged {
		return c, errors.New("HostConfig.Privileged is not allowed")
	}
	for _, m := range hostModes {
		if strings.EqualFold(m.get(h), "host") {
			return c, fmt.Errorf("HostConfig.%s=host is not allowed", m.name)
		}
	}
	switch {
	case len(h.CapAdd) > 0:
		return c, fmt.Errorf("HostConfig.CapAdd is not allowed: %s", strings.Join(h.CapAdd, ", "))
	case len(h.Devices) > 0:
		return c, errors.New("HostConfig.Devices is not allowed")
	case len(h.DeviceRequests) > 0:
		return c, errors.New("HostConfig.DeviceRequests is not allowed")
	case len(h.DeviceCgroupRules) > 0:
		return c, errors.New("HostConfig.DeviceCgroupRules is not allowed")
	case h.MaskedPaths != nil:
		return c, errors.New("HostConfig.MaskedPaths is not allowed")
	case h.ReadonlyPaths != nil:
		return c, errors.New("HostConfig.ReadonlyPaths is not allowed")
	}
	for _, opt := range h.SecurityOpt {
		if !allowedSecurityOpt(opt) {
			return c, fmt.Errorf("HostConfig.SecurityOpt %q is not allowed", opt)
		}
	}
	if err := p.CheckBinds(h.Binds, h.Mounts); err != nil {
		return c, err
	}
	// The daemon restarts such a container on its own, mounting the bind
	// sources again without the gate's start check: a repo directory swapped
	// for a symlink after the start would then be mounted. VolumesFrom
	// inherits another container's binds, which the gate cannot see here.
	if rp := h.RestartPolicy.Name; rp != "" && rp != "no" && p.reachesRepo(h) {
		return c, fmt.Errorf("HostConfig.RestartPolicy %s is not allowed with bind mounts or VolumesFrom", shown(rp))
	}
	// Refused without asking: the user cannot see in a prompt what root in
	// a privileged dind means for the host's files.
	if c.User != "" && p.reachesRepo(h) {
		if err := repoUser(c.User); err != nil {
			return c, err
		}
	}
	for _, m := range h.Mounts {
		switch m.Type {
		case "bind", "tmpfs":
		case "volume":
			if disguisedBind(m) {
				return c, fmt.Errorf("HostConfig.Mounts volume %s with device or bind options is not allowed", m.Source)
			}
		default:
			return c, fmt.Errorf("HostConfig.Mounts type %q is not allowed", m.Type)
		}
	}
	return c, nil
}

// CheckBinds refuses bind mounts, in Binds entries and in Mounts of type
// bind, whose source is not under a root, both as written and after
// resolving symlinks. It runs at create and again before a start, because a
// path that was a directory at create can be a symlink by then.
func (p Policy) CheckBinds(binds []string, mounts []mount) error {
	for _, b := range binds {
		if src, ok := bindSource(b); ok {
			if err := p.checkBindSource(src); err != nil {
				return fmt.Errorf("HostConfig.Binds source %s", err)
			}
		}
	}
	for _, m := range mounts {
		if m.Type == "bind" {
			if err := p.checkBindSource(m.Source); err != nil {
				return fmt.Errorf("HostConfig.Mounts bind source %s", err)
			}
		}
	}
	return nil
}

// checkBindSource refuses a bind source outside the roots, one that does not
// resolve (a missing path included) and one whose resolved path leaves the
// roots. The error text continues "... bind source ".
func (p Policy) checkBindSource(src string) error {
	if !underRoots(src, p.Roots) {
		return fmt.Errorf("%s is outside the allowed roots", shown(src))
	}
	resolve := p.Resolve
	if resolve == nil {
		resolve = filepath.EvalSymlinks
	}
	resolved, err := resolve(src)
	if err != nil {
		return fmt.Errorf("%s cannot be resolved: %v", shown(src), err)
	}
	if !underRoots(resolved, p.Roots) {
		return fmt.Errorf("%s resolves to %s, outside the allowed roots", shown(src), shown(resolved))
	}
	return nil
}

// allowedSecurityOpt reports whether a SecurityOpt entry keeps the default
// confinement. seccomp and apparmor may only name the default profiles: the
// CLI sends a custom seccomp profile inline as JSON, and one that allows
// every syscall is as good as unconfined. The daemon accepts "=" and the
// older ":" as separator. An SELinux label may only set the level (other
// label options change the process type or user), and writable cgroups
// stay off.
func allowedSecurityOpt(opt string) bool {
	o := strings.ToLower(opt)
	if strings.Contains(o, "unconfined") || strings.Contains(o, "disable") {
		return false
	}
	key, val, ok := strings.Cut(opt, "=")
	if !ok {
		key, val, _ = strings.Cut(opt, ":")
	}
	switch strings.ToLower(key) {
	case "seccomp":
		return strings.EqualFold(val, "builtin")
	case "apparmor":
		return val == "docker-default"
	case "label":
		return strings.HasPrefix(val, "level:")
	case "writable-cgroups":
		on, err := strconv.ParseBool(val)
		return err == nil && !on
	}
	return true
}

// bindSource returns the source of a Binds entry ("src:dst[:opts]") when it
// is a bind mount. A source starting with "/" is a path; anything else is a
// named volume, and an entry without a colon is an anonymous volume.
func bindSource(b string) (string, bool) {
	src, _, ok := strings.Cut(b, ":")
	if !ok || !strings.HasPrefix(src, "/") {
		return "", false
	}
	return src, true
}

// disguisedBind reports whether a volume mount carries local driver options
// that make the volume a bind mount of an arbitrary path.
func disguisedBind(m mount) bool {
	if m.VolumeOptions == nil || m.VolumeOptions.DriverConfig == nil {
		return false
	}
	return bindLikeOptions(m.VolumeOptions.DriverConfig.Options)
}

// bindLikeOptions reports whether volume driver options would make the
// volume a bind mount: a "device" key in any case, or an "o" value that
// contains "bind". It also applies to the DriverOpts of POST /volumes/create.
func bindLikeOptions(opts map[string]string) bool {
	for k, v := range opts {
		if strings.EqualFold(k, "device") || strings.EqualFold(k, "o") && strings.Contains(strings.ToLower(v), "bind") {
			return true
		}
	}
	return false
}

// bindsRepo reports whether a checked create bind-mounts anything below a
// root.
func (p Policy) bindsRepo(h *hostConfig) bool {
	if h == nil {
		return false
	}
	for _, b := range h.Binds {
		if src, ok := bindSource(b); ok && underRoots(src, p.Roots) {
			return true
		}
	}
	for _, m := range h.Mounts {
		if m.Type == "bind" && underRoots(m.Source, p.Roots) {
			return true
		}
	}
	return false
}

// hardenRepo returns body with no-new-privileges switched on and, when user
// is not empty, User set to user. opts is HostConfig.SecurityOpt as the gate
// decoded it, which is what the daemon would read. The body is decoded into a
// generic map so that fields the gate does not know survive, with numbers
// kept verbatim; every case variant of a replaced key is dropped first
// because the daemon would read whichever comes last. Two spellings of
// HostConfig are refused: the daemon's decoder merges them, which a rewrite
// of one could not reproduce.
func hardenRepo(body []byte, user string, opts []string) ([]byte, error) {
	m, err := decodeMap(body)
	if err != nil {
		return nil, err
	}
	if user != "" {
		dropKey(m, "User")
		m["User"] = user
	}
	hcKey := ""
	for k := range m {
		if strings.EqualFold(k, "HostConfig") {
			if hcKey != "" {
				return nil, errors.New("HostConfig is given twice in different spellings")
			}
			hcKey = k
		}
	}
	hc, ok := m[hcKey].(map[string]any)
	if hcKey == "" || !ok {
		return nil, errors.New("docker-gate could not read HostConfig to add no-new-privileges")
	}
	kept := []string{}
	for _, opt := range opts {
		if _, _, isNNP := noNewPrivileges(opt); !isNNP {
			kept = append(kept, opt)
		}
	}
	dropKey(hc, "SecurityOpt")
	hc["SecurityOpt"] = append(kept, "no-new-privileges:true")
	return json.Marshal(m)
}

// decodeMap decodes a JSON object with numbers kept verbatim.
func decodeMap(body []byte) (map[string]any, error) {
	dec := json.NewDecoder(bytes.NewReader(body))
	dec.UseNumber()
	var m map[string]any
	if err := dec.Decode(&m); err != nil {
		return nil, fmt.Errorf("unreadable create body: %v", err)
	}
	return m, nil
}

// dropKey deletes every case variant of key from m.
func dropKey(m map[string]any, key string) {
	for k := range m {
		if strings.EqualFold(k, key) {
			delete(m, k)
		}
	}
}

// underRoots reports whether path, once cleaned, is one of roots or lies
// below one. Relative paths and relative or empty roots never match.
func underRoots(p string, roots []string) bool {
	if !path.IsAbs(p) {
		return false
	}
	p = path.Clean(p)
	for _, root := range roots {
		if !path.IsAbs(root) {
			continue
		}
		root = path.Clean(root)
		if p == root || root == "/" || strings.HasPrefix(p, root+"/") {
			return true
		}
	}
	return false
}

// describeCreate renders a checked create for the approval prompt.
func describeCreate(c createRequest, name string) (summary, detail string) {
	summary = "create container from " + shown(c.Image)
	if name != "" {
		summary = fmt.Sprintf("create container %s from %s", shown(name), shown(c.Image))
	}
	var lines []string
	command := shownJoin(append(append([]string{}, c.Entrypoint...), c.Cmd...), " ")
	if command == "" {
		command = "(image default)"
	}
	lines = append(lines, "command "+command)
	if h := c.HostConfig; h != nil {
		for _, b := range h.Binds {
			lines = append(lines, "mount "+shown(b))
		}
		for _, m := range h.Mounts {
			line := fmt.Sprintf("mount %s %s:%s", shown(m.Type), shown(m.Source), shown(m.Target))
			if m.ReadOnly {
				line += " (read-only)"
			}
			lines = append(lines, line)
		}
		for _, v := range h.VolumesFrom {
			lines = append(lines, "volumes from "+shown(v))
		}
		tmpfs := make([]string, 0, len(h.Tmpfs))
		for dir := range h.Tmpfs {
			tmpfs = append(tmpfs, dir)
		}
		sort.Strings(tmpfs)
		for _, dir := range tmpfs {
			lines = append(lines, strings.TrimSpace("tmpfs "+shown(dir)+" "+shown(h.Tmpfs[dir])))
		}
		if h.ReadonlyRootfs {
			lines = append(lines, "read-only root filesystem")
		}
		for _, opt := range h.SecurityOpt {
			lines = append(lines, "security-opt "+shown(opt))
		}
		ports := make([]string, 0, len(h.PortBindings))
		for port := range h.PortBindings {
			ports = append(ports, port)
		}
		sort.Strings(ports)
		for _, port := range ports {
			for _, b := range h.PortBindings[port] {
				host := shown(b.HostPort)
				if b.HostIP != "" {
					host = shown(b.HostIP) + ":" + host
				}
				lines = append(lines, fmt.Sprintf("port %s -> %s", host, shown(port)))
			}
		}
	}
	user := shown(c.User)
	if user == "" {
		user = "(image default)"
	}
	lines = append(lines, "user "+user)
	return summary, strings.Join(lines, "\n")
}

// execRequest is the part of an exec create body the policy reads.
type execRequest struct {
	Privileged bool
	User       string
	Cmd        strSlice
}

// Exec checks an exec create body and describes it for the approval prompt.
func (p Policy) Exec(body []byte) (summary string, err error) {
	var e execRequest
	if err := json.Unmarshal(body, &e); err != nil {
		return "", fmt.Errorf("unreadable exec body: %v", err)
	}
	if e.Privileged {
		return "", errors.New("exec Privileged is not allowed")
	}
	summary = "exec " + shownJoin(e.Cmd, " ")
	if e.User != "" {
		summary += " as user " + shown(e.User)
	}
	return summary, nil
}

// RepoExec checks an exec create into a container that reaches the
// repositories, whose own user is containerUser. The exec may only run as
// that user: an empty User means the container's user, and anything else,
// root above all, is refused. A container whose own user is root or not a
// number takes no exec, since it was not created under the rules above
// (it predates them).
func (p Policy) RepoExec(body []byte, containerUser string) error {
	var e execRequest
	if err := json.Unmarshal(body, &e); err != nil {
		return fmt.Errorf("unreadable exec body: %v", err)
	}
	if e.Privileged {
		return errors.New("exec Privileged is not allowed")
	}
	if err := repoUser(containerUser); err != nil {
		return fmt.Errorf("exec is not allowed into a container that mounts the repositories and runs as %s", shown(orDefault(containerUser)))
	}
	if e.User != "" && e.User != containerUser {
		if repoUser(e.User) != nil {
			return fmt.Errorf("exec as user %s is not allowed into a container that mounts the repositories", shown(e.User))
		}
		return fmt.Errorf("exec as user %s is not allowed into a container that mounts the repositories: it runs as %s", shown(e.User), shown(containerUser))
	}
	return nil
}

// orDefault names an empty user for a message.
func orDefault(user string) string {
	if user == "" {
		return "the image's default user"
	}
	return user
}

// fromLine matches a Dockerfile FROM instruction.
var fromLine = regexp.MustCompile(`(?i)^\s*FROM\s`)

// Build checks the query of a classic POST /build and describes the build.
// q must be the daemon's effective form values: the daemon reads build
// options with r.FormValue, where a form-encoded body wins over the URL
// query, so the caller guarantees the request carries no form body.
// buildContext is the context tar, or nil when it was too large to buffer;
// the FROM lines of its Dockerfile go into detail when it can be read.
func (p Policy) Build(q url.Values, buildContext []byte) (summary, detail string, err error) {
	if strings.EqualFold(q.Get("networkmode"), "host") {
		return "", "", errors.New("build networkmode=host is not allowed")
	}
	summary = "build (untagged)"
	if tags := q["t"]; len(tags) > 0 {
		summary = "build " + shownJoin(tags, ", ")
	}
	dockerfile := q.Get("dockerfile")
	if dockerfile == "" {
		dockerfile = "Dockerfile"
	}
	lines := []string{"dockerfile " + shown(dockerfile)}
	if target := q.Get("target"); target != "" {
		lines = append(lines, "target "+shown(target))
	}
	if buildContext == nil {
		lines = append(lines, "(context too large to read the Dockerfile)")
	} else {
		lines = append(lines, fromLines(buildContext, dockerfile)...)
	}
	return summary, strings.Join(lines, "\n"), nil
}

// fromLines returns the FROM lines of the named Dockerfile in a context tar,
// which may be gzip-compressed. It returns nothing when the file cannot be
// found or read.
func fromLines(buildContext []byte, dockerfile string) []string {
	var r io.Reader = bytes.NewReader(buildContext)
	if bytes.HasPrefix(buildContext, []byte{0x1f, 0x8b}) {
		gz, err := gzip.NewReader(r)
		if err != nil {
			return nil
		}
		r = gz
	}
	want := path.Clean(strings.TrimPrefix(dockerfile, "/"))
	tr := tar.NewReader(r)
	for {
		h, err := tr.Next()
		if err != nil {
			return nil
		}
		if h.Typeflag != tar.TypeReg || path.Clean(strings.TrimPrefix(h.Name, "/")) != want {
			continue
		}
		var lines []string
		sc := bufio.NewScanner(tr)
		for sc.Scan() {
			if fromLine.MatchString(sc.Text()) {
				lines = append(lines, shown(strings.TrimSpace(sc.Text())))
			}
		}
		return lines
	}
}

// shown renders a value for the approval prompt. A value containing control
// characters, line or paragraph separators or bidi controls is quoted with
// escapes, so it cannot add lines, move the cursor or reorder text and make
// the prompt show something other than what runs. Invalid UTF-8 is quoted
// too. Plain values stay as they are.
func shown(s string) string {
	if !utf8.ValidString(s) {
		return strconv.Quote(s)
	}
	for _, r := range s {
		if unicode.IsControl(r) || r == '\u2028' || r == '\u2029' ||
			r >= '\u202a' && r <= '\u202e' || r >= '\u2066' && r <= '\u2069' ||
			r == '\u200e' || r == '\u200f' || r == '\u061c' {
			return strconv.Quote(s)
		}
	}
	return s
}

// shownJoin joins values with sep after rendering each with shown.
func shownJoin(values []string, sep string) string {
	out := make([]string, len(values))
	for i, v := range values {
		out[i] = shown(v)
	}
	return strings.Join(out, sep)
}

// errReader is a reader that fails with err, to replay a read error after
// the bytes read before it.
type errReader struct{ err error }

func (e errReader) Read([]byte) (int, error) { return 0, e.err }

// readContext buffers up to limit bytes of a build context. body replays the
// whole context, buffered bytes first; whole is false when the context was
// larger than limit (or failed to read), and head then holds only its start.
func readContext(r io.Reader, limit int64) (head []byte, body io.Reader, whole bool) {
	buf, err := io.ReadAll(io.LimitReader(r, limit+1))
	rest := r
	if err != nil {
		rest = errReader{err}
	}
	body = io.MultiReader(bytes.NewReader(buf), rest)
	if err != nil || int64(len(buf)) > limit {
		return buf[:min(int64(len(buf)), limit)], body, false
	}
	return buf, body, true
}
