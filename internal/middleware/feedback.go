package middleware

import (
	"encoding/json"
	"errors"

	"log"
	"strings"

	"deploycp/internal/feedback"
	"github.com/gofiber/fiber/v2"
)

// Store only strings so existing sessions stay readable across upgrades.
func (m *SessionManager) notify(c *fiber.Ctx, n feedback.Notice, credential string) {
	sess, err := m.Store.Get(c)
	if err != nil {
		return
	}
	b, _ := json.Marshal(n)
	sess.Set(SessionKeyFlash, string(b))
	if credential != "" {
		sess.Set("issued_credential", credential)
	}
	_ = sess.Save()
}
func (m *SessionManager) Success(c *fiber.Ctx, title string) {
	m.notify(c, feedback.Notice{Kind: "success", Title: title}, "")
}
func (m *SessionManager) Warning(c *fiber.Ctx, title string) {
	m.notify(c, feedback.Notice{Kind: "warning", Title: title}, "")
}
func (m *SessionManager) Credential(c *fiber.Ctx, title, secret string) {
	m.notify(c, feedback.Notice{Kind: "success", Title: title}, secret)
}
func (m *SessionManager) Failure(c *fiber.Ctx, err error) {
	n := feedback.Public(err)
	if n.Code != "CHECK_INPUT" {
		n.Reference = Reference(c)
		log.Printf("panel reference=%q method=%s route=%q code=%s cause=%T", n.Reference, c.Method(), c.Route().Path, n.Code, err)
	}
	m.notify(c, n, "")
}
func Reference(c *fiber.Ctx) string {
	id := string(c.Response().Header.Peek("X-Request-ID"))
	if len(id) > 64 || strings.Trim(id, "0123456789abcdefABCDEF-") != "" {
		return ""
	}
	return strings.Clone(id)
}
func (m *SessionManager) SetFlash(c *fiber.Ctx, message string) {
	// Callers provide fixed UI copy. Forward dependency errors through Failure.
	n := feedback.Public(errors.New(message))
	if n.Code == "OPERATION_FAILED" {
		n = feedback.Failure("CHECK_INPUT", message, "")
	}
	m.Failure(c, n)
}
func (m *SessionManager) PullNotice(c *fiber.Ctx) (feedback.Notice, string) {
	sess, err := m.Store.Get(c)
	if err != nil {
		return feedback.Notice{}, ""
	}
	var n feedback.Notice
	raw, _ := sess.Get(SessionKeyFlash).(string)
	if raw != "" && (json.Unmarshal([]byte(raw), &n) != nil || n.Kind == "") {
		n = feedback.Notice{Kind: "info", Title: raw}
	}
	credential, _ := sess.Get("issued_credential").(string)
	sess.Delete(SessionKeyFlash)
	sess.Delete("issued_credential")
	_ = sess.Save()
	if credential != "" {
		c.Set("Cache-Control", "private, no-store")
	}
	return n, credential
}
func (m *SessionManager) PullFlash(c *fiber.Ctx) string { n, _ := m.PullNotice(c); return n.Title }

func ErrorResponse(c *fiber.Ctx, n feedback.Notice) fiber.Map {
	n.Reference = Reference(c)
	return fiber.Map{"error": n.Title, "notice": n}
}

func RateLimited(c *fiber.Ctx, message string) error {
	c.Set("Retry-After", "60")
	if expectsJSON(c) {
		return c.Status(429).JSON(ErrorResponse(c, feedback.Failure("RATE_LIMIT", message, "")))
	}
	return c.Status(429).SendString(message)
}
func forbidden(c *fiber.Ctx) error {
	result := ErrorResponse(c, feedback.HTTP(403))
	result["error"] = "forbidden"
	return c.Status(403).JSON(result)
}
