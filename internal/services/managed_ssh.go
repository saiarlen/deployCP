package services

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"deploycp/internal/feedback"
	"deploycp/internal/hostops"
	"deploycp/internal/models"
	"deploycp/internal/utils"
	"deploycp/internal/validators"
)

const DelegatedSSH = "managed-ssh"

func (s *WebsiteService) ManageSSH(ctx context.Context, id, uid uint, op, username, password string, actor *uint, ip string) (string, error) {
	if !s.cfg.App.Separated {
		return "", fmt.Errorf("separated platform required")
	}
	site, err := s.repo.Find(id)
	if err != nil {
		return "", err
	}
	ref, err := managedRef(site)
	if err != nil {
		return "", err
	}
	req := &hostops.SSHAccount{SiteRef: ref}
	var item *models.SiteUser
	if op == "ssh-create" {
		username = strings.TrimSpace(username)
		if err = validators.ValidateUsername(username); err != nil {
			return "", err
		}
		if uid != 0 || username == site.SiteUser.Username {
			return "", fmt.Errorf("select a new username")
		}
		item = &models.SiteUser{Username: username, HomeDirectory: ref.Home(), AllowedRoot: ref.Home(), WebsiteID: &id, IsActive: true, SSHEnabled: true, Shell: "/usr/local/bin/deploycp-rshell", RestrictedPolicy: DelegatedSSH}
	} else {
		item, err = s.siteUsers.Find(uid)
		if err != nil || item.WebsiteID == nil || *item.WebsiteID != id || item.ID == site.SiteUser.ID || item.RestrictedPolicy != DelegatedSSH || item.UID == nil || item.GID == nil || item.HomeDirectory != ref.Home() || !item.SSHEnabled || !item.IsActive {
			return "", fmt.Errorf("select an additional managed account on this platform")
		}
		req.UID = *item.UID
		req.GID = *item.GID
	}
	req.User = item.Username
	generated := ""
	if op != "ssh-delete" {
		if password == "" {
			generated = utils.GeneratePassword()
			password = generated
		}
		req.Password = password
	}
	err = s.siteUsers.ManagedSSH(site, item, op, func() error {
		out, err := hostops.Call(ctx, hostops.Request{Operation: op, SSH: req}, nil)
		if err != nil {
			return feedback.Failure("SSH_CHANGE", "SSH operation refused.", "Check username, password (12+ characters), site ownership and active sessions")
		}
		if op == "ssh-create" {
			var result hostops.Login
			if json.Unmarshal([]byte(out), &result) != nil || result.User != req.User || result.UID < 1000 || result.GID < 1000 {
				return fmt.Errorf("could not verify new login")
			}
			item.UID = &result.UID
			item.GID = &result.GID
		}
		return nil
	})
	if err != nil {
		return "", err
	}
	s.audit.Record(actor, op, "site_user", fmt.Sprint(item.ID), ip, map[string]any{"username": item.Username, "website": id})
	return generated, nil
}
