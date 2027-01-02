package services

import (
	"context"
	"errors"
	"fmt"
	"log"
	"strings"
	"time"

	"deploycp/internal/feedback"
	"deploycp/internal/hostops"
	"deploycp/internal/utils"
	"gorm.io/gorm"
)

func (s *SettingsService) ManagedGeneral(ctx context.Context, domain, address, timezone *string, actor *uint, ip string) error {
	if !s.cfg.App.Separated {
		return fmt.Errorf("separated controller required")
	}
	var warning string
	if timezone != nil {
		if domain != nil || address != nil {
			return fmt.Errorf("save the timezone separately from domain and FTP changes")
		}
		s.zoneMu.Lock()
		defer s.zoneMu.Unlock()
		if strings.TrimSpace(*timezone) == "" {
			return errors.New("choose a timezone")
		}
		normalized, err := s.NormalizeTimezone(*timezone)
		if err != nil {
			return err
		}
		timezone = &normalized
	}
	err := s.repo.ManagedGeneral(domain, address, timezone, func(op, previous string) error {
		if op == "timezone" {
			var e error
			warning, e = s.syncZone(ctx, *timezone)
			return e
		}
		if op == "panel-domain" {
			change := &hostops.PanelDomain{Previous: previous, Domain: *domain}
			if _, err := hostops.Call(ctx, hostops.Request{Operation: op, Panel: change}, nil); err != nil {
				return feedback.Failure("PANEL_HOSTNAME", "panel hostname change refused.", "Check DNS, ingress socket, certificate and Nginx configuration")
			}
			return nil
		}
		change := &hostops.FTPMasquerade{Previous: previous, Address: *address}
		if _, err := hostops.Call(ctx, hostops.Request{Operation: "ftp-masquerade", Masquerade: change}, nil); err != nil {
			return feedback.Failure("FTP_CONFIG", "FTP change refused.", "Check the IPv4 address, managed configuration and service status")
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
		s.zoneWarning.Store(warning)
		if err := s.ApplyTimezone(*timezone); err != nil {
			return err
		}
	}
	s.audit.Record(actor, "settings.general", "setting", "general", ip, map[string]any{"panel_custom_domain": domain, "panel_timezone": timezone, "proftpd_masquerade_address": address})
	return nil
}

func (s *SettingsService) ZoneWarning() string {
	msg, _ := s.zoneWarning.Load().(string)
	return msg
}

func (s *SettingsService) syncZone(ctx context.Context, zone string) (string, error) {
	if s.cfg.Features.PlatformMode == "dryrun" {
		return "", nil
	}
	warnings, err := hostops.Call(ctx, hostops.Request{Operation: "timezone", Timezone: zone}, nil)
	if err != nil {
		return "", errors.New("timezone sync failed. Check timedatectl and the DeployCP host service, then save again")
	}
	if warnings != "" {
		return "Timezone saved. Check " + warnings + " and save the timezone again to retry.", nil
	}
	return "", nil
}

// Only the running separated controller reconciles host settings. A missing
// preference adopts the host zone. An explicitly saved UTC is intentional.
func (s *SettingsService) StartTimezoneSync() {
	if !s.cfg.App.Separated || s.cfg.Features.PlatformMode == "dryrun" {
		return
	}
	s.zoneMu.Lock()
	defer s.zoneMu.Unlock()
	zone, err := s.repo.Get("panel_timezone")
	if errors.Is(err, gorm.ErrRecordNotFound) {
		zone = utils.HostZone()
		if zone != "" {
			err = s.repo.Set("panel_timezone", zone, false)
		}
	}
	if err != nil || zone == "" || !utils.ValidZone(zone) {
		s.zoneWarning.Store("Could not determine the server timezone. Choose a timezone and save to synchronize.")
		return
	}
	_ = s.ApplyTimezone(zone)
	// Keep panel health checks available while the host reloads services.
	go func() {
		for attempt := 0; attempt < 3; attempt++ {
			if attempt > 0 {
				time.Sleep(time.Duration(attempt) * 5 * time.Second)
			}
			s.zoneMu.Lock()
			current, e := s.repo.Get("panel_timezone")
			if e != nil || current != zone {
				s.zoneMu.Unlock()
				return
			}
			msg, e := s.syncZone(context.Background(), zone)
			if e != nil {
				msg = e.Error()
			}
			s.zoneWarning.Store(msg)
			s.zoneMu.Unlock()
			if msg == "" {
				return
			}
			log.Printf("timezone %s: %s", zone, msg)
		}
	}()
}
