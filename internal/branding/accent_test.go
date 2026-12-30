package branding

import "testing"

func TestAccentShades(t *testing.T) {
	for _, name := range []string{"mint", "blue", "violet", "rose", "amber"} {
		if !ValidAccent(name) || CustomAccent(name) != nil {
			t.Fatalf("invalid preset %s", name)
		}
	}
	for _, bad := range []string{"", "#abc", "#abcdff00", "#ffffff;", "red", "rgb(1,2,3)", "#12GG44"} {
		if CustomAccent(bad) != nil || ValidAccent(bad) {
			t.Fatalf("accepted invalid custom color %q", bad)
		}
	}
	luminance := func(value string) float64 {
		c := rgb(value)
		return .2126*linear(c[0]) + .7152*linear(c[1]) + .0722*linear(c[2])
	}
	for _, raw := range []string{"#000000", "#FFFFFF", "#ff00CC", "#2857DD", "#FFFF00", "#666666", "#00ff00"} {
		shades := CustomAccent(raw)
		if !ValidAccent(raw) || shades == nil {
			t.Fatal(raw)
		}
		if (luminance("#eef2f8")+.05)/(luminance(shades.Light)+.05) < 4.5 ||
			(luminance(shades.Dark)+.05)/(luminance("#202226")+.05) < 4.5 {
			t.Errorf("low contrast for %s: %+v", raw, shades)
		}
	}
}
