package utils

import (
	"os"
	"path/filepath"
	"testing"
)

func TestHostZoneReadsCurrentClock(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "zoneinfo")
	local := filepath.Join(root, "localtime")
	hint := filepath.Join(root, "timezone")
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(os.MkdirAll(dir+"/Asia", 0755))
	must(os.WriteFile(dir+"/Asia/Kolkata", []byte("TZif-asian"), 0644))
	must(os.WriteFile(dir+"/UTC", []byte("TZif-utc"), 0644))
	must(os.WriteFile(hint, []byte("Asia/Kolkata\n"), 0644))
	check := func(want string) {
		t.Helper()
		if got := hostZone(local, hint, dir); got != want {
			t.Fatalf("host zone %q want %q", got, want)
		}
	}
	check("")
	must(os.Symlink("zoneinfo/UTC", local))
	check("UTC")
	must(os.Remove(local))
	must(os.WriteFile(local, []byte("TZif-asian"), 0644))
	check("Asia/Kolkata")
	must(os.WriteFile(local, []byte("TZif-utc"), 0644))
	check("UTC")
	must(os.WriteFile(local, []byte("TZif-other"), 0644))
	check("")
}
