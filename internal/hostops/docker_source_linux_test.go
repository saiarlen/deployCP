package hostops

import (
	"archive/tar"
	"bytes"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"

	"deploycp/internal/containers"
)

// Run in a disposable Linux container as root to also exercise the UID drop.
func TestDockerProjectSource(t *testing.T) {
	home, err := os.MkdirTemp("", "dcp-source-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(home)
	if err = os.Chmod(home, 0755); err != nil {
		t.Fatal(err)
	}
	var cred *syscall.SysProcAttr
	if os.Getuid() == 0 {
		cred = siteCredentials(siteRecord{UID: 65534, GID: 65534})
	}
	root := filepath.Join(home, "htdocs")
	const dir = "apps/Shop API"
	for _, name := range []string{
		"Dockerfile", dir + "/compose.yaml", dir + "/api/Dockerfile", "other/docker-compose.yml",
		dir + "/.env.local", dir + "/api/tls.key", dir + "/.git/config",
		"vendor/Dockerfile", ".ssh/Dockerfile", "js/node_modules/Dockerfile", strings.Repeat("sub/", 13) + "compose.yml",
	} {
		path := filepath.Join(root, name)
		if err = os.MkdirAll(filepath.Dir(path), 0755); err != nil {
			t.Fatal(err)
		}
		if err = os.WriteFile(path, []byte(name), 0644); err != nil {
			t.Fatal(err)
		}
	}
	if err = os.Symlink("apps", root+"/alias"); err != nil {
		t.Fatal(err)
	}
	if err = os.Symlink("other/docker-compose.yml", root+"/compose.yml"); err != nil {
		t.Fatal(err)
	}
	if fd, e := openSiteDir(home, "htdocs/alias/Shop API"); e == nil {
		syscall.Close(fd)
		t.Fatal("followed intermediate symlink")
	}
	if os.Getuid() == 0 {
		site := siteRecord{UID: 65534, GID: 65534}
		req := containers.Request{ID: 1, Action: "changes", Revision: "1500000000000000000", Options: containers.Options{Directory: dir}}
		result := checkDockerFiles(t.Context(), home, site, req)
		var changes containers.Summary
		if result.Failed || json.Unmarshal([]byte(result.Output), &changes) != nil || !changes.Changed {
			t.Fatal("missed edit", result.Output)
		}
		req.Revision = "9000000000000000000"
		result = checkDockerFiles(t.Context(), home, site, req)
		changes = containers.Summary{}
		if result.Failed || json.Unmarshal([]byte(result.Output), &changes) != nil || changes.Changed {
			t.Fatal("spurious edit", result.Output)
		}
		req.Options.Directory = "alias/Shop API"
		if !checkDockerFiles(t.Context(), home, site, req).Failed {
			t.Fatal("followed symlink in changes")
		}
	}
	got := dockerSources(t.Context(), home, cred)
	var s containers.Summary
	want := []string{"Dockerfile", dir + "/api/Dockerfile", dir + "/compose.yaml", "other/docker-compose.yml"}
	if got.Failed || json.Unmarshal([]byte(got.Output), &s) != nil || !slices.Equal(s.Sources, want) {
		t.Fatalf("scan: %s", got.Output)
	}
	for _, path := range []string{"htdocs", "htdocs/" + dir} {
		fd, e := openSiteDir(home, path)
		if e != nil {
			t.Fatal(e)
		}
		project := os.NewFile(uintptr(fd), "project")
		defer project.Close()
		if path != "htdocs" {
			// Replacing the selected path must not redirect a running snapshot.
			if e = os.Rename(root+"/"+dir, root+"/moved"); e != nil {
				t.Fatal(e)
			}
			if e = os.Symlink("../other", root+"/"+dir); e != nil {
				t.Fatal(e)
			}
		}
		cmd := dockerArchive(t.Context(), project, cred)
		var stderr bytes.Buffer
		cmd.Stderr = &stderr
		b, e := cmd.Output()
		if e != nil {
			t.Fatalf("%s: %v %s", path, e, stderr.String())
		}
		tr := tar.NewReader(bytes.NewReader(b))
		var files []string
		for {
			h, e := tr.Next()
			if e == io.EOF {
				break
			}
			if e != nil {
				t.Fatal(e)
			}
			if h.Typeflag == tar.TypeReg {
				files = append(files, h.Name)
			}
		}
		slices.Sort(files)
		if path == "htdocs" {
			if !slices.Contains(files, "htdocs/Dockerfile") {
				t.Fatal(files)
			}
		} else if !slices.Equal(files, []string{"htdocs/api/Dockerfile", "htdocs/compose.yaml"}) {
			t.Fatal(files)
		}
	}
	for i := range 129 {
		path := filepath.Join(root, strconv.Itoa(i))
		if err := os.Mkdir(path, 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path+"/Dockerfile", nil, 0644); err != nil {
			t.Fatal(err)
		}
	}
	if result := dockerSources(t.Context(), home, cred); !result.Failed || !strings.Contains(result.Output, "Too many") {
		t.Fatal("scan exposed a partial project list")
	}
}
