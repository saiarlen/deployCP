package services

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"golang.org/x/crypto/ssh"

	"deploycp/internal/config"
	"deploycp/internal/models"
)

func TestValidateGitRefNameRejectsUnsafeRefs(t *testing.T) {
	valid := []string{"main", "release/2026-05", "feature.deploy"}
	for _, ref := range valid {
		if err := validateGitRefName(ref); err != nil {
			t.Fatalf("expected %q to be valid: %v", ref, err)
		}
	}

	invalid := []string{"", "-main", "../main", "feature..main", "main;rm", "main\nnext", "main lock"}
	for _, ref := range invalid {
		if err := validateGitRefName(ref); err == nil {
			t.Fatalf("expected %q to be rejected", ref)
		}
	}
}

func TestGitCommandArgsAddsSafeDirectory(t *testing.T) {
	got := gitCommandArgs("/home/deploycp-sites/example/htdocs", "remote", "set-url", "origin", "git@github.com:org/repo.git")
	want := []string{"-c", "safe.directory=/home/deploycp-sites/example/htdocs", "remote", "set-url", "origin", "git@github.com:org/repo.git"}
	if !slices.Equal(got, want) {
		t.Fatalf("git args = %#v, want %#v", got, want)
	}
}

func TestExtractTarGzSafeRejectsTraversal(t *testing.T) {
	tmp := t.TempDir()
	archivePath := filepath.Join(tmp, "bad.tar.gz")
	if err := writeTestArchive(archivePath, "../escape.txt", "owned"); err != nil {
		t.Fatal(err)
	}
	if err := extractTarGzSafe(archivePath, filepath.Join(tmp, "dest")); err == nil {
		t.Fatal("expected traversal archive to be rejected")
	}
	if _, err := os.Stat(filepath.Join(tmp, "escape.txt")); !os.IsNotExist(err) {
		t.Fatalf("escape file should not exist, stat err=%v", err)
	}
}

func TestWriteAndExtractTarGzRoundTrip(t *testing.T) {
	tmp := t.TempDir()
	src := filepath.Join(tmp, "src")
	dest := filepath.Join(tmp, "dest")
	if err := os.MkdirAll(filepath.Join(src, "htdocs"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(src, "htdocs", "index.html"), []byte("ok"), 0o644); err != nil {
		t.Fatal(err)
	}
	archivePath := filepath.Join(tmp, "backup.tar.gz")
	if err := writeTarGz(src, archivePath); err != nil {
		t.Fatal(err)
	}
	if err := extractTarGzSafe(archivePath, dest); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(filepath.Join(dest, "htdocs", "index.html"))
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != "ok" {
		t.Fatalf("unexpected restored content %q", string(got))
	}
}

func TestWriteTarGzAddsMetadataAndSkipsDeployPrivateKey(t *testing.T) {
	tmp := t.TempDir()
	src := filepath.Join(tmp, "src")
	if err := os.MkdirAll(filepath.Join(src, ".deploycp", "deploy"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(src, ".deploycp", "deploy", "id_deploy"), []byte("private-key"), 0o600); err != nil {
		t.Fatal(err)
	}
	private := filepath.Join(src, ".deploycp-user-state", "editor")
	if err := os.MkdirAll(private, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(private, ".bash_history"), []byte("private"), 0600); err != nil {
		t.Fatal(err)
	}
	metaPath := filepath.Join(tmp, "manifest.json")
	if err := os.WriteFile(metaPath, []byte(`{"version":1}`), 0o600); err != nil {
		t.Fatal(err)
	}
	archivePath := filepath.Join(tmp, "backup.tar.gz")
	if err := writeTarGz(src, archivePath, map[string]string{".deploycp-backup/manifest.json": metaPath}); err != nil {
		t.Fatal(err)
	}
	names, err := archiveNames(archivePath)
	if err != nil {
		t.Fatal(err)
	}
	if !names[".deploycp-backup/manifest.json"] {
		t.Fatal("backup metadata manifest was not included")
	}
	if names[".deploycp-user-state"] || names[".deploycp-user-state/editor/.bash_history"] {
		t.Fatal("private shell state included in site archive")
	}
	if names[".deploycp/deploy/id_deploy"] {
		t.Fatal("deploy private key must not be archived")
	}
}

func TestGenerateDeploySSHKeyWritesMatchingDeployKey(t *testing.T) {
	privateKey, publicKey, err := generateDeploySSHKey("example.com")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(publicKey, "ssh-ed25519 ") {
		t.Fatalf("expected ed25519 public key, got %q", publicKey)
	}
	parsedPublic, _, _, _, err := ssh.ParseAuthorizedKey([]byte(publicKey))
	if err != nil {
		t.Fatalf("generated public key is not an authorized key: %v", err)
	}
	rawPrivate, err := ssh.ParseRawPrivateKey([]byte(privateKey))
	if err != nil {
		t.Fatalf("generated private key is not parseable: %v", err)
	}
	signer, err := ssh.NewSignerFromKey(rawPrivate)
	if err != nil {
		t.Fatalf("generated private key cannot sign: %v", err)
	}
	if !bytes.Equal(parsedPublic.Marshal(), signer.PublicKey().Marshal()) {
		t.Fatal("generated public key does not match private key")
	}

	home := t.TempDir()
	service := &PlatformOpsService{cfg: &config.Config{Security: config.SecurityConfig{SessionSecret: "test-secret-with-enough-length"}}}
	site := &models.Website{Name: "example.com", RootPath: filepath.Join(home, "htdocs")}
	keyPath, storedPublic, enc, err := service.writeDeployKey(site, privateKey, publicKey)
	if err != nil {
		t.Fatal(err)
	}
	if storedPublic != publicKey {
		t.Fatal("stored public key changed")
	}
	if enc == "" {
		t.Fatal("encrypted private key was not stored")
	}
	info, err := os.Stat(keyPath)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("deploy private key mode = %o, want 600", info.Mode().Perm())
	}
}

func TestExtractBackupMetadataOnlyExtractsDeployCPMetadata(t *testing.T) {
	tmp := t.TempDir()
	archivePath := filepath.Join(tmp, "backup.tar.gz")
	if err := writeTestArchiveFiles(archivePath, map[string]string{
		".deploycp-backup/manifest.json": `{"version":1}`,
		"htdocs/index.html":              "ok",
	}); err != nil {
		t.Fatal(err)
	}
	dest := filepath.Join(tmp, "metadata")
	if err := extractBackupMetadata(archivePath, dest); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dest, ".deploycp-backup", "manifest.json")); err != nil {
		t.Fatalf("manifest should exist: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dest, "htdocs", "index.html")); !os.IsNotExist(err) {
		t.Fatalf("site file should not be extracted by metadata extraction, stat err=%v", err)
	}
}

func writeTestArchive(path, name, body string) error {
	return writeTestArchiveFiles(path, map[string]string{name: body})
}

func writeTestArchiveFiles(path string, files map[string]string) error {
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	defer f.Close()
	gz := gzip.NewWriter(f)
	defer gz.Close()
	tw := tar.NewWriter(gz)
	defer tw.Close()
	for name, body := range files {
		if err := tw.WriteHeader(&tar.Header{Name: name, Mode: 0o644, Size: int64(len(body))}); err != nil {
			return err
		}
		if _, err := tw.Write([]byte(body)); err != nil {
			return err
		}
	}
	return nil
}

func archiveNames(path string) (map[string]bool, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	gz, err := gzip.NewReader(f)
	if err != nil {
		return nil, err
	}
	defer gz.Close()
	tr := tar.NewReader(gz)
	names := map[string]bool{}
	for {
		header, err := tr.Next()
		if err != nil {
			if errors.Is(err, io.EOF) {
				return names, nil
			}
			return nil, err
		}
		names[header.Name] = true
	}
}

func TestRestoreNeverWritesThroughExistingLinks(t *testing.T) {
	for _, kind := range []string{"file", "directory", "hardlink"} {
		t.Run(kind, func(t *testing.T) {
			root := t.TempDir()
			victim := filepath.Join(t.TempDir(), "file")
			if err := os.WriteFile(victim, []byte("keep"), 0600); err != nil {
				t.Fatal(err)
			}
			name := "file"
			var err error
			switch kind {
			case "file":
				err = os.Symlink(victim, filepath.Join(root, name))
			case "directory":
				err = os.Symlink(filepath.Dir(victim), filepath.Join(root, "link"))
				name = "link/file"
			case "hardlink":
				err = os.Link(victim, filepath.Join(root, name))
			}
			if err != nil {
				t.Fatal(err)
			}
			archive := filepath.Join(t.TempDir(), "backup.tar.gz")
			if err := writeTestArchive(archive, name, "restore"); err != nil {
				t.Fatal(err)
			}
			err = extractTarGzSafe(archive, root)
			if (kind == "hardlink") != (err == nil) {
				t.Fatalf("unexpected result %s: %v", kind, err)
			}
			if data, err := os.ReadFile(victim); err != nil || string(data) != "keep" {
				t.Fatal("modified linked data")
			}
		})
	}
}
func TestBackupSeparatesPrivateMetadataAndRejectsBadTrailer(t *testing.T) {
	archive := filepath.Join(t.TempDir(), "backup.tar.gz")
	if err := writeTestArchiveFiles(archive, map[string]string{"htdocs/content": "ok", ".deploycp-backup/manifest.json": "private"}); err != nil {
		t.Fatal(err)
	}
	home := t.TempDir()
	if err := extractTarGzSafe(archive, home); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(home, ".deploycp-backup")); !os.IsNotExist(err) {
		t.Fatal("exposed metadata")
	}
	fi, err := os.Stat(archive)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Truncate(archive, fi.Size()-3); err != nil {
		t.Fatal(err)
	}
	if err := extractBackupMetadata(archive, t.TempDir()); err == nil {
		t.Fatal("accepted incomplete gzip stream")
	}
}

func TestScheduledDatabaseScope(t *testing.T) {
	dest := filepath.Join(t.TempDir(), "dumps")
	for _, conn := range []models.DatabaseConnection{
		{Host: "remote.invalid", Database: "example"},
		{Host: "127.0.0.1", Database: "host=other"},
		{Host: "::1", Database: "--option"},
	} {
		if err := DumpLocalDatabases(t.Context(), "test", []models.DatabaseConnection{conn}, dest); err == nil {
			t.Fatal("expected rejection")
		}
		if _, err := os.Stat(dest); !os.IsNotExist(err) {
			t.Fatal("partial dumps remain")
		}
	}
	if err := os.Mkdir(dest, 0700); err != nil {
		t.Fatal(err)
	}
	if err := DumpLocalDatabases(t.Context(), "test", nil, dest); err == nil {
		t.Fatal("existing directory reused")
	}
	if _, err := os.Stat(dest); err != nil {
		t.Fatal(err)
	}
}
