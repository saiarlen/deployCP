package containers

import (
	"archive/tar"
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"deploycp/internal/utils"
)

// Only the execution account touches this private directory. Committed
// manifests contain runtime secrets and are never fed to a shell.
type project struct {
	ctx             context.Context
	root, name, key string
	state           state
	run             func(io.Reader, io.Writer, ...string) error
}
type state struct {
	LastRestart                                time.Time
	Restoring, RestoreSafety, Exported         string
	Active, Pending, Interrupted               string
	History, Backups, Volumes, Stopped, Events []string
}
type Summary struct {
	Review                                                                                                 *ReviewInfo `json:",omitempty"`
	Changed                                                                                                bool        `json:",omitempty"`
	Sources                                                                                                []string    `json:",omitempty"`
	PendingKeys                                                                                            []string    `json:",omitempty"`
	Result                                                                                                 string      `json:",omitempty"`
	Truncated                                                                                              bool        `json:",omitempty"`
	Active, Pending, Primary, File, Exported, Status, Error, Logs, Version, Compose, Buildx, Stage, Source string
	Port, Target                                                                                           int
	Restoring, RestoreSafety                                                                               string
	Options                                                                                                Options
	Services, History, Backups, Events, Volumes, EnvKeys, VarKeys                                          []string
	Rows                                                                                                   []Row
}
type Row struct {
	TCPPorts                                                                                                []int `json:",omitempty"`
	Name, Image, Engine, ID, State, Health, Started, Exit, CPU, Memory, MemPercent, Network, IO, Pids, Size string
	Restarts                                                                                                int
	OOM, Desired, Required, Job                                                                             bool
}
type tail struct {
	mu      sync.Mutex
	clipped bool
	b       []byte
}

func (w *tail) Write(b []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.b = append(w.b, b...)
	if len(w.b) > 65536 {
		w.clipped = true
		w.b = w.b[len(w.b)-65536:]
	}
	return len(b), nil
}
func atomic(path string, b []byte) error {
	f, e := os.CreateTemp(filepath.Dir(path), ".write-")
	if e != nil {
		return e
	}
	defer os.Remove(f.Name())
	if _, e = f.Write(b); e == nil {
		e = f.Sync()
	}
	closeErr := f.Close()
	if e != nil {
		return e
	}
	if closeErr != nil {
		return closeErr
	}
	return os.Rename(f.Name(), path)
}
func (p *project) save() error {
	b, e := json.Marshal(p.state)
	if e != nil {
		return e
	}
	return atomic(p.root+"/state.json", b)
}
func (p *project) store(r Release) error {
	b, e := json.Marshal(r)
	if e != nil {
		return e
	}
	v, e := utils.EncryptString(p.key, string(b))
	if e != nil {
		return e
	}
	return atomic(p.root+"/"+r.ID+".enc", []byte(v))
}
func (p *project) load(id string) (Release, error) {
	var r Release
	if !revision.MatchString(id) {
		return r, errors.New("no approved deployment")
	}
	b, e := os.ReadFile(p.root + "/" + id + ".enc")
	if e != nil {
		return r, errors.New("deployment record missing")
	}
	return p.decodeRelease(id, b)
}
func (p *project) decodeRelease(id string, b []byte) (Release, error) {
	var r Release
	raw, e := utils.DecryptString(p.key, string(b))
	if e != nil || json.Unmarshal([]byte(raw), &r) != nil || r.ID != id || r.Plan.Services[r.Options.Primary] == nil {
		return Release{}, errors.New("deployment record verification failed")
	}
	return r, nil
}
func (p *project) cmd(in io.Reader, out io.Writer, args ...string) error {
	cmd := exec.CommandContext(p.ctx, "/usr/bin/docker", args...)
	cmd.Dir = p.root
	cmd.Stdin = in
	cmd.Stdout = out
	if len(args) > 0 && (args[0] == "compose" || args[0] == "logs") {
		cmd.Stderr = out
	}
	cmd.WaitDelay = 3 * time.Second
	return cmd.Run()
}
func (p *project) output(args ...string) (string, error) {
	var w tail
	if p.run(nil, &w, args...) != nil {
		return "", errors.New("Docker operation failed. Check the rootless engine and project logs")
	}
	return strings.TrimSpace(string(w.b)), nil
}
func (p *project) compose(r Release, args ...string) error {
	// Inspect pinned images once per creation. Return only IDs of images
	// without a TZ default, never the image environment or its secrets.
	var inherit []string
	if len(r.Images) > 0 && (args[0] == "up" || args[0] == "create") {
		inspect := []string{"image", "inspect", "--format", `{{.Id}}{{range .Config.Env}}{{if eq (printf "%.3s" .) "TZ="}}:TZ{{end}}{{end}}`}
		for key := range r.Plan.Services {
			if id := r.Images[key]; strings.HasPrefix(id, "sha256:") {
				inspect = append(inspect, id)
			}
		}
		if len(inspect) > 4 {
			if ids, err := p.output(inspect...); err == nil {
				inherit = strings.Fields(ids)
			}
		}
	}
	b, e := r.configWithZone(utils.HostZone(), inherit)
	if e != nil {
		return e
	}
	flags := []string{"compose", "--project-directory", p.root + "/" + r.ID, "--env-file", p.root + "/empty.env", "-p", p.name, "-f", "-"}
	w := buildOutput{project: p, release: r, live: args[0] == "build" || args[0] == "up"}
	e = p.run(bytes.NewReader(b), &w, append(flags, args...)...)
	if len(w.b) > 0 && args[0] != "config" {
		if w.clipped {
			_, w.b, _ = bytes.Cut(w.b, []byte{'\n'})
		}
		path := p.root + "/operation.log"
		old, _ := os.ReadFile(path)
		stamp := time.Now().UTC().Format(time.RFC3339) + " "
		output := strings.TrimSuffix(redact(r, string(w.b)), "\n")
		log := strings.TrimSuffix(string(old), "\n") + "\n" + stamp + strings.ReplaceAll(output, "\n", "\n"+stamp) + "\n"
		if len(log) > 32768 {
			// Keep only complete, dated lines when trimming the history.
			_, log, _ = strings.Cut(log[len(log)-32768:], "\n")
			if log == "" {
				log = stamp + "[oversized line omitted]\n"
			}
		}
		_ = atomic(path, []byte(log))
	}
	if e != nil {
		return fmt.Errorf("Compose %s failed. Check the image, dependency health and available resources", args[0])
	}
	return nil
}
func logReplacer(r Release) *logValues {
	var values []string
	for _, line := range strings.Split(r.Options.Vars, "\n") {
		if _, value, ok := strings.Cut(strings.TrimSuffix(line, "\r"), "="); ok && value != "" {
			values = append(values, value)
		}
	}
	for _, svc := range r.Plan.Services {
		switch m := svc.Environment.(type) {
		case map[string]any:
			for _, v := range m {
				if val, ok := v.(string); ok && val != "" {
					values = append(values, val)
				}
			}
		case map[string]string:
			for _, v := range m {
				if v != "" {
					values = append(values, v)
				}
			}
		}
	}
	slices.SortFunc(values, func(a, b string) int { return len(b) - len(a) })
	pairs := make([]string, 0, 2*len(values))
	var digits string
	for _, v := range values {
		if len(v) == 1 && v[0] >= '0' && v[0] <= '9' {
			digits += v
			continue
		}
		pairs = append(pairs, v, "[hidden]")
		if masked := maskFields(v); masked != v {
			pairs = append(pairs, masked, "[hidden]")
		}
	}
	return &logValues{values: strings.NewReplacer(pairs...), digits: digits}
}
func redact(r Release, s string) string {
	s = maskLog(s, logReplacer(r))
	if len(s) > 32768 {
		s = s[len(s)-32768:]
	}
	return strings.ToValidUTF8(s, "?")
}
func (p *project) engine() (Summary, error) {
	var s Summary
	info, e := p.output("info", "--format", "{{.ServerVersion}} {{.CgroupVersion}} {{.CgroupDriver}} {{json .SecurityOptions}}")
	parts := strings.Fields(info)
	if e != nil || len(parts) < 4 || !strings.Contains(info, "name=rootless") || parts[1] != "2" || parts[2] != "systemd" {
		return s, errors.New("rootless Docker with systemd and cgroup v2 is required")
	}
	major, _ := strconv.Atoi(strings.Split(parts[0], ".")[0])
	if major < 28 {
		return s, errors.New("Docker Engine 28 or later is required")
	}
	s.Version = parts[0]
	if s.Compose, e = p.output("compose", "version", "--short"); e != nil {
		return s, errors.New("Docker Compose plugin unavailable")
	}
	if s.Buildx, e = p.output("buildx", "version"); e != nil {
		return s, errors.New("Docker Buildx plugin unavailable")
	}
	s.Status = "Ready"
	return s, nil
}
func snapshot(dest string, in io.Reader) error {
	tr := tar.NewReader(in)
	remaining := int64(1 << 30)
	for i := 0; i < 50000; i++ {
		h, e := tr.Next()
		if e == io.EOF {
			return nil
		}
		if e != nil {
			return errors.New("source transfer failed")
		}
		if (h.Name == "htdocs/" || h.Name == "htdocs") && h.Typeflag == tar.TypeDir {
			continue
		}
		name, ok := strings.CutPrefix(h.Name, "htdocs/")
		if !ok {
			return errors.New("invalid source root")
		}
		if name == "" || name == "." {
			continue
		}
		if !filepath.IsLocal(name) || strings.Contains(name, "\\") || strings.Contains(name, "..") || len(name) > 1024 {
			return errors.New("invalid build context path")
		}
		base := filepath.Base(name)
		if base == ".git" || base == ".ssh" || base == ".env" || strings.HasPrefix(base, ".env.") || strings.HasSuffix(base, ".pem") || strings.HasSuffix(base, ".key") || strings.Contains("/"+name+"/", "/.git/") || strings.Contains("/"+name+"/", "/.ssh/") {
			continue
		}
		if h.Typeflag == tar.TypeDir {
			if e = os.MkdirAll(filepath.Join(dest, name), 0755); e != nil {
				return e
			}
			continue
		}
		if h.Typeflag != tar.TypeReg {
			return errors.New("remove symbolic links, hardlinks and special files from the build context")
		}
		remaining -= h.Size
		if remaining < 0 {
			return errors.New("build context exceeds 1 GiB")
		}
		path := filepath.Join(dest, name)
		if e = os.MkdirAll(filepath.Dir(path), 0755); e != nil {
			return e
		}
		f, e := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0644|os.FileMode(h.Mode&0111))
		if e != nil {
			return e
		}
		_, e = io.CopyN(f, tr, h.Size)
		closeErr := f.Close()
		if e != nil {
			return e
		}
		if closeErr != nil {
			return closeErr
		}
	}
	return errors.New("too many source files")
}
func newID() string { return strconv.FormatInt(time.Now().UnixNano(), 10) }
func (p *project) stage(o Options, src io.Reader) error {
	id := newID()
	dir := p.root + "/" + id
	if e := os.Mkdir(dir, 0700); e != nil {
		return e
	}
	done := false
	defer func() {
		if !done {
			p.discard(id)
		}
	}()
	if o.File != "image" {
		if e := snapshot(dir, src); e != nil {
			return e
		}
	}
	inherit := o.Env == "" && o.Vars == "" && !o.ClearEnv || o.MergeEnv
	base := p.state.Active
	if o.MergeFrom != "" {
		if o.MergeFrom != p.state.Pending {
			return errors.New("the reviewed variables changed. Reload before editing")
		}
		base = o.MergeFrom
		o.MergeFrom = ""
	}
	var inheritedPrimary string
	if base == "" && o.MergeEnv {
		return errors.New("no active variables to edit. Refresh the deployment")
	}
	if base != "" && inherit {
		old, e := p.load(base)
		if e != nil {
			return e
		}
		if base != p.state.Active && old.Review != nil && old.Review.Base != p.state.Active {
			return errors.New("the live release changed. Reload before editing")
		}
		if old.Options.Env != "" {
			inheritedPrimary = old.Options.Primary
		}
		if (old.Options.Directory != o.Directory || imageRepository(old.Options.Image) != imageRepository(o.Image)) && (old.Options.Env != "" || old.Options.Vars != "") {
			return errors.New("the project directory or image repository changed. Replace or explicitly clear saved variables before validating")
		}
		if o.MergeEnv {
			if e = mergeVariables(&o, old.Options); e != nil {
				return e
			}
		} else {
			o.Env, o.Vars = old.Options.Env, old.Options.Vars
		}
	}
	r, e := compile(dir, p.name, id, o)
	if e != nil {
		return e
	}
	if p.state.Active != "" {
		old, e := p.load(p.state.Active)
		if e != nil {
			return e
		}
		r.HostPort = old.HostPort
	} else {
		ln, e := net.Listen("tcp4", "127.0.0.1:0")
		if e != nil {
			return e
		}
		r.HostPort = ln.Addr().(*net.TCPAddr).Port
		ln.Close()
	}
	if inheritedPrimary != "" && r.Options.Primary != inheritedPrimary {
		return errors.New("the HTTP service changed. Replace or explicitly clear its saved environment")
	}
	r.Review, e = p.review(r)
	if e != nil {
		return e
	}
	if e = p.compose(r, "config", "--quiet"); e != nil {
		return e
	}
	if e = p.store(r); e != nil {
		return e
	}
	old := p.state.Pending
	p.state.Pending = id
	if e = p.save(); e != nil {
		p.state.Pending = old
		return e
	}
	done = true
	if old != p.state.Active {
		p.discard(old)
	}
	return nil
}
func (p *project) discard(id string) {
	if revision.MatchString(id) && !slices.Contains(p.state.History, id) && id != p.state.Active {
		p.untag(id)
		_ = os.RemoveAll(p.root + "/" + id)
		_ = os.Remove(p.root + "/" + id + ".enc")
	}
}

var containerID = regexp.MustCompile(`^[0-9a-f]{64}$`)

type inspected struct {
	ID, Image string
	Config    struct {
		Image        string
		Labels       map[string]string
		ExposedPorts map[string]struct{}
	}
	State struct {
		Status, StartedAt string
		ExitCode          int
		OOMKilled         bool
		Health            *struct{ Status string }
	}
	HostConfig struct {
		Memory, NanoCpus, PidsLimit int64
		Privileged                  bool
	}
	RestartCount    int
	NetworkSettings struct {
		Ports    map[string][]struct{ HostIP, HostPort string }
		Networks map[string]struct{ NetworkID, IPAddress string }
	}
	SizeRw int64
	Mounts []struct{ Type, Name, Destination string }
}

func (p *project) inspect(id string, size bool) (inspected, error) {
	var obj inspected
	if !containerID.MatchString(id) {
		return obj, invalid
	}
	// The Unix client is private to the execution account. Decode selected
	// fields without logging or returning the container's environment.
	tr := &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "unix", strings.TrimPrefix(os.Getenv("DOCKER_HOST"), "unix://"))
	}, DisableKeepAlives: true}
	req, _ := http.NewRequestWithContext(p.ctx, "GET", "http://docker/v1.48/containers/"+id+"/json?size="+strconv.FormatBool(size), nil)
	res, e := tr.RoundTrip(req)
	if e != nil {
		return obj, e
	}
	defer res.Body.Close()
	if res.StatusCode != 200 || json.NewDecoder(io.LimitReader(res.Body, 4<<20)).Decode(&obj) != nil || obj.ID != id || obj.Config.Labels["com.docker.compose.project"] != p.name {
		return obj, errors.New("container identity mismatch")
	}
	return obj, nil
}
func (p *project) inventory(r Release, size bool) (map[string]inspected, error) {
	raw, e := p.output("ps", "-aq", "--no-trunc", "--filter", "label=com.docker.compose.project="+p.name)
	if e != nil {
		return nil, e
	}
	out := map[string]inspected{}
	for _, id := range strings.Fields(raw) {
		obj, e := p.inspect(id, size)
		if e != nil {
			return nil, e
		}
		name := obj.Config.Labels["com.docker.compose.service"]
		if r.Plan.Services[name] == nil || out[name].ID != "" {
			return nil, errors.New("unexpected container in managed project")
		}
		out[name] = obj
	}
	return out, nil
}
func (p *project) verify(r Release, name string, c inspected) error {
	s := r.Plan.Services[name]
	if s == nil || c.HostConfig.Privileged || c.HostConfig.Memory <= 0 || c.HostConfig.NanoCpus <= 0 || c.HostConfig.PidsLimit <= 0 {
		return errors.New("container resource limits are unverified")
	}
	memory := r.Options.Memory
	if s.Memory != "" {
		memory = memoryMiB(s.Memory, memory)
	}
	if c.HostConfig.NanoCpus > int64(s.CPU*1e9) || c.HostConfig.PidsLimit > int64(s.Pids) || c.HostConfig.Memory > int64(memory)<<20 {
		return errors.New("container exceeds the approved resource limits")
	}
	if pinned := r.Images[name]; pinned == "" || pinned != c.Image {
		return errors.New("container image drift")
	}
	if len(c.Mounts) != len(s.Volumes) {
		return errors.New("container storage differs from the approved deployment")
	}
	for _, m := range c.Mounts {
		key, ok := strings.CutPrefix(m.Name, p.name+"_")
		_, declared := r.Plan.Volumes[key]
		if m.Type != "volume" || !ok || !declared || !slices.Contains(s.Volumes, key+":"+m.Destination) {
			return errors.New("use named project volumes for all image data directories")
		}
	}
	if c.State.Status != "running" {
		return nil
	}
	count := 0
	for key, bindings := range c.NetworkSettings.Ports {
		for _, b := range bindings {
			if name != r.Options.Primary || key != strconv.Itoa(r.Options.Port)+"/tcp" || b.HostIP != "127.0.0.1" || b.HostPort != strconv.Itoa(r.HostPort) {
				return errors.New("unexpected published port")
			}
			count++
		}
	}
	if name == r.Options.Primary && count != 1 {
		return errors.New("private port binding missing")
	}
	return nil
}
func (p *project) open() error {
	if e := os.MkdirAll(p.root, 0700); e != nil {
		return e
	}
	b, e := os.ReadFile(p.root + "/key")
	if os.IsNotExist(e) {
		if _, err := os.Stat(p.root + "/state.json"); !os.IsNotExist(err) {
			return errors.New("project key missing. Recover the key from the server backup")
		}
		b = []byte(rand.Text() + rand.Text())
		if e = atomic(p.root+"/key", b); e != nil {
			return e
		}
	}
	if e != nil || len(b) < 32 {
		return errors.New("project key unavailable")
	}
	p.key = string(b)
	b, e = os.ReadFile(p.root + "/state.json")
	if os.IsNotExist(e) {
		return nil
	}
	if e != nil || json.Unmarshal(b, &p.state) != nil {
		return errors.New("cannot verify Docker project state")
	}
	return nil
}

// Remove only revision-qualified local tags. Base images can be shared.
func (p *project) untag(id string) {
	r, e := p.load(id)
	if e != nil {
		return
	}
	for name := range r.Plan.Services {
		if serviceName.MatchString(name) {
			_, _ = p.output("image", "rm", "dcp-local/"+p.name+"-"+name+":"+id)
		}
	}
}
