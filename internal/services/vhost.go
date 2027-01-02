package services

import (
	"context"
	"deploycp/internal/feedback"
	"encoding/json"
	"fmt"

	"deploycp/internal/hostops"
	"deploycp/internal/webpolicy"
)

// The application owns the basic settings and the host owns generated files.
// Bind preview and save to the verified record, including the current upstream.
func (s *WebsiteService) VhostEditor(ctx context.Context, id uint, action, input, revision string, actor *uint, ip string) (hostops.VhostView, error) {
	var view hostops.VhostView
	if !s.cfg.App.Separated || actor == nil || *actor == 0 || (action != "view" && action != "test" && action != "save") {
		return view, feedback.Failure("NGINX_CONFIG", "invalid Nginx editor request", "")
	}
	site, err := s.repo.Find(id)
	if err != nil {
		return view, feedback.Failure("NGINX_CONFIG", "platform unavailable", "")
	}
	ref, err := managedRef(site)
	if err != nil {
		return view, err
	}
	edit := hostops.SiteEdit{SiteRef: ref}
	if action != "view" {
		if len(revision) != 64 {
			return view, feedback.Failure("NGINX_CONFIG", "refresh the editor before continuing", "")
		}
		kind := site.Type
		if site.UsesRuntimeProxy() {
			kind = "proxy"
		}
		draft, e := webpolicy.ParseVhost(input, kind)
		if e != nil {
			return view, feedback.Field("draft", e.Error())
		}
		edit.Actor, edit.Revision = *actor, revision
		edit.Limit, edit.Directives, edit.Extra = draft.Limit, draft.Basic, draft.Extra
		site.CustomDirectives, site.ClientMaxBodySize = draft.Basic, draft.Limit
	}
	change := func() error {
		data, e := hostops.Call(ctx, hostops.Request{Operation: "site-vhost-" + action, Edit: &edit}, nil)
		if e != nil {
			switch data {
			case "changed":
				return feedback.Failure("NGINX_CONFIG", "platform configuration changed. Copy your draft and refresh before retrying", "")
			case "invalid":
				return feedback.Failure("NGINX_CONFIG", "the rules do not match this platform. Review the site type and location rules", "")
			case "test":
				return feedback.Failure("NGINX_CONFIG", "Nginx rejected the test. Check the server configuration and certificate paths. No changes were applied", "")
			case "rollback":
				return feedback.Failure("NGINX_CONFIG", "could not verify rollback. Check the Nginx configuration and service before retrying", "")
			case "restored":
				return feedback.Failure("NGINX_CONFIG", "Nginx could not apply these rules. The previous configuration was restored", "")
			default:
				return feedback.Failure("NGINX_CONFIG", "cannot verify the managed configuration. Check the host service, platform ownership and manual file changes before retrying", "")
			}
		}
		if action != "save" && json.Unmarshal([]byte(data), &view) != nil {
			return feedback.Failure("NGINX_CONFIG", "unable to read the Nginx configuration", "")
		}
		return nil
	}
	if action != "save" {
		err = change()
		return view, err
	}
	var failure error
	err = s.repo.EditManaged(site, func() error { failure = change(); return failure })
	if err != nil && failure == nil {
		err = feedback.Failure("NGINX_CONFIG", "could not confirm the platform record. Refresh and verify the saved configuration before retrying", "")
	}
	s.audit.Record(actor, "site-vhost-save", "website", fmt.Sprint(site.ID), ip, map[string]any{"success": err == nil, "domain": ref.Domain})

	return view, err
}
