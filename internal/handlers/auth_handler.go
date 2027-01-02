package handlers

import (
	"crypto/rand"
	"encoding/json"
	"fmt"
	"math/big"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/gofiber/fiber/v2"

	"deploycp/internal/config"
	"deploycp/internal/feedback"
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
	c.Set("Cache-Control", "private, no-store")
	if !h.auth.NeedsSetup() {
		return c.Redirect("/login")
	}
	theme := normalizeTheme(c.Locals("ui_theme"))
	if theme == "" {
		theme = "light"
	}
	notice, _ := h.base.Sessions.PullNotice(c)
	return c.Render("auth_setup", fiber.Map{
		"Accent":        c.Locals("panel_accent"),
		"Notice":        notice,
		"Title":         "Create Admin Account",
		"TokenRequired": h.base.Config.Security.SetupTokenRequired,
		"AppName":       h.base.Config.App.Name,
		"Flash":         notice.Title,
		"CSRFToken":     csrfTokenFromContext(c),
		"Theme":         theme,
		"AssetVersion":  AssetVersion(),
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
	if c.Locals("auth_user") != nil {
		return c.Redirect("/")
	}
	theme := normalizeTheme(c.Locals("ui_theme"))
	if theme == "" {
		theme = "light"
	}
	c.Set("Cache-Control", "private, no-store")
	title, verification := "Sign In", ""
	var captchaExpr, captchaTok string
	if p, ok := c.Locals(middleware.SessionKeyChallenge).(*services.LoginChallenge); ok {
		title, verification = "Two-factor authentication", p.ID
	} else {
		var err error
		captchaExpr, captchaTok, err = h.issueLoginCaptcha(c)
		if err != nil {
			return fiber.NewError(503, "Cannot create the login challenge. Please try again.")
		}
	}
	notice, _ := h.base.Sessions.PullNotice(c)
	return c.Render("auth_login", fiber.Map{
		"Accent":            c.Locals("panel_accent"),
		"Notice":            notice,
		"Title":             title,
		"Verification":      verification,
		"AppName":           h.base.Config.App.Name,
		"CurrentYear":       time.Now().Year(),
		"Flash":             notice.Title,
		"CSRFToken":         csrfTokenFromContext(c),
		"Theme":             theme,
		"AssetVersion":      AssetVersion(),
		"CaptchaExpression": captchaExpr,
		"CaptchaToken":      captchaTok,
	})
}

// LoginCaptcha refreshes an existing login form.
func (h *AuthHandler) LoginCaptcha(c *fiber.Ctx) error {
	sess, err := h.base.Sessions.Store.Get(c)
	if err != nil {
		return fiber.ErrServiceUnavailable
	}
	if sess.Get(loginCaptchaKey) == nil || c.Locals("auth_user") != nil {
		return c.Status(fiber.StatusConflict).JSON(publicError(c, feedback.Failure("CAPTCHA", "Reload the sign-in page to get a new calculation.", "")))
	}
	expr, tok, err := h.issueLoginCaptcha(c)
	if err != nil {
		return c.Status(fiber.StatusInternalServerError).JSON(publicError(c, feedback.Failure("CAPTCHA", "captcha unavailable", "")))
	}
	return c.JSON(fiber.Map{"expression": expr, "token": tok})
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
	if c.Locals("auth_user") != nil {
		return c.Redirect("/")
	}
	valid, err := h.consumeLoginCaptcha(c)
	if err != nil {
		return fiber.ErrServiceUnavailable
	}
	if !valid {
		h.base.Sessions.SetFlash(c, "incorrect or expired captcha answer")
		return c.Redirect("/login")
	}
	username := strings.TrimSpace(c.FormValue("username"))
	password := c.FormValue("password")
	u, err := h.auth.Authenticate(username, password, "")
	if p, ok := err.(*services.LoginChallenge); ok {
		return h.saveLoginChallenge(c, p, "")
	}
	if err != nil {
		h.auth.RecordLogin(nil, c.IP())
		h.base.Sessions.Failure(c, err)
		return c.Redirect("/login")
	}
	return h.completeLogin(c, u.ID)
}

// Rotate the anonymous session after the password check. Only completeLogin
// can create a registered panel session.
func (h *AuthHandler) saveLoginChallenge(c *fiber.Ctx, p *services.LoginChallenge, message string) error {
	sess, err := h.base.Sessions.Store.Get(c)
	if err != nil {
		return fiber.ErrServiceUnavailable
	}
	next := "/login"
	if p == nil {
		sess.Delete(middleware.SessionKeyChallenge)
	} else {
		if p.Attempts == 0 {
			if err := sess.Reset(); err != nil {
				return fiber.ErrServiceUnavailable
			}
		}
		data, err := json.Marshal(p)
		if err != nil {
			return err
		}
		sess.Set(middleware.SessionKeyChallenge, string(data))
		next = "/login/verify"
	}
	if message != "" {
		data, _ := json.Marshal(feedback.Notice{Kind: "error", Title: message})
		sess.Set(middleware.SessionKeyFlash, string(data))
	}
	if err := sess.Save(); err != nil {
		return fiber.ErrServiceUnavailable
	}
	return c.Redirect(next)
}

func (h *AuthHandler) PendingLogin(c *fiber.Ctx) error {
	if c.Locals("auth_user") != nil {
		return c.Redirect("/")
	}
	sess, err := h.base.Sessions.Store.Get(c)
	if err != nil {
		return fiber.ErrServiceUnavailable
	}
	raw, _ := sess.Get(middleware.SessionKeyChallenge).(string)
	if raw == "" {
		if c.Method() == fiber.MethodPost {
			h.base.Sessions.SetFlash(c, services.ErrLoginExpired.Error())
		}
		return c.Redirect("/login")
	}
	var p services.LoginChallenge
	if json.Unmarshal([]byte(raw), &p) != nil || !p.Valid() {
		return h.saveLoginChallenge(c, nil, services.ErrLoginExpired.Error())
	}
	if c.Method() == fiber.MethodPost && c.FormValue("challenge_id") != p.ID {
		h.base.Sessions.SetFlash(c, "This verification screen is out of date. Use the latest sign-in window.")
		return c.Redirect("/login")
	}
	c.Locals(middleware.SessionKeyChallenge, &p)
	c.Locals("pending_login_uid", p.UID)
	return c.Next()
}

func (h *AuthHandler) VerifyLogin(c *fiber.Ctx) error {
	p, _ := c.Locals(middleware.SessionKeyChallenge).(*services.LoginChallenge)
	if p == nil || c.FormValue("cancel") == "1" {
		return h.saveLoginChallenge(c, nil, "")
	}
	u, err := h.auth.VerifyLogin(p, c.FormValue("verification_code"))
	if err == nil {
		return h.completeLogin(c, u.ID)
	}
	h.auth.RecordLogin(nil, c.IP())
	p.Attempts++
	if err == services.ErrLoginExpired {
		return h.saveLoginChallenge(c, nil, services.ErrLoginExpired.Error())
	}
	if !p.Valid() {
		return h.saveLoginChallenge(c, nil, "Too many incorrect codes. Sign in again.")
	}
	return h.saveLoginChallenge(c, p, "That code is invalid or has already been used. Try a new code.")
}

func (h *AuthHandler) completeLogin(c *fiber.Ctx, uid uint) error {
	if err := h.base.Sessions.SetUserID(c, uid); err != nil {
		h.base.Sessions.SetFlash(c, "failed to create session")
		return c.Redirect("/login")
	}
	h.auth.RecordLogin(&uid, c.IP())
	return c.Redirect("/")
}

func (h *AuthHandler) Logout(c *fiber.Ctx) error {
	if err := h.base.Sessions.Clear(c); err != nil {
		return fiber.NewError(503, "Unable to sign out. Try again.")
	}
	return c.Redirect("/login")
}

func (h *AuthHandler) PasswordPage(c *fiber.Ctx) error {
	return c.Redirect("/profile#security")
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
			"AssetVersion": AssetVersion(), "Approval": false, "EnrollmentRequired": true, "Accent": c.Locals("ui_accent"),
			"CSRFToken": csrfTokenFromContext(c), "Theme": c.Locals("ui_theme"),
			"Message": h.base.Sessions.PullFlash(c),
		})
	}
	items, err := h.auth.ActiveSessions(*uid)
	if err != nil {
		return fiber.NewError(503, "Cannot load active sessions. Try again.")
	}
	current, _ := c.Locals("verified_login").(string)
	type login struct {
		ID                           uint
		IP, Device, Started, Expires string
		Current                      bool
	}
	rows := make([]login, 0, len(items))
	for _, item := range items {
		device := sessionDevice(item.UserAgent)
		const layout = "02 Jan 2006 15:04 MST"
		row := login{ID: item.ID, IP: item.IP, Device: device, Expires: item.ExpiresAt.In(utils.PanelLocation()).Format(layout), Current: current == item.SessionID}
		if !item.CreatedAt.IsZero() {
			row.Started = item.CreatedAt.In(utils.PanelLocation()).Format(layout)
		}
		rows = append(rows, row)
	}
	sort.SliceStable(rows, func(i, j int) bool { return rows[i].Current && !rows[j].Current })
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
		h.base.Sessions.Failure(c, fmt.Errorf("could not revoke the selected session. Refresh and try again"))
	} else {
		h.base.Sessions.Success(c, "Session access revoked")
	}
	return c.Redirect("/profile#active-sessions")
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
	h.base.Sessions.Success(c, "Account details saved.")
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
	if next != confirm {
		h.base.Sessions.Failure(c, fmt.Errorf("new password and confirmation do not match"))
		return c.Redirect("/profile#security")
	}
	if err := h.auth.ChangePassword(*uid, current, next); err != nil {
		h.base.Sessions.Failure(c, err)
		return c.Redirect("/profile#security")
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
		if accent == "default" {
			accent, _ = c.Locals("panel_accent").(string)
		}
	} else {
		err = h.settings.SetUserTheme(*uid, theme, uid, c.IP())
	}
	if strings.Contains(c.Get("Accept"), "application/json") {
		if err != nil {
			return fiber.NewError(400, "Your appearance preference could not be saved.")
		}
		if accent == "" {
			h.setThemeCookie(c, theme)
		} else {
			return accentResponse(c, h.settings.Branding(), accent)
		}
		return c.JSON(fiber.Map{"ok": true})
	}
	if err != nil {
		h.base.Sessions.Failure(c, err)
	} else if accent == "" {
		h.setThemeCookie(c, theme)
	}
	return c.Redirect("/profile#appearance")
}
func (h *AuthHandler) ThemeSwitch(c *fiber.Ctx) error {
	theme := normalizeTheme(strings.TrimSpace(c.FormValue("theme")))
	if theme == "" {
		return c.Redirect("/login")
	}
	h.setThemeCookie(c, theme)
	if c.FormValue("step") == "verify" {
		return c.Redirect("/login/verify")
	}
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
	if theme == "light" || theme == "dark" || theme == "system" {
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
			if os == "Macintosh" {
				os = "macOS"
			}
			return browser + " on " + os
		}
	}
	return browser
}
