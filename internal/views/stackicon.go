package views

import (
	"encoding/base64"
	"encoding/json"

	"deploycp/internal/branding"
)

func panelFavicon(b branding.Choice) string {
	svg := `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 64 64"><rect width="64" height="64" rx="16" fill="#0b72ff"/><path transform="translate(8 8) scale(1.5)" fill="white" fill-rule="evenodd" d="` + b.TabIcon().Path + `"/></svg>`
	return "data:image/svg+xml;base64," + base64.StdEncoding.EncodeToString([]byte(svg))
}

func brandIcons() string {
	data, _ := json.Marshal(branding.Icons())
	return string(data)
}
