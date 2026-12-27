package containers

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Stop writers before copying named volumes. Never run uploaded code as
// a backup hook or extract an archive into the host filesystem.
const archiveImage = "busybox:1.37.0"

func (p *project) volume(key, path string, restore bool) error {
	name := p.name + "_" + key
	label, e := p.output("volume", "inspect", "--format", `{{index .Labels "com.docker.compose.project"}}`, name)
	if e != nil || label != p.name {
		return errors.New("volume is missing or not owned by this project")
	}
	users, e := p.output("ps", "-q", "--filter", "volume="+name)
	if e != nil || users != "" {
		return errors.New("volume is in use")
	}
	args := []string{"run", "--rm", "--pull=never", "-i", "--network=none", "--read-only", "--security-opt=no-new-privileges", "--pids-limit=32", "--memory=128m", "--volume"}
	if restore {
		f, e := os.Open(path)
		if e != nil {
			return e
		}
		defer f.Close()
		return p.run(f, nil, append(args, name+":/data", archiveImage, "sh", "-ec", `cd /data && find . -mindepth 1 -maxdepth 1 -exec rm -rf -- {} + && tar xpf -`)...)
	}
	f, e := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if e != nil {
		return e
	}
	defer f.Close()
	if e = p.run(nil, f, append(args, name+":/data:ro", archiveImage, "tar", "cf", "-", "-C", "/data", ".")...); e != nil {
		return e
	}
	return f.Sync()
}
func (p *project) backup(r Release, mode string) (err error) {
	if mode == "backup" && len(p.state.Backups) >= 10 {
		return errors.New("backup limit reached. Remove an older manual backup first")
	}
	id := newID()
	base := filepath.Join(p.root, "backups", id)
	if err = os.MkdirAll(base, 0700); err != nil {
		return err
	}
	defer func() {
		if !slices.Contains(p.state.Backups, id) {
			_ = os.RemoveAll(base)
		}
	}()
	if len(r.Plan.Volumes) > 0 {
		if _, e := p.output("image", "inspect", "--format", "{{.Id}}", archiveImage); e != nil {
			if _, e = p.output("pull", archiveImage); e != nil {
				return errors.New("backup requires the BusyBox 1.37.0 helper image")
			}
		}
	}
	p.phase("Saving deployment and images")
	if err = os.CopyFS(base+"/source", os.DirFS(p.root+"/"+r.ID)); err != nil {
		return err
	}
	b, e := os.ReadFile(p.root + "/" + r.ID + ".enc")
	if e != nil {
		return e
	}
	if e = atomic(base+"/release.enc", b); e != nil {
		return e
	}
	if e = atomic(base+"/version", []byte(r.ID)); e != nil {
		return e
	}
	stopped, e := json.Marshal(p.state.Stopped)
	if e != nil {
		return e
	}
	if e = atomic(base+"/stopped.json", stopped); e != nil {
		return e
	}
	var images []string
	for _, svc := range r.Plan.Services {
		images = append(images, svc.Image)
	}
	if len(r.Plan.Volumes) > 0 {
		images = append(images, archiveImage)
	}
	sort.Strings(images)
	if _, err = p.output(append([]string{"image", "save", "-o", base + "/images.tar"}, images...)...); err != nil {
		return err
	}
	if len(r.Plan.Volumes) > 0 {
		p.phase("Stopping writers for cold backup")
		defer func() {
			if mode == "safety" && err == nil {
				return
			}
			if e := p.reinstate(p.state.Stopped); e != nil {
				err = errors.New("check the backup and resume the application")
			}
		}()
		if err = p.compose(r, "stop", "--timeout", "60"); err != nil {
			return err
		}
		for key := range r.Plan.Volumes {
			if err = p.volume(key, base+"/volume-"+key+".tar", false); err != nil {
				return err
			}
		}
	}
	if err = p.checkArchive(base, false); err != nil {
		return err
	}
	p.state.Backups = append([]string{id}, p.state.Backups...)
	var old string
	if mode == "export" {
		old = p.state.Exported
		p.state.Exported = id
		p.state.Backups = slices.DeleteFunc(p.state.Backups, func(v string) bool { return v == old })

		// The offline checker must know which payloads belong to the
		// export without decrypting the release. Keep this separate from
		// state.Volumes, which marks data already present on the target.
		volumes := make([]string, 0, len(r.Plan.Volumes))
		for key := range r.Plan.Volumes {
			volumes = append(volumes, key)
		}
		sort.Strings(volumes)
		portable, e := json.Marshal(struct {
			state
			ExportVolumes []string
		}{state{Backups: []string{id}, Exported: id}, volumes})
		if e != nil {
			return e
		}
		if e = atomic(p.root+"/recovery.json", portable); e != nil {
			return e
		}
	}
	if err = p.save(); err != nil {
		return err
	}
	if revision.MatchString(old) {
		_ = os.RemoveAll(p.root + "/backups/" + old)
	}
	return nil
}
func (p *project) restore(id string) error {
	if !revision.MatchString(id) || !slices.Contains(p.state.Backups, id) {
		return invalid
	}
	// A retry bypasses the cold safety copy. Only the original target and
	// that operation's safety backup have passed the volume ownership checks.
	if p.state.Restoring != "" && id != p.state.Restoring && id != p.state.RestoreSafety {
		return errors.New("retry the interrupted restore or select its safety backup")
	}
	if p.state.Active == "" && len(p.state.Volumes) > 0 && p.state.Restoring == "" {
		return errors.New("roll back to the last release first so existing volumes can be backed up")
	}
	base := p.root + "/backups/" + id
	if e := p.checkArchive(base, true); e != nil {
		return e
	}
	b, e := os.ReadFile(base + "/version")
	if e != nil || !revision.Match(b) {
		return invalid
	}
	rev := string(b)
	record, e := os.ReadFile(base + "/release.enc")
	if e != nil {
		return e
	}
	r, e := p.decodeRelease(rev, record)
	if e != nil {
		return e
	}
	var stopped []string
	raw, e := os.ReadFile(base + "/stopped.json")
	if e != nil || json.Unmarshal(raw, &stopped) != nil {
		return errors.New("backup service state is missing or invalid")
	}
	// Stage a complete authenticated tree before stopping writers. A partial
	// source copy from a prior interruption must never become the next rebuild.
	staged, e := os.MkdirTemp(p.root, ".restore-")
	if e != nil {
		return e
	}
	defer os.RemoveAll(staged)
	if e = os.CopyFS(staged, os.DirFS(base+"/source")); e != nil {
		return e
	}
	if p.state.Restoring == "" {
		if p.state.Interrupted != "" {
			return errors.New("resume the interrupted deployment before restoring")
		}
		if _, e = p.current(); e != nil {
			return e
		}
		if p.state.Active != "" {
			cur, err := p.load(p.state.Active)
			if err != nil {
				return err
			}
			for key := range r.Plan.Volumes {
				if _, active := cur.Plan.Volumes[key]; !active && slices.Contains(p.state.Volumes, key) {
					return errors.New("restore includes a detached volume. Roll back to its release first to protect its current data")
				}
			}
			if e = p.backup(cur, "safety"); e != nil {
				return e
			}
			p.state.RestoreSafety = p.state.Backups[0]
		}
	}
	p.state.Restoring = id
	p.state.Interrupted = rev
	if e = p.save(); e != nil {
		return e
	}
	if e = p.route(Summary{}); e != nil {
		return e
	}
	if p.state.Active != "" {
		cur, err := p.load(p.state.Active)
		if err != nil {
			return err
		}
		if e = p.compose(cur, "down", "--remove-orphans"); e != nil {
			return e
		}
	}
	if e = atomic(p.root+"/"+rev+".enc", record); e != nil {
		return e
	}
	if e = os.RemoveAll(p.root + "/" + rev); e != nil {
		return e
	}
	if e = os.Rename(staged, p.root+"/"+rev); e != nil {
		return e
	}
	if _, e = p.output("image", "load", "-i", base+"/images.tar"); e != nil {
		return e
	}
	for k := range r.Plan.Volumes {
		if !slices.Contains(p.state.Volumes, k) {
			p.state.Volumes = append(p.state.Volumes, k)
		}
	}
	if e = p.compose(r, "down", "--remove-orphans"); e != nil {
		return e
	}
	if e = p.compose(r, "create", "--no-build", "--pull", "never"); e != nil {
		return e
	}
	for key := range r.Plan.Volumes {
		if e = p.volume(key, base+"/volume-"+key+".tar", true); e != nil {
			return errors.New("volume restore incomplete. Keep traffic paused and restore the safety backup")
		}
	}
	p.state.Stopped = stopped
	if e = p.activate(r); e != nil {
		_ = p.compose(r, "stop", "--timeout", "30")
		return e
	}
	p.state.Restoring = ""
	p.state.RestoreSafety = ""
	p.state.Active = rev
	p.state.Interrupted = ""
	return p.remember(rev)
}

// ExportAll runs under the dedicated engine account from the offline backup
// launcher. It never reads the panel environment or accepts project paths.
func ExportAll() error {
	if os.Geteuid() == 0 || os.Getenv("HOME") != Home {
		return invalid
	}
	dirs, e := os.ReadDir(Home + "/projects")
	if os.IsNotExist(e) {
		return nil
	}
	if e != nil {
		return e
	}
	for _, d := range dirs {
		if !strings.HasPrefix(d.Name(), "dcp-") {
			continue
		}
		if !d.IsDir() {
			return errors.New("invalid project directory")
		}
		if err := exportOne(d.Name()); err != nil {
			return err
		}
	}
	return nil
}

func exportOne(name string) error {
	id, e := strconv.ParseUint(strings.TrimPrefix(name, "dcp-"), 10, 32)
	if e != nil || id == 0 {
		return invalid
	}
	ctx, cancel := context.WithTimeout(context.Background(), 40*time.Minute)
	defer cancel()
	p := project{ctx: ctx, name: name, root: Home + "/projects/" + name}
	p.run = p.cmd
	if e = p.open(); e != nil {
		return e
	}
	if p.state.Interrupted != "" {
		return errors.New("resolve interrupted Docker deployment before backup")
	}
	if p.state.Active == "" {
		return nil
	}
	summary, e := p.execute(Request{Action: "export", ID: uint(id)}, nil)
	if e != nil {
		return e
	}
	if !revision.MatchString(summary.Exported) {
		return errors.New("missing portable backup")
	}
	_, e = fmt.Fprintln(os.Stdout, name)
	return e
}

// Authenticate the exact set of files (including source) before stopping writers.
// Symlinks and device entries have no place in a project backup.
func (p *project) checkArchive(base string, verify bool) error {
	files := map[string][]byte{}
	err := filepath.WalkDir(base, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		if !d.Type().IsRegular() {
			return invalid
		}
		name, err := filepath.Rel(base, path)
		if err != nil {
			return err
		}
		if name == "manifest.mac" {
			return nil
		}
		f, err := os.Open(path)
		if err != nil {
			return err
		}
		defer f.Close()
		h := sha256.New()
		if _, err = io.Copy(h, f); err != nil {
			return err
		}
		files[name] = h.Sum(nil)
		return p.ctx.Err()
	})
	if err != nil {
		return err
	}
	encoded, err := json.Marshal(files)
	if err != nil {
		return err
	}
	mac := hmac.New(sha256.New, []byte(p.key))
	mac.Write([]byte(p.name + "/" + filepath.Base(base) + "/"))
	mac.Write(encoded)
	path := base + "/manifest.mac"
	if !verify {
		return atomic(path, mac.Sum(nil))
	}
	expected, err := os.ReadFile(path)
	if err != nil || !hmac.Equal(expected, mac.Sum(nil)) {
		return errors.New("backup integrity check failed")
	}
	return nil
}
