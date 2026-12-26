package config

import (
	"strings"
	"testing"
)

func TestInstalledDefaultsFailClosed(t *testing.T) {
	c := Config{}
	c.App.Env = "production"
	c.App.Host = "127.0.0.1"
	c.App.Port = 2024
	c.Database.SQLitePath = "panel.sqlite"
	c.Security.SessionHours = 24
	c.Security.CSRFEnabled = true
	c.Security.SetupTokenRequired = true
	c.Security.SessionSecret = strings.Repeat("a", 64)
	if c.Validate() != nil || c.Security.StorageKey() != c.Security.SessionSecret {
		t.Fatal("older environment must retain its key")
	}
	c.Security.DataSecret = strings.Repeat("b", 64)
	if err := c.Validate(); err != nil {
		t.Fatal(err)
	}
	for _, test := range []func(*Config){
		func(v *Config) { v.Security.CSRFEnabled = false },
		func(v *Config) { v.Security.SetupTokenRequired = false },
		func(v *Config) { v.Security.SessionSecret = "change-me-in-production-now" },
		func(v *Config) { v.Security.DataSecret = v.Security.SessionSecret },
		func(v *Config) { v.App.Host = "0.0.0.0" },
	} {
		v := c
		test(&v)
		if v.Validate() == nil {
			t.Fatal("insecure production configuration accepted")
		}
	}
}
