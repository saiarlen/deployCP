package hostops

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"deploycp/internal/containers"
	linuxscripts "deploycp/scripts/linux"
)

type DockerRequest struct {
	SiteRef
	Job containers.Request
}

func (d DockerRequest) validate() error {
	if d.Job.Action == "export" || d.Job.ID != d.ID || d.Job.Check() != nil {
		return denied
	}
	if d.ID == 0 && d.Domain == "" || d.valid() {
		return nil
	}
	return denied
}
func (d DockerRequest) apply(ctx context.Context, stream *os.File) response {
	fail := response{Failed: true}
	if d.Job.Action == "install" {
		err := withRegistry(func() error {
			return command(ctx, "/bin/bash", "-c", linuxscripts.DockerHosting).Run()
		})
		if err != nil {
			// Package manager output can contain credentials. Return only the setup stage.
			if exit, ok := err.(*exec.ExitError); ok {
				fail.Output = strconv.Itoa(exit.ExitCode())
			}
			return fail
		}
		d.Job.Action = "engine"
	}
	var site siteRecord
	var e error
	if d.ID != 0 {
		site, e = d.SiteRef.load()
		if e != nil || site.Kind != "docker" || site.Runtime != nil || site.Port != 0 || d.Job.Action == "recover" && site.Disabled {
			return fail
		}
	}
	if d.Job.Action == "changes" {
		return dockerChanges(ctx, site, d.Job)
	}
	if d.Job.Action == "sources" {
		return dockerSources(ctx, site.Home(), siteCredentials(site))
	}
	u, e := user.Lookup(containers.Account)
	if e != nil || u.HomeDir != containers.Home || u.Username != containers.Account {
		return response{Failed: true, Output: "Enable rootless Docker hosting in Settings → Services first."}
	}
	uid, e := strconv.Atoi(u.Uid)
	if e != nil || uid < 1000 {
		return fail
	}
	gid, e := strconv.Atoi(u.Gid)
	if e != nil || gid <= 0 {
		return fail
	}
	cmd := command(ctx, "/opt/deploycp/bin/deploycp", "docker-worker")
	cmd.Env = append(cmd.Env, "HOME="+u.HomeDir, "USER="+u.Username, "XDG_RUNTIME_DIR=/run/user/"+u.Uid, "DOCKER_HOST=unix:///run/user/"+u.Uid+"/docker.sock", "COMPOSE_DISABLE_ENV_FILE=1", "COMPOSE_PARALLEL_LIMIT=1")
	cmd.SysProcAttr = &syscall.SysProcAttr{Credential: &syscall.Credential{Uid: uint32(uid), Gid: uint32(gid), Groups: []uint32{}}}
	b, _ := json.Marshal(d.Job)
	cmd.Stdin = bytes.NewReader(b)
	if d.Job.TransferPipe() {
		if stream == nil {
			return fail
		}
		st, err := stream.Stat()
		if err != nil || st.Mode()&os.ModeNamedPipe == 0 {
			return fail
		}
		cmd.ExtraFiles = []*os.File{stream}
	}
	if d.Job.Action == "validate" && d.Job.Options.File != "image" {
		// Read as the verified site account, never as root. Snapshot completion
		// is checked before handing a read-only descriptor to the engine account.
		file, e := os.CreateTemp("", "dcp-context-")
		if e != nil {
			return fail
		}
		defer file.Close()
		src, e := os.Open(file.Name())
		os.Remove(file.Name())
		if e != nil {
			return fail
		}
		defer src.Close()
		fd, err := openSiteDir(site.Home(), filepath.Join("htdocs", d.Job.Options.Directory))
		if err != nil {
			return response{Failed: true, Output: "Project directory not found. Choose a folder inside htdocs without symbolic links."}
		}
		project := os.NewFile(uintptr(fd), "project")
		defer project.Close()
		tar := dockerArchive(ctx, project, siteCredentials(site))
		stdout, e := tar.StdoutPipe()
		if e != nil || tar.Start() != nil {
			return fail
		}
		n, copyErr := io.Copy(file, io.LimitReader(stdout, 1100<<20))
		stdout.Close()
		if tar.Wait() != nil || copyErr != nil || n >= 1100<<20 {
			return response{Failed: true, Output: "Cannot safely snapshot the project directory. Check permissions, size and concurrent changes."}
		}
		cmd.ExtraFiles = []*os.File{src}
	}
	var output limited
	cmd.Stdout = &output
	if cmd.Run() != nil {
		return fail
	}
	var s containers.Summary
	if json.Unmarshal(output.buf.Bytes(), &s) != nil {
		return fail
	}
	if s.Error != "" {
		return response{Output: s.Error, Failed: true}
	}
	switch d.Job.Action {
	case "deploy", "start", "resume", "rebuild", "redeploy", "rollback", "restore", "purge", "remove":
		enabled := s.Active != ""
		unit := fmt.Sprintf("deploycp-container@%d", d.ID)
		e = withRegistry(func() error {
			current, e := d.SiteRef.load()
			if e != nil || current.Kind != "docker" {
				return denied
			}
			switch d.Job.Action {
			case "deploy", "rollback", "restore", "resume", "remove", "purge":
				keep := ""
				if enabled {
					keep = s.Options.RelayProject()
				}
				if err := changeSiteRelays(ctx, d.SiteRef, !enabled, keep); err != nil {
					fail.Output = "Container action completed. Check TCP relay cleanup and UFW, then run Resume."
					return err
				}
			}
			if enabled && system(ctx, "enable", "--now", unit+".socket") != nil {
				return denied
			}
			if !enabled {
				if system(ctx, "disable", "--now", unit+".socket") != nil {
					return denied
				}
				if system(ctx, "stop", unit+".service") != nil || !stopped(ctx, unit+".socket") || !stopped(ctx, unit+".service") {
					return denied
				}
			}
			if current.ContainerProxy != enabled {
				next := current
				next.ContainerProxy = enabled
				if e = current.change(ctx, next); e != nil {
					return e
				}
			}
			return nil
		})
		if e != nil {
			if fail.Output != "" {
				return fail
			}
			return response{Failed: true, Output: "Container action completed. Verify the proxy socket and Nginx, then run Resume."}
		}
	}
	return response{Output: output.buf.String()}
}

func siteCredentials(s siteRecord) *syscall.SysProcAttr {
	return &syscall.SysProcAttr{Credential: &syscall.Credential{Uid: uint32(s.UID), Gid: uint32(s.GID), Groups: []uint32{}}}
}

// Discovery is advisory. Read names only, as the site user. Never pass a
// partial result to the panel as if it were the only project on the site.
func dockerSources(ctx context.Context, home string, cred *syscall.SysProcAttr) response {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	args := []string{"-P", "htdocs", "-maxdepth", "13", "-type", "d", "(", "-name", ".*", "-o", "-name", "node_modules", "-o", "-name", "vendor", ")", "-prune", "-o", "-type", "f", "("}
	for i, name := range containers.Names {
		if i != 0 {
			args = append(args, "-o")
		}
		args = append(args, "-name", name)
	}
	find := command(ctx, "/usr/bin/find", append(args, ")", "-printf", "%P\\0")...)
	find.Dir, find.SysProcAttr = home, cred
	var output limited
	find.Stdout = &output
	if find.Run() != nil || output.buf.Len() >= maxOutput {
		return response{Failed: true, Output: "Could not scan htdocs. Enter the project directory manually."}
	}
	var result containers.Summary
	for name := range strings.SplitSeq(output.buf.String(), "\x00") {
		dir, file := filepath.Split(name)
		if !slices.Contains(containers.Names, file) || !containers.ValidDirectory(strings.TrimSuffix(dir, "/")) {
			continue
		}
		if len(result.Sources) >= 128 {
			return response{Failed: true, Output: "Too many Docker files. Enter the project directory manually."}
		}
		result.Sources = append(result.Sources, name)
	}
	slices.Sort(result.Sources)
	b, _ := json.Marshal(result)
	return response{Output: string(b)}
}

// GNU tar reads from the pinned directory as the site account. Keep the
// existing htdocs/ archive contract so rebuilds use the frozen project root.
func dockerArchive(ctx context.Context, dir *os.File, cred *syscall.SysProcAttr) *exec.Cmd {
	tar := command(ctx, "/usr/bin/tar", "--format=posix", "--exclude=.git", "--exclude=.env*", "--exclude=.ssh", "--exclude=*.pem", "--exclude=*.key", "--transform=s,^\\.,htdocs,", "-cf", "-", "-C", "/proc/self/fd/3", ".")
	tar.ExtraFiles = []*os.File{dir}
	tar.SysProcAttr = cred
	return tar
}
