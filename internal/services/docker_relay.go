package services

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"deploycp/internal/hostops"
	"deploycp/internal/jobs"
	"deploycp/internal/models"
)

func DockerRelays(ctx context.Context, site *models.Website) ([]hostops.RelayRecord, error) {
	var q hostops.RelayRequest
	if site != nil {
		ref, e := managedRef(site)
		if e != nil || site.Type != "docker" {
			return nil, errors.New("managed Docker platform required")
		}
		q.SiteRef = ref
	}
	return readRelays(ctx, "relay-list", q)
}

func readRelays(ctx context.Context, op string, q hostops.RelayRequest) ([]hostops.RelayRecord, error) {
	var result []hostops.RelayRecord
	data, err := hostops.Call(ctx, hostops.Request{Operation: op, Relay: &q}, nil)
	if err != nil || json.Unmarshal([]byte(data), &result) != nil {
		return nil, errors.New("could not verify TCP relay reservations")
	}
	return result, nil
}

func relayConflict(rows []hostops.RelayRecord, port int) error {
	for _, r := range rows {
		if r.Port == port {
			return fmt.Errorf("Port %d is reserved by the Docker relay for %s → %s:%d.", port, r.Domain, r.Service, r.Target)
		}
	}
	return nil
}

func (s *WebsiteService) ChangeRelay(ctx context.Context, site *models.Website, op string, q hostops.RelayRequest, actor *uint, ip string) (err error) {
	ref, e := managedRef(site)
	if e != nil || site.Type != "docker" || !s.cfg.App.Separated {
		return errors.New("managed Docker platform required")
	}
	if s.cfg.Features.PlatformMode == "dryrun" {
		return errors.New("TCP relay changes are unavailable in dry-run mode")
	}
	q.SiteRef = ref
	req := hostops.Request{Operation: op, Relay: &q}
	if !validRuntimePort(q.Port) || q.Port == 2024 {
		return errors.New("choose a server port from 1024 to 65535, excluding panel port 2024")
	}
	if req.Check() != nil {
		return errors.New("check the service, container port and allowed sources")
	}
	if op != "relay-check" {
		jobs.Resource(ctx, ref.ID)
		defer func() {
			s.audit.Record(actor, "docker."+op, "website", fmt.Sprint(ref.ID), ip, map[string]any{"service": q.Service, "port": q.Port, "target": q.Target, "sources": len(q.Sources), "local": q.Local, "success": err == nil})
		}()
	}
	if op != "relay-remove" && op != "relay-disable" {
		if q.Port == s.cfg.App.Port {
			return errors.New("port reserved by the control panel")
		}
		apps, e := s.appRepo.PortAssignments(q.Port)
		if e != nil {
			return errors.New("could not verify runtime assignments")
		}
		for _, app := range apps {
			if appBindingsConflict(app.Host, app.Port, "0.0.0.0", q.Port) {
				return fmt.Errorf("Port %d is already assigned to platform %s.", q.Port, strings.TrimSpace(app.Name))
			}
		}
		if op == "relay-add" || op == "relay-check" {
			rows, e := readRelays(ctx, "relay-reservation", hostops.RelayRequest{Port: q.Port})
			if e != nil {
				return e
			}
			if e = relayConflict(rows, q.Port); e != nil {
				return e
			}
		}
	}
	data, e := hostops.Call(ctx, req, nil)
	if e != nil {
		if data != "" && len(data) < 300 {
			return errors.New(data)
		}
		return errors.New("relay worker unavailable. Refresh to verify the current policy")
	}
	return nil
}
