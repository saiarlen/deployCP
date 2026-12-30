package branding

import (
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

func ValidAccent(value string) bool {
	switch value {
	case "mint", "blue", "violet", "rose", "amber":
		return true
	}
	return rgb(value) != nil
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
