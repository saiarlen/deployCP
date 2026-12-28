package handlers

import (
	"crypto/rand"
	"fmt"
	"math/big"
	"strconv"
	"strings"
	"time"

	"github.com/gofiber/fiber/v2"

	"deploycp/internal/config"
	"deploycp/internal/middleware"
	"deploycp/internal/services"
	"deploycp/internal/utils"
)

const themeCookieName = "deploycp_theme"

type AuthHandler struct {
	base     *BaseHandler
	auth     *services.AuthService
	settings *services.SettingsService
}

func NewAuthHandler(
	cfg *config.Config,
	sessions *middleware.SessionManager,
	auth *services.AuthService,
	settings *services.SettingsService,
) *AuthHandler {
	return &AuthHandler{
		base:     &BaseHandler{Config: cfg, Sessions: sessions},
		auth:     auth,
		settings: settings,
	}
}

func (h *AuthHandler) SetupPage(c *fiber.Ctx) error {
	if !h.auth.NeedsSetup() {
		return c.Redirect("/login")
	}
	theme := normalizeTheme(c.Locals("ui_theme"))
	if theme == "" {
		theme = "light"
	}
	notice, _ := h.base.Sessions.PullNotice(c)
	return c.Render("auth_setup", fiber.Map{
		"Notice":        notice,
		"Title":         "Create Admin Account",
		"TokenRequired": h.base.Config.Security.SetupTokenRequired,
		"AppName":       h.base.Config.App.Name,
		"Flash":         notice.Title,
		"CSRFToken":     csrfTokenFromContext(c),
		"Theme":         theme,
		"AssetVersion":  assetVersion(),
	})
}

func (h *AuthHandler) SetupCreate(c *fiber.Ctx) error {
	if !h.auth.NeedsSetup() {
		return c.Redirect("/login")
	}
	name := strings.TrimSpace(c.FormValue("name"))
	email := strings.TrimSpace(c.FormValue("email"))
	username := strings.TrimSpace(c.FormValue("username"))
	password := c.FormValue("password")
	if err := h.auth.CreateInitialAdmin(name, email, username, password, c.FormValue("setup_token")); err != nil {
		h.base.Sessions.Failure(c, err)
		return c.Redirect("/setup")
	}
	h.base.Sessions.Success(c, "Admin account created. Sign in to continue.")
	return c.Redirect("/login")
}

func (h *AuthHandler) LoginPage(c *fiber.Ctx) error {
	theme := normalizeTheme(c.Locals("ui_theme"))
	if theme == "" {
		theme = "light"
	}
	captchaExpr, captchaTok, err := h.issueLoginCaptcha(c)
	if err != nil {
		return fiber.NewError(503, "Cannot create the login challenge. Please try again.")
	}
	notice, _ := h.base.Sessions.PullNotice(c)
	return c.Render("auth_login", fiber.Map{
		"Notice":            notice,
		"Title":             "Sign In",
		"AppName":           h.base.Config.App.Name,
		"Flash":             notice.Title,
		"CSRFToken":         csrfTokenFromContext(c),
		"Theme":             theme,
		"AssetVersion":      assetVersion(),
		"CaptchaExpression": captchaExpr,
		"CaptchaToken":      captchaTok,
	})
}

// LoginCaptcha returns a fresh math expression for the login form (JSON: { "expression": "…" }).
func (h *AuthHandler) LoginCaptcha(c *fiber.Ctx) error {
	expr, tok, err := h.issueLoginCaptcha(c)
	if err != nil {
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": "captcha unavailable"})
	}
	return c.JSON(fiber.Map{"expression": expr, "token": tok})
}

func (h *AuthHandler) issueLoginCaptcha(c *fiber.Ctx) (expression, token string, err error) {
	expr, ans := newLoginCaptcha()
	tok, err := signLoginCaptchaToken(h.base.Config.Security.SessionSecret, expr, ans)
	return expr, tok, err
}

func newLoginCaptcha() (expression, answer string) {
	a := int(randInt63n(18) + 1)
	b := int(randInt63n(18) + 1)
	if randInt63n(2) == 0 {
		expression = fmt.Sprintf("%d + %d = ?", a, b)
		answer = strconv.Itoa(a + b)
		return
	}
	if a < b {
		a, b = b, a
	}
	expression = fmt.Sprintf("%d - %d = ?", a, b)
	answer = strconv.Itoa(a - b)
	return
}

func randInt63n(n int64) int64 {
	if n <= 0 {
		return 0
	}
	v, err := rand.Int(rand.Reader, big.NewInt(n))
	if err != nil {
		return 0
	}
	return v.Int64()
}

func (h *AuthHandler) Login(c *fiber.Ctx) error {
	if !verifyLoginCaptchaToken(h.base.Config.Security.SessionSecret, c.FormValue("captcha_token"), c.FormValue("captcha_answer")) {
		h.base.Sessions.SetFlash(c, "incorrect or expired captcha answer")
		return c.Redirect("/login")
	}
	username := strings.TrimSpace(c.FormValue("username"))
	password := c.FormValue("password")
	u, err := h.auth.Authenticate(username, password, c.FormValue("verification_code"))
	if err != nil {
		h.auth.RecordLogin(nil, c.IP())
		h.base.Sessions.Failure(c, err)
		return c.Redirect("/login")
	}
	if err := h.base.Sessions.SetUserID(c, u.ID); err != nil {
		h.base.Sessions.SetFlash(c, "failed to create session")
		return c.Redirect("/login")
	}
	h.auth.RecordLogin(&u.ID, c.IP())
	return c.Redirect("/")
}

func (h *AuthHandler) Logout(c *fiber.Ctx) error {
	if err := h.base.Sessions.Clear(c); err != nil {
		return fiber.NewError(503, "Unable to sign out. Try again.")
	}
	return c.Redirect("/login")
}

func (h *AuthHandler) PasswordPage(c *fiber.Ctx) error {
	return c.Redirect("/profile")
}

func (h *AuthHandler) ProfilePage(c *fiber.Ctx) error {
	uid := currentUserID(c)
	if uid == nil {
		return c.Redirect("/login")
	}
	enabled, err := h.auth.FactorEnabled(*uid)
	if err != nil {
		return fiber.NewError(503, "Cannot load two-factor settings. Try again.")
	}
	required := c.Locals("factor_required") == true
	if required && !enabled {
		// The policy blocks all other panel actions until enrollment.
		protectFactorPage(c)
		return c.Render("auth_factor", fiber.Map{
			"Approval": false, "EnrollmentRequired": true,
			"CSRFToken": csrfTokenFromContext(c), "Theme": normalizeTheme(c.Locals("ui_theme")),
			"Message": h.base.Sessions.PullFlash(c),
		})
	}
	items, err := h.auth.ActiveSessions(*uid)
	if err != nil {
		return fiber.NewError(503, "Cannot load active sessions. Try again.")
	}
	current, _ := c.Locals("verified_login").(string)
	type login struct {
		ID                  uint
		IP, Device, Expires string
		Current             bool
	}
	rows := make([]login, 0, len(items))
	for _, item := range items {
		device := sessionDevice(item.UserAgent)
		rows = append(rows, login{item.ID, item.IP, device, item.ExpiresAt.In(utils.PanelLocation()).Format("02 Jan 2006 15:04 MST"), current == item.SessionID})
	}
	return h.base.Render(c, "profile_index", fiber.Map{"Title": "Profile", "Logins": rows, "FactorRequired": required, "FactorEnabled": enabled})
}

func (h *AuthHandler) RevokeSession(c *fiber.Ctx) error {
	uid := currentUserID(c)
	if uid == nil {
		return c.Redirect("/login")
	}
	raw := c.Params("session")
	var target uint
	if raw != "others" {
		n, err := strconv.ParseUint(raw, 10, strconv.IntSize)
		if err != nil || n == 0 {
			return fiber.ErrBadRequest
		}
		target = uint(n)
	}
	current, _ := c.Locals("verified_login").(string)
	if err := h.auth.RevokeSessions(*uid, current, target, c.IP()); err != nil {
		h.base.Sessions.SetFlash(c, "Could not revoke the selected session. Refresh and try again.")
	} else {
		h.base.Sessions.Success(c, "Session access revoked")
	}
	return c.Redirect("/profile")
}

func (h *AuthHandler) ProfileUpdate(c *fiber.Ctx) error {
	uid := currentUserID(c)
	if uid == nil {
		return c.Redirect("/login")
	}
	name := strings.TrimSpace(c.FormValue("name"))
	email := strings.TrimSpace(c.FormValue("email"))
	if err := h.auth.UpdateProfile(*uid, name, email); err != nil {
		h.base.Sessions.Failure(c, err)
		return c.Redirect("/profile")
	}
	h.base.Sessions.Success(c, "profile updated successfully")
	return c.Redirect("/profile")
}

func (h *AuthHandler) PasswordUpdate(c *fiber.Ctx) error {
	uid := currentUserID(c)
	if uid == nil {
		return c.Redirect("/login")
	}
	current := c.FormValue("current_password")
	next := c.FormValue("new_password")
	confirm := c.FormValue("confirm_password")
	if len(next) < 10 {
		h.base.Sessions.SetFlash(c, "new password must be at least 10 characters")
		return c.Redirect("/profile")
	}
	if next != confirm {
		h.base.Sessions.SetFlash(c, "new password and confirmation do not match")
		return c.Redirect("/profile")
	}
	if err := h.auth.ChangePassword(*uid, current, next); err != nil {
		h.base.Sessions.Failure(c, err)
		return c.Redirect("/profile")
	}
	_ = h.base.Sessions.Clear(c)
	return c.Redirect("/login")
}

func (h *AuthHandler) ThemeUpdate(c *fiber.Ctx) error {
	uid := currentUserID(c)
	if uid == nil {
		return c.Redirect("/login")
	}
	theme := strings.TrimSpace(c.FormValue("theme"))
	accent := strings.TrimSpace(c.FormValue("accent"))
	var err error
	if accent != "" {
		err = h.settings.SetAccent(*uid, accent)
	} else {
		err = h.settings.SetUserTheme(*uid, theme, uid, c.IP())
	}
	if strings.Contains(c.Get("Accept"), "application/json") {
		if err != nil {
			return fiber.NewError(400, "Your appearance preference could not be saved.")
		}
		if accent == "" {
			h.setThemeCookie(c, theme)
		}
		return c.JSON(fiber.Map{"ok": true})
	}
	if err != nil {
		h.base.Sessions.Failure(c, err)
	} else if accent == "" {
		h.setThemeCookie(c, theme)
	}
	return c.Redirect("/profile")
}
func (h *AuthHandler) ThemeSwitch(c *fiber.Ctx) error {
	theme := normalizeTheme(strings.TrimSpace(c.FormValue("theme")))
	if theme == "" {
		return c.Redirect("/login")
	}
	h.setThemeCookie(c, theme)
	return c.Redirect("/login")
}

func (h *AuthHandler) setThemeCookie(c *fiber.Ctx, theme string) {
	safeTheme := normalizeTheme(theme)
	if safeTheme == "" {
		return
	}
	c.Cookie(&fiber.Cookie{
		Name:     themeCookieName,
		Value:    safeTheme,
		Path:     "/",
		HTTPOnly: false,
		Secure:   false,
		Expires:  time.Now().Add(365 * 24 * time.Hour),
	})
}

func normalizeTheme(raw any) string {
	theme := strings.TrimSpace(strings.ToLower(strings.TrimSpace(toString(raw))))
	if theme == "light" || theme == "dark" {
		return theme
	}
	return ""
}

func toString(raw any) string {
	switch v := raw.(type) {
	case string:
		return v
	case []byte:
		return string(v)
	default:
		return ""
	}
}

func sessionDevice(ua string) string {
	if ua == "" {
		return "Existing session"
	}
	browser := "Browser"
	for _, pair := range [][2]string{{"Edg/", "Edge"}, {"Firefox/", "Firefox"}, {"FxiOS/", "Firefox"}, {"Chrome/", "Chrome"}, {"CriOS/", "Chrome"}, {"Safari/", "Safari"}} {
		if strings.Contains(ua, pair[0]) {
			browser = pair[1]
			break
		}
	}
	for _, os := range []string{"Android", "iPhone", "iPad", "Macintosh", "Windows", "Linux"} {
		if strings.Contains(ua, os) {
			return browser + " on " + os
		}
	}
	return browser
}
