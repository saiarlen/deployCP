package hostops

import (
	"strings"
	"testing"
)

func TestPoolOverrideBoundary(t *testing.T) {
	edit := SiteEdit{SiteRef: SiteRef{ID: 8, Domain: "php.test"}, PHP: "8.2",
		Settings:     &PHPOptions{"128M", "60", "30", "1000", "16M", "8M"},
		PHPOverrides: PHPOverrides{Timezone: "America/New_York", HideErrors: true}}
	if err := edit.validate("site-php"); err != nil {
		t.Fatal(err)
	}
	s := siteRecord{SiteRef: edit.SiteRef, Settings: edit.Settings}
	before := s.poolText()
	s.PHPOverrides = edit.PHPOverrides
	if s.poolText() != before+"php_admin_flag[display_errors] = off\nphp_admin_value[date.timezone] = America/New_York\n" {
		t.Fatal(s.poolText())
	}
	for _, zone := range []string{"Local", "/etc/passwd", "../UTC", "UTC\nuser=root", "UTC;other", "Foo/Bar", strings.Repeat("x", 101)} {
		edit.PHPOverrides.Timezone = zone
		if edit.validate("site-php") == nil {
			t.Fatalf("accepted zone %q", zone)
		}
	}
	edit.Settings = nil
	edit.PHPOverrides = PHPOverrides{HideErrors: true}
	if edit.validate("site-edit") == nil {
		t.Fatal("ordinary edit accepted PHP overrides")
	}
}

func TestPoolDefaultsPreserveExplicitSettings(t *testing.T) {
	s := siteRecord{SiteRef: SiteRef{ID: 17, Domain: "studio.test"}, Kind: "php", PHP: "8.5", User: "studio"}
	legacy, current := s.poolConfig(false), s.poolText()
	if !strings.HasPrefix(current, legacy) || strings.Contains(legacy, "php_value") || strings.Contains(current, "php_admin_value") {
		t.Fatal(current)
	}
	for _, line := range []string{"memory_limit] = 256M", "max_execution_time] = 60", "max_input_time] = 60", "max_input_vars] = 1000", "post_max_size] = 64M", "upload_max_filesize] = 64M"} {
		if strings.Count(current, "php_value["+line+"\n") != 1 {
			t.Errorf("missing %s", line)
		}
	}
	s.Settings = &PHPOptions{"128M", "120", "30", "5000", "32M", "8M"}
	s.PHPOverrides = PHPOverrides{HideErrors: true}
	if s.poolText() != s.poolConfig(false) || !strings.Contains(s.poolText(), "php_admin_value[upload_max_filesize] = 8M") || strings.Contains(s.poolText(), "php_value[") {
		t.Fatal("changed a configured pool")
	}
}
