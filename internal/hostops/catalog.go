package hostops

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"

	"golang.org/x/mod/semver"
)

// Minimal public key export of nodejs/release-keys. Never import keys from
// a release response or read the invoking user's keyring.
//
//go:embed node-release.gpg
var nodeKeys []byte

var (
	archiveHash = regexp.MustCompile("^[a-f0-9]{64}$")
	nodeTag     = regexp.MustCompile("^v([1-9][0-9])[.][0-9]{1,3}[.][0-9]{1,3}$")
	pythonTar   = regexp.MustCompile(`^cpython-(3[.]1[1-9][.][0-9]{1,3})[+]([0-9]{8})-(aarch64|x86_64)-unknown-linux-gnu-install_only[.]tar[.]gz$`)
	phpTar      = regexp.MustCompile(`^php-(8[.][3-9])[.]([0-9]{1,3})[.]tar[.]gz$`)
)

func catalogPath(kind string) string { return runtimeRoot + "/.catalog-" + kind + "-" + runtime.GOARCH }

// Only these exact filenames can generate URLs. Cache records never carry
// hostnames, paths, commands or package names from the panel.
func parseRelease(kind, arch, file, sum string) (distribution, bool) {
	d := distribution{file: file, digest: sum}
	if !archiveHash.MatchString(sum) {
		return d, false
	}
	switch kind {
	case "node":
		cpu := map[string]string{"amd64": "x64", "arm64": "arm64", "arm": "armv7l"}[arch]
		tag, ok := strings.CutSuffix(strings.TrimPrefix(file, "node-"), "-linux-"+cpu+".tar.gz")
		if cpu == "" || !ok || !strings.HasPrefix(file, "node-") || !nodeTag.MatchString(tag) {
			return d, false
		}
		d.version = "node" + tag[1:]
		d.url = "https://nodejs.org/dist/" + tag + "/" + file
	case "go":
		cpu := map[string]string{"amd64": "amd64", "arm64": "arm64", "arm": "armv6l"}[arch]
		v, ok := strings.CutSuffix(file, ".linux-"+cpu+".tar.gz")
		if cpu == "" || !ok || !goPackage.MatchString(v) || strings.Count(v, ".") != 2 {
			return d, false
		}
		d.version = v
		d.url = "https://dl.google.com/go/" + file
	case "python":
		m := pythonTar.FindStringSubmatch(file)
		if m == nil || m[3] != map[string]string{"amd64": "x86_64", "arm64": "aarch64"}[arch] {
			return d, false
		}
		d.version = "python" + m[1]
		d.url = "https://github.com/astral-sh/python-build-standalone/releases/download/" + m[2] + "/" + strings.Replace(file, "+", "%2B", 1)
	case "php":
		m := phpTar.FindStringSubmatch(file)
		if m == nil {
			return d, false
		}
		d.version = m[1]
		d.url = "https://www.php.net/distributions/" + file
	default:
		return d, false
	}
	return d, semver.IsValid(d.releaseVersion(kind))
}

func (d distribution) releaseVersion(kind string) string {
	if kind == "php" {
		return "v" + strings.TrimSuffix(strings.TrimPrefix(d.file, "php-"), ".tar.gz")
	}
	return "v" + strings.TrimPrefix(d.version, kind)
}

func parseCatalog(kind, arch, sums string) []distribution {
	var out []distribution
	for line := range strings.Lines(sums) {
		sum, file, ok := strings.Cut(strings.TrimSpace(line), "  ")
		if d, valid := parseRelease(kind, arch, file, sum); ok && valid {
			out = append(out, d)
		}
	}
	return out
}

func catalogFor(kind, arch string, fresh []distribution) []distribution {
	// Keep one patch per maintained series. A stale mirror cannot replace a
	// newer bundled pin, or change the digest of the same artifact.
	bySeries := map[string]distribution{}
	for _, d := range append(parseCatalog(kind, arch, runtimeSums), fresh...) {
		v := d.releaseVersion(kind)
		key := semver.MajorMinor(v)
		if kind == "node" {
			key = semver.Major(v)
		}
		old, found := bySeries[key]
		// Astral can rebuild a patch with newer bundled dependencies. For
		// the same interpreter and architecture only the YYYYMMDD varies.
		if !found || semver.Compare(v, old.releaseVersion(kind)) > 0 ||
			(kind == "python" && v == old.releaseVersion(kind) && d.file > old.file) {
			bySeries[key] = d
		}
	}
	var list []distribution
	for _, d := range bySeries {
		list = append(list, d)
	}
	slices.SortFunc(list, func(a, b distribution) int { return semver.Compare(b.releaseVersion(kind), a.releaseVersion(kind)) })
	limit := map[string]int{"go": 2, "node": 3, "python": 5, "php": 4}[kind]
	return list[:min(len(list), limit)]
}

func distributions(kind, arch string) []distribution {
	switch kind {
	case "node", "go", "php", "python":
	default:
		return nil
	}
	return catalogFor(kind, arch, readCatalog(kind, arch))
}

func CatalogUpdated(kind string) string {
	switch kind {
	case "go", "node", "php", "python":
	default:
		return ""
	}
	path := catalogPath(kind)
	if trustedReleaseFile(path) {
		if st, err := os.Stat(path); err == nil {
			return st.ModTime().UTC().Format("02 Jan 2006 15:04 UTC")
		}
	}
	return ""
}

func readCatalog(kind, arch string) []distribution {
	path := catalogPath(kind)
	if arch != runtime.GOARCH || !trustedReleaseFile(path) {
		return nil
	}
	data, err := os.ReadFile(path)
	if err != nil || len(data) > 32768 {
		return nil
	}
	return parseCatalog(kind, arch, string(data))
}

type fetchMetadata func(string) ([]byte, error)

func metadata(ctx context.Context) fetchMetadata {
	return func(url string) ([]byte, error) {
		req, err := http.NewRequestWithContext(ctx, "GET", url, nil)
		if err != nil {
			return nil, err
		}
		client := http.Client{Timeout: 30 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
		res, err := client.Do(req)
		if err != nil {
			return nil, err
		}
		defer res.Body.Close()
		if res.StatusCode != http.StatusOK {
			return nil, fmt.Errorf("metadata request to %s returned HTTP %d", req.URL.Hostname(), res.StatusCode)
		}
		const limit = 8 << 20
		data, err := io.ReadAll(io.LimitReader(res.Body, limit+1))
		if err != nil {
			return nil, err
		}
		if len(data) > limit {
			return nil, errors.New("response exceeded the metadata size limit")
		}
		return data, nil
	}
}

func nodeChecksums(ctx context.Context, get fetchMetadata, tag string) (string, error) {
	if !nodeTag.MatchString(tag) {
		return "", denied
	}
	url := "https://nodejs.org/dist/" + tag + "/SHASUMS256.txt"
	sums, err := get(url)
	if err != nil {
		return "", err
	}
	sig, err := get(url + ".sig")
	if err != nil {
		return "", err
	}
	dir, err := os.MkdirTemp("", "dcp-verify-")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(dir)
	for name, data := range map[string][]byte{"keys.gpg": nodeKeys, "sums": sums, "sig": sig} {
		if err = os.WriteFile(dir+"/"+name, data, 0600); err != nil {
			return "", err
		}
	}
	if err = command(ctx, "/usr/bin/gpgv", "--homedir", dir, "--keyring", dir+"/keys.gpg", dir+"/sig", dir+"/sums").Run(); err != nil {
		return "", fmt.Errorf("could not verify Node.js release signature: %w", err)
	}
	return string(sums), nil
}

func discover(ctx context.Context, kind, arch string, get fetchMetadata) ([]distribution, error) {
	var entries []distribution
	add := func(name, sum string) {
		if d, ok := parseRelease(kind, arch, name, sum); ok {
			entries = append(entries, d)
		}
	}
	switch kind {
	case "go":
		data, e := get("https://go.dev/dl/?mode=json")
		var items []struct {
			Stable bool
			Files  []struct{ Filename, SHA256 string }
		}
		if e != nil {
			return nil, e
		}
		if json.Unmarshal(data, &items) != nil {
			return nil, errors.New("invalid or unsupported release metadata")
		}
		for _, item := range items {
			if item.Stable {
				for _, file := range item.Files {
					add(file.Filename, file.SHA256)
				}
			}
		}
	case "node":
		data, e := get("https://nodejs.org/dist/index.json")
		var items []struct {
			Version string
			LTS     any
			Files   []string
		}
		if e != nil {
			return nil, e
		}
		if json.Unmarshal(data, &items) != nil {
			return nil, errors.New("invalid or unsupported release metadata")
		}
		cpu := map[string]string{"amd64": "x64", "arm64": "arm64", "arm": "armv7l"}[arch]
		seen := map[string]bool{}
		for _, item := range items {
			tag := item.Version
			major := semver.Major(tag)
			if lts, _ := item.LTS.(string); lts == "" || !nodeTag.MatchString(tag) || seen[major] || !slices.Contains(item.Files, "linux-"+cpu) {
				continue
			}
			seen[major] = true
			sums, err := nodeChecksums(ctx, get, tag)
			if err != nil {
				return nil, err
			}
			for _, d := range parseCatalog(kind, arch, sums) {
				if d.version == "node"+tag[1:] {
					entries = append(entries, d)
				}
			}
			if len(entries) != len(seen) {
				return nil, errors.New("invalid or unsupported release metadata")
			}
			if len(seen) == 3 || arch == "arm" {
				break
			}
		}
	case "python":
		data, e := get("https://api.github.com/repos/astral-sh/python-build-standalone/releases/latest")
		var rel struct {
			Tag    string `json:"tag_name"`
			Assets []struct{ Name, Digest string }
		}
		if e != nil {
			return nil, e
		}
		if json.Unmarshal(data, &rel) != nil {
			return nil, errors.New("invalid or unsupported release metadata")
		}
		for _, a := range rel.Assets {
			if m := pythonTar.FindStringSubmatch(a.Name); m != nil && rel.Tag == m[2] && strings.HasPrefix(a.Digest, "sha256:") {
				add(a.Name, a.Digest[7:])
			}
		}
	case "php":
		const url = "https://www.php.net/releases/index.php?json&version="
		data, e := get(url + "8")
		var index struct {
			Versions []string `json:"supported_versions"`
		}
		if e != nil {
			return nil, e
		}
		if json.Unmarshal(data, &index) != nil || len(index.Versions) > 10 {
			return nil, errors.New("invalid or unsupported release metadata")
		}
		for _, v := range index.Versions {
			if !phpTar.MatchString("php-" + v + ".0.tar.gz") {
				continue
			}
			data, e = get(url + v)
			var rel struct {
				Version string
				Source  []struct{ Filename, SHA256 string }
			}
			if e != nil {
				return nil, e
			}
			if json.Unmarshal(data, &rel) != nil || !strings.HasPrefix(rel.Version, v+".") {
				return nil, errors.New("invalid or unsupported release metadata")
			}
			for _, f := range rel.Source {
				if f.Filename == "php-"+rel.Version+".tar.gz" {
					add(f.Filename, f.SHA256)
				}
			}
		}
	}
	if len(entries) == 0 {
		return nil, errors.New("invalid or unsupported release metadata")
	}
	return entries, nil
}

// Refresh sources independently. A failed source keeps its last good file.
// This is also the daily maintenance entry point. It never installs a runtime.
func RefreshCatalogs(ctx context.Context) error {
	if os.Geteuid() != 0 {
		return errors.New("refreshing runtime catalogs requires root")
	}
	if rootDir(runtimeRoot) != nil || trustedParent(runtimeRoot) != nil {
		return errors.New("check ownership and permissions of the runtime directory")
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	var wg sync.WaitGroup
	var publishMu sync.Mutex
	failures := make(chan error, 4)
	for _, kind := range []string{"go", "node", "python", "php"} {
		if kind == "python" && runtime.GOARCH == "arm" {
			continue
		}
		wg.Go(func() {
			fresh, err := discover(ctx, kind, runtime.GOARCH, metadata(ctx))
			if err == nil {
				publishMu.Lock()
				defer publishMu.Unlock()
				err = withRegistry(func() error {
					list := catalogFor(kind, runtime.GOARCH, append(readCatalog(kind, runtime.GOARCH), fresh...))
					var buf strings.Builder
					for _, d := range list {
						fmt.Fprintf(&buf, "%s  %s\n", d.digest, d.file)
					}
					return replaceFile(catalogPath(kind), buf.String(), 0644)
				})
			}
			if err != nil {
				failures <- fmt.Errorf("%s catalog unchanged: %w", kind, err)
			}
		})
	}
	wg.Wait()
	close(failures)
	var errs []error
	for e := range failures {
		errs = append(errs, e)
	}
	return errors.Join(errs...)
}
