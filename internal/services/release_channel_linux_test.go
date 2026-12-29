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

func TestReleaseCheckStorageFailure(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err = db.AutoMigrate(&models.Setting{}); err != nil {
		t.Fatal(err)
	}
	cfg := &config.Config{}
	cfg.App.ReleaseRepo = "example/project"
	cfg.App.Version = "v1.3.2"
	svc := NewUpdateService(cfg, repositories.New(db, "").Settings, nil)
	original := http.DefaultTransport
	defer func() { http.DefaultTransport = original }()
	body := []byte(`{"tag_name":"v1.4.0","html_url":"https://github.com/example/project/releases/tag/v1.4.0"}`)
	http.DefaultTransport = channelTransport(func(req *http.Request) (*http.Response, error) {
		if req.URL.String() != "https://api.github.com/repos/example/project/releases/latest" {
			t.Fatalf("unexpected URL %s", req.URL)
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(bytes.NewReader(body)), Header: make(http.Header)}, nil
	})
	if err = svc.CheckNow(context.Background()); err != nil {
		t.Fatal(err)
	}
	before := svc.FooterView()
	if !before.UpdateAvailable || before.LatestVersion != "v1.4.0" || before.LastCheckedAt == "" {
		t.Fatalf("missing check: %+v", before)
	}
	body = []byte(`{"tag_name":"not-a-version"}`)
	if err = svc.CheckNow(context.Background()); err == nil || svc.FooterView() != before {
		t.Fatal("invalid release replaced a confirmed stable release")
	}
	if err = db.Exec("CREATE TRIGGER reject_check BEFORE UPDATE ON settings WHEN NEW.key='" + updateCheckedAtKey + "' BEGIN SELECT RAISE(ABORT,'write failure'); END").Error; err != nil {
		t.Fatal(err)
	}
	body = []byte(`{"tag_name":"v1.4.1","html_url":"https://github.com/example/project/releases/tag/v1.4.1"}`)
	if err = svc.CheckNow(context.Background()); err == nil {
		t.Fatal("check reported success despite storage failure")
	}
	if after := svc.FooterView(); after != before {
		t.Fatalf("partially saved release: %+v", after)
	}
}
