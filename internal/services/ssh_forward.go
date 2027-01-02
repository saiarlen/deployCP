package services

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"

	"deploycp/internal/feedback"
	"deploycp/internal/hostops"
	"deploycp/internal/models"
)

type ForwardChoice struct {
	Key, Label string
	Port       int
	Selected   bool
	target     hostops.ForwardTarget
}

func forwardChoices(site *models.Website, dbs []models.DatabaseConnection, caches []models.RedisConnection, relays []hostops.RelayRecord, current []hostops.ForwardTarget) []ForwardChoice {
	out := []ForwardChoice{}
	if !site.Enabled {
		return out
	}
	seen := map[int]int{}
	add := func(label string, t hostops.ForwardTarget) {
		if !t.Valid() {
			return
		}
		selected := slices.Contains(current, t)
		// Multiple SQL databases share a listener. Preserve the original
		// grant when a newer database sorts ahead of it.
		if i, exists := seen[t.Port]; exists && (!selected || out[i].Selected) {
			return
		}
		key := fmt.Sprintf("%s:%d:%d:%s:%s", t.Kind, t.Port, t.Resource, t.Name, t.Revision)
		choice := ForwardChoice{key, label, t.Port, selected, t}
		if i, exists := seen[t.Port]; exists {
			out[i] = choice
			return
		}
		seen[t.Port] = len(out)
		out = append(out, choice)
	}
	// The legacy list also matches labels. Only explicit links grant access.
	linked := func(web, app *uint) bool {
		return web != nil && *web == site.ID && app == nil || web == nil && app != nil && *app == site.ID
	}
	if site.Type == "proxy" && site.AppRuntime != "" && site.Host == "127.0.0.1" {
		add("Application", hostops.ForwardTarget{Kind: "runtime", Port: site.Port})
	}
	for _, r := range relays {
		if site.Type == "docker" && r.ID == site.ID && r.Domain == site.ManagedDomain() && r.Local && r.Enabled && !r.Pending && r.Status == "Active" {
			add(fmt.Sprintf("Docker · %s:%d", r.Service, r.Target), hostops.ForwardTarget{Kind: "relay", Port: r.Port, Revision: r.Revision})
		}
	}
	for _, db := range dbs {
		if linked(db.WebsiteID, db.GoAppID) && LocalDatabaseHost(db.Host) && (db.Engine == "mariadb" || db.Engine == "postgres") {
			add(map[string]string{"mariadb": "MariaDB", "postgres": "PostgreSQL"}[db.Engine], hostops.ForwardTarget{Kind: db.Engine, Name: db.Database, Resource: db.ID, Port: db.Port})
		}
	}
	for _, r := range caches {
		if linked(r.WebsiteID, r.GoAppID) && LocalDatabaseHost(r.Host) {
			add("Redis", hostops.ForwardTarget{Kind: "redis", Resource: r.ID, Port: r.Port})
		}
	}
	return out
}

func (s *WebsiteService) ForwardOptions(ctx context.Context, site *models.Website, user *models.SiteUser, dbs []models.DatabaseConnection, caches []models.RedisConnection) (hostops.ForwardRequest, []ForwardChoice, error) {
	var q hostops.ForwardRequest
	ref, e := managedRef(site)
	if e != nil || !s.cfg.App.Separated || user == nil || !user.IsActive || !user.SSHEnabled || user.UID == nil || user.GID == nil || user.HomeDirectory != ref.Home() || user.Shell != "/usr/local/bin/deploycp-rshell" ||
		(site.SiteUser.ID != user.ID && (user.WebsiteID == nil || *user.WebsiteID != site.ID || user.RestrictedPolicy != DelegatedSSH)) {
		return q, nil, errors.New("select an active managed SSH login on this site")
	}
	q.SiteRef = ref
	q.Login = hostops.Login{User: user.Username, UID: *user.UID, GID: *user.GID}
	data, e := hostops.Call(ctx, hostops.Request{Operation: "ssh-forward-list", Forward: &q}, nil)
	if e != nil || json.Unmarshal([]byte(data), &q.Targets) != nil {
		return q, nil, feedback.Failure("SSH_PERMISSIONS", "could not verify SSH permissions", "")
	}
	var relays []hostops.RelayRecord
	if site.Type == "docker" {
		relays, e = DockerRelays(ctx, site)
		if e != nil {
			// An unavailable Docker inventory must not prevent turning off access.
			if len(q.Targets) > 0 {
				return q, []ForwardChoice{}, nil
			}
			return q, nil, e
		}
	}
	return q, forwardChoices(site, dbs, caches, relays, q.Targets), nil
}

func selectedTargets(choices []ForwardChoice, keys []string) ([]hostops.ForwardTarget, error) {
	var selected []hostops.ForwardTarget
	for _, c := range choices {
		if slices.Contains(keys, c.Key) {
			selected = append(selected, c.target)
		}
	}
	if len(selected) != len(keys) || len(keys) == 0 || len(keys) > 16 {
		return nil, errors.New("select 1–16 current destinations for this site")
	}
	return selected, nil
}

func (s *WebsiteService) SaveForwarding(ctx context.Context, q hostops.ForwardRequest, choices []ForwardChoice, enabled bool, keys []string, actor *uint, ip string) error {
	if !s.cfg.App.Separated || s.cfg.Features.PlatformMode == "dryrun" {
		return errors.New("managed SSH required")
	}
	q.Previous = q.Revision()
	q.Targets = nil
	if enabled {
		targets, e := selectedTargets(choices, keys)
		if e != nil {
			return e
		}
		q.Targets = targets
	}
	_, err := hostops.Call(ctx, hostops.Request{Operation: "ssh-forward-set", Forward: &q}, nil)
	var ports []int
	for _, t := range q.Targets {
		ports = append(ports, t.Port)
	}
	s.audit.Record(actor, "ssh-forward-set", "website", fmt.Sprint(q.ID), ip, map[string]any{"username": q.User, "ports": ports, "success": err == nil})
	if err != nil {
		return feedback.Failure("SSH_FORWARDING", "could not apply SSH forwarding.", "Verify the site, selected services and SSH configuration")
	}
	return nil
}
