package services

import "testing"

func TestManagedPHPOverrides(t *testing.T) {
	raw, err := normalizePHPAdditionalDirectives("; comment\r\ndisplay_errors=Off\r\ndate.timezone = Asia/Kolkata")
	if err != nil {
		t.Fatal(err)
	}
	settings, err := managedPHPOverrides(raw)
	if err != nil || !settings.HideErrors || settings.Timezone != "Asia/Kolkata" {
		t.Fatal(settings, err)
	}
	empty, err := managedPHPOverrides("")
	if err != nil || empty.HideErrors || empty.Timezone != "" {
		t.Fatal(empty, err)
	}
	for _, text := range []string{
		"display_errors=on", "display_errors=Off\ndisplay_errors=0",
		"date.timezone=", "date.timezone=UTC\ndate.timezone=America/New_York",
		"date.timezone=Unknown/Place", "date.timezone=UTC\nuser=root",
		"date.timezone=UTC;other", "memory_limit=900M", "include=other.conf",
	} {
		if _, err := managedPHPOverrides(text); err == nil {
			t.Errorf("accepted %q", text)
		}
	}
}
