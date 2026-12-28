package handlers

import (
	"bufio"
	"encoding/json"
	"math"
	"runtime"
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
	metrics, err := h.dashboard.Build(c.Context())
	if err != nil {
		h.base.Sessions.Failure(c, err)
	}
	vcpu := runtime.NumCPU()
	if vcpu < 1 {
		vcpu = 1
	}
	// Load bar: 1m load vs vCPU (100% ≈ load == vCPU), capped for display.
	loadBarPct := (metrics.Load1 / float64(vcpu)) * 100
	loadBarPct = math.Min(100, math.Max(0, loadBarPct))
	return h.base.Render(c, "dashboard_index", fiber.Map{
		"Title": "Dashboard", "DockerOverview": h.base.Config.App.Separated && authUserRole(c) == "admin",
		"Metrics":    metrics,
		"VCPUCount":  vcpu,
		"LoadBarPct": loadBarPct,
	})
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
	points, err := h.dashboard.History(rangeKey)
	if err != nil {
		return c.Status(fiber.StatusInternalServerError).JSON(publicError(c, err))
	}
	return c.JSON(fiber.Map{
		"range":  rangeKey,
		"points": points,
	})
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
