package utils

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestTailLog(t *testing.T) {
	p := filepath.Join(t.TempDir(), "log")
	for _, data := range []string{"", "one", "a\nb\nc\n", strings.Repeat("0123456789abcdef", 1024) + "\nend\n", strings.Repeat("longer log line\n", 4000)} {
		if err := os.WriteFile(p, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
		for _, n := range []int{0, 1, 2, 3, 1500, 4001} {
			rows := strings.Split(data, "\n")
			want := strings.Join(rows[max(0, len(rows)-n):], "\n")
			got, err := TailLog(p, n)
			if err != nil || got != want {
				t.Fatalf("size=%d lines=%d got=%d want=%d err=%v", len(data), n, len(got), len(want), err)
			}
		}
	}
	if err := os.Truncate(p, 1<<30); err != nil {
		t.Fatal(err)
	}
	got, err := TailLog(p, 3)
	if err != nil || len(got) > maxLogBytes+64 || !strings.HasPrefix(got, "[Earlier log data omitted]") {
		t.Fatal("missing bound")
	}
}
func BenchmarkTailLargeLog(b *testing.B) {
	path := filepath.Join(b.TempDir(), "log")
	f, err := os.Create(path)
	if err != nil {
		b.Fatal(err)
	}
	if _, err := f.Seek(1<<30, 0); err != nil {
		b.Fatal(err)
	}
	if _, err := f.WriteString(strings.Repeat("test log line\n", 2000)); err != nil {
		b.Fatal(err)
	}
	f.Close()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := TailLog(path, 200); err != nil {
			b.Fatal(err)
		}
	}
}
