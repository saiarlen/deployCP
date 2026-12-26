package middleware

import (
	"encoding/base64"
	"strings"

	"github.com/gofiber/fiber/v2"

	"deploycp/internal/utils"
	"strconv"
)

func CheckPanelBasicAuth(c *fiber.Ctx, settings map[string]string) error {
	path := c.Path()
	if strings.HasPrefix(path, "/assets/") || path == "/robots.txt" {
		return nil
	}
	enabled, err := strconv.ParseBool(settings["panel_basic_auth_enabled"])
	if err != nil {
		return fiber.NewError(503, "Invalid access policy")
	}
	if !enabled {
		return nil
	}

	authHeader := strings.TrimSpace(c.Get("Authorization"))
	if !strings.HasPrefix(strings.ToLower(authHeader), "basic ") {
		return panelBasicAuthChallenge(c)
	}

	rawToken := strings.TrimSpace(authHeader[6:])
	decoded, err := base64.StdEncoding.DecodeString(rawToken)
	if err != nil {
		return panelBasicAuthChallenge(c)
	}
	parts := strings.SplitN(string(decoded), ":", 2)
	if len(parts) != 2 {
		return panelBasicAuthChallenge(c)
	}
	username := strings.TrimSpace(parts[0])
	password := parts[1]

	wantUser := settings["panel_basic_auth_username"]
	wantHash := settings["panel_basic_auth_password_hash"]
	if wantUser == "" || wantHash == "" {
		return panelBasicAuthChallenge(c)
	}
	if username != wantUser || !utils.VerifyPassword(wantHash, password) {
		return panelBasicAuthChallenge(c)
	}
	return nil
}

func panelBasicAuthChallenge(c *fiber.Ctx) error {
	c.Set("WWW-Authenticate", `Basic realm="DeployCP Panel", charset="UTF-8"`)
	return c.Status(fiber.StatusUnauthorized).SendString("Authentication required")
}
