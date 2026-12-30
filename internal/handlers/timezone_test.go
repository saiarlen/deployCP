package handlers

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"deploycp/internal/utils"
)

func TestBackupResultInPanelZone(t *testing.T) {
	loc, err := time.LoadLocation("Asia/Kolkata")
	if err != nil {
		t.Fatal(err)
	}
	defer utils.SetPanelLocation(utils.PanelLocation())
	utils.SetPanelLocation(loc)
	root := t.TempDir()
	dir := filepath.Join(root, "system")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	ts := time.Date(2026, 12, 31, 20, 0, 0, 0, time.UTC)
	if err := os.WriteFile(filepath.Join(dir, "backup.status"), []byte("complete "+strconv.FormatInt(ts.Unix(), 10)+" true"), 0600); err != nil {
		t.Fatal(err)
	}
	if got := backupResult(root); !strings.HasPrefix(got, "Local and encrypted copies saved") || !strings.HasSuffix(got, "01 Jan 01:30 IST") {
		t.Fatalf("unexpected result %q", got)
	}
}
