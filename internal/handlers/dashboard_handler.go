package handlers

import (
	"bufio"
	"encoding/json"
	"time"

	"github.com/gofiber/fiber/v2"

	"deploycp/internal/config"
	"deploycp/internal/middleware"
	"deploycp/internal/services"
)

type DashboardHandler struct {
	base      *BaseHandler
	dashboard *services.DashboardService
}

func NewDashboardHandler(cfg *config.Config, sessions *middleware.SessionManager, dashboard *services.DashboardService) *DashboardHandler {
	return &DashboardHandler{base: &BaseHandler{Config: cfg, Sessions: sessions}, dashboard: dashboard}
}

func (h *DashboardHandler) Index(c *fiber.Ctx) error {
	return h.base.Render(c, "dashboard_index", fiber.Map{"Title": "Dashboard", "Metrics": h.dashboard.Preview()})
}

func (h *DashboardHandler) Summary(c *fiber.Ctx) error {
	admin := authUserRole(c) == "admin"
	m, err := h.dashboard.Build(c.Context(), admin)
	if err != nil {
		return c.Status(fiber.StatusServiceUnavailable).JSON(publicError(c, err))
	}
	result := fiber.Map{
		"host": m.Hostname, "ip": dashboardPublicIPv4(), "os": m.OperatingSystem, "uptime": m.Uptime,
		"cpuSize": m.SizeCPU, "ram": m.SizeRAM, "total": m.DiskTotal, "free": m.DiskAvailable,
	}
	if admin {
		result["websites"] = m.WebsitesCount
		result["apps"] = m.AppsCount
		result["databases"] = m.DatabasesCount
		if !m.ServicesUnavailable {
			result["services"] = m.ServicesCount
		}
	}
	c.Set("Cache-Control", "private, no-store")
	return c.JSON(result)
}

func (h *DashboardHandler) Live(c *fiber.Ctx) error {
	metrics, err := h.dashboard.Live()
	if err != nil {
		return c.Status(fiber.StatusInternalServerError).JSON(publicError(c, err))
	}
	return c.JSON(metrics)
}

func (h *DashboardHandler) History(c *fiber.Ctx) error {
	rangeKey := c.Query("range", "1h")
	history, err := h.dashboard.History(rangeKey)
	if err != nil {
		return c.Status(fiber.StatusInternalServerError).JSON(publicError(c, err))
	}
	return c.JSON(fiber.Map{
		"range":  rangeKey,
		"points": history.Points, "average": history.Average, "peak": history.Peak, "count": history.Count,
	})
}

func platformScope(c *fiber.Ctx) ([]uint, error) {
	var ids []uint
	switch authUserRole(c) {
	case "admin", "site_manager":
	case "user":
		ids = []uint{}
		for id := range allowedPlatformIDSet(c) {
			ids = append(ids, id)
		}
	default:
		return nil, fiber.ErrForbidden
	}
	return ids, nil
}
func (h *DashboardHandler) Platforms(c *fiber.Ctx) error {
	ids, err := platformScope(c)
	if err != nil {
		return err
	}
	rows, err := h.dashboard.Platforms(ids, h.base.Config.App.Separated && authUserRole(c) == "admin")
	if err != nil {
		return fiber.ErrServiceUnavailable
	}
	c.Set("Cache-Control", "private, no-store")
	return c.JSON(rows)
}

func (h *DashboardHandler) Health(c *fiber.Ctx) error {
	c.Set("Cache-Control", "private, no-store")
	return c.JSON(h.dashboard.Health(c.Context()))
}

// Streams are deliberately short. Every reconnect re-enters the normal session,
// IP and role checks. Do not retain a Fiber request context in the writer.
// Leave capacity in the 32-slot ingress worker for ordinary panel actions.
var streamSlots = make(chan struct{}, 8)

func (h *DashboardHandler) Stream(c *fiber.Ctx) error {
	if c.Method() != "GET" {
		return fiber.ErrMethodNotAllowed
	}
	select {
	case streamSlots <- struct{}{}:
	default:
		return fiber.ErrServiceUnavailable
	}
	c.Set("Content-Type", "text/event-stream")
	c.Set("X-Accel-Buffering", "no")
	c.Set("Cache-Control", "private, no-store")
	c.Context().SetBodyStreamWriter(func(w *bufio.Writer) {
		defer func() { <-streamSlots }()
		for range 12 {
			sample, e := h.dashboard.Live()
			if e != nil {
				return
			}
			if _, e = w.WriteString("data: "); e != nil {
				return
			}
			if e = json.NewEncoder(w).Encode(sample); e != nil {
				return
			}
			if e = w.WriteByte('\n'); e != nil || w.Flush() != nil {
				return
			}
			time.Sleep(2 * time.Second)
		}
		_, _ = w.WriteString("event: renew\ndata: {}\n\n")
		_ = w.Flush()
	})
	return nil
}
