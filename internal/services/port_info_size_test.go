package services

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"deploycp/internal/config"
	"deploycp/internal/models"
)

func TestPortInfoDiskUsage(t *testing.T) {
	cfg := &config.Config{}
	s := NewPortInfoService(cfg, nil, nil)
	dir := t.TempDir()
	app := models.GoApp{ID: 1, WorkingDirectory: dir}
	check := func(expected string) {
		t.Helper()
		if got := s.row(t.Context(), app).Disk; got != expected {
			t.Fatalf("%s disk %q, want %q", app.Runtime, got, expected)
		}
	}
	check("0 B")
	if err := os.WriteFile(filepath.Join(dir, "file"), make([]byte, 182), 0600); err != nil {
		t.Fatal(err)
	}
	for _, runtime := range []string{"go", "node", "python"} {
		app.Runtime = runtime
		check("182 B")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	app.Port = 8081
	if row := s.row(ctx, app); row.Disk != "Unavailable" || row.Port != app.Port || row.Status != "Unknown" {
		t.Fatalf("unexpected canceled row: %+v", row)
	}
	cfg.App.Separated = true
	check("Unavailable")
	cfg.App.Separated = false
	app.WorkingDirectory = filepath.Join(dir, "missing")
	check("Unavailable")
}
