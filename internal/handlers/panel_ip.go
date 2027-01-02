package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"strconv"
	"strings"
	"time"

	"deploycp/internal/feedback"
	"deploycp/internal/hostops"
	"deploycp/internal/services"
	"github.com/gofiber/fiber/v2"
)

type panelIPView struct {
	IP, Sources, Client, Expiry, Backend               string
	Port                                               int
	All, Warning, Private, Unavailable, AddressChanged bool
}

func panelIPStatus(ctx context.Context) (hostops.PanelIPStatus, error) {
	var state hostops.PanelIPStatus
	data, e := hostops.Call(ctx, hostops.Request{Operation: "panel-ip-status", Access: &hostops.PanelAccess{}}, nil)
	if e != nil {
		return state, e
	}
	e = json.Unmarshal([]byte(data), &state)
	return state, e
}

func panelIPSettings(c *fiber.Ctx, ports *services.PortInfoView) panelIPView {
	s, e := panelIPStatus(c.Context())
	v := panelIPView{Port: hostops.DefaultPanelPort, Unavailable: e != nil}
	if ip := net.ParseIP(c.IP()); ip.To4() != nil && !ip.IsLoopback() {
		v.Client = ip.String()
	}
	if e != nil {
		if ports.Check.Available {
			ports.Check.Available = false
			ports.Check.Message = "Panel port reservations could not be verified."
		}
		return v
	}
	if s.IP != "" {
		v.AddressChanged = s.LocalAddress && !hostops.PanelIPAssigned(s.IP)
		v.IP, v.Port, v.Backend, v.Private = s.IP, s.Port, s.Backend, s.Private
		v.Sources = strings.Join(s.Sources, ", ")
		v.All = v.Sources == "any"
		v.Expiry = s.Expires.UTC().Format("02 Jan 2006 15:04 UTC")
		v.Warning = time.Until(s.Expires) < 48*time.Hour
		if ports.Check.Port == s.Port {
			ports.Check.Available = false
			ports.Check.Message = "Reserved for panel HTTPS."
		}
	}
	return v
}

func panelAccessRequest(c *fiber.Ctx, old hostops.PanelIPStatus, domain string) (hostops.Request, error) {
	a := &hostops.PanelAccess{}
	r := hostops.Request{Access: a}
	switch c.FormValue("panel_ip_action") {
	case "disable":
		r.Operation = "panel-ip-disable"
	case "enable":
		r.Operation = "panel-ip-enable"
		a.IP = strings.TrimSpace(c.FormValue("panel_address"))
		a.Port, _ = strconv.Atoi(c.FormValue("panel_port"))
		switch c.FormValue("panel_scope") {
		case "any":
			a.Sources = []string{"any"}
		case "current":
			if ip := net.ParseIP(c.IP()); ip.To4() == nil || ip.IsLoopback() {
				return r, errors.New("Enter the IPv4 address you will connect from.")
			}
			a.Sources = []string{c.IP()}
		case "custom":
			for _, raw := range strings.Split(c.FormValue("panel_sources"), ",") {
				src := strings.TrimSpace(raw)
				if src == "any" {
					return r, errors.New("Select All IPv4 addresses to allow public access.")
				}
				a.Sources = append(a.Sources, src)
			}
		}
	}
	if r.Check() != nil {
		return r, errors.New("Check the server IPv4 address, port and up to 16 distinct IPv4 addresses or networks.")
	}
	// A successful, authenticated visit via a different route proves that
	// the administrator can still reach Settings after this endpoint goes away.
	host := c.Hostname()
	if name, _, err := net.SplitHostPort(host); err == nil {
		host = name
	}
	alternate := c.Protocol() == "https" && domain != "" && strings.EqualFold(host, domain) ||
		c.Protocol() == "http" && net.ParseIP(c.IP()).IsLoopback() && (host == "127.0.0.1" || host == "localhost" || host == "::1")
	if old.IP != "" && !alternate && (old.IP != a.IP || old.Port != a.Port || !a.Allows(c.IP())) {
		return r, feedback.Failure("PANEL_ACCESS", "Open Settings through your panel domain or SSH tunnel before removing your current access.", "")
	}
	return r, nil
}

func (h *SettingsHandler) updatePanelIP(c *fiber.Ctx) error {
	if c.FormValue("panel_ip_action") == "enable" {
		cfg := h.base.Config.Security
		if !cfg.CheckProxy || !c.IsProxyTrusted() || cfg.SessionSecureCookies == "false" {
			h.base.Sessions.Failure(c, errors.New("Enable the managed loopback proxy and secure cookies (auto or true) before enabling panel HTTPS by IP."))
			return c.Redirect("/settings?tab=general")
		}
	}
	old, err := panelIPStatus(c.Context())
	domain, _ := h.service.Get("panel_custom_domain")
	if err == nil {
		var r hostops.Request
		r, err = panelAccessRequest(c, old, domain)
		if err == nil {
			out, e := hostops.Call(c.Context(), r, nil)
			err = e
			if e != nil && out != "" {
				err = errors.New(out)
			}
			h.audit.Record(currentUserID(c), r.Operation, "setting", "panel-ip", c.IP(), map[string]any{"success": e == nil, "address": r.Access.IP, "port": r.Access.Port, "sources": r.Access.Sources})
		}
	}
	if err != nil {
		h.base.Sessions.Failure(c, err)
	} else {
		h.base.Sessions.Success(c, "Panel IP access updated.")
	}
	return c.Redirect("/settings?tab=general")
}
