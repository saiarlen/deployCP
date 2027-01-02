package containers

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"deploycp/internal/utils"
)

func (r Release) job(k string) bool      { return slices.Contains(splitList(r.Options.Jobs), k) }
func (r Release) required(k string) bool { return !slices.Contains(splitList(r.Options.Optional), k) }
func (r Release) blockers(name string, stopped []string) []string {
	var out []string
	for _, k := range r.Order {
		ds, _ := deps(r.Plan.Services[k])
		if !slices.Contains(stopped, k) && slices.ContainsFunc(ds, func(d string) bool { return d == name || slices.Contains(out, d) }) {
			out = append(out, k)
		}
	}
	return out
}
func (p *project) event(msg string) {
	p.state.Events = append([]string{time.Now().UTC().Format(time.RFC3339) + " " + msg}, p.state.Events...)
	p.state.Events = p.state.Events[:min(20, len(p.state.Events))]
}
func (p *project) phase(label string) { _ = atomic(p.root+"/phase", []byte(label)) }
func (p *project) update(r Release, req Request) error {
	name, op := req.Service, req.Action
	if name != "" && (r.Plan.Services[name] == nil || r.job(name)) {
		return invalid
	}
	if op == "stop" && name != "" && !req.Confirm {
		if users := r.blockers(name, p.state.Stopped); len(users) > 0 {
			return fmt.Errorf("required by %s. Stop dependents first or confirm the override", strings.Join(users, ", "))
		}
	}
	if name == "" && op == "stop" {
		if e := p.compose(r, "stop", "--timeout", "30"); e != nil {
			return e
		}
		p.state.Stopped = slices.DeleteFunc(slices.Clone(r.Order), r.job)
		return p.save()
	}
	if op == "restart" && name == "" {
		var running []string
		for _, k := range r.Order {
			if !slices.Contains(p.state.Stopped, k) && !r.job(k) {
				running = append(running, k)
			}
		}
		if len(running) == 0 {
			return errors.New("no enabled services to restart")
		}
		return p.compose(r, append([]string{"restart", "--no-deps"}, running...)...)
	}
	if name == "" && op == "start" {
		if e := p.reinstate(nil); e != nil {
			return e
		}
		p.state.Stopped = nil
		return p.save()
	}
	if name == "" {
		return invalid
	}
	if op != "stop" {
		ds, _ := deps(r.Plan.Services[name])
		for _, d := range ds {
			if slices.Contains(p.state.Stopped, d) {
				return fmt.Errorf("start dependency %s first", d)
			}
		}
	}
	args := []string{op, name}
	if op == "recreate" {
		args = []string{"up", "-d", "--no-deps", "--force-recreate", "--no-build", "--pull", "never", name}
	}
	if op == "start" {
		args = []string{"up", "-d", "--no-deps", "--no-build", "--pull", "never", name}
	}
	if op == "restart" {
		args = []string{"restart", "--no-deps", name}
	}
	if e := p.compose(r, args...); e != nil {
		return e
	}
	p.state.Stopped = slices.DeleteFunc(p.state.Stopped, func(k string) bool { return k == name })
	if op == "stop" {
		p.state.Stopped = append(p.state.Stopped, name)
	}
	return p.save()
}

func (p *project) pin(r *Release) error {
	r.Images = map[string]string{}
	for _, k := range r.Order {
		s := r.Plan.Services[k]
		if s.Build != nil {
			p.phase("Building " + k)
			if e := p.compose(*r, "build", k); e != nil {
				return e
			}
			s.Build = nil
		} else {
			p.phase("Checking image for " + k)
			if _, e := p.output("image", "inspect", "--format", "{{.Id}}", s.Image); e != nil {
				if _, e = p.output("pull", s.Image); e != nil {
					return fmt.Errorf("could not pull the image for %s", k)
				}
			}
		}
		id, e := p.output("image", "inspect", "--format", "{{.Id}}", s.Image)
		if e != nil || !strings.HasPrefix(id, "sha256:") {
			return errors.New("cannot pin image")
		}
		tag := "dcp-local/" + p.name + "-" + k + ":" + r.ID
		volumes, e := p.output("image", "inspect", "--format", "{{json .Config.Volumes}}", id)
		var paths map[string]any
		if e != nil || json.Unmarshal([]byte(volumes), &paths) != nil {
			return errors.New("image storage unknown")
		}
		for path := range paths {
			if !slices.ContainsFunc(s.Volumes, func(v string) bool { return strings.HasSuffix(v, ":"+path) }) {
				return fmt.Errorf("declare a named volume for every data directory of %s", k)
			}
		}
		if s.Image != tag {
			if _, e = p.output("image", "tag", id, tag); e != nil {
				return e
			}
		}
		s.Image = tag
		r.Images[k] = id
	}
	return nil
}
func (r Release) wanted(stopped []string) []string {
	var names []string
	for _, name := range r.Order {
		if !r.job(name) && !slices.Contains(stopped, name) {
			names = append(names, name)
		}
	}
	return names
}

func (p *project) activate(r Release) error {
	p.phase("Starting services")
	target := r
	args := []string{"up", "-d", "--no-build", "--pull", "never", "--remove-orphans"}
	// A previously committed release has already run its one-time jobs.
	// Do not replay migrations on a rollback, redeploy or data restore.
	if p.state.Restoring != "" || slices.Contains(p.state.History, r.ID) {
		names := r.wanted(p.state.Stopped)
		if len(names) == 0 {
			return nil
		}
		if r.Options.Jobs != "" {
			// Do not leave a completed container from another revision in the
			// project. Compose removes it as an orphan of this replay-only plan.
			target.Plan.Services = make(map[string]*Service)
			for _, name := range r.wanted(nil) {
				svc := *r.Plan.Services[name]
				svc.Depends = nil
				target.Plan.Services[name] = &svc
			}
		}
		args = append(append(args, "--no-deps"), names...)
	}
	if e := p.compose(target, args...); e != nil {
		return e
	}
	if p.state.Restoring != "" && slices.ContainsFunc(p.state.Stopped, r.required) {
		return nil
	}
	return p.waitReady(r)
}

func (p *project) waitReady(r Release) error {
	p.phase("Checking application health")
	deadline := time.Now().Add(time.Duration(max(15, r.Options.Grace)) * time.Second)
	for {
		summary, e := p.status(r, false, false)
		if e != nil {
			return e
		}
		if summary.Status == "Healthy" || summary.Status == "Running" || summary.Status == "Degraded" && summary.Port > 0 {
			return nil
		}
		if time.Now().After(deadline) {
			return errors.New("application failed its readiness checks")
		}
		select {
		case <-p.ctx.Done():
			return p.ctx.Err()
		case <-time.After(time.Second):
		}
	}
}

// Match the registered project before Compose may replace or remove containers.
// An empty registry never authorizes adopting a pre-existing project.
func (p *project) current() (map[string]inspected, error) {
	var r Release
	var err error
	if p.state.Active != "" {
		r, err = p.load(p.state.Active)
		if err != nil {
			return nil, err
		}
	}
	objects, err := p.inventory(r, false)
	if err != nil {
		return nil, err
	}
	for name, obj := range objects {
		if err = p.verify(r, name, obj); err != nil {
			return nil, err
		}
	}
	return objects, nil
}

func (p *project) unchanged(before map[string]inspected) bool {
	after, err := p.current()
	if err != nil || len(after) != len(before) {
		return false
	}
	for k, old := range before {
		now := after[k]
		if old.ID != now.ID || old.State.Status != now.State.Status || old.State.StartedAt != now.State.StartedAt {
			return false
		}
	}
	return true
}
func (p *project) deploy(id string, rollback bool) error {
	if rollback && !slices.Contains(p.state.History, id) || !rollback && id != p.state.Pending {
		return errors.New("validate this revision before deploying")
	}
	r, e := p.load(id)
	if e != nil {
		return e
	}
	if !rollback && r.Review != nil && r.Review.Base != p.state.Active {
		return errors.New("the live release changed. Review the latest files again")
	}
	return p.deployRelease(r)
}

// A rebuild uses a fresh copy of the active release. Only a deployment of
// the reviewed snapshot itself may consume the pending approval.
func (p *project) deployRelease(r Release) error {
	id := r.ID
	before, e := p.current()
	if e != nil {
		return e
	}
	if len(r.Images) == 0 {
		if slices.Contains(p.state.History, id) {
			return errors.New("pinned images missing from deployment record")
		}
		if e = p.pin(&r); e != nil {
			return e
		}
		if e = p.store(r); e != nil {
			return e
		}
	}
	for k := range r.Plan.Volumes {
		if !slices.Contains(p.state.Volumes, k) {
			p.state.Volumes = append(p.state.Volumes, k)
		}
	}
	p.state.Interrupted = id
	if e = p.save(); e != nil {
		return e
	}
	stopped := p.state.Stopped
	p.state.Stopped = nil
	if e = p.activate(r); e != nil {
		p.event("Failed deployment " + id)
		if p.unchanged(before) {
			p.state.Interrupted = ""
		} else if e2 := p.compose(r, "down", "--remove-orphans"); e2 == nil {
			p.state.Interrupted = ""
			if p.state.Active != "" {
				if err := p.reinstate(stopped); err != nil {
					p.state.Stopped = stopped
					p.state.Interrupted = id
					_ = p.save()
					return errors.New("deployment and recovery failed. Check volumes before retrying")
				}
			}
		}
		p.state.Stopped = stopped
		_ = p.save()
		return e
	}
	p.state.Active = id
	p.state.Interrupted = ""
	if p.state.Pending == id {
		p.state.Pending = ""
	}
	return p.remember(id)
}
func (p *project) remember(id string) error {
	list := append([]string{id}, slices.DeleteFunc(p.state.History, func(item string) bool { return item == id })...)
	p.state.History = list[:min(3, len(list))]
	if e := p.save(); e != nil {
		return e
	}
	for _, old := range list[len(p.state.History):] {
		p.discard(old)
	}
	return nil
}
func (p *project) reinstate(stopped []string) error {
	r, e := p.load(p.state.Active)
	if e != nil {
		return e
	}
	wanted := r.wanted(stopped)
	if len(wanted) == 0 {
		return nil
	}
	return p.compose(r, append([]string{"up", "-d", "--no-deps", "--no-build", "--pull", "never"}, wanted...)...)
}

// Check the entire set before stopping the deployment and again under
// the purge lock. A stopped foreign container can still hold a volume.
func (p *project) purgeVolumes() ([]string, error) {
	if p.state.Interrupted != "" || p.state.Restoring != "" {
		return nil, errors.New("resolve the interrupted operation first")
	}
	objects, err := p.current()
	if err != nil {
		return nil, err
	}
	var volumes []string
	for _, key := range p.state.Volumes {
		if !serviceName.MatchString(key) {
			return nil, invalid
		}
		name := p.name + "_" + key
		found, e := p.output("volume", "ls", "--format", "{{.Name}}", "--filter", "name=^"+name+"$")
		if e != nil {
			return nil, e
		}
		if found == "" {
			continue
		}
		if found != name || slices.Contains(volumes, name) {
			return nil, errors.New("ambiguous volume identity")
		}
		label, e := p.output("volume", "inspect", "--format", `{{index .Labels "com.docker.compose.project"}}`, name)
		if e != nil || label != p.name {
			return nil, errors.New("volume identity unavailable")
		}
		users, e := p.output("ps", "-aq", "--no-trunc", "--filter", "volume="+name)
		if e != nil {
			return nil, e
		}
		for _, id := range strings.Fields(users) {
			owned := false
			for _, obj := range objects {
				if obj.ID == id {
					owned = true
					break
				}
			}
			if !owned {
				return nil, errors.New("volume is still attached to another container")
			}
		}
		volumes = append(volumes, name)
	}
	return volumes, nil
}

func (p *project) action(req Request, src io.Reader) error {
	id := p.state.Active
	switch req.Action {
	case "validate":
		if req.Revision != "" && req.Revision != id && !(id == "" && req.Revision == "new") {
			return errors.New("the live release changed. Refresh before reviewing")
		}
		return p.stage(req.Options, src)
	case "deploy", "rollback":
		return p.deploy(req.Revision, req.Action == "rollback")
	case "restore":
		return p.restore(req.Revision)
	case "forget":
		if req.Revision == p.state.Exported || !slices.Contains(p.state.Backups, req.Revision) {
			return invalid
		}
		p.state.Backups = slices.DeleteFunc(p.state.Backups, func(id string) bool { return id == req.Revision })
		if e := p.save(); e != nil {
			return e
		}
		return os.RemoveAll(p.root + "/backups/" + req.Revision)
	case "purge":
		if id != "" || p.state.Interrupted != "" {
			return errors.New("remove the deployment before purging data")
		}
		volumes, err := p.purgeVolumes()
		if err != nil {
			return err
		}
		for _, name := range volumes {
			if _, e := p.output("volume", "rm", name); e != nil {
				return e
			}
		}
		for _, key := range append(slices.Clone(p.state.History), p.state.Pending) {
			p.untag(key)
		}
		return os.RemoveAll(p.root)
	case "resume":
		if p.state.Restoring != "" {
			return errors.New("restore was interrupted. Select a backup and repeat the restore")
		}
		if p.state.Interrupted == "" {
			if _, e := p.current(); e != nil {
				return e
			}
		} else {
			r, e := p.load(p.state.Interrupted)
			if e != nil {
				return e
			}
			if e = p.compose(r, "down", "--remove-orphans"); e != nil {
				return e
			}
			p.state.Interrupted = ""
		}
		if id == "" {
			return p.save()
		}
		if err := p.reinstate(p.state.Stopped); err != nil {
			p.state.Interrupted = id
			return err
		}
		return p.save()
	}
	r, e := p.load(id)
	if e != nil {
		return e
	}
	if _, err := p.current(); err != nil {
		return err
	}
	switch req.Action {
	case "recover":
		if !r.Options.Recover || len(r.Plan.Services[r.Options.Primary].Volumes) > 0 || time.Since(p.state.LastRestart) < 15*time.Minute {
			return invalid
		}
		s, e := p.status(r, false, false)
		if e != nil || s.Status != "Unhealthy" {
			return invalid
		}
		for _, row := range s.Rows {
			if row.Job && (row.State == "completed" || row.State == "skipped") {
				continue
			}
			if !row.Desired || row.Required && row.Name != s.Primary && (row.State != "running" || row.Health == "unhealthy" || row.Health == "starting") {
				return invalid
			}
			if row.Name == s.Primary && row.State != "running" {
				return invalid
			}
		}
		p.state.LastRestart = time.Now()
		if e = p.save(); e != nil {
			return e
		}
		return p.update(r, Request{Action: "restart", Service: s.Primary})
	case "backup", "export":
		return p.backup(r, req.Action)
	case "remove":
		if e = p.compose(r, "down", "--remove-orphans"); e != nil {
			return e
		}
		p.state.Active = ""
		p.state.Stopped = nil
		return nil
	case "start", "stop", "restart", "recreate":
		return p.update(r, req)
	case "redeploy":
		return p.deploy(id, true)
	case "rebuild", "pull":
		next := newID()
		if e = os.CopyFS(p.root+"/"+next, os.DirFS(p.root+"/"+id)); e != nil {
			p.discard(next)
			return e
		}
		clone, e := compile(p.root+"/"+next, p.name, next, r.Options)
		if e != nil {
			p.discard(next)
			return e
		}
		clone.HostPort = r.HostPort
		if req.Action == "pull" {
			for _, k := range clone.Order {
				s := clone.Plan.Services[k]
				if s.Build == nil {
					if _, e = p.output("pull", s.Image); e != nil {
						p.discard(next)
						return e
					}
				}
			}
			p.discard(next)
			return nil
		}
		if e = p.store(clone); e != nil {
			p.discard(next)
			return e
		}
		if e = p.deployRelease(clone); e != nil && p.state.Interrupted != next {
			p.discard(next)
		}
		return e
	}
	return invalid
}
func probe(ctx context.Context, r Release) bool {
	method, path := http.MethodGet, r.Options.Path
	if path == "" {
		method, path = http.MethodHead, "/"
	}
	ctx, cancel := context.WithTimeout(ctx, time.Duration(r.Options.Timeout)*time.Second)
	defer cancel()
	req, e := http.NewRequestWithContext(ctx, method, fmt.Sprintf("http://127.0.0.1:%d%s", r.HostPort, path), nil)
	if e != nil {
		return false
	}
	tr := &http.Transport{DisableKeepAlives: true}
	res, e := tr.RoundTrip(req)
	if e != nil {
		return false
	}
	res.Body.Close()
	// With no explicit path, check HTTP reachability only. Authenticated
	// applications and APIs can legitimately reject HEAD or redirect it.
	if r.Options.Path == "" {
		return res.StatusCode >= 200 && res.StatusCode < 500
	}
	return res.StatusCode >= 200 && res.StatusCode < 300
}
func (p *project) status(r Release, stats, size bool) (Summary, error) {
	return p.serviceState(r, stats, size, true)
}
func (p *project) serviceState(r Release, stats, size, healthCheck bool) (Summary, error) {
	objs, e := p.inventory(r, size)
	if e != nil {
		return Summary{}, e
	}
	s := Summary{Active: r.ID, Primary: r.Options.Primary, File: r.Options.File, Target: r.Options.Port, Options: r.Options, Status: "Healthy"}
	s.publicOptions(r.Options)
	var ids []string
	down, degraded, unverified, starting := false, false, false, false
	for _, k := range r.Order {
		c := objs[k]
		row := Row{TCPPorts: tcpPorts(r, k, c), Name: k, Engine: r.Databases[k], Image: r.Plan.Services[k].Image, State: "missing", Health: "not configured", Desired: !slices.Contains(p.state.Stopped, k), Required: r.required(k), Job: r.job(k)}
		if c.ID != "" {
			if e = p.verify(r, k, c); e != nil {
				return Summary{}, e
			}
			row.ID = c.ID
			row.State = c.State.Status
			row.Started = c.State.StartedAt
			row.OOM = c.State.OOMKilled
			row.Restarts = c.RestartCount
			if row.State == "running" {
				ids = append(ids, c.ID)
			} else {
				row.Exit = strconv.Itoa(c.State.ExitCode)
			}
			if size {
				row.Size = strconv.FormatInt(c.SizeRw, 10)
			}
			if c.State.Health != nil {
				row.Health = c.State.Health.Status
			}
		}
		switch {
		case row.Job && (row.State == "missing" || row.State == "created") && (slices.Contains(p.state.History, r.ID) || p.state.Restoring != ""):
			row.State = "skipped"
			row.Health = "previous release"
		case row.Job && row.State == "running":
			if row.Required {
				starting = true
			} else {
				degraded = true
			}
		case row.Job && row.State == "exited" && row.Exit == "0":
			row.State = "completed"
		case !row.Desired:
			if row.Required {
				down = true
			} else {
				degraded = true
			}
		case row.State != "running" || row.Health == "unhealthy":
			if row.Required {
				down = true
			} else {
				degraded = true
			}
		case row.Health == "starting":
			if row.Required {
				starting = true
			} else {
				degraded = true
			}
		case row.Health == "not configured" && row.Required && (k != r.Options.Primary || r.Options.Path == ""):
			unverified = true
		}
		s.Rows = append(s.Rows, row)
	}
	if len(ids) > 0 && stats {
		p.stats(s.Rows, ids)
	}
	switch {
	case slices.Contains(p.state.Stopped, r.Options.Primary):
		s.Status = "Stopped"
	case down:
		s.Status = "Unhealthy"
	case starting:
		s.Status = "Starting"
	case !healthCheck:
		// Log readers must not generate application requests or interfere with
		// HTTP access logs. Ownership and resource verification still run above.
		s.Status = "Running"
	case !probe(p.ctx, r):
		s.Status = "Unhealthy"
	default:
		s.Port = r.HostPort
		if degraded {
			s.Status = "Degraded"
		} else if unverified {
			s.Status = "Running"
		}
	}
	return s, nil
}
func (p *project) stats(rows []Row, ids []string) {
	data, e := p.output(append([]string{"stats", "--no-stream", "--no-trunc", "--format", "{{json .}}"}, ids...)...)
	if e != nil {
		return
	}
	for l := range strings.Lines(data) {
		var v struct{ ID, Container, CPUPerc, MemUsage, MemPerc, NetIO, BlockIO, PIDs string }
		if json.Unmarshal([]byte(l), &v) != nil {
			continue
		}
		for i := range rows {
			row := &rows[i]
			if row.ID != "" && (strings.HasPrefix(v.ID, row.ID) || strings.HasPrefix(v.Container, row.ID)) {
				row.CPU = v.CPUPerc
				row.Memory = v.MemUsage
				row.MemPercent = v.MemPerc
				row.Network = v.NetIO
				row.IO = v.BlockIO
				row.Pids = v.PIDs
			}
		}
	}
}
func (p *project) view(req Request) (Summary, error) { return p.viewLogs(req, nil) }
func (p *project) viewLogs(req Request, out io.Writer) (Summary, error) {
	st := p.state
	s := Summary{Status: "Awaiting deployment"}
	if req.Action == "logs" && req.Service == "" && !req.All {
		b, err := os.ReadFile(p.root + "/operation.log")
		if err != nil && (!os.IsNotExist(err) || req.Download) {
			return s, errors.New("no deployment output available")
		}
		output := maskLog(string(b), nil)
		if req.Since != 0 || req.Until != 0 {
			var filtered strings.Builder
			window := utils.LogWindow{Since: req.Since, Until: req.Until, Zone: "UTC"}
			if err := window.Copy(p.ctx, &filtered, strings.NewReader(output)); err != nil {
				return s, err
			}
			output = filtered.String()
		}
		if req.Download {
			if out == nil {
				return s, errors.New("missing log output")
			}
			_, err := io.WriteString(out, output)
			return s, err
		}
		lines := strings.Split(strings.TrimSpace(output), "\n")
		s.Logs = strings.Join(lines[max(0, len(lines)-req.Lines):], "\n")
		s.Truncated = len(lines) > req.Lines
		s.Active = st.Active
		return s, nil
	}
	if st.Active != "" && st.Interrupted == "" {
		r, e := p.load(st.Active)
		if e != nil {
			return s, e
		}
		s, e = p.serviceState(r, req.Action == "status" || req.Action == "sample" || req.Action == "storage", req.Action == "storage", req.Action != "logs")
		if e != nil {
			return s, e
		}
		if req.Action == "logs" && (req.Service != "" || req.All) {
			if req.Release != "" && req.Release != r.ID {
				return s, errors.New("the live release changed. Refresh the log sources")
			}
			s.Logs, s.Truncated, e = p.containerLogs(r, s.Rows, req, out)
			if e != nil {
				return s, e
			}
		}
	}

	// An unapproved snapshot is never needed for health checks, routing
	// or disaster recovery. Keep the active release usable if it is lost.
	if req.Action == "logs" {
		return Summary{Active: s.Active, Status: s.Status, Logs: s.Logs, Truncated: s.Truncated}, nil
	}
	if st.Pending != "" && req.Action != "sample" && st.Interrupted == "" {
		r, e := p.load(st.Pending)
		if e != nil {
			st.Pending = ""
			st.Events = append([]string{"Pending snapshot unavailable. Validate the source again."}, st.Events...)
		} else {
			s.Review = r.Review
			s.Services = r.Order
			s.PendingKeys = append(variableNames(r.Options.Env), variableNames(r.Options.Vars)...)
			s.Source = filepath.Join(r.Options.Directory, r.Options.File) + " · " + r.Options.Primary + ":" + strconv.Itoa(r.Options.Port)
			if r.Options.File == "image" {
				s.Source = r.Options.Image + " · " + r.Options.Primary + ":" + strconv.Itoa(r.Options.Port)
			}
			if st.Active == "" {
				s.publicOptions(r.Options)
			}
		}
	}
	if st.Interrupted != "" {
		s.Restoring, s.RestoreSafety = st.Restoring, st.RestoreSafety
		s.Active = st.Active
		s.Status = "Interrupted"
		s.Port = 0
	}
	s.Pending = st.Pending
	s.History = st.History
	s.Backups = st.Backups
	s.Exported = st.Exported
	s.Volumes = st.Volumes
	s.Events = st.Events
	return s, nil
}
func (p *project) execute(req Request, src io.Reader) (Summary, error) {
	if req.Action == "engine" {
		return p.engine()
	}
	if err := req.Check(); err != nil {
		return Summary{}, err
	}
	read := slices.Contains([]string{"status", "check", "storage", "logs", "sample", "purge-check"}, req.Action)
	if _, err := os.Stat(p.root + "/state.json"); os.IsNotExist(err) {
		if req.Download {
			return Summary{}, errors.New("no active deployment to download logs from")
		}
		if read {
			return Summary{Status: "Awaiting deployment"}, nil
		}
		if req.Action != "validate" && req.Action != "purge" && req.Action != "resume" {
			return Summary{}, errors.New("validate a snapshot first")
		}
		// The CLI runs in the project directory. Create it before the first
		// engine probe, which runs once below under the project lock.
		if err = os.MkdirAll(p.root, 0700); err != nil {
			return Summary{}, err
		}
	}
	lock, e := os.OpenFile(p.root+"/lock", os.O_CREATE|os.O_RDWR, 0600)
	if e != nil {
		return Summary{}, e
	}
	defer lock.Close()
	mode := syscall.LOCK_EX
	if read && req.Action != "sample" {
		mode = syscall.LOCK_SH
	}
	// A stats sample holds the lock for about a second. Let foreground
	// operations wait briefly for it, without retrying any actual command.
	deadline := time.Now().Add(3 * time.Second)
	for {
		err := syscall.Flock(int(lock.Fd()), mode|syscall.LOCK_NB)
		if err == nil {
			break
		}
		if !errors.Is(err, syscall.EWOULDBLOCK) {
			return Summary{}, errors.New("cannot lock Docker project")
		}
		phase, _ := os.ReadFile(p.root + "/phase")
		if read {
			if req.Download {
				return Summary{}, errors.New("project busy. Retry the log download after deployment")
			}
			progress := Summary{Status: "Busy", Stage: "Working " + string(phase)}
			if req.Action == "check" || req.Action == "logs" && req.Service == "" && !req.All {
				b, _ := os.ReadFile(p.root + "/progress.log")
				progress.Logs = string(b)
			}
			return progress, nil
		}
		if len(phase) != 0 || time.Now().After(deadline) {
			return Summary{}, errors.New("project busy")
		}
		select {
		case <-p.ctx.Done():
			return Summary{}, p.ctx.Err()
		case <-time.After(100 * time.Millisecond):
		}
	}
	// Purge can remove a project while its old lock descriptor is open.
	held, statErr := lock.Stat()
	current, pathErr := os.Lstat(lock.Name())
	if statErr != nil || pathErr != nil || !os.SameFile(held, current) {
		return Summary{}, errors.New("Docker project changed")
	}
	if e = p.open(); e != nil {
		return Summary{}, e
	}
	if req.Action == "database" {
		return p.database(req, src)
	}
	if req.Action == "purge-check" {
		_, err := p.purgeVolumes()
		return Summary{Active: p.state.Active}, err
	}
	if read {
		var writer io.Writer
		if req.Download {
			if !req.Deployment && (p.state.Active == "" || p.state.Interrupted != "") {
				return Summary{}, errors.New("no active deployment to download logs from")
			}
			writer, _ = src.(io.Writer)
		}
		s, err := p.viewLogs(req, writer)
		if req.Action == "sample" {
			if err != nil {
				_ = p.route(Summary{})
			} else {
				err = p.route(s)
			}
		}
		return s, err
	}
	if p.state.Interrupted != "" && req.Action != "resume" && req.Action != "restore" {
		return Summary{}, errors.New("resolve the interrupted operation first")
	}
	defer os.Remove(p.root + "/phase")
	_ = os.Remove(p.root + "/progress.log")
	defer os.Remove(p.root + "/progress.log")
	p.phase(req.Action)
	if _, e = p.engine(); e != nil {
		return Summary{}, e
	}
	if e = atomic(p.root+"/empty.env", nil); e != nil {
		return Summary{}, e
	}
	e = p.action(req, src)
	// Compose can return before dependencies finish starting. Do not report
	// success with no route until the next background health sample.
	if e == nil && p.state.Active != "" {
		switch req.Action {
		case "start", "restart", "recreate", "resume", "recover", "backup", "export":
			var r Release
			r, e = p.load(p.state.Active)
			if e == nil && !slices.ContainsFunc(p.state.Stopped, r.required) {
				e = p.waitReady(r)
			}
		}
	}
	if e == nil && req.Action == "purge" {
		return Summary{Status: "Removed"}, nil
	}
	msg := req.Action + " " + req.Service
	if e != nil {
		msg += " failed"
	} else {
		msg += " completed"
	}
	p.event(msg)
	if err := p.save(); err != nil {
		return Summary{}, err
	}
	s, err := p.view(Request{Action: "check"})
	if err != nil {
		_ = p.route(Summary{})
	}
	if err == nil && req.Action != "validate" && req.Action != "pull" {
		p.phase("Verifying application routing")
		err = p.route(s)
	}
	if e != nil {
		return s, e
	}
	return s, err
}

// Worker runs only after the host helper has dropped all supplementary groups.
func Worker() error {
	if os.Geteuid() == 0 || os.Getenv("HOME") != Home {
		return invalid
	}
	var r Request
	if json.NewDecoder(os.Stdin).Decode(&r) != nil || r.Check() != nil {
		return invalid
	}
	var f *os.File
	if r.TransferPipe() || r.Action == "validate" && r.Options.File != "image" {
		f = os.NewFile(3, "source")
		if f == nil {
			return invalid
		}
		defer f.Close()
	}
	limit := 40 * time.Minute
	switch r.Action {
	case "database":
		limit = 90 * time.Second
	case "status", "check", "logs", "storage", "engine", "sample":
		limit = 24 * time.Second
	}
	if r.Download {
		limit = 90 * time.Second
	}
	ctx, cancel := context.WithTimeout(context.Background(), limit)
	defer cancel()
	name := fmt.Sprintf("dcp-%d", r.ID)
	p := project{ctx: ctx, name: name, root: filepath.Join(Home, "projects", name)}
	p.run = p.cmd
	if r.Action == "engine" {
		p.root = Home
	}
	s, e := p.execute(r, f)
	if e != nil {
		s.Error = e.Error()
		if len(s.Error) > 300 {
			s.Error = "Docker operation failed"
		}
	}
	return json.NewEncoder(os.Stdout).Encode(s)
}
