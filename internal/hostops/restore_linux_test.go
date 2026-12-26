package hostops

import (
	"io"
	"net"
	"os"
	"path/filepath"
	"testing"
)

func TestRestoreCommit(t *testing.T) {
	for _, mode := range []string{"commit", "reject", "disconnect", "rollback-error"} {
		t.Run(mode, func(t *testing.T) {
			home := t.TempDir()
			live := filepath.Join(home, "htdocs")
			stage := filepath.Join(home, ".incoming")
			for _, p := range []string{live, stage} {
				if err := os.Mkdir(p, 0700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(p, "entry"), []byte(p), 0700); err != nil {
					t.Fatal(err)
				}
			}
			parent, child := net.Pipe()
			defer parent.Close()
			type outcome struct {
				cleanup bool
				err     error
			}
			done := make(chan outcome, 1)
			go func() {
				defer child.Close()
				clean, err := publishApp(stage, live, child)
				done <- outcome{clean, err}
			}()
			if !restoreSignal(parent, 'R') {
				t.Fatal("no publication signal")
			}
			check := func(p, want string) {
				b, err := os.ReadFile(filepath.Join(p, "entry"))
				if err != nil || string(b) != want {
					t.Fatalf("%s: expected %s, got %q", p, want, b)
				}
			}
			check(live, stage)
			check(stage, live)
			switch mode {
			case "commit":
				io.WriteString(parent, "Y")
			case "reject":
				io.WriteString(parent, "N")
				if !restoreSignal(parent, 'B') {
					t.Fatal("missing rollback confirmation")
				}
			case "rollback-error":
				if err := os.Rename(live, live+".moved"); err != nil {
					t.Fatal(err)
				}
			}
			parent.Close()
			result := <-done
			if (result.err == nil) != (mode == "commit") || result.cleanup != (mode != "rollback-error") {
				t.Fatal(result)
			}
			switch mode {
			case "commit":
				check(live, stage)
			case "rollback-error":
				check(stage, live)
			default:
				check(live, live)
			}
		})
	}
}
