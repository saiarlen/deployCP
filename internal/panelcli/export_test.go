package panelcli

import (
	"os"
	"path/filepath"
	"testing"
)

func TestCollectExports(t *testing.T) {
	for _, kind := range []string{"valid", "symlink", "hardlink", "empty", "misnamed", "permissions", "owner", "directory"} {
		t.Run(kind, func(t *testing.T) {
			dest := t.TempDir()
			dir := filepath.Join(dest, ".work", "sql")
			must := func(err error) {
				t.Helper()
				if err != nil {
					t.Fatal(err)
				}
			}
			must(os.MkdirAll(dir, 0700))
			uid := uint32(os.Geteuid())
			file := filepath.Join(dir, "1.sql")
			must(os.WriteFile(file, []byte("sql"), 0600))
			switch kind {
			case "symlink":
				must(os.Symlink(file, filepath.Join(dir, "2.sql")))
			case "hardlink":
				must(os.Link(file, filepath.Join(dest, "source")))
			case "empty":
				must(os.Truncate(file, 0))
			case "misnamed":
				must(os.Rename(file, filepath.Join(dir, "1.sql.gz")))
			case "permissions":
				must(os.Chmod(file, 0644))
			case "owner":
				uid++
			case "directory":
				must(os.Mkdir(filepath.Join(dir, "2.sql"), 0700))
			}
			err := collectExports(dest, uid)
			if kind == "valid" {
				must(err)
				data, e := os.ReadFile(filepath.Join(dest, "1.sql"))
				must(e)
				if string(data) != "sql" {
					t.Fatal("wrong dump")
				}
			} else if err == nil {
				t.Fatalf("accepted %s", kind)
			}
		})
	}
}
