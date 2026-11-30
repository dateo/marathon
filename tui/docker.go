package main

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io/fs"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"
)

// Stack wraps `docker compose` for the project at Root. Compose reads
// compose.yaml and .env from the working directory, so every call runs there.
type Stack struct {
	Root string
}

func (s *Stack) cmd(ctx context.Context, name string, args ...string) *exec.Cmd {
	c := exec.CommandContext(ctx, name, args...)
	c.Dir = s.Root
	return c
}

func (s *Stack) output(ctx context.Context, name string, args ...string) (string, error) {
	c := s.cmd(ctx, name, args...)
	var stderr strings.Builder
	c.Stderr = &stderr
	out, err := c.Output()
	if err != nil {
		msg := strings.TrimSpace(stderr.String())
		if msg == "" {
			msg = err.Error()
		}
		return string(out), fmt.Errorf("%s", lastLine(msg))
	}
	return string(out), nil
}

func lastLine(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.LastIndex(s, "\n"); i >= 0 {
		return s[i+1:]
	}
	return s
}

type composeConfig struct {
	Name     string `json:"name"`
	Services map[string]struct {
		Image string `json:"image"`
		Build *struct {
			Context    string `json:"context"`
			Dockerfile string `json:"dockerfile"`
		} `json:"build"`
	} `json:"services"`
}

type ServiceStatus struct {
	Name       string
	Image      string
	Buildable  bool
	Dockerfile string // absolute path, buildable services only
	Agent      bool
	Orphan     bool // container exists but its profile is not selected

	State, Status  string // empty without a container
	ContainerImage string // image ID the container was created from
	ConfigHash     string // config hash the container was created with
	WantHash       string // config hash Compose would use now

	LocalImageID string
	ImageCreated time.Time
	RepoDigests  []string
}

func (s ServiceStatus) Running() bool { return s.State == "running" }

// StaleContainer: the image tag moved on (rebuilt/pulled) but the container
// still runs the old image.
func (s ServiceStatus) StaleContainer() bool {
	return s.ContainerImage != "" && s.LocalImageID != "" && s.ContainerImage != s.LocalImageID
}

// ConfigDrift: compose.yaml or .env changed since the container was created.
func (s ServiceStatus) ConfigDrift() bool {
	return s.ConfigHash != "" && s.WantHash != "" && s.ConfigHash != s.WantHash
}

type Snapshot struct {
	Project  string
	Services []ServiceStatus
	Err      error
}

var agentRe = regexp.MustCompile(`^claude-(local-)?\d+$`)

func (s *Stack) Snapshot(ctx context.Context) Snapshot {
	raw, err := s.output(ctx, "docker", "compose", "config", "--format", "json")
	if err != nil {
		return Snapshot{Err: fmt.Errorf("compose config: %w", err)}
	}
	var cfg composeConfig
	if err := json.Unmarshal([]byte(raw), &cfg); err != nil {
		return Snapshot{Err: fmt.Errorf("compose config: %w", err)}
	}
	byName := map[string]*ServiceStatus{}
	for name, svc := range cfg.Services {
		st := &ServiceStatus{Name: name, Image: svc.Image, Agent: agentRe.MatchString(name)}
		if svc.Build != nil {
			st.Buildable = true
			df := svc.Build.Dockerfile
			if !filepath.IsAbs(df) {
				df = filepath.Join(svc.Build.Context, df)
			}
			st.Dockerfile = df
		}
		byName[name] = st
	}

	if hashes, err := s.output(ctx, "docker", "compose", "config", "--hash", "*"); err == nil {
		for _, line := range strings.Split(hashes, "\n") {
			if f := strings.Fields(line); len(f) == 2 && byName[f[0]] != nil {
				byName[f[0]].WantHash = f[1]
			}
		}
	}

	format := strings.Join([]string{
		`{{.Label "com.docker.compose.service"}}`,
		`{{.ID}}`,
		`{{.Label "com.docker.compose.config-hash"}}`,
		`{{.Label "com.docker.compose.oneoff"}}`,
		`{{.State}}`, `{{.Status}}`, `{{.Image}}`,
	}, "\t")
	containerOf := map[string]string{} // container ID -> service
	if ps, err := s.output(ctx, "docker", "ps", "-a", "--no-trunc", "--filter",
		"label=com.docker.compose.project="+cfg.Name, "--format", format); err == nil {
		for _, line := range strings.Split(strings.TrimSpace(ps), "\n") {
			f := strings.Split(line, "\t")
			if len(f) != 7 || f[3] == "True" || f[0] == "" {
				continue
			}
			st := byName[f[0]]
			if st == nil {
				st = &ServiceStatus{Name: f[0], Image: f[6], Orphan: true, Agent: agentRe.MatchString(f[0])}
				byName[f[0]] = st
			}
			st.ConfigHash, st.State, st.Status = f[2], f[4], f[5]
			containerOf[f[1]] = f[0]
		}
	}
	// The container's own image ID. (The com.docker.compose.image label holds
	// the platform manifest digest under the containerd image store, which
	// never equals the image ID of a multi-platform image.)
	if len(containerOf) > 0 {
		args := []string{"inspect", "--format", "{{.Id}}\t{{.Image}}"}
		for id := range containerOf {
			args = append(args, id)
		}
		if out, err := s.output(ctx, "docker", args...); err == nil {
			for _, line := range strings.Split(strings.TrimSpace(out), "\n") {
				if f := strings.Split(line, "\t"); len(f) == 2 {
					if st := byName[containerOf[f[0]]]; st != nil {
						st.ContainerImage = f[1]
					}
				}
			}
		}
	}

	// Inspect each distinct image once.
	type imgInfo struct {
		id      string
		created time.Time
		digests []string
	}
	images := map[string]*imgInfo{}
	var mu sync.Mutex
	var wg sync.WaitGroup
	for _, st := range byName {
		if _, ok := images[st.Image]; ok || st.Image == "" {
			continue
		}
		images[st.Image] = nil
		wg.Add(1)
		go func(ref string) {
			defer wg.Done()
			out, err := s.output(ctx, "docker", "image", "inspect", ref,
				"--format", "{{.Id}}\t{{.Created}}\t{{json .RepoDigests}}")
			if err != nil {
				return
			}
			f := strings.SplitN(strings.TrimSpace(out), "\t", 3)
			if len(f) != 3 {
				return
			}
			info := &imgInfo{id: f[0]}
			info.created, _ = time.Parse(time.RFC3339Nano, f[1])
			_ = json.Unmarshal([]byte(f[2]), &info.digests)
			mu.Lock()
			images[ref] = info
			mu.Unlock()
		}(st.Image)
	}
	wg.Wait()

	snap := Snapshot{Project: cfg.Name}
	for _, st := range byName {
		if info := images[st.Image]; info != nil {
			st.LocalImageID, st.ImageCreated, st.RepoDigests = info.id, info.created, info.digests
		}
		snap.Services = append(snap.Services, *st)
	}
	sort.Slice(snap.Services, func(i, j int) bool {
		a, b := snap.Services[i], snap.Services[j]
		if a.Agent != b.Agent {
			return a.Agent
		}
		return a.Name < b.Name
	})
	return snap
}

// ---- Update checks (network) ------------------------------------------------

type UpdateInfo struct {
	Checked bool
	Update  bool     // newer image/base/inputs exist: build or pull will change something
	Notes   []string // human readable reasons
	Err     string
}

type UpdateReport struct {
	PerImage            map[string]UpdateInfo // keyed by image ref
	LatestClaude        string
	InstalledClaude     string
	ConfiguredClaudeVer string
	CheckedAt           time.Time
}

func (s *Stack) remoteDigest(ctx context.Context, ref string) (string, error) {
	out, err := s.output(ctx, "docker", "buildx", "imagetools", "inspect", ref,
		"--format", "{{json .Manifest.Digest}}")
	if err != nil {
		return "", err
	}
	var d string
	if err := json.Unmarshal([]byte(strings.TrimSpace(out)), &d); err != nil {
		return "", err
	}
	return d, nil
}

func (s *Stack) localDigests(ctx context.Context, ref string) []string {
	out, err := s.output(ctx, "docker", "image", "inspect", ref, "--format", "{{json .RepoDigests}}")
	if err != nil {
		return nil
	}
	var d []string
	_ = json.Unmarshal([]byte(strings.TrimSpace(out)), &d)
	return d
}

// baseNewer reports whether a rebuild would pick up a newer base image. With a
// local copy of the base the digests are compared; BuildKit on the containerd
// store usually keeps none, so otherwise the remote image's creation time is
// compared with the time our image was built.
func (s *Stack) baseNewer(ctx context.Context, ref string, built time.Time) (bool, error) {
	if local := s.localDigests(ctx, ref); len(local) > 0 {
		d, err := s.remoteDigest(ctx, ref)
		if err != nil {
			return false, err
		}
		return !hasDigest(local, d), nil
	}
	out, err := s.output(ctx, "docker", "buildx", "imagetools", "inspect", ref, "--format", "{{json .Image}}")
	if err != nil {
		return false, err
	}
	var single struct {
		Created time.Time `json:"created"`
	}
	var multi map[string]struct {
		Created time.Time `json:"created"`
	}
	created := time.Time{}
	if json.Unmarshal([]byte(out), &single) == nil && !single.Created.IsZero() {
		created = single.Created
	} else if json.Unmarshal([]byte(out), &multi) == nil {
		created = multi["linux/"+runtime.GOARCH].Created
	}
	if created.IsZero() {
		return false, fmt.Errorf("no creation time for %s", ref)
	}
	return !built.IsZero() && created.After(built), nil
}

func hasDigest(digests []string, d string) bool {
	for _, x := range digests {
		if strings.HasSuffix(x, "@"+d) {
			return true
		}
	}
	return false
}

var argRef = regexp.MustCompile(`\$\{?([A-Za-z_][A-Za-z0-9_]*)\}?`)

// baseImages lists the FROM images of a Dockerfile with ARG defaults applied
// and vars (build args such as DOCKER_REGISTRY) taking precedence.
func baseImages(dockerfile string, vars map[string]string) []string {
	f, err := os.Open(dockerfile)
	if err != nil {
		return nil
	}
	defer f.Close()
	stages := map[string]bool{}
	args := map[string]string{}
	var bases []string
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		fields := strings.Fields(sc.Text())
		if len(fields) >= 2 && strings.EqualFold(fields[0], "ARG") {
			name, def, _ := strings.Cut(fields[1], "=")
			args[name] = strings.Trim(def, `"'`)
			if v, ok := vars[name]; ok && v != "" {
				args[name] = v
			}
			continue
		}
		if len(fields) < 2 || !strings.EqualFold(fields[0], "FROM") {
			continue
		}
		for i := range fields {
			fields[i] = argRef.ReplaceAllStringFunc(fields[i], func(ref string) string {
				if v, ok := args[argRef.FindStringSubmatch(ref)[1]]; ok {
					return v
				}
				return ref
			})
		}
		args := fields[1:]
		for len(args) > 0 && strings.HasPrefix(args[0], "--") {
			args = args[1:]
		}
		if len(args) == 0 {
			continue
		}
		img := args[0]
		if len(args) >= 3 && strings.EqualFold(args[1], "AS") {
			stages[strings.ToLower(args[2])] = true
		}
		if strings.Contains(img, "$") || stages[strings.ToLower(img)] || img == "scratch" {
			continue
		}
		bases = append(bases, img)
	}
	return bases
}

// newestInput returns the newest mtime of the Dockerfile and its directory.
func newestInput(dockerfile string) time.Time {
	var newest time.Time
	_ = filepath.WalkDir(filepath.Dir(dockerfile), func(_ string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		if info, err := d.Info(); err == nil && info.ModTime().After(newest) {
			newest = info.ModTime()
		}
		return nil
	})
	return newest
}

func LatestClaudeVersion(ctx context.Context) (string, error) {
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet,
		"https://registry.npmjs.org/@anthropic-ai/claude-code/latest", nil)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("npm registry: %s", resp.Status)
	}
	var v struct {
		Version string `json:"version"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&v); err != nil {
		return "", err
	}
	return v.Version, nil
}

var semverRe = regexp.MustCompile(`\d+\.\d+\.\d+`)

// CheckUpdates compares local images with their registries. registry is
// DOCKER_REGISTRY: Docker Hub base images are looked up through it.
func (s *Stack) CheckUpdates(ctx context.Context, snap Snapshot, configuredClaude, registry string) UpdateReport {
	rep := UpdateReport{PerImage: map[string]UpdateInfo{}, ConfiguredClaudeVer: configuredClaude, CheckedAt: time.Now()}
	var mu sync.Mutex
	var wg sync.WaitGroup

	wg.Add(1)
	go func() {
		defer wg.Done()
		v, err := LatestClaudeVersion(ctx)
		mu.Lock()
		defer mu.Unlock()
		if err == nil {
			rep.LatestClaude = v
		}
	}()
	for _, st := range snap.Services {
		if st.Agent && st.Running() {
			wg.Add(1)
			go func(name string) {
				defer wg.Done()
				out, err := s.output(ctx, "docker", "compose", "exec", "-T", name, "claude", "--version")
				if err != nil {
					return
				}
				mu.Lock()
				defer mu.Unlock()
				if rep.InstalledClaude == "" {
					rep.InstalledClaude = semverRe.FindString(out)
				}
			}(st.Name)
			break
		}
	}

	seen := map[string]bool{}
	for _, st := range snap.Services {
		if seen[st.Image] || st.Image == "" || st.Orphan {
			continue
		}
		seen[st.Image] = true
		wg.Add(1)
		go func(st ServiceStatus) {
			defer wg.Done()
			info := UpdateInfo{Checked: true}
			switch {
			case st.LocalImageID == "":
				info.Update = true
				info.Notes = append(info.Notes, "image missing locally")
			case !st.Buildable:
				d, err := s.remoteDigest(ctx, st.Image)
				if err != nil {
					info.Err = err.Error()
				} else if !hasDigest(st.RepoDigests, d) {
					info.Update = true
					info.Notes = append(info.Notes, "newer upstream image")
				}
			default:
				for _, base := range baseImages(st.Dockerfile, map[string]string{"DOCKER_REGISTRY": registry}) {
					newer, err := s.baseNewer(ctx, base, st.ImageCreated)
					if err != nil {
						info.Err = base + ": " + err.Error()
					} else if newer {
						info.Update = true
						info.Notes = append(info.Notes, "new base "+base)
					}
				}
				if t := newestInput(st.Dockerfile); !st.ImageCreated.IsZero() && t.After(st.ImageCreated) {
					info.Update = true
					rel, _ := filepath.Rel(s.Root, filepath.Dir(st.Dockerfile))
					info.Notes = append(info.Notes, rel+"/ changed since build")
				}
			}
			mu.Lock()
			rep.PerImage[st.Image] = info
			mu.Unlock()
		}(st)
	}
	wg.Wait()

	// Claude Code itself is installed by `npm install` in the agent image.
	if rep.LatestClaude != "" && rep.InstalledClaude != "" && rep.LatestClaude != rep.InstalledClaude &&
		(configuredClaude == "" || configuredClaude == "latest") {
		for _, st := range snap.Services {
			if st.Agent && !st.Orphan {
				info := rep.PerImage[st.Image]
				info.Update = true
				info.Notes = append(info.Notes, fmt.Sprintf("claude %s → %s", rep.InstalledClaude, rep.LatestClaude))
				rep.PerImage[st.Image] = info
				break
			}
		}
	}
	return rep
}
