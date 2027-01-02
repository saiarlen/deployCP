package containers

import (
	"crypto/sha256"
	"errors"
	"io"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// Keep only a bounded summary in the encrypted, immutable release. Compare
// the exact trees the builder can read, once per review, never on polling.
type ReviewInfo struct {
	Base      string
	Changes   []string
	Count     int
	Jobs      string
	ImageOnly bool
	Shared    []string `json:",omitempty"`
	Overrides []string `json:",omitempty"`
}

func sourceFiles(root string) (map[string]string, error) {
	files := make(map[string]string)
	var size int64
	err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() {
			return nil
		}
		info, err := entry.Info()
		if err != nil || !info.Mode().IsRegular() || len(files) >= 50000 {
			return invalid
		}
		size += info.Size()
		if size > 1<<30 {
			return invalid
		}
		file, err := os.Open(path)
		if err != nil {
			return err
		}
		defer file.Close()
		h := sha256.New()
		if n, err := io.Copy(h, io.LimitReader(file, info.Size()+1)); err != nil || n != info.Size() {
			return invalid
		}
		files[strings.TrimPrefix(path, root+"/")] = string(h.Sum(nil)) + info.Mode().Perm().String()
		return nil
	})
	return files, err
}
func (p *project) review(r Release) (*ReviewInfo, error) {
	info := &ReviewInfo{Base: p.state.Active, Jobs: r.Options.Jobs, ImageOnly: true, Shared: variableNames(r.Options.Vars), Overrides: variableNames(r.Options.Env)}
	for _, svc := range r.Plan.Services {
		if svc.Build != nil {
			info.ImageOnly = false
		}
	}
	if info.Base == "" || r.Options.File == "image" {
		return info, nil
	}
	previous, e := sourceFiles(filepath.Join(p.root, info.Base))
	if e != nil {
		return nil, errors.New("cannot compare files with the active release. Check the saved project directory")
	}
	root := filepath.Join(p.root, r.ID)
	current, e := sourceFiles(root)
	if e != nil {
		return nil, errors.New("cannot compare project files. Review the project directory")
	}
	add := func(action, name string) {
		info.Count++
		if len(info.Changes) < 20 {
			info.Changes = append(info.Changes, action+"  "+strings.Map(func(c rune) rune {
				if c < 32 || c == 127 {
					return '?'
				}
				return c
			}, name))
		}
	}
	// Keep ordering deterministic across retries.
	for _, key := range slices.Sorted(maps.Keys(current)) {
		if old, ok := previous[key]; !ok {
			add("Added", key)
		} else if old != current[key] {
			add("Modified", key)
		}
		delete(previous, key)
	}
	for _, key := range slices.Sorted(maps.Keys(previous)) {
		add("Deleted", key)
	}
	return info, nil
}

// A tag or digest update may reuse variables within the same repository.
// Switching between a local build and an image changes the source as well.
func imageRepository(image string) string {
	name, _, _ := strings.Cut(image, "@")
	if i := strings.LastIndexByte(name, ':'); i > strings.LastIndexByte(name, '/') {
		return name[:i]
	}
	return name
}

// Keys absent from a patch stay in the worker. Never send stored values to
// the browser, including when a pending review is reopened.
func mergeVariables(o *Options, old Options) error {
	patch := func(before, updates, removed string) (string, error) {
		// Removing the last line must not leave a bare CR on the previous value.
		before = strings.ReplaceAll(before, "\r\n", "\n")
		updates = strings.ReplaceAll(updates, "\r\n", "\n")
		seen := map[string]bool{}
		for line := range strings.SplitSeq(updates, "\n") {
			if strings.TrimSpace(line) == "" {
				continue
			}
			key, _, ok := strings.Cut(line, "=")
			if !ok || seen[key] {
				return "", errors.New("use each variable name once, with KEY=value")
			}
			seen[key] = true
		}
		drop := map[string]bool{}
		for _, key := range splitList(removed) {
			if seen[key] || drop[key] {
				return "", errors.New("edit or remove each variable only once")
			}
			drop[key] = true
		}
		var lines []string
		for line := range strings.SplitSeq(before, "\n") {
			key, _, ok := strings.Cut(line, "=")
			if !ok {
				continue
			}
			if drop[key] {
				delete(drop, key)
				continue
			}
			if !seen[key] {
				lines = append(lines, line)
			}
		}
		if len(drop) != 0 {
			return "", errors.New("saved variables changed. Refresh before editing")
		}
		if updates != "" {
			lines = append(lines, updates)
		}
		return strings.Join(lines, "\n"), nil
	}
	var err error
	if o.Env, err = patch(old.Env, o.Env, o.RemoveEnv); err != nil {
		return err
	}
	if o.Vars, err = patch(old.Vars, o.Vars, o.RemoveVars); err != nil {
		return err
	}
	o.MergeEnv, o.RemoveEnv, o.RemoveVars = false, "", ""
	return o.check()
}
