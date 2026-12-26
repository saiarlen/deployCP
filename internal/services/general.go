package services

import (
	"context"
	"fmt"

	"deploycp/internal/hostops"
)

func (s *SettingsService) ManagedGeneral(ctx context.Context, domain, address, timezone *string, actor *uint, ip string) error {
	if !s.cfg.App.Separated {
		return fmt.Errorf("separated controller required")
	}
	if timezone != nil {
		normalized, err := s.NormalizeTimezone(*timezone)
		if err != nil {
			return err
		}
		timezone = &normalized
	}
	err := s.repo.ManagedGeneral(domain, address, timezone, func(op, previous string) error {
		if op == "panel-domain" {
			change := &hostops.PanelDomain{Previous: previous, Domain: *domain}
			if _, err := hostops.Call(ctx, hostops.Request{Operation: op, Panel: change}, nil); err != nil {
				return fmt.Errorf("panel hostname change refused. Check DNS, ingress socket, certificate and Nginx configuration")
			}
			return nil
		}
		change := &hostops.FTPMasquerade{Previous: previous, Address: *address}
		if _, err := hostops.Call(ctx, hostops.Request{Operation: "ftp-masquerade", Masquerade: change}, nil); err != nil {
			return fmt.Errorf("FTP change refused. Check the IPv4 address, managed configuration and service status")
		}
		return nil
	})
	if err != nil {
		return err
	}
	if domain != nil {
		s.cfg.App.SetPanelDomain(*domain)
	}
	if timezone != nil {
		if err := s.ApplyTimezone(*timezone); err != nil {
			return err
		}
	}
	s.audit.Record(actor, "settings.general", "setting", "general", ip, map[string]any{"panel_custom_domain": domain, "panel_timezone": timezone, "proftpd_masquerade_address": address})
	return nil
}
