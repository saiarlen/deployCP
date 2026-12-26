package services

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"os"
	"testing"

	"deploycp/internal/config"
	"deploycp/internal/models"
	"deploycp/internal/repositories"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

type channelTransport func(*http.Request) (*http.Response, error)

func (f channelTransport) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }

// Invoked by tests/bootstrap-linux.sh under the installed controller UID.
// Only GitHub is simulated. The local worker and its policy store are real.
func TestInstalledChannelRefresh(t *testing.T) {
	if os.Getenv("DEPLOYCP_DISPOSABLE_TEST") != "1" || os.Geteuid() == 0 {
		t.Skip("isolated Linux controller required")
	}
	if _, err := os.Stat("/.dockerenv"); err != nil {
		t.Skip("Docker only")
	}
	body, err := os.ReadFile("/tmp/dashboard-channel.json")
	if err != nil {
		t.Fatal(err)
	}
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&models.Setting{}); err != nil {
		t.Fatal(err)
	}
	cfg := &config.Config{}
	cfg.App.Separated = true
	cfg.App.Version = "v1.2.5"
	cfg.App.ReleaseRepo = "ignored/location"
	settings := repositories.New(db, "").Settings
	svc := NewUpdateService(cfg, settings, nil)
	original := http.DefaultTransport
	defer func() { http.DefaultTransport = original }()
	var count int
	http.DefaultTransport = channelTransport(func(req *http.Request) (*http.Response, error) {
		count++
		var response []byte
		switch req.URL.String() {
		case "https://github.com/other/project/releases/latest/download/deploycp-channel.json":
			response = body
		case "https://api.github.com/repos/final/project/releases/latest":
			response = []byte(`{"tag_name":"v1.2.6","html_url":"https://invalid.example/"}`)
		default:
			t.Fatalf("unexpected request %s", req.URL)
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(bytes.NewReader(response)), Header: make(http.Header)}, nil
	})
	if err = svc.CheckNow(context.Background()); err != nil {
		t.Fatal(err)
	}
	link, err := settings.Get(updateLatestURLKey)
	if err != nil || count != 2 || link != "https://github.com/final/project/releases/tag/v1.2.6" {
		t.Fatalf("destination: %q, error %v", link, err)
	}
}
