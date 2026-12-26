package services

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"deploycp/internal/hostops"
	"deploycp/internal/models"
)

func (s *WebsiteService) ChangeAlias(ctx context.Context, id, removeID uint, domain string, actor *uint, ip string) error {
	if !s.cfg.App.Separated {
		return fmt.Errorf("managed domain operation unavailable")
	}
	site, err := s.repo.Find(id)
	if err != nil {
		return err
	}
	ref, err := managedRef(site)
	if err != nil {
		return err
	}
	alias := models.WebsiteDomain{WebsiteID: id, Domain: strings.ToLower(strings.TrimSpace(domain))}
	op := "alias-add"
	var previous []string
	for _, d := range site.Domains {
		if d.Primary {
			continue
		}
		previous = append(previous, d.Domain)
		if removeID != 0 && d.ID == removeID {
			alias = d
			op = "alias-remove"
		}
	}
	if removeID != 0 && alias.ID == 0 {
		return fmt.Errorf("select an alias belonging to this site")
	}
	slices.Sort(previous)
	req := hostops.Request{Operation: op, Alias: &hostops.Alias{SiteRef: ref, DomainName: alias.Domain, Previous: previous}}
	if err = s.repo.ChangeAlias(site, alias, removeID != 0, func() error {
		if _, err := hostops.Call(ctx, req, nil); err != nil {
			return fmt.Errorf("domain change refused. Check the domain, existing vhosts and site owner")
		}
		return nil
	}); err != nil {
		return err
	}
	s.audit.Record(actor, op, "website", fmt.Sprint(id), ip, alias.Domain)
	return nil
}
