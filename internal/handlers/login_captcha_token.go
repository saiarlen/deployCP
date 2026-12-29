package handlers

import (
	"crypto/rand"
	"encoding/json"
	"strings"
	"time"

	"github.com/gofiber/fiber/v2"
)

const loginCaptchaKey = "login_captcha"

type loginCaptcha struct {
	Token   string
	Answer  string
	Expires int64
}

// Keep the solution in the anonymous session. Refreshing the calculation
// replaces the old challenge, even if the new answer happens to be the same.
func (h *AuthHandler) issueLoginCaptcha(c *fiber.Ctx) (string, string, error) {
	sess, err := h.base.Sessions.Store.Get(c)
	if err != nil {
		return "", "", err
	}
	expr, answer := newLoginCaptcha()
	check := loginCaptcha{Token: rand.Text(), Answer: answer, Expires: time.Now().Add(20 * time.Minute).Unix()}
	raw, err := json.Marshal(check)
	if err != nil {
		return "", "", err
	}
	sess.Set(loginCaptchaKey, string(raw))
	if err := sess.Save(); err != nil {
		return "", "", err
	}
	return expr, check.Token, nil
}

func (h *AuthHandler) consumeLoginCaptcha(c *fiber.Ctx) (bool, error) {
	sess, err := h.base.Sessions.Store.Get(c)
	if err != nil {
		return false, err
	}
	raw, _ := sess.Get(loginCaptchaKey).(string)
	var check loginCaptcha
	if raw == "" || json.Unmarshal([]byte(raw), &check) != nil || check.Token == "" || check.Token != c.FormValue("captcha_token") {
		return false, nil
	}
	// Consume before checking credentials, including on a wrong answer.
	sess.Delete(loginCaptchaKey)
	if err := sess.Save(); err != nil {
		return false, err
	}
	return check.Expires > time.Now().Unix() && check.Answer == strings.TrimSpace(c.FormValue("captcha_answer")), nil
}
