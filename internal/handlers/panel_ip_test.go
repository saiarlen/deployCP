package handlers

import (
	"deploycp/internal/hostops"
	"github.com/gofiber/fiber/v2"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestPanelIPAccessProtection(t *testing.T) {
	old := hostops.PanelIPStatus{PanelAccess: hostops.PanelAccess{IP: "203.0.113.10", Port: 8103, Sources: []string{"198.51.100.3"}}}
	app := fiber.New(fiber.Config{ProxyHeader: "X-Real-IP"})
	app.Post("/", func(c *fiber.Ctx) error {
		if _, err := panelAccessRequest(c, old, "panel.example.org"); err != nil {
			return c.SendStatus(400)
		}
		return c.SendStatus(200)
	})
	const disable = "panel_ip_action=disable"
	const same = "panel_ip_action=enable&panel_address=203.0.113.10&panel_port=8103&panel_scope="
	const ip = "203.0.113.10:8103"
	for _, tc := range []struct {
		host, fields string
		want         int
	}{
		{"127.0.0.1:2024", disable, 200}, {"localhost:2024", disable, 200}, {"127.0.0.1:8103", disable, 400},
		{ip, disable, 400}, {"other.example.org", disable, 400}, {"panel.example.org", disable, 200},
		{ip, same + "current", 200}, {ip, same + "custom&panel_sources=192.168.0.0/24", 400},
		{ip, same + "custom&panel_sources=any", 400}, {ip, same + "any", 200},
		{ip, strings.Replace(same, "8103", "8200", 1) + "current", 400},
	} {
		req := httptest.NewRequest("POST", "/", strings.NewReader(tc.fields))
		req.Host = tc.host
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		if strings.HasSuffix(tc.host, ":2024") {
			req.Header.Set("X-Real-IP", "127.0.0.1")
		} else {
			req.Header.Set("X-Real-IP", "198.51.100.3")
			req.Header.Set("X-Forwarded-Proto", "https")
		}
		res, e := app.Test(req)
		if e != nil || res.StatusCode != tc.want {
			t.Fatalf("case %v: %v %v", tc, e, res)
		}
		res.Body.Close()
	}
}
