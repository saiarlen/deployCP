package hostops

import (
	"context"
	"crypto/sha256"
	_ "embed"
	"fmt"
	"io"
	"net/http"
	"os"
	"runtime"
	"strings"
	"time"
)

// The signed DeployCP release pins both the version and digest. There is
// no URL, executable, checksum or package name supplied by the controller.
// See docs/separated-panel.md for the release verification procedure.
//
//go:embed runtimes.sha256
var runtimeSums string

type distribution struct{ version, file, url, digest string }

func distributions(kind, arch string) []distribution {
	var releases []distribution
	for line := range strings.Lines(runtimeSums) {
		sum, name, ok := strings.Cut(strings.TrimSpace(line), "  ")
		if !ok || len(sum) != 64 {
			continue
		}
		switch kind {
		case "node":
			cpu := map[string]string{"amd64": "x64", "arm64": "arm64", "arm": "armv7l"}[arch]
			ver, match := strings.CutSuffix(strings.TrimPrefix(name, "node-v"), "-linux-"+cpu+".tar.gz")
			if cpu != "" && match && nodePackage.MatchString("node"+ver) {
				releases = append(releases, distribution{"node" + ver, name, "https://nodejs.org/dist/v" + ver + "/" + name, sum})
			}
		case "go":
			cpu := map[string]string{"amd64": "amd64", "arm64": "arm64", "arm": "armv6l"}[arch]
			ver, match := strings.CutSuffix(name, ".linux-"+cpu+".tar.gz")
			if cpu != "" && match && goPackage.MatchString(ver) {
				releases = append(releases, distribution{ver, name, "https://dl.google.com/go/" + name, sum})
			}
		}
	}
	return releases
}

func OfficialVersions(kind string) []string {
	var versions []string
	for _, d := range distributions(kind, runtime.GOARCH) {
		versions = append(versions, d.version)
	}
	return versions
}

func (p Package) official() (distribution, bool) {
	for _, d := range distributions(p.Kind, runtime.GOARCH) {
		if p.Version == d.version {
			return d, true
		}
	}
	return distribution{}, false
}

const maxRuntimeArchive = 256 << 20

func (d distribution) source(ctx context.Context) (io.ReadCloser, error) {
	// Optional administrator-provided offline archive. Always verify a
	// private copy, even when the cache is owned by root.
	path := "/var/cache/deploycp/runtimes/" + d.file
	if _, err := os.Lstat(path); !os.IsNotExist(err) {
		if !trustedReleaseFile(path) {
			return nil, denied
		}
		return os.Open(path)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, d.url, nil)
	if err != nil {
		return nil, err
	}
	client := http.Client{Timeout: 10 * time.Minute, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	res, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	if res.StatusCode != http.StatusOK || res.ContentLength > maxRuntimeArchive {
		res.Body.Close()
		return nil, denied
	}
	return res.Body, nil
}

func (d distribution) verifiedCopy(dst *os.File, src io.Reader) error {
	h := sha256.New()
	n, err := io.Copy(io.MultiWriter(dst, h), io.LimitReader(src, maxRuntimeArchive+1))
	if err != nil || n == 0 || n > maxRuntimeArchive || fmt.Sprintf("%x", h.Sum(nil)) != d.digest {
		return denied
	}
	_, err = dst.Seek(0, io.SeekStart)
	return err
}

func (p Package) stageOfficial(ctx context.Context, plan packagePlan, stage string, d distribution) error {
	in, err := d.source(ctx)
	if err != nil {
		return err
	}
	defer in.Close()
	archive, err := os.CreateTemp("", "deploycp-runtime-*")
	if err != nil {
		return err
	}
	defer archive.Close()
	if err = os.Remove(archive.Name()); err != nil {
		return err
	}
	if err = d.verifiedCopy(archive, in); err != nil {
		return err
	}
	// Only exact, approved upstream archives may reach tar. The staging
	// directory is private, empty and discarded on any verification error.
	cmd := command(ctx, "/usr/bin/tar", "--extract", "--gzip", "--file=-", "--strip-components=1", "--no-same-owner", "--no-same-permissions", "--no-overwrite-dir", "--directory="+stage)
	cmd.Stdin = archive
	if err = cmd.Run(); err != nil {
		return err
	}
	if p.Kind == "node" {
		if err = ensureNodeLibraries(ctx, stage+"/bin/node"); err != nil {
			return err
		}
	}
	if err = os.Chmod(stage, 0755); err != nil {
		return err
	}
	entry := stage + "/bin/" + plan.command
	if !trustedReleaseFile(entry) || p.verifyAsNobody(ctx, entry, plan.check) != nil {
		return denied
	}
	if p.Kind == "node" {
		// Run bundled npm with this exact node, with no dependency on PATH.
		return p.verifyTool(ctx, entry, stage+"/lib/node_modules/npm/bin/npm-cli.js", "--version")
	}
	return nil
}
