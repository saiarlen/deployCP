package middleware

import (
	"crypto/sha256"
	"fmt"
	"hash/maphash"
	"strings"
	"sync"
	"time"

	"github.com/gofiber/fiber/v2"
	"github.com/gofiber/fiber/v2/middleware/limiter"
)

// Fiber loads and saves entire sessions. Serialize requests from the same
// browser so simultaneous posts cannot consume a check twice or lose retries.
// Fixed stripes bound memory independently of incoming cookie values.
func SerializeLogin(cookieName string) fiber.Handler {
	var locks [256]sync.Mutex
	seed := maphash.MakeSeed()
	return func(c *fiber.Ctx) error {
		if id := c.Cookies(cookieName); id != "" {
			lock := &locks[maphash.String(seed, id)%uint64(len(locks))]
			lock.Lock()
			defer lock.Unlock()
		}
		return c.Next()
	}
}

func LoginRateLimit(max int) fiber.Handler {
	if max <= 0 {
		max = 20
	}
	return limiter.New(limiter.Config{
		Max:        max,
		Expiration: time.Minute,
		KeyGenerator: func(c *fiber.Ctx) string {
			return fmt.Sprintf("%s:%s", c.IP(), c.Path())
		},
		LimitReached: func(c *fiber.Ctx) error {
			return c.Status(fiber.StatusTooManyRequests).SendString("Too many login attempts. Please try again in one minute.")
		},
	})
}

// Keep the existing client limit and also bound attempts against one account
// across different source addresses. Do not retain supplied usernames in keys.
func AccountRateLimit(max int) fiber.Handler {
	if max <= 0 {
		max = 20
	}
	return limiter.New(limiter.Config{
		Max: max, Expiration: time.Minute,
		KeyGenerator: func(c *fiber.Ctx) string {
			if uid, ok := c.Locals("pending_login_uid").(uint); ok {
				return fmt.Sprintf("verification:%d", uid)
			}
			user := strings.ToLower(strings.TrimSpace(c.FormValue("username")))
			return fmt.Sprintf("account:%x", sha256.Sum256([]byte(user)))
		},
		LimitReached: func(c *fiber.Ctx) error {
			return c.Status(429).SendString("Too many login attempts. Try again in one minute.")
		},
	})
}
