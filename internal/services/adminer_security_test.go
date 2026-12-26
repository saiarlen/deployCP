package services

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"deploycp/internal/config"
)

func TestPrivateAdminerHelper(t *testing.T) {
	root := t.TempDir()
	src, err := filepath.Abs("../../assets/adminer")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(src, "adminer.php")); os.IsNotExist(err) {
		t.Skip("bundled PHP not present")
	}
	if err := os.Mkdir(filepath.Join(root, "assets"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(src, filepath.Join(root, "assets", "adminer")); err != nil {
		t.Fatal(err)
	}
	t.Chdir(root)
	cfg := &config.Config{}
	cfg.Paths.StorageRoot = root
	cfg.Security.SessionSecret = "test-secret-that-must-never-be-in-the-wrapper"
	db := &DatabaseService{cfg: cfg}
	settings := &SettingsService{cfg: cfg}
	dir, err := db.prepareAdminerHelper()
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "index.php")
	body, err := os.ReadFile(path)
	if err != nil || strings.Contains(string(body), cfg.Security.SessionSecret) {
		t.Fatal("invalid wrapper or leaked panel key")
	}
	for _, name := range []string{dir, path, filepath.Join(dir, "adminer.php")} {
		fi, err := os.Stat(name)
		if err != nil || fi.Mode().Perm()&0077 != 0 {
			t.Errorf("helper permissions %v %v", fi, err)
		}
	}
	// Verify the generated PHP against the actual Go headers without contacting a DB.
	php, err := exec.LookPath("php")
	if err != nil {
		t.Skip("PHP CLI unavailable")
	}
	t.Chdir(dir)
	token, err := db.signAdminerToken(adminerTokenPayload{Engine: "mariadb", Expires: time.Now().Add(time.Minute).Unix(), Username: "fixture", Server: "localhost", Database: "db", Password: "token-value"})
	if err != nil {
		t.Fatal(err)
	}
	for _, tt := range []struct{ engine, proof, query, form, token, want string }{
		{"mariadb", "", "", "", "", "status:403"},
		{"mariadb", settings.AdminerProof("mariadb", ""), "pgsql=host", "", "", "status:403"},
		{"postgres", settings.AdminerProof("postgres", ""), "server=host", "", "", "status:403"},
		{"postgres", settings.AdminerProof("postgres", ""), "", "auth[driver]=server", "", "status:403"},
		{"postgres", settings.AdminerProof("mariadb", ""), "", "", "", "status:403"},
		{"mariadb", settings.AdminerProof("mariadb", ""), "", "", token, "status:403"},
		{"mariadb", settings.AdminerProof("mariadb", ""), "", "", "", "auth[password]"},
		{"postgres", settings.AdminerProof("postgres", ""), "", "", "", "auth[password]"},
	} {
		cmd := exec.Command(php, "-d", "session.save_path="+root, "-d", "display_errors=0", "-r", `
 $_SERVER["HTTP_X_DEPLOYCP_ENGINE"]=$argv[1]; $_SERVER["HTTP_X_DEPLOYCP_PROOF"]=$argv[2]; $_SERVER["HTTP_X_DEPLOYCP_ADMINER_TOKEN"]=$argv[5];
 $_SERVER["REQUEST_URI"]="/"; $_SERVER["REQUEST_METHOD"]="GET"; $_SERVER["HTTP_HOST"]="localhost"; $_SERVER["REMOTE_ADDR"]="127.0.0.1";
 parse_str($argv[3],$_GET);parse_str($argv[4],$_POST);
 register_shutdown_function(function(){echo "status:".http_response_code();});
 include "index.php";`, tt.engine, tt.proof, tt.query, tt.form, tt.token)
		out, err := cmd.CombinedOutput()
		if err != nil || !strings.Contains(string(out), tt.want) {
			t.Errorf("%s %s %s want %s: %v %.340s", tt.engine, tt.query, tt.form, tt.want, err, out)
		}
	}
	// Inspect successful one-click login with a stub in the test directory.
	if err := os.WriteFile("adminer.php", []byte("<?php echo (($_SESSION['pwds']['server']['localhost']['fixture'] ?? '') === 'token-value') ? 'ok' : 'error';"), 0600); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(php, "-d", "session.save_path="+root, "-r", `$_SERVER["HTTP_X_DEPLOYCP_ENGINE"]="mariadb";$_SERVER["HTTP_X_DEPLOYCP_ADMINER_TOKEN"]=$argv[1];$_SERVER["HTTP_X_DEPLOYCP_PROOF"]=$argv[2];include "index.php";`, token, settings.AdminerProof("mariadb", token))
	if out, err := cmd.CombinedOutput(); err != nil || string(out) != "ok" {
		t.Errorf("one-click login: %v %.160s", err, out)
	}
}
