package services

import (
	"errors"
	"fmt"
)

const FactorPolicyKey = "panel_factor_policy"

func validFactorPolicy(value string) bool {
	return value == "optional" || value == "admins" || value == "everyone"
}

func (s *SettingsService) FactorPolicy() (string, error) {
	value, err := s.repo.Get(FactorPolicyKey)
	if err != nil || !validFactorPolicy(value) {
		return "", errors.New("two-factor policy unavailable")
	}
	return value, nil
}

func (s *SettingsService) SaveFactorPolicy(value string, actor *uint, ip string) error {
	if actor == nil || *actor == 0 || !validFactorPolicy(value) {
		return fmt.Errorf("choose a valid two-factor policy")
	}
	if err := s.repo.Set(FactorPolicyKey, value, false); err != nil {
		return errors.New("could not save two-factor policy")
	}
	s.audit.Record(actor, "settings.two_factor", "setting", FactorPolicyKey, ip, map[string]string{"policy": value})
	return nil
}
