package handlers

import (
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gofiber/fiber/v2"

	"deploycp/internal/config"
	"deploycp/internal/feedback"
	"deploycp/internal/middleware"
)

var publicIPv4Cache = struct {
	sync.Mutex
	value     string
	checkedAt time.Time
}{}

type BaseHandler struct {
	Config   *config.Config
	Sessions *middleware.SessionManager
}

func (h *BaseHandler) Render(c *fiber.Ctx, page string, data fiber.Map) error {
	if data == nil {
		data = fiber.Map{}
	}
	data["Page"] = page
	section := sectionFromPage(page)
	data["Section"] = section
	data["AppName"] = h.Config.App.Name
	data["BaseURL"] = h.Config.App.EffectiveURL()
	notice, credential := h.Sessions.PullNotice(c)
	data["Flash"] = notice.Title
	data["Notice"] = notice
	data["IssuedCredential"] = credential
	data["Accent"] = c.Locals("ui_accent")
	data["ThemeChoice"] = c.Locals("ui_theme")
	data["PanelHost"] = c.Hostname()
	if data["Accent"] == nil {
		data["Accent"] = "mint"
	}
	if data["ThemeChoice"] == nil {
		data["ThemeChoice"] = "light"
	}
	data["AuthUser"] = c.Locals("auth_user")
	data["AuthUserRole"] = authUserRole(c)
	data["CanAccessSettings"] = canAccessSettings(c)
	data["HostManaged"] = h.Config.App.Separated
	theme := fmt.Sprintf("%v", c.Locals("ui_theme"))
	if theme != "light" && theme != "dark" {
		theme = "light"
	}
	data["Theme"] = theme
	data["CSRFToken"] = csrfTokenFromContext(c)
	data["AssetVersion"] = assetVersion()
	data["CurrentYear"] = time.Now().Year()
	data["AppVersion"] = strings.TrimSpace(fmt.Sprintf("%v", c.Locals("app_version_display")))
	data["AppVersionIsDev"] = strings.EqualFold(strings.TrimSpace(fmt.Sprintf("%v", c.Locals("app_version_is_dev"))), "true")
	return c.Render(page, data, "layouts_base")
}

func currentUserID(c *fiber.Ctx) *uint {
	v := fmt.Sprintf("%v", c.Locals("auth_user_id"))
	if v == "" || v == "<nil>" {
		return nil
	}
	n, err := strconv.ParseUint(v, 10, 64)
	if err != nil {
		return nil
	}
	u := uint(n)
	return &u
}

func authUserRole(c *fiber.Ctx) string {
	role := strings.ToLower(strings.TrimSpace(fmt.Sprintf("%v", c.Locals("auth_user_role"))))
	switch role {
	case "admin", "site_manager", "user":
		return role
	default:
		return ""
	}
}

func canAccessSettings(c *fiber.Ctx) bool {
	return authUserRole(c) == "admin"
}

func allowedPlatformIDSet(c *fiber.Ctx) map[uint]struct{} {
	out := map[uint]struct{}{}
	raw := c.Locals("auth_platform_access_ids")
	switch ids := raw.(type) {
	case []uint:
		for _, id := range ids {
			if id != 0 {
				out[id] = struct{}{}
			}
		}
	case []int:
		for _, id := range ids {
			if id > 0 {
				out[uint(id)] = struct{}{}
			}
		}
	case []any:
		for _, value := range ids {
			n, err := strconv.ParseUint(strings.TrimSpace(fmt.Sprintf("%v", value)), 10, 64)
			if err == nil && n > 0 {
				out[uint(n)] = struct{}{}
			}
		}
	}
	return out
}

func boolFromForm(c *fiber.Ctx, key string) bool {
	v := c.FormValue(key)
	return v == "on" || v == "1" || v == "true"
}

func displayServerAddress(cfg *config.Config, requestHost string) string {
	candidates := make([]string, 0, 3)
	if cfg != nil {
		candidates = append(candidates, strings.TrimSpace(cfg.App.Host))
		baseURL := strings.TrimSpace(cfg.App.EffectiveURL())
		if baseURL != "" {
			if u, err := url.Parse(baseURL); err == nil {
				candidates = append(candidates, strings.TrimSpace(u.Hostname()))
			}
		}
	}
	candidates = append(candidates, strings.TrimSpace(requestHost))

	for _, raw := range candidates {
		host := normalizeHostCandidate(raw)
		if host == "" {
			continue
		}
		if ip := net.ParseIP(host); ip != nil && !ip.IsLoopback() && !ip.IsUnspecified() && !isPrivateIPv4(ip) {
			return ip.String()
		}
	}

	if external := detectedExternalPublicIPv4(); external != "" {
		return external
	}

	for _, raw := range candidates {
		host := normalizeHostCandidate(raw)
		if host == "" || isLocalHostName(host) {
			continue
		}
		if ip := net.ParseIP(host); ip != nil {
			continue
		}
		return host
	}
	if detected := detectedServerIP(); detected != "" {
		return detected
	}

	for _, raw := range candidates {
		host := normalizeHostCandidate(raw)
		switch strings.ToLower(host) {
		case "", "0.0.0.0", "::", "[::]":
			continue
		case "localhost":
			return "127.0.0.1"
		default:
			return host
		}
	}
	return "127.0.0.1"
}

func isLocalHostName(host string) bool {
	switch strings.ToLower(strings.TrimSpace(host)) {
	case "", "localhost", "0.0.0.0", "::", "[::]":
		return true
	default:
		return false
	}
}

func detectedExternalPublicIPv4() string {
	publicIPv4Cache.Lock()
	if publicIPv4Cache.value != "" && time.Since(publicIPv4Cache.checkedAt) < 10*time.Minute {
		value := publicIPv4Cache.value
		publicIPv4Cache.Unlock()
		if value == "Unavailable" {
			return ""
		}
		return value
	}
	publicIPv4Cache.Unlock()

	client := &http.Client{Timeout: 1500 * time.Millisecond}
	resp, err := client.Get("https://api.ipify.org")
	if err != nil {
		rememberExternalPublicIPv4("Unavailable")
		return ""
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 64))
	if err != nil {
		rememberExternalPublicIPv4("Unavailable")
		return ""
	}
	ipText := strings.TrimSpace(string(raw))
	ip := net.ParseIP(ipText)
	if ip == nil || ip.To4() == nil || ip.IsLoopback() || ip.IsUnspecified() || isPrivateIPv4(ip) {
		rememberExternalPublicIPv4("Unavailable")
		return ""
	}
	return rememberExternalPublicIPv4(ip.String())
}

func rememberExternalPublicIPv4(value string) string {
	publicIPv4Cache.Lock()
	defer publicIPv4Cache.Unlock()
	publicIPv4Cache.value = value
	publicIPv4Cache.checkedAt = time.Now()
	if value == "Unavailable" {
		return ""
	}
	return value
}

func detectedServerIP() string {
	ifaces, err := net.Interfaces()
	if err != nil {
		return ""
	}

	privateCandidate := ""
	for _, iface := range ifaces {
		if iface.Flags&net.FlagUp == 0 || iface.Flags&net.FlagLoopback != 0 {
			continue
		}
		addrs, err := iface.Addrs()
		if err != nil {
			continue
		}
		for _, addr := range addrs {
			ip := ipFromAddr(addr)
			if ip == nil || ip.IsLoopback() || ip.IsUnspecified() {
				continue
			}
			ip = ip.To4()
			if ip == nil {
				continue
			}
			if ip.IsGlobalUnicast() && !isPrivateIPv4(ip) {
				return ip.String()
			}
			if privateCandidate == "" && ip.IsGlobalUnicast() {
				privateCandidate = ip.String()
			}
		}
	}
	return privateCandidate
}

func ipFromAddr(addr net.Addr) net.IP {
	switch value := addr.(type) {
	case *net.IPNet:
		return value.IP
	case *net.IPAddr:
		return value.IP
	default:
		return nil
	}
}

func isPrivateIPv4(ip net.IP) bool {
	if ip == nil {
		return false
	}
	privateRanges := []string{
		"10.0.0.0/8",
		"172.16.0.0/12",
		"192.168.0.0/16",
		"100.64.0.0/10",
		"169.254.0.0/16",
	}
	for _, cidr := range privateRanges {
		_, block, err := net.ParseCIDR(cidr)
		if err == nil && block.Contains(ip) {
			return true
		}
	}
	return false
}

func normalizeHostCandidate(v string) string {
	host := strings.TrimSpace(v)
	if host == "" {
		return ""
	}
	if parsed, _, err := net.SplitHostPort(host); err == nil {
		host = parsed
	}
	host = strings.TrimPrefix(host, "[")
	host = strings.TrimSuffix(host, "]")
	return strings.TrimSpace(host)
}

func csrfTokenFromContext(c *fiber.Ctx) string {
	v := c.Locals("csrf")
	switch token := v.(type) {
	case nil:
		return ""
	case string:
		return token
	case []byte:
		return string(token)
	case *string:
		if token == nil {
			return ""
		}
		return *token
	case func() string:
		return token()
	case fiber.Handler:
		return ""
	default:
		return fmt.Sprintf("%v", token)
	}
}

func assetVersion() string {
	candidates := []string{
		"./frontend/assets/vendor/panel.js",
		"../frontend/assets/vendor/panel.js",
		"../../frontend/assets/vendor/panel.js",
		"./frontend/assets/css/app.css",
		"../frontend/assets/css/app.css",
		"../../frontend/assets/css/app.css",
		"./assets/css/app.css",
		"../assets/css/app.css",
		"../../assets/css/app.css",
	}
	for _, p := range candidates {
		clean := filepath.Clean(p)
		if info, err := os.Stat(clean); err == nil {
			return strconv.FormatInt(info.ModTime().UnixNano(), 10)
		}
	}
	return strconv.FormatInt(time.Now().Unix(), 10)
}

func sectionFromPage(page string) string {
	if idx := strings.Index(page, "/"); idx >= 0 {
		return page[:idx]
	}
	known := []string{
		"dashboard",
		"platforms",
		"sites",
		"websites",
		"apps",
		"services",
		"site_users",
		"databases",
		"ssl",
		"logs",
		"settings",
		"updates",
		"auth",
	}
	for _, prefix := range known {
		if page == prefix || strings.HasPrefix(page, prefix+"_") {
			return prefix
		}
	}
	return page
}

func publicError(c *fiber.Ctx, err error) fiber.Map {
	n := feedback.Public(err)
	n.Reference = middleware.Reference(c)
	return fiber.Map{"error": n.Title, "notice": n}
}
