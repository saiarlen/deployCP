package hostops

import (
	"strings"
	"testing"
)

func TestTimezoneRequest(t *testing.T) {
	for _, zone := range []string{"UTC", "Asia/Kolkata", "America/New_York", "Etc/GMT+5"} {
		r := Request{Operation: "timezone", Timezone: zone}
		if r.Check() != nil {
			t.Error(zone)
		}
		r.Unit = "cron"
		if r.Check() == nil {
			t.Error("mixed request")
		}
	}
	for _, zone := range []string{"", "Local", "../UTC", "/etc/passwd", "right/UTC", "UTC'", "UTC\n", "Asia/NoSuchZone", "UTC;shutdown"} {
		if (Request{Operation: "timezone", Timezone: zone}).Check() == nil {
			t.Error(zone)
		}
	}
	s := siteRecord{DefaultTimezone: "Asia/Kolkata"}
	if !strings.Contains(s.poolText(), "php_value[date.timezone] = Asia/Kolkata") {
		t.Fatal("missing default")
	}
	s.PHPOverrides.Timezone = "Europe/Paris"
	if !strings.Contains(s.poolText(), "php_admin_value[date.timezone] = Europe/Paris") || strings.Contains(s.poolText(), "Kolkata") {
		t.Fatal("lost override")
	}
}
