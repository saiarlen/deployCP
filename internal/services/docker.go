package services

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
	"time"

	"deploycp/internal/containers"
	"deploycp/internal/hostops"
	"deploycp/internal/jobs"
	"deploycp/internal/models"
	"deploycp/internal/system"
	"deploycp/internal/utils"
)

func (s *WebsiteService) Docker(ctx context.Context, site *models.Website, req containers.Request, actor *uint, ip string) (containers.Summary, error) {
	if req.Action == "database" {
		return containers.Summary{}, errors.New("use the database handler")
	}
	return s.dockerCall(ctx, site, req, actor, ip, nil, nil)
}

func (s *WebsiteService) DockerLogs(ctx context.Context, site *models.Website, req containers.Request, actor *uint, ip string, dump io.Writer) error {
	if req.Action != "logs" || !req.Download {
		return errors.New("invalid log request")
	}
	_, err := s.dockerCall(ctx, site, req, actor, ip, nil, dump)
	return err
}
func (s *WebsiteService) DockerDatabase(ctx context.Context, site *models.Website, req containers.Request, actor *uint, ip string, sql []byte, dump io.Writer) (containers.Summary, error) {
	if req.Action != "database" || req.Check() != nil {
		return containers.Summary{}, errors.New("invalid database operation")
	}
	return s.dockerCall(ctx, site, req, actor, ip, sql, dump)
}

// Keep large SQL bodies out of the control socket. Close the local file
// even when the helper rejects the request before consuming its input.
func databaseTransfer(req containers.Request, sql []byte, dump io.Writer, send func(*os.File) (string, error)) (string, error) {
	if !req.TransferPipe() {
		return send(nil)
	}
	exporting := req.DB.Mode == "export" || req.Download
	if exporting && dump == nil || len(sql) > containers.MaxSQL {
		return "", errors.New("invalid SQL transfer")
	}
	reader, writer, e := os.Pipe()
	if e != nil {
		return "", errors.New("database transfer unavailable")
	}
	child, local := reader, writer
	if exporting {
		child, local = writer, reader
	}
	done := make(chan error, 1)
	go func() {
		defer local.Close()
		var err error
		if exporting {
			var n int64
			n, err = io.Copy(dump, io.LimitReader(local, containers.MaxDump+1))
			if n > containers.MaxDump || n == 0 && !req.Download {
				err = errors.New("empty or oversized dump")
			}
		} else {
			_, err = io.Copy(local, bytes.NewReader(sql))
		}
		done <- err
	}()
	out, err := send(child)
	child.Close()
	if e := <-done; e != nil && err == nil {
		if req.Download {
			return "", errors.New("log export exceeds 256 MiB or failed. Choose a shorter range")
		}
		err = errors.New("SQL transfer failed. Exports are limited to 256 MiB")
	}
	return out, err
}

func (s *WebsiteService) dockerCall(ctx context.Context, site *models.Website, req containers.Request, actor *uint, ip string, sql []byte, dump io.Writer) (containers.Summary, error) {
	var out containers.Summary
	d := hostops.DockerRequest{Job: req}
	if req.ID != 0 {
		if site == nil || site.ID != req.ID || site.Type != "docker" {
			return out, errors.New("Docker platform required")
		}
		ref, e := managedRef(site)
		if e != nil {
			return out, e
		}
		d.SiteRef = ref
	}
	if err := req.Check(); err != nil {
		return out, err
	}
	jobs.Resource(ctx, req.ID)
	data, err := databaseTransfer(req, sql, dump, func(stream *os.File) (string, error) {
		return hostops.Call(ctx, hostops.Request{Operation: "docker", Docker: &d}, stream)
	})
	if err != nil {
		if req.Action == "install" {
			stage, _ := strconv.Atoi(data)
			err = jobs.DockerSetupFailure(stage)
		} else if req.Action == "logs" && data == utils.ErrLogDates.Error() {
			err = utils.ErrLogDates
		} else if data != "" && len(data) <= 300 {
			err = errors.New(data)
		} else {
			err = errors.New("Docker helper unavailable. Check installation and service status")
		}
	} else if json.Unmarshal([]byte(data), &out) != nil {
		err = errors.New("invalid Docker response")
	}
	if actor != nil {
		name := "docker." + req.Action
		if req.Action == "database" {
			name += "." + req.DB.Mode
		}
		s.audit.Record(actor, name, "website", fmt.Sprint(req.ID), ip, map[string]any{"success": err == nil, "service": req.Service, "revision": req.Revision, "override": req.Confirm})
	}
	return out, err
}

func (s *PlatformOpsService) DockerHistory(id uint) ([]models.DockerMetric, error) {
	return s.repos.Websites.DockerHistory(id, time.Now().Add(-24*time.Hour))
}

type dockerWatch struct {
	revision              string
	next, recorded, since time.Time
	good, bad             int
}

func metric(id uint, s containers.Summary, at time.Time) models.DockerMetric {
	m := models.DockerMetric{WebsiteID: id, At: at, Status: s.Status, Total: len(s.Rows)}
	for _, row := range s.Rows {
		m.Restarts += row.Restarts
		if row.State != "running" {
			continue
		}
		m.Running++
		cpu, e := strconv.ParseFloat(strings.TrimSuffix(row.CPU, "%"), 64)
		part, _, _ := strings.Cut(row.Memory, " / ")
		for suffix, factor := range map[string]float64{"GiB": 1024, "MiB": 1, "KiB": 1.0 / 1024, "B": 1.0 / (1024 * 1024)} {
			if num, ok := strings.CutSuffix(part, suffix); ok {
				value, err := strconv.ParseFloat(strings.TrimSpace(num), 64)
				if err == nil && e == nil {
					m.Memory += value * factor
					m.CPU += cpu
					m.Available = true
					break
				}
			}
		}
	}
	return m
}

func (w *dockerWatch) observe(s containers.Summary, now time.Time) (alert, resolve bool) {
	if w.revision != s.Active {
		*w = dockerWatch{revision: s.Active, since: now}
	}
	w.next = now.Add(time.Duration(max(15, s.Options.Interval)) * time.Second)
	switch s.Status {
	case "Stopped", "Awaiting deployment":
		w.bad = 0
		w.good = 0
		return false, true
	case "Healthy", "Running":
		w.bad = 0
		w.good++
		return false, w.good >= max(1, s.Options.Successes)
	default:
		w.good = 0
		if now.Sub(w.since) < time.Duration(s.Options.Grace)*time.Second {
			return false, false
		}
		w.bad++
		return w.bad >= max(1, s.Options.Failures), false
	}
}

// Monitor only registered projects. Never enumerate or act on a system Docker engine.
func (s *PlatformOpsService) MonitorDocker(stop <-chan struct{}) {
	ticker := time.NewTicker(15 * time.Second)
	defer ticker.Stop()
	watches := map[uint]*dockerWatch{}
	var cleanup time.Time
	for {
		select {
		case <-stop:
			return
		case <-ticker.C:
		}
		if _, err := os.Stat("/etc/systemd/system/deploycp-container@.socket"); err != nil {
			continue
		}
		now := time.Now()
		if now.After(cleanup) {
			_ = s.repos.Websites.CleanDocker(now.Add(-24 * time.Hour))
			cleanup = now.Add(time.Hour)
		}
		sites, e := s.repos.Websites.DockerSites()
		if e != nil {
			continue
		}
		seen := map[uint]bool{}
		for i := range sites {
			select {
			case <-stop:
				return
			default:
			}
			site := &sites[i]
			id := site.ID
			seen[id] = true
			w := watches[id]
			if w == nil {
				w = &dockerWatch{}
				watches[id] = w
			}
			if time.Now().Before(w.next) {
				continue
			}
			ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
			sample, e := s.websites.Docker(ctx, site, containers.Request{ID: id, Action: "sample"}, nil, "")
			cancel()
			if sample.Stage != "" {
				continue
			}
			if e != nil {
				sample = containers.Summary{Status: "Unavailable", Options: containers.Options{Failures: 3, Interval: 60}}
			}
			at := time.Now()
			alert, resolve := w.observe(sample, at)
			if at.Sub(w.recorded) >= time.Minute {
				m := metric(id, sample, at)
				if s.repos.Websites.RecordDocker(&m) == nil {
					w.recorded = at
				}
			}
			if !site.Enabled || resolve {
				_ = s.repos.Alerts.Resolve(id, "docker", at)
				continue
			}
			if alert {
				item, fresh, e := s.repos.Alerts.OpenOrUpdate(id, "docker", "warning", "Docker application "+sample.Status, at)
				if e == nil && fresh {
					s.sendAlertWebhook(item)
				}
				if sample.Options.Recover && sample.Status == "Unhealthy" {
					lock, err := system.LockOperations(s.cfg.Database.SQLitePath)
					if err == nil {
						ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
						_, _ = s.websites.Docker(ctx, site, containers.Request{ID: id, Action: "recover"}, nil, "")
						cancel()
						lock.Close()
					}
				}
			}
		}
		for id := range watches {
			if !seen[id] {
				delete(watches, id)
			}
		}
	}
}
