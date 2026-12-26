package middleware

import (
	"crypto/sha256"
	"fmt"
	"strings"
	"time"

	"github.com/gofiber/fiber/v2"
	"github.com/gofiber/fiber/v2/middleware/limiter"
)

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
			user := strings.ToLower(strings.TrimSpace(c.FormValue("username")))
			return fmt.Sprintf("account:%x", sha256.Sum256([]byte(user)))
		},
		LimitReached: func(c *fiber.Ctx) error {
			return c.Status(429).SendString("Too many login attempts. Try again in one minute.")
		},
	})
}
