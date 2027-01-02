package services

import (
	"encoding/json"
	"errors"
	"strings"

	"deploycp/internal/branding"
	"deploycp/internal/feedback"
	"gorm.io/gorm"
)

const brandingKey = "panel_branding"

// Branding is shared by all users. Cache the small snapshot to avoid a database
// query on every page, including unauthenticated sign-in and recovery screens.
func (s *SettingsService) Branding() branding.Choice {
	s.brandMu.Lock()
	defer s.brandMu.Unlock()
	if s.brand == nil {
		var b branding.Choice
		raw, err := s.repo.Get(brandingKey)
		if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
			return branding.Choice{Logo: "bolt"}
		}
		if json.Unmarshal([]byte(raw), &b) != nil || !b.Valid() {
			b = branding.Choice{Logo: "bolt"}
		}
		s.brand = &b
	}
	return *s.brand
}

func (s *SettingsService) SaveBranding(b branding.Choice, actor *uint, ip string) error {
	b.Name = strings.Trim(b.Name, " ")
	if !b.Valid() {
		return feedback.Failure("CHECK_INPUT", "Check the logo name and icons.", "Use up to 32 printable characters and choose an icon from the list.")
	}
	raw, err := json.Marshal(b)
	if err != nil {
		return err
	}
	s.brandMu.Lock()
	defer s.brandMu.Unlock()
	if err = s.repo.Set(brandingKey, string(raw), false); err != nil {
		return err
	}
	s.brand = &b
	s.audit.Record(actor, "settings.branding", "setting", brandingKey, ip, map[string]any{"custom_name": b.Name != "", "logo": b.Logo, "favicon": b.Favicon})
	return nil
}

func (s *SettingsService) SetPanelAccent(actor *uint, ip, accent string) error {
	if actor == nil || *actor == 0 || !branding.ValidAccent(accent) {
		return errors.New("invalid panel accent")
	}
	if err := s.repo.SetPanelAccent(*actor, accent); err != nil {
		return err
	}
	s.audit.Record(actor, "settings.accent", "setting", "panel_accent", ip, map[string]any{"accent": accent})
	return nil
}
