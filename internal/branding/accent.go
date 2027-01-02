package branding

import (
	"encoding/base64"
	"encoding/hex"
	"math"
)

type Shades struct {
	Light string `json:"light"`
	Dark  string `json:"dark"`
}

func rgb(value string) []byte {
	if len(value) != 7 || value[0] != '#' {
		return nil
	}
	color, err := hex.DecodeString(value[1:])
	if err != nil {
		return nil
	}
	return color
}

// Use the light palette for the white glyph on the browser tab, regardless
// of the browser's own tab strip theme.
var presets = map[string]string{
	"mint": "#08765b", "blue": "#2857dd", "violet": "#7243c4", "rose": "#bf3560", "amber": "#995504",
}

func ValidAccent(value string) bool { return presets[value] != "" || rgb(value) != nil }

func AccentColor(value string) string {
	if color := presets[value]; color != "" {
		return color
	}
	if shades := CustomAccent(value); shades != nil {
		return shades.Light
	}
	return presets["mint"]
}

func FaviconURL(b Choice, accent string) string {
	svg := `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 64 64"><rect width="64" height="64" rx="16" fill="` + AccentColor(accent) + `"/><path transform="translate(8 8) scale(1.5)" fill="white" fill-rule="evenodd" d="` + b.TabIcon().Path + `"/></svg>`
	return "data:image/svg+xml;base64," + base64.StdEncoding.EncodeToString([]byte(svg))
}

// Keep the selected RGB value when legible. Otherwise mix towards
// black or white until links and filled buttons work on the panel surfaces.
func CustomAccent(value string) *Shades {
	base := rgb(value)
	if base == nil {
		return nil
	}
	shade := func(target int) string {
		var color [3]byte
		for step := 0; step <= 20; step++ {
			for i, c := range base {
				color[i] = byte((int(c)*(20-step) + target*step + 10) / 20)
			}
			y := .2126*linear(color[0]) + .7152*linear(color[1]) + .0722*linear(color[2])
			if (target == 0 && y <= .14) || (target == 255 && y >= .32) {
				break
			}
		}
		return "#" + hex.EncodeToString(color[:])
	}
	return &Shades{Light: shade(0), Dark: shade(255)}
}

func linear(c byte) float64 {
	v := float64(c) / 255
	if v <= .04045 {
		return v / 12.92
	}
	return math.Pow((v+.055)/1.055, 2.4)
}
