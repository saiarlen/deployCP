package views

import (
	"encoding/json"

	"deploycp/internal/branding"
)

func brandIcons() string {
	data, _ := json.Marshal(branding.Icons())
	return string(data)
}
