package services

import (
	"context"
	"fmt"

	"deploycp/internal/hostops"
	"deploycp/internal/models"
	"deploycp/internal/utils"
	"golang.org/x/crypto/bcrypt"
)

func (s *WebsiteService) ManagedRule(ctx context.Context, id, ruleID uint, op, value string, auth *models.BasicAuth, cloud *models.CloudflareConfig, actor *uint, ip string) error {
	if !s.cfg.App.Separated {
		return fmt.Errorf("separated platform required")
	}
	site, err := s.repo.Find(id)
	if err != nil {
		return err
	}
	ref, err := managedRef(site)
	if err != nil {
		return err
	}
	change := &hostops.RuleChange{SiteRef: ref}
	if auth != nil && auth.Enabled {
		pass, err := utils.DecryptString(s.cfg.Security.StorageKey(), auth.PasswordEnc)
		if err != nil || pass == "" {
			return fmt.Errorf("a valid password is required")
		}
		hash, err := bcrypt.GenerateFromPassword([]byte(pass), 10)
		if err != nil {
			return fmt.Errorf("use a password of at most 72 bytes")
		}
		change.Enabled = true
		value = auth.Username
		change.Hash = string(hash)
		change.Exempt = utils.SplitLinesComma(auth.WhitelistedIPs)
	}
	if cloud != nil {
		change.Enabled = cloud.Enabled
	}
	err = s.repo.WebRule(id, ruleID, op, value, auth, cloud, func(v string) error {
		change.Value = v
		if _, err := hostops.Call(ctx, hostops.Request{Operation: op, Rule: change}, nil); err != nil {
			return fmt.Errorf("rule rejected. Check the value, existing rules and managed configuration")
		}
		return nil
	})
	if err == nil {
		s.audit.Record(actor, op, "website", fmt.Sprint(id), ip, ref)
	}
	return err
}

func (s *WebsiteService) ManagedCache(ctx context.Context, site *models.Website, item *models.VarnishConfig, actor *uint, ip string) error {
	ref, err := managedRef(site)
	if err != nil {
		return err
	}
	if !s.cfg.App.Separated || item == nil || item.WebsiteID != ref.ID || item.Server != "127.0.0.1:6081" {
		return fmt.Errorf("use the managed local Varnish service")
	}
	change := managedCacheChange(ref, item)
	err = s.repo.ManagedCache(item, func() error {
		if _, err := hostops.Call(ctx, hostops.Request{Operation: "site-cache", Cache: change}, nil); err != nil {
			return fmt.Errorf("Varnish change refused. Check the managed include, site security, lifetime and literal path exclusions")
		}
		return nil
	})
	if err == nil {
		s.audit.Record(actor, "site-cache", "website", fmt.Sprint(site.ID), ip, ref)
	}
	return err
}

func managedCacheChange(ref hostops.SiteRef, item *models.VarnishConfig) *hostops.CacheChange {
	change := &hostops.CacheChange{SiteRef: ref}
	if item.Enabled {
		if item.ExcludedParams == "" {
			item.ExcludedParams = "__SID,noCache"
		}
		change.Policy = &hostops.CachePolicy{Seconds: item.CacheLifetime, Tag: item.CacheTagPrefix, Params: utils.SplitLinesComma(item.ExcludedParams), Paths: utils.SplitLinesComma(item.Excludes)}
	}
	return change
}
