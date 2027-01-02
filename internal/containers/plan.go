// Package containers manages a restricted Compose project on a dedicated
// rootless engine. Never pass an uploaded Compose file to a Docker command.
package containers

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"math"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"gopkg.in/yaml.v3"
)

const Home = "/var/lib/deploycp-docker"
const Account = "deploycp-docker"

var Names = []string{"compose.yaml", "compose.yml", "docker-compose.yaml", "docker-compose.yml", "Dockerfile"}
var serviceName = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,47}$`)
var imageName = regexp.MustCompile(`^[a-z0-9][a-z0-9._/-]*(?::[A-Za-z0-9._-]+)?(?:@sha256:[0-9a-f]{64})?$`)
var envKey = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]{0,127}$`)
var volumeTarget = regexp.MustCompile(`^/[A-Za-z0-9_./-]+$`)
var revision = regexp.MustCompile(`^[0-9]{10,20}$`)
var invalid = errors.New("invalid Docker project request")

type Request struct {
	DB                        Database
	ID                        uint
	Action, Service, Revision string
	Options                   Options
	Lines                     int
	LogQuery
	Confirm bool
}
type Options struct {
	// Relative to htdocs. The source archive is already rooted here.
	Directory                                                               string `json:",omitempty"`
	File, Image, Primary, Env, Vars, Path, Restart, Optional, Jobs, Storage string
	Port, Memory, Pids, Interval, Timeout, Failures, Successes, Grace       int
	CPU                                                                     float64
	Recover, ClearEnv                                                       bool
	MergeEnv                                                                bool
	MergeFrom                                                               string `json:",omitempty"`
	RemoveEnv, RemoveVars                                                   string
	LogSize, LogFiles                                                       int
}

func (r Request) Check() error {
	if r.Action == "install" || r.Action == "engine" {
		if r == (Request{Action: r.Action}) {
			return nil
		}
		return invalid
	}
	if r.ID == 0 || (r.Service != "" && !serviceName.MatchString(r.Service)) {
		return invalid
	}
	expected := Request{ID: r.ID, Action: r.Action}
	switch r.Action {
	case "sources", "status", "sample", "storage", "check", "backup", "pull", "rebuild", "redeploy", "remove", "purge", "purge-check", "recover", "resume", "export":
	case "changes":
		if !ValidDirectory(r.Options.Directory) || !revision.MatchString(r.Revision) {
			return invalid
		}
		expected.Revision = r.Revision
		expected.Options.Directory = r.Options.Directory
	case "logs":
		containers := r.All || r.Service != ""
		if !r.LogQuery.valid() || r.All && r.Service != "" || r.Deployment && containers || r.Release != "" && !containers {
			return invalid
		}
		if !containers && !r.Deployment && (r.Download || r.Since != 0 || r.Until != 0) {
			return invalid
		}
		expected.LogQuery = r.LogQuery
		if r.Lines != 100 && r.Lines != 500 && r.Lines != 1000 {
			return invalid
		}
		expected.Service = r.Service
		expected.Lines = r.Lines
	case "start", "restart", "stop", "recreate":
		expected.Service = r.Service
		if r.Action == "stop" && r.Service != "" {
			expected.Confirm = r.Confirm
		}
	case "deploy", "rollback", "restore", "forget":
		if !revision.MatchString(r.Revision) {
			return invalid
		}
		expected.Revision = r.Revision
	case "database":
		if r.Service == "" || !revision.MatchString(r.Revision) || !r.DB.valid() {
			return invalid
		}
		expected.Service, expected.Revision, expected.DB = r.Service, r.Revision, r.DB
	case "validate":
		if r.Options.MergeEnv && r.Revision == "" || r.Revision != "" && r.Revision != "new" && !revision.MatchString(r.Revision) {
			return invalid
		}
		expected.Revision = r.Revision
		expected.Options = r.Options
		if err := r.Options.check(); err != nil {
			return err
		}
	default:
		return invalid
	}
	if r != expected {
		return invalid
	}
	return nil
}

// Directory choices come from site-owned filenames, including on manual entry.
var projectPart = regexp.MustCompile(`^[\pL\pN_-][\pL\pN._ -]*$`)

func ValidDirectory(dir string) bool {
	if dir == "" {
		return true
	}
	if len(dir) > 255 {
		return false
	}
	for part := range strings.SplitSeq(dir, "/") {
		if !projectPart.MatchString(part) || strings.HasSuffix(part, " ") || strings.HasSuffix(part, ".pem") || strings.HasSuffix(part, ".key") {
			return false
		}
	}
	return true
}

func (o Options) check() error {
	if !ValidDirectory(o.Directory) || o.File == "image" && o.Directory != "" {
		return errors.New("choose a project directory relative to htdocs, such as apps/shop")
	}
	if o.LogSize < 0 || o.LogSize > 50 || o.LogFiles < 0 || o.LogFiles > 10 {
		return errors.New("choose 1–50 MiB and 1–10 log files per container")
	}
	if o.MergeFrom != "" && (!o.MergeEnv || !revision.MatchString(o.MergeFrom)) {
		return invalid
	}
	if len(o.RemoveVars)+len(o.RemoveEnv) > 16384 || !o.MergeEnv && (o.RemoveVars != "" || o.RemoveEnv != "") || o.ClearEnv && (o.MergeEnv || o.Env != "" || o.Vars != "") {
		return errors.New("check variable edits or clear all variables separately")
	}
	if !utf8.ValidString(o.Env) || !utf8.ValidString(o.Vars) || len(o.Env)+len(o.Vars) > 16384 {
		return errors.New("use valid UTF-8 and at most 16 KiB across both variable fields")
	}
	if o.File != "" && !slices.Contains(Names, o.File) && o.File != "image" {
		return invalid
	}
	if (o.File == "image") != (o.Image != "") || o.Primary != "" && !serviceName.MatchString(o.Primary) || o.Port < 0 || o.Port > 65535 || o.Memory < 64 || o.Memory > 1048576 || o.Pids < 16 || o.Pids > 65536 || math.IsNaN(o.CPU) || o.CPU < 0.1 || o.CPU > 256 {
		return errors.New("check image, service, port and CPU, RAM or process limits")
	}
	if !slices.Contains([]string{"no", "always", "unless-stopped", "on-failure"}, o.Restart) {
		return invalid
	}
	if o.Interval < 15 || o.Interval > 3600 || o.Timeout < 1 || o.Timeout > 15 || o.Failures < 1 || o.Failures > 20 || o.Successes < 1 || o.Successes > 20 || o.Grace < 0 || o.Grace > 600 {
		return errors.New("check health thresholds")
	}
	if o.Path != "" {
		u, e := url.ParseRequestURI(o.Path)
		if e != nil || u.IsAbs() || u.Host != "" || !strings.HasPrefix(o.Path, "/") || strings.HasPrefix(o.Path, "//") || strings.ContainsAny(o.Path, "?#\\") || len(o.Path) > 256 {
			return errors.New("use a local health path such as /health")
		}
	}
	return nil
}

type Service struct {
	Image       string   `yaml:"image" json:"image"`
	Build       any      `yaml:"build" json:"build,omitempty"`
	Command     any      `yaml:"command" json:"command,omitempty"`
	Entrypoint  any      `yaml:"entrypoint" json:"entrypoint,omitempty"`
	Environment any      `yaml:"environment" json:"environment,omitempty"`
	Expose      []string `yaml:"expose" json:"expose,omitempty"`
	Ports       []string `yaml:"ports" json:"ports,omitempty"`
	Volumes     []string `yaml:"volumes" json:"volumes,omitempty"`
	Depends     any      `yaml:"depends_on" json:"depends_on,omitempty"`
	Health      *Health  `yaml:"healthcheck" json:"healthcheck,omitempty"`
	Restart     string   `yaml:"restart" json:"restart"`
	CPU         float64  `yaml:"cpus" json:"cpus"`
	Memory      string   `yaml:"mem_limit" json:"mem_limit"`
	Pids        int      `yaml:"pids_limit" json:"pids_limit"`
	Logging     any      `yaml:"-" json:"logging"`
	Security    []string `yaml:"-" json:"security_opt"`
}
type Health struct {
	Test     any    `yaml:"test" json:"test"`
	Interval string `yaml:"interval" json:"interval,omitempty"`
	Timeout  string `yaml:"timeout" json:"timeout,omitempty"`
	Start    string `yaml:"start_period" json:"start_period,omitempty"`
	Retries  int    `yaml:"retries" json:"retries,omitempty"`
}
type Plan struct {
	Version  string                    `yaml:"version" json:"-"`
	Services map[string]*Service       `yaml:"services" json:"services"`
	Volumes  map[string]map[string]any `yaml:"volumes" json:"volumes,omitempty"`
}
type Release struct {
	Review    *ReviewInfo `json:",omitempty"`
	ID        string
	Options   Options
	Plan      Plan
	Order     []string
	HostPort  int
	Created   time.Time
	Images    map[string]string
	Databases map[string]string
}

func splitList(v string) []string {
	return strings.FieldsFunc(v, func(c rune) bool { return c == ',' || c == ' ' || c == '\n' })
}
func decodePlan(data []byte, p *Plan) error {
	if len(data) > 256<<10 {
		return errors.New("Compose file exceeds 256 KiB")
	}
	var tree yaml.Node
	if yaml.Unmarshal(data, &tree) != nil {
		return errors.New("invalid Compose YAML")
	}
	if len(tree.Content) > 0 && tree.Content[0].Kind == yaml.MappingNode {
		fields := tree.Content[0].Content
		for i := 0; i < len(fields); i += 2 {
			if fields[i].Value == "name" {
				return errors.New("Remove the top-level name: field from the Compose file and validate again. DeployCP assigns the project name.")
			}
		}
	}
	var check func(*yaml.Node, int, bool) bool
	check = func(n *yaml.Node, depth int, env bool) bool {
		if !env && strings.Contains(n.Value, "${") {
			return false
		}
		if depth > 18 || n.Kind == yaml.AliasNode || n.Anchor != "" || n.Tag == "!!merge" || n.Style&yaml.TaggedStyle != 0 {
			return false
		}
		for i, v := range n.Content {
			isEnv := depth == 3 && n.Kind == yaml.MappingNode && i%2 == 1 && n.Content[i-1].Value == "environment"
			if !check(v, depth+1, env || isEnv) {
				return false
			}
		}
		return true
	}
	if !check(&tree, 0, false) {
		return errors.New("use substitutions only in environment values and remove YAML anchors, aliases or tags")
	}
	d := yaml.NewDecoder(bytes.NewReader(data))
	d.KnownFields(true)
	if err := d.Decode(p); err != nil {
		field := regexp.MustCompile(`field ([a-zA-Z_][a-zA-Z0-9_-]{0,48}) not found`).FindStringSubmatch(err.Error())
		if len(field) > 1 {
			return fmt.Errorf("unsupported Compose field %s", field[1])
		}
		return errors.New("use supported Compose service fields and short port and volume syntax")
	}
	if d.Decode(&tree) != io.EOF {
		return errors.New("provide one Compose document")
	}
	return nil
}
func validImage(s string) bool {
	return len(s) < 255 && imageName.MatchString(s) && !strings.Contains(s, "..") && !strings.HasPrefix(s, "dcp-local/")
}
func deps(s *Service) ([]string, error) {
	var out []string
	switch v := s.Depends.(type) {
	case nil:
	case []any:
		for _, k := range v {
			str, ok := k.(string)
			if !ok {
				return nil, invalid
			}
			out = append(out, str)
		}
	case map[string]any:
		for k, opts := range v {
			m, ok := opts.(map[string]any)
			if !ok || len(m) != 1 {
				return nil, invalid
			}
			switch m["condition"] {
			case "service_started", "service_healthy", "service_completed_successfully":
			default:
				return nil, invalid
			}
			out = append(out, k)
		}
	default:
		return nil, invalid
	}
	sort.Strings(out)
	return out, nil
}
func (p Plan) order() ([]string, error) {
	var order []string
	seen := map[string]int{}
	var visit func(string) error
	visit = func(k string) error {
		s := p.Services[k]
		if s == nil || seen[k] == 1 {
			return errors.New("missing or circular Compose dependency")
		}
		if seen[k] == 2 {
			return nil
		}
		seen[k] = 1
		names, e := deps(s)
		if e != nil {
			return errors.New("unsupported depends_on condition")
		}
		for _, n := range names {
			if e = visit(n); e != nil {
				return e
			}
		}
		seen[k] = 2
		order = append(order, k)
		return nil
	}
	var keys []string
	for k := range p.Services {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		if e := visit(k); e != nil {
			return nil, e
		}
	}
	return order, nil
}
func envMap(raw any, vars, overrides map[string]string) (map[string]string, error) {
	m := map[string]string{}
	size := 0
	put := func(k, v string) error {
		if !envKey.MatchString(k) || strings.ContainsAny(v, "\x00\r\n") {
			return errors.New("use one KEY=value per line")
		}
		if _, exists := m[k]; exists {
			return fmt.Errorf("duplicate environment variable %s", k)
		}
		if strings.Contains(v, "${") {
			var rendered strings.Builder
			for {
				left, rest, ok := strings.Cut(v, "${")
				rendered.WriteString(left)
				if !ok {
					break
				}
				key, tail, closed := strings.Cut(rest, "}")
				if !closed || !envKey.MatchString(key) {
					return errors.New("use ${NAME} in Compose environment values")
				}
				value, found := vars[key]
				if !found {
					return fmt.Errorf("missing Compose variable %s", key)
				}
				if rendered.Len()+len(value) > 65536 {
					return errors.New("expanded environment value exceeds 64 KiB")
				}
				rendered.WriteString(value)
				v = tail
			}
			v = rendered.String()
		}
		if len(v) > 65536 {
			return errors.New("environment value exceeds 64 KiB")
		}
		size += len(k) + len(v)
		if size > 256<<10 {
			return errors.New("service environment exceeds 256 KiB")
		}
		m[k] = v
		return nil
	}
	var lines []string
	switch v := raw.(type) {
	case map[string]any:
		for k, x := range v {
			switch x.(type) {
			case string, bool, int, float64:
			default:
				return nil, invalid
			}
			if e := put(k, fmt.Sprint(x)); e != nil {
				return nil, e
			}
		}
	case []any:
		for _, x := range v {
			str, ok := x.(string)
			if !ok {
				return nil, invalid
			}
			lines = append(lines, str)
		}
	case nil:
	default:
		return nil, invalid
	}
	for _, l := range lines {
		if strings.TrimSpace(l) == "" {
			continue
		}
		k, v, ok := strings.Cut(l, "=")
		if !ok {
			return nil, errors.New("use one KEY=value per line")
		}
		if err := put(k, v); err != nil {
			return nil, err
		}
	}
	maps.Copy(m, overrides)
	return m, nil
}
func parsePort(s string) (int, error) {
	_, tail, _ := strings.Cut(s, ":")
	if tail != "" {
		s = tail
	}
	port, e := strconv.Atoi(strings.TrimSuffix(s, "/tcp"))
	if e != nil || port < 1 || port > 65535 {
		return 0, errors.New("use one TCP container port")
	}
	return port, nil
}

// Reject oversized inputs before allocating them. A snapshot can be 1 GiB.
func readConfig(path string, limit int64) ([]byte, error) {
	f, e := os.Open(path)
	if e != nil {
		return nil, e
	}
	defer f.Close()
	data, e := io.ReadAll(io.LimitReader(f, limit+1))
	if e != nil || int64(len(data)) > limit {
		return nil, invalid
	}
	return data, nil
}
func compile(dir, project, id string, o Options) (Release, error) {
	r := Release{ID: id, Created: time.Now().UTC()}
	if e := o.check(); e != nil {
		return r, e
	}
	if o.File == "" {
		var matches []string
		for _, n := range Names {
			if st, e := os.Lstat(filepath.Join(dir, n)); e == nil && st.Mode().IsRegular() {
				matches = append(matches, n)
			}
		}
		if len(matches) == 0 {
			return r, errors.New("no Compose file or Dockerfile found in the selected project directory")
		}
		// A Dockerfile often supplies the build for the Compose project.
		if len(matches) > 1 {
			matches = slices.DeleteFunc(matches, func(n string) bool { return n == "Dockerfile" })
		}
		if len(matches) > 1 {
			return r, errors.New("multiple Compose files found. Choose a file under Source")
		}
		o.File = matches[0]
	}
	p := Plan{}
	if o.File == "Dockerfile" || o.File == "image" {
		if o.Vars != "" {
			return r, errors.New("use service overrides for a Dockerfile or image. Shared variables require a Compose file")
		}
		o.Primary = "web"
		s := &Service{Image: o.Image}
		if o.File == "Dockerfile" {
			s.Build = "."
			b, e := readConfig(filepath.Join(dir, "Dockerfile"), 1<<20)
			if e != nil || len(b) > 1<<20 {
				return r, errors.New("missing or oversized Dockerfile")
			}
			if o.Port == 0 {
				m := regexp.MustCompile(`(?im)^\s*EXPOSE\s+([0-9]+)(?:/tcp)?\s*$`).FindAllSubmatch(b, 2)
				if len(m) == 1 {
					o.Port, _ = strconv.Atoi(string(m[0][1]))
				}
			}
		}
		if o.Storage != "" {
			p.Volumes = map[string]map[string]any{"data": {}}
			s.Volumes = []string{"data:" + o.Storage}
		}
		p.Services = map[string]*Service{"web": s}
	} else {
		if o.Storage != "" {
			return r, errors.New("declare named storage in Compose")
		}
		b, e := readConfig(filepath.Join(dir, o.File), 256<<10)
		if e != nil {
			return r, errors.New("missing Compose file or larger than 256 KiB")
		}
		if e = decodePlan(b, &p); e != nil {
			return r, e
		}
	}
	if len(p.Services) < 1 || len(p.Services) > 24 || len(p.Volumes) > 32 {
		return r, errors.New("use 1–24 services and up to 32 named volumes")
	}
	for name, v := range p.Volumes {
		if !serviceName.MatchString(name) || len(v) > 0 {
			return r, errors.New("use project-local named volumes without driver options")
		}
	}
	order, e := p.order()
	if e != nil {
		return r, e
	}
	if len(order) == 1 && o.Primary == "" {
		o.Primary = order[0]
	}
	if o.Primary == "" {
		// Only infer an unambiguous web endpoint. Never guess from a database port.
		var candidates []string
		for _, name := range order {
			svc := p.Services[name]
			if svc == nil || databaseImage(svc.Image) != "" || slices.Contains(splitList(o.Jobs), name) || slices.Contains(splitList(o.Optional), name) {
				continue
			}
			ports := svc.Ports
			if len(ports) == 0 {
				ports = svc.Expose
			}
			if len(ports) != 1 {
				continue
			}
			port, err := parsePort(ports[0])
			if err == nil && slices.Contains([]int{80, 3000, 5000, 8000, 8080, 8081}, port) && slices.Contains([]string{"nginx", "web", "http", "proxy", "frontend", "app", "api"}, name) {
				candidates = append(candidates, name)
			}
		}
		if len(candidates) == 1 {
			o.Primary = candidates[0]
		}
	}
	if p.Services[o.Primary] == nil {
		return r, fmt.Errorf("choose the primary service from %s", strings.Join(order, ", "))
	}
	for _, n := range append(splitList(o.Optional), splitList(o.Jobs)...) {
		if p.Services[n] == nil || n == o.Primary {
			return r, errors.New("optional services and jobs must name secondary services")
		}
	}
	vars, overrides, e := panelEnv(o, p.Services)
	if e != nil {
		return r, e
	}
	r.Databases = map[string]string{}
	usedVolumes := map[string]bool{}
	for name, s := range p.Services {
		if !serviceName.MatchString(name) {
			return r, errors.New("use lowercase service names without dots")
		}

		if s.Build != nil {
			ctx, ok := s.Build.(string)
			if opts, yes := s.Build.(map[string]any); yes && (len(opts) == 1 || len(opts) == 2 && opts["dockerfile"] == "Dockerfile") {
				ctx, ok = opts["context"].(string)
			}
			// Accept the common ./api/ spelling without cleaning away traversal.
			ctx = strings.TrimPrefix(strings.TrimSuffix(ctx, "/"), "./")
			if !ok || ctx != "." && (!filepath.IsLocal(ctx) || filepath.Clean(ctx) != ctx || strings.ContainsAny(ctx, "$:\\~")) {
				return r, errors.New("build must use a local project directory")
			}
			if st, e := os.Lstat(filepath.Join(dir, ctx, "Dockerfile")); e != nil || !st.Mode().IsRegular() || st.Size() > 1<<20 {
				return r, errors.New("missing Dockerfile in build directory")
			}
			s.Build = ctx
			s.Image = "dcp-local/" + project + "-" + name + ":" + id
		} else if !validImage(s.Image) {
			return r, fmt.Errorf("invalid image for %s", name)
		} else if engine := databaseImage(s.Image); engine != "" {
			if name == o.Primary {
				return r, errors.New("choose an HTTP application as primary and keep database services internal")
			}
			if !slices.Contains(splitList(o.Jobs), name) {
				r.Databases[name] = engine
			}
		}
		for _, v := range s.Volumes {
			key, target, ok := strings.Cut(v, ":")
			usedVolumes[key] = true
			_, exists := p.Volumes[key]
			if !ok || !exists || !volumeTarget.MatchString(target) || filepath.Clean(target) != target || target == "/" {
				return r, errors.New("only named volumes mounted at absolute container paths are supported")
			}
		}
		if len(s.Ports) > 0 && (name != o.Primary || len(s.Ports) > 1) {
			return r, errors.New("remove secondary host ports and use internal services by name")
		}
		if len(s.Ports) > 0 {
			if _, err := parsePort(s.Ports[0]); err != nil {
				return r, err
			}
		}
		if name == o.Primary && o.Port == 0 {
			ports := s.Ports
			if len(ports) == 0 {
				ports = s.Expose
			}
			if len(ports) == 1 {
				o.Port, e = parsePort(ports[0])
				if e != nil {
					return r, e
				}
			}
		}
		s.Ports = nil
		s.Environment, e = envMap(s.Environment, vars, overrides[name])
		if e != nil {
			return r, e
		}
		if s.CPU == 0 {
			s.CPU = o.CPU
		}
		if s.Pids == 0 {
			s.Pids = o.Pids
		}
		if s.Memory == "" {
			s.Memory = strconv.Itoa(o.Memory) + "m"
		}
		if math.IsNaN(s.CPU) || s.CPU < 0.1 || s.CPU > o.CPU || s.Pids < 16 || s.Pids > o.Pids || memoryMiB(s.Memory, o.Memory) == 0 {
			return r, errors.New("service limits exceed the configured maximum or use unsupported memory units")
		}
		if s.Restart == "" {
			s.Restart = o.Restart
		}
		if slices.Contains(splitList(o.Jobs), name) {
			s.Restart = "no"
		}
		if !slices.Contains([]string{"no", "always", "unless-stopped", "on-failure"}, s.Restart) {
			return r, errors.New("invalid restart policy")
		}
		s.Security = []string{"no-new-privileges:true"}
		size, count := o.LogSize, o.LogFiles
		if size == 0 {
			size = 10
		}
		if count == 0 {
			count = 3
		}
		s.Logging = map[string]any{"driver": "local", "options": map[string]string{"max-size": strconv.Itoa(size) + "m", "max-file": strconv.Itoa(count)}}
	}
	if len(usedVolumes) != len(p.Volumes) {
		return r, errors.New("remove unused named volumes before deployment")
	}
	if o.Port < 1 || o.Port > 65535 {
		return r, errors.New("specify the HTTP container port")
	}
	if o.Recover && len(p.Services[o.Primary].Volumes) > 0 {
		return r, errors.New("automatic recovery requires a stateless HTTP service")
	}
	if o.ClearEnv && (o.Env != "" || o.Vars != "") {
		return r, errors.New("choose either clear or replace variables")
	}
	r.Plan = p
	r.Options = o
	r.Order = order
	return r, nil
}
func memoryMiB(v string, max int) int {
	v = strings.ToLower(v)
	if len(v) < 2 {
		return 0
	}
	n, e := strconv.Atoi(v[:len(v)-1])
	if e != nil || n < 1 || n > max {
		return 0
	}
	switch {
	case v[len(v)-1] == 'm' && n >= 16:
		return n
	case v[len(v)-1] == 'g' && n <= max/1024:
		return n * 1024
	}
	return 0
}

// Compose interpolates even JSON string values. All environment data is literal.
func (r Release) config() ([]byte, error) { return r.configWithZone("", nil) }
func (r Release) configWithZone(zone string, inherit []string) ([]byte, error) {
	p := r.Plan
	web := *p.Services[r.Options.Primary]
	p.Services = maps.Clone(p.Services)
	web.Ports = []string{fmt.Sprintf("127.0.0.1:%d:%d", r.HostPort, r.Options.Port)}
	p.Services[r.Options.Primary] = &web
	if zone != "" {
		for key, svc := range p.Services {
			if !slices.Contains(inherit, r.Images[key]) {
				continue
			}
			copy := *svc
			// Newly compiled plans have string maps, saved JSON plans have any maps.
			env := map[string]any{"TZ": zone}
			switch values := svc.Environment.(type) {
			case map[string]string:
				for k, v := range values {
					env[k] = v
				}
			case map[string]any:
				maps.Copy(env, values)
			case nil:
			default:
				continue
			}
			copy.Environment = env
			p.Services[key] = &copy
		}
	}

	b, e := json.Marshal(p)
	return bytes.ReplaceAll(b, []byte("$"), []byte("$$")), e
}
