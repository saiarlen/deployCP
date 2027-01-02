package hostops

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
	"unicode"

	"deploycp/internal/containers"
)

// Advisory only. Scan metadata once on opening a project and exit at the
// first recent entry. Deployment always compares the actual captured files.
func dockerChanges(ctx context.Context, s siteRecord, req containers.Request) response {
	return checkDockerFiles(ctx, s.Home(), s, req)
}
func checkDockerFiles(ctx context.Context, home string, s siteRecord, req containers.Request) response {
	fail := response{Failed: true, Output: "Could not check file dates. Review latest files to compare."}
	ns, err := strconv.ParseInt(req.Revision, 10, 64)
	if err != nil || ns <= 0 {
		return fail
	}
	fd, err := openSiteDir(home, filepath.Join("htdocs", req.Options.Directory))
	if err != nil {
		return fail
	}
	dir := os.NewFile(uintptr(fd), "project")
	defer dir.Close()
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	cmd := command(ctx, "/usr/bin/find", "-H", "/proc/self/fd/3", "(", "-name", ".git", "-o", "-name", ".ssh", "-o", "-name", ".env*", "-o", "-name", "*.pem", "-o", "-name", "*.key", ")", "-prune", "-o", "-newermt", fmt.Sprintf("@%d.%09d", ns/1e9, ns%1e9), "-printf", "changed", "-quit")
	cmd.ExtraFiles = []*os.File{dir}
	cmd.SysProcAttr = siteCredentials(s)
	out, err := cmd.Output()
	if err != nil {
		return fail
	}
	b, _ := json.Marshal(containers.Summary{Changed: string(out) == "changed"})
	return response{Output: string(b)}
}

// The privileged parent fixes the identity at SSH login. Never accept a
// platform, Docker ID, operation, or socket path from the sandbox.
type ShellDocker struct {
	ref   SiteRef
	home  string
	login Login
}

func RestrictedDocker(home string, login Login) ShellDocker {
	s, err := restrictedSite(home, login)
	if err != nil || s.Kind != "docker" || s.Disabled || !s.ContainerProxy {
		return ShellDocker{}
	}
	return ShellDocker{s.SiteRef, home, login}
}
func (d ShellDocker) Read(status bool, service string, since int64, lines int) (string, error) {
	if d.ref.ID == 0 {
		return "", denied
	}
	site, e := d.ref.load()
	if e != nil || site.Kind != "docker" || site.Disabled || !site.ContainerProxy || site.Home() != d.home || !site.ownsLogin(d.login) {
		return "", denied
	}
	r := containers.Request{ID: d.ref.ID, Action: "check"}
	if !status {
		r.Action = "logs"
		r.All = service == ""
		r.Service = service
		r.Since = since
		r.Lines = lines
	}
	op := DockerRequest{SiteRef: d.ref, Job: r}
	if op.validate() != nil {
		return "", denied
	}
	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
	defer cancel()
	resp := op.apply(ctx, nil)
	var result containers.Summary
	if resp.Failed || json.Unmarshal([]byte(resp.Output), &result) != nil || result.Stage != "" || result.Active == "" || result.Status == "Interrupted" {
		return "", denied
	}
	if status {
		var b strings.Builder
		fmt.Fprintln(&b, result.Status)
		for _, row := range result.Rows {
			fmt.Fprintln(&b, row.Name, row.State, row.Health)
		}
		return b.String(), nil
	}
	// Neutralize untrusted terminal controls in application output.
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) && r != '\n' && r != '\t' {
			return -1
		}
		return r
	}, result.Logs), nil
}
