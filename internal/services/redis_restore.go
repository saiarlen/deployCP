package services

import (
	"context"
	"fmt"
	"io"
	"time"

	"deploycp/internal/hostops"
	"github.com/redis/go-redis/v9"
)

// Queue on a single non-retrying connection. The live database stays
// untouched until the complete archive has been decoded and EXEC is sent.
// Redis does not roll back command errors inside EXEC, so the caller must
// reapply the safety dump on any error, including an ambiguous disconnect.
func replaceRedisData(ctx context.Context, target hostops.Redis, r io.Reader) error {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Minute)
	defer cancel()
	client := redis.NewClient(&redis.Options{Addr: fmt.Sprintf("127.0.0.1:%d", target.Port), Password: target.Password, DB: target.DB, MaxRetries: -1, ContextTimeoutEnabled: true, ReadTimeout: time.Minute, WriteTimeout: time.Minute, PoolSize: 1})
	defer client.Close()
	c := client.Conn()
	defer c.Close()
	if err := c.Process(ctx, redis.NewStatusCmd(ctx, "MULTI")); err != nil {
		return err
	}
	if result, err := c.FlushDB(ctx).Result(); err != nil || result != "QUEUED" {
		return fmt.Errorf("could not queue Redis replacement")
	}
	count := 1
	if err := readRedisArchive(r, func(key string, ttl time.Duration, payload []byte) error {
		result, err := c.RestoreReplace(ctx, key, ttl, string(payload)).Result()
		if err != nil || result != "QUEUED" {
			return fmt.Errorf("could not queue Redis key")
		}
		count++
		return nil
	}); err != nil {
		return err
	}
	commit := redis.NewSliceCmd(ctx, "EXEC")
	if err := c.Process(ctx, commit); err != nil {
		return err
	}
	results, err := commit.Result()
	if err != nil || len(results) != count {
		return fmt.Errorf("incomplete Redis transaction")
	}
	for _, value := range results {
		if value != "OK" {
			return fmt.Errorf("Redis rejected a restore command")
		}
	}
	return nil
}
