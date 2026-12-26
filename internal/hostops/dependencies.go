package hostops

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
)

// Called only in the site user's mount namespace. Limit the size of inputs
// and reject symlinks, directories and device files before opening them.
func dependencyFile(path string, dst io.Writer) error {
	const max = 16 << 20
	st, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if !st.Mode().IsRegular() || st.Size() > max {
		return denied
	}
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	n, err := io.Copy(dst, io.LimitReader(f, max+1))
	if err != nil || n != st.Size() {
		return denied
	}
	return nil
}

func pythonRequirements(dir string) (string, error) {
	resolved, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return "", err
	}
	dir = resolved
	h := sha256.New()
	remaining := int64(16 << 20)
	seen := map[string]bool{}
	var visit func(string) error
	visit = func(rel string) error {
		if seen[rel] {
			return nil
		}
		if !filepath.IsLocal(rel) || len(seen) >= 64 {
			return denied
		}
		seen[rel] = true
		path := filepath.Join(dir, rel)
		if st, e := os.Lstat(path); e != nil {
			return e
		} else if !st.Mode().IsRegular() || st.Size() > remaining {
			return denied
		}
		if real, e := filepath.EvalSymlinks(path); e != nil || real != path {
			return denied
		}
		var data bytes.Buffer
		if e := dependencyFile(path, &data); e != nil {
			return e
		}
		remaining -= int64(data.Len())
		if remaining < 0 {
			return denied
		}
		if rel != "requirements.txt" {
			fmt.Fprintf(h, "\x00%s\x00", rel)
		}
		h.Write(data.Bytes())
		for line := range strings.SplitSeq(data.String(), "\n") {
			line = strings.TrimSpace(strings.SplitN(line, "#", 2)[0])
			for _, prefix := range []string{"-r", "-c", "--requirement", "--constraint"} {
				if !strings.HasPrefix(line, prefix) {
					continue
				}
				name := strings.TrimSpace(strings.TrimLeft(strings.TrimPrefix(line, prefix), "= "))
				if name == "" || filepath.IsAbs(name) {
					return denied
				}
				if e := visit(filepath.Join(filepath.Dir(rel), name)); e != nil {
					return e
				}
				break
			}
		}
		return nil
	}
	if _, e := os.Lstat(filepath.Join(dir, "requirements.txt")); os.IsNotExist(e) {
		return "", nil
	}
	if err := visit("requirements.txt"); err != nil {
		return "", err
	}
	return fmt.Sprintf("%x", h.Sum(nil)), nil
}

func (a Runtime) npm(dir, action string, packages ...string) error {
	args := []string{action, "--prefix", dir, "--omit=dev", "--no-audit", "--no-fund", "--ignore-scripts"}
	cache := a.Home() + "/.deploycp/npm-cache"
	if st, err := os.Stat(cache); err == nil && st.IsDir() {
		args = append(args, "--cache", cache, "--offline")
	}
	cmd := exec.Command("npm", append(args, packages...)...)
	cmd.Dir = dir
	return cmd.Run()
}

// npm ci removes node_modules on startup. Run it in a private staging
// directory and leave a site owner's existing dependencies intact.
func (a Runtime) installNodeDependencies() error {
	dir := a.workPath()
	modulesDir := a.Home() + "/node_modules"
	const marker = "/.deploycp-inputs"
	if _, e := os.Lstat(dir + "/node_modules"); e == nil {
		return nil
	} else if !os.IsNotExist(e) {
		return e
	}
	existing := false
	if st, e := os.Lstat(modulesDir); e == nil {
		if !st.IsDir() {
			return denied
		}
		// User-provided dependencies have no ownership marker.
		if _, e = os.Lstat(modulesDir + marker); os.IsNotExist(e) {
			return nil
		} else if e != nil {
			return e
		}
		existing = true
	} else if !os.IsNotExist(e) {
		return e
	}
	if _, err := os.Lstat(dir + "/package.json"); os.IsNotExist(err) {
		return nil
	} else if err != nil {
		return err
	}
	stage, err := os.MkdirTemp(a.Home()+"/.deploycp", ".npm-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(stage)
	h := sha256.New()
	fmt.Fprintf(h, "%s\x00%s\x00%s\x00", a.Version, runtime.GOARCH, a.WorkDir)
	action := "install"
	for _, name := range []string{"package.json", "package-lock.json"} {
		f, err := os.OpenFile(stage+"/"+name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
		if err != nil {
			return err
		}
		fmt.Fprintf(h, "\x00%s\x00", name)
		err = dependencyFile(dir+"/"+name, io.MultiWriter(f, h))
		closeErr := f.Close()
		if err != nil {
			if name == "package-lock.json" && os.IsNotExist(err) {
				if err := os.Remove(f.Name()); err != nil {
					return err
				}
				break
			}
			return err
		}
		if closeErr != nil {
			return closeErr
		}
		if name == "package-lock.json" {
			action = "ci"
		}
	}
	fingerprint := fmt.Sprintf("%x", h.Sum(nil))
	if existing {
		var current bytes.Buffer
		if e := dependencyFile(modulesDir+marker, &current); e != nil {
			return e
		}
		if current.String() == fingerprint {
			return nil
		}
	}
	if err := a.npm(stage, action); err != nil {
		return err
	}
	modules := stage + "/node_modules"
	st, err := os.Lstat(modules)
	if os.IsNotExist(err) {
		if err = os.Mkdir(modules, 0700); err != nil {
			return err
		}
	} else if err != nil || !st.IsDir() {
		return denied
	}
	if err := os.WriteFile(modules+marker, []byte(fingerprint), 0600); err != nil {
		return err
	}
	if !existing {
		return os.Rename(modules, modulesDir)
	}
	// Only the isolated tenant worker may exchange generated trees.
	if err := exchangeDirs(modules, modulesDir); err != nil {
		return err
	}
	previous := a.Home() + "/.deploycp/npm-previous"
	if old, e := nodeMarker(previous); e != nil || old == "unmanaged" || os.RemoveAll(previous) != nil || os.Rename(modules, previous) != nil {
		_ = exchangeDirs(modules, modulesDir)
		return denied
	}
	return nil
}

// Debian uses a fixed /usr/share/python-wheels path. For a side-by-side
// package, bootstrap pip from the selected runtime's authenticated wheels.
func createVenv(interpreter, tools string) error {
	wheels := filepath.Join(filepath.Dir(interpreter), "../usr/share/python-wheels")
	pip, err := filepath.Glob(wheels + "/pip-*.whl")
	if err != nil || len(pip) > 1 {
		return denied
	}
	// Preserve the real Python prefix in pyvenv.cfg for relocated packages.
	interpreter, err = filepath.EvalSymlinks(interpreter)
	if err != nil {
		return err
	}
	args := []string{"-I", "-m", "venv", "--copies", tools}
	if len(pip) == 0 {
		return exec.Command(interpreter, args...).Run()
	}
	if err := exec.Command(interpreter, append(args, "--without-pip")...).Run(); err != nil {
		return err
	}
	const bootstrap = "import sys,runpy; sys.path.insert(0,sys.argv.pop(1)); runpy.run_module('pip',run_name='__main__')"
	args = []string{"-I", "-c", bootstrap, pip[0], "install", "--no-index", "--no-cache-dir", pip[0]}
	if extras, _ := filepath.Glob(wheels + "/setuptools-*.whl"); len(extras) == 1 {
		args = append(args, extras[0])
	}
	return exec.Command(tools+"/bin/python", args...).Run()
}

// These helpers run as the tenant in the Git sandbox. Never exchange or
// discard an unmarked dependency directory supplied by the application.
func nodeMarker(dir string) (string, error) {
	st, err := os.Lstat(dir)
	if os.IsNotExist(err) {
		return "absent", nil
	}
	if err != nil || !st.IsDir() {
		return "", denied
	}
	var b bytes.Buffer
	if err := dependencyFile(dir+"/.deploycp-inputs", &b); os.IsNotExist(err) {
		return "unmanaged", nil
	} else if err != nil || !requirementDigest.Match(b.Bytes()) {
		return "", denied
	}
	return b.String(), nil
}

func revertNodeModules(home, failed string) error {
	var b bytes.Buffer
	if err := dependencyFile(failed+"/.git/deploycp-npm", &b); err != nil {
		return err
	}
	live := home + "/node_modules"
	before := b.String()
	now, err := nodeMarker(live)
	if err != nil {
		return err
	}
	if before == now {
		return nil
	}
	if !requirementDigest.MatchString(now) {
		return denied
	}
	if before == "absent" {
		return os.Rename(live, failed+"/.git/deploycp-failed-modules")
	}
	previous := home + "/.deploycp/npm-previous"
	if old, err := nodeMarker(previous); err != nil || old != before || !requirementDigest.MatchString(old) {
		return denied
	}
	return exchangeDirs(live, previous)
}
