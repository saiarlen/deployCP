// Package branding defines the fixed, offline artwork shared by the login and panel views.
package branding

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

type Icon struct{ ID, Label, Path string }

// All marks use a 32 × 32 view box and the even-odd fill rule. Only the ID is saved.
var icons = [...]Icon{
	{"bolt", "Bolt", "M15 1H28L16 15H3ZM14 15H29L9 32L14 18H2L4 15Z"},
	{"cloud", "Cloud", "M9 27A8 8 0 0 1 7 11.25A10 10 0 0 1 26.5 13A7.2 7.2 0 0 1 24 27ZM14 22H18V17H22L16 10L10 17H14Z"},
	{"cube", "Cube", "M16 1L30 8L16 15L2 8ZM2 11L14.5 17.3V31L2 24ZM30 11L17.5 17.3V31L30 24Z"},
	{"layers", "Layers", "M16 2L31 10L16 18L1 10ZM1 16L5 14L16 20L27 14L31 16L16 24ZM1 22L5 20L16 26L27 20L31 22L16 30Z"},
	{"terminal", "Terminal", "M5 4H27Q31 4 31 8V24Q31 28 27 28H5Q1 28 1 24V8Q1 4 5 4ZM6 11L11 16L6 21L8.5 23.5L16 16L8.5 8.5ZM16 20V23H26V20Z"},
	{"server", "Server", "M5 2H27Q30 2 30 5V12Q30 15 27 15H5Q2 15 2 12V5Q2 2 5 2ZM6 7V10H10V7ZM14 7V10H26V7ZM5 17H27Q30 17 30 20V27Q30 30 27 30H5Q2 30 2 27V20Q2 17 5 17ZM6 22V25H10V22ZM14 22V25H26V22Z"},
	{"shield", "Shield", "M16 1L29 6V14Q29 24 16 31Q3 24 3 14V6ZM8 16L14 22L25 11L22 8L14 16L11 13Z"},
	{"rocket", "Rocket", "M9 15Q15 2 30 2Q30 17 17 23ZM19 10A3 3 0 1 0 25 10A3 3 0 1 0 19 10ZM8 13L1 12L6 7L11 8ZM19 24L20 31L25 26L24 21ZM8 18L14 24L3 29Z"},
	{"mountain", "Peaks", "M1 28L13 5L20 18L24 11L32 28ZM9 23H17L13 15Z"},
	{"aperture", "Aperture", "M16 1A15 15 0 1 0 16 31A15 15 0 1 0 16 1ZM16 7L24 11V21L16 25L8 21V11ZM16 12L20 14V18L16 20L12 18V14Z"},
	{"spark", "Spark", "M14 2Q15 15 28 16Q15 17 14 31Q13 17 0 16Q13 15 14 2ZM26 0Q26 6 32 6Q26 6 26 12Q26 6 20 6Q26 6 26 0Z"},
	{"flag", "Flag", "M4 2H8V4C16 0 20 8 29 4V20C20 24 16 16 8 20V31H4Z"},
}

func Icons() [len(icons)]Icon { return icons }

func lookup(id string) Icon {
	for _, icon := range icons {
		if icon.ID == id {
			return icon
		}
	}
	return icons[0]
}

type Choice struct{ Name, Logo, Favicon string }

func (b Choice) Mark() Icon { return lookup(b.Logo) }

func (b Choice) TabIcon() Icon {
	if b.Favicon == "" {
		return b.Mark()
	}
	return lookup(b.Favicon)
}

func (b Choice) Valid() bool {
	return b.Mark().ID == b.Logo && (b.Favicon == "" || b.TabIcon().ID == b.Favicon) &&
		utf8.ValidString(b.Name) && utf8.RuneCountInString(b.Name) <= 32 &&
		strings.IndexFunc(b.Name, func(r rune) bool { return !unicode.IsPrint(r) }) < 0
}
