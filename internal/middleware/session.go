package middleware

import (
	"crypto/hmac"
	"crypto/sha256"
	"fmt"
	"strconv"
	"strings"
	"time"

	"deploycp/internal/models"
	"deploycp/internal/repositories"

	"github.com/gofiber/fiber/v2"
	"github.com/gofiber/fiber/v2/middleware/session"
)

const (
	SessionKeyUserID    = "user_id"
	SessionKeyCSRFToken = "csrf_token"
	SessionKeyFlash     = "flash"
)

type SessionManager struct {
	LoginKey string
	Store    *session.Store
	Registry *repositories.SessionRepository
}

func NewSessionManager(store *session.Store) *SessionManager {
	return &SessionManager{Store: store}
}

func (m *SessionManager) fingerprint(id string) string {
	if m.LoginKey == "" {
		return repositories.SessionFingerprint(id)
	}
	h := hmac.New(sha256.New, []byte(m.LoginKey))
	h.Write([]byte("deploycp/session/" + id))
	return fmt.Sprintf("v1:%x", h.Sum(nil))
}

func (m *SessionManager) SetUserID(c *fiber.Ctx, userID uint) error {
	sess, err := m.Store.Get(c)
	if err != nil {
		return err
	}
	if err := sess.Regenerate(); err != nil {
		return err
	}
	sess.Set(SessionKeyUserID, fmt.Sprintf("%d", userID))
	if m.Registry == nil {
		return sess.Save()
	}
	key := m.fingerprint(sess.ID())
	record := &models.AuthSession{UserID: userID, SessionID: key, IP: strings.Clone(c.IP()), UserAgent: strings.Clone(c.Get("User-Agent")), ExpiresAt: time.Now().UTC().Add(m.Store.Expiration)}
	if err := m.Registry.Create(record); err != nil {
		return err
	}
	if err := sess.Save(); err != nil {
		_ = m.Registry.DeleteBySessionID(key)
		return err
	}
	return nil
}

func (m *SessionManager) GetUserID(c *fiber.Ctx) (uint, error) {
	sess, err := m.Store.Get(c)
	if err != nil {
		return 0, err
	}
	v := fmt.Sprintf("%v", sess.Get(SessionKeyUserID))
	if v == "" || v == "<nil>" {
		return 0, nil
	}
	n, err := strconv.ParseUint(v, 10, 64)
	if err != nil {
		return 0, err
	}
	if m.Registry != nil {
		key := m.fingerprint(sess.ID())
		if checked, ok := c.Locals("verified_login").(string); !ok || checked != key {
			valid, err := m.Registry.Active(uint(n), key)
			if err != nil || !valid {
				return 0, err
			}
			c.Locals("verified_login", key)
		}
	}
	return uint(n), nil
}

func (m *SessionManager) Clear(c *fiber.Ctx) error {
	sess, err := m.Store.Get(c)
	if err != nil {
		return err
	}
	if m.Registry != nil && sess.Get(SessionKeyUserID) != nil {
		if err := m.Registry.DeleteBySessionID(m.fingerprint(sess.ID())); err != nil {
			return err
		}
	}
	return sess.Destroy()
}

func (m *SessionManager) SetFlash(c *fiber.Ctx, message string) {
	sess, err := m.Store.Get(c)
	if err != nil {
		return
	}
	sess.Set(SessionKeyFlash, message)
	_ = sess.Save()
}

func (m *SessionManager) PullFlash(c *fiber.Ctx) string {
	sess, err := m.Store.Get(c)
	if err != nil {
		return ""
	}
	v := fmt.Sprintf("%v", sess.Get(SessionKeyFlash))
	if v == "<nil>" {
		v = ""
	}
	sess.Delete(SessionKeyFlash)
	_ = sess.Save()
	return v
}
