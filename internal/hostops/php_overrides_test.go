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
