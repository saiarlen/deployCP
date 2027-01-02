package views

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"deploycp/internal/branding"
	"deploycp/internal/config"
)

func TestAuthBranding(t *testing.T) {
	choice := branding.Choice{Name: "Orbit & Co", Logo: "shield", Favicon: "cube"}
	engine := NewEngine(&config.Config{}, func() branding.Choice { return choice })
	if err := engine.Load(); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, view, required string
		extra                map[string]any
	}{
		{"setup", "auth_setup", `name="setup_token"`, map[string]any{"TokenRequired": true}},
		{"login", "auth_login", `name="captcha_answer"`, nil},
		{"verify", "auth_login", `name="verification_code"`, map[string]any{"Verification": "fixture"}},
		{"approval", "auth_factor", `name="code"`, map[string]any{"Approval": true, "FactorEnabled": true, "Target": "/"}},
		{"required", "auth_factor", `action="/profile/factor/start"`, map[string]any{"EnrollmentRequired": true, "Accent": "#2857DD", "Theme": "system"}},
		{"enroll", "auth_factor", `pattern="[0-9]{6}"`, map[string]any{"QR": "", "Secret": "sample", "Ticket": "test"}},
		{"recovery", "auth_factor", "sample-code", map[string]any{"Codes": []string{"sample-code"}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			data := map[string]any{
				"AppName": "DeployCP", "Title": "Sign in", "CurrentYear": 2026,
				"Theme": "light", "Accent": "blue", "Flash": "", "AssetVersion": "test",
				"CSRFToken": "test", "Message": "", "Approval": false, "EnrollmentRequired": false,
				"Codes": []string{}, "Verification": "", "CaptchaToken": "test", "CaptchaExpression": "5 + 6",
			}
			for k, v := range tc.extra {
				data[k] = v
			}
			var out bytes.Buffer
			if err := engine.Render(&out, tc.view, data); err != nil {
				t.Fatal(err)
			}
			html := out.String()
			for _, fragment := range []string{tc.required, `d="` + choice.Mark().Path + `"`, "Orbit &amp; Co", `rel="icon" type="image/svg+xml" href="` + branding.FaviconURL(choice, data["Accent"].(string)) + `"`} {
				if !strings.Contains(html, fragment) {
					t.Errorf("missing %s", fragment)
				}
			}
			if strings.Count(html, "Orbit &amp; Co") != 1 || !strings.Contains(html, "DeployCP</title>") {
				t.Error("logo name escaped its scope")
			}
			if tc.view == "auth_factor" && strings.Contains(html, "<script") {
				t.Error("sensitive page must remain script-free")
			}
			if tc.name == "required" && !strings.Contains(html, "--custom-light:#2857dd;--custom-dark:#") {
				t.Error("missing system mode custom accent")
			}
			if dir := os.Getenv("DEPLOYCP_RENDER_FIXTURES"); dir != "" {
				if err := os.MkdirAll(dir, 0700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(dir, "brand-"+tc.name+".html"), out.Bytes(), 0600); err != nil {
					t.Fatal(err)
				}
			}
		})
	}
}
