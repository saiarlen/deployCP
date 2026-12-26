package bootstrap

import (
	"path/filepath"
	"testing"
	"time"
)

func TestSessionExpiryIndependentOfSweep(t *testing.T) {
	s := newSessionStorage(filepath.Join(t.TempDir(), "panel.sqlite"))
	defer s.Close()
	if err := s.Set("active", []byte("value"), time.Hour); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Conn().Exec("INSERT INTO fiber_sessions(k,v,e) VALUES(?,?,?)", "expired", []byte("secret"), time.Now().Unix()-1); err != nil {
		t.Fatal(err)
	}
	if value, err := s.Get("expired"); err != nil || value != nil {
		t.Fatalf("expired session available: %v", err)
	}
	if value, err := s.Get("active"); err != nil || string(value) != "value" {
		t.Fatalf("active session lost: %v", err)
	}
	var n int
	if err := s.Conn().QueryRow("SELECT count(*) FROM fiber_sessions").Scan(&n); err != nil || n != 2 {
		t.Fatalf("test requires uncollected rows: %d %v", n, err)
	}
}
