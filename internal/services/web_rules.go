package services

import (
	"context"
	"fmt"

	"deploycp/internal/feedback"
	"deploycp/internal/hostops"
	"deploycp/internal/models"
	"deploycp/internal/utils"
	"deploycp/internal/webpolicy"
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
			return feedback.Failure("SITE_RULE", "rule rejected.", "Disable the Varnish policy first if enabled, then check the value and existing rules")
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
			return feedback.Failure("VARNISH_CONFIG", "Varnish change refused.", "Check the managed include, site security, lifetime and literal path exclusions")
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

func (s *WebsiteService) PurgeCache(ctx context.Context, site *models.Website, path string, actor *uint, ip string) error {
	ref, err := managedRef(site)
	if err != nil || !s.cfg.App.Separated || path == "" {
		return fmt.Errorf("select this site or enter a literal path to purge")
	}
	change := &hostops.CacheChange{SiteRef: ref, Purge: path}
	if _, err = hostops.Call(ctx, hostops.Request{Operation: "site-cache-purge", Cache: change}, nil); err != nil {
		return fmt.Errorf("purge failed. Check that the site policy and Varnish service are active and use a path like /news without a query string")
	}
	s.audit.Record(actor, "site-cache-purge", "website", fmt.Sprint(site.ID), ip, path)
	return nil
}

func (s *WebsiteService) SetIPAccess(ctx context.Context, id uint, mode, raw, revision string, actor *uint, ip string) error {
	if !s.cfg.App.Separated {
		return fmt.Errorf("managed platform required")
	}
	next, err := webpolicy.ParseIPAccess(mode, raw)
	if err != nil {
		if mode != "allow" && mode != "block" {
			return feedback.Field("mode", err.Error())
		}
		return feedback.Field("addresses", err.Error())
	}
	site, err := s.repo.Find(id)
	if err != nil {
		return err
	}
	ref, err := managedRef(site)
	if err != nil {
		return err
	}
	change := &hostops.RuleChange{SiteRef: ref, Access: &next, Revision: revision}
	err = s.repo.ReplaceIPAccess(id, revision, next, func() error {
		if _, e := hostops.Call(ctx, hostops.Request{Operation: "web-ip-access", Rule: change}, nil); e != nil {
			return feedback.Failure("IP_ACCESS", "IP access change refused.", "Check Varnish and the managed site configuration")
		}
		return nil
	})
	if err == nil {
		s.audit.Record(actor, "web-ip-access", "website", fmt.Sprint(id), ip, map[string]any{"mode": mode, "entries": len(next.IPs)})
	}
	return err
}
