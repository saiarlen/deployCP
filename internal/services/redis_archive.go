package services

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"time"
	"unicode/utf8"

	"github.com/redis/go-redis/v9"
)

// []byte is encoded as base64 in JSON, preserving the original array format.
// Non-UTF-8 keys need an explicit byte representation to round-trip.
type redisKeyDump struct {
	Key       string `json:"key"`
	BinaryKey []byte `json:"key_base64,omitempty"`
	TTLMillis int64  `json:"ttl_millis"`
	Payload   []byte `json:"payload"`
}

func writeRedisArchive(ctx context.Context, client *redis.Client, dest string) (err error) {
	f, err := os.OpenFile(dest, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	defer func() {
		err = errors.Join(err, f.Close())
		if err != nil {
			_ = os.Remove(dest)
		}
	}()
	w := bufio.NewWriter(f)
	if err = w.WriteByte('['); err != nil {
		return err
	}
	encoder := json.NewEncoder(w)
	first := true
	var cursor uint64
	for {
		keys, next, e := client.Scan(ctx, cursor, "*", 100).Result()
		if e != nil {
			return e
		}
		for _, key := range keys {
			payload, e := client.Dump(ctx, key).Bytes()
			if e == redis.Nil {
				continue
			}
			if e != nil {
				return e
			}
			ttl, e := client.PTTL(ctx, key).Result()
			if e != nil {
				return e
			}
			// Keys that expire between SCAN, DUMP and PTTL must not become permanent.
			if ttl == -2*time.Nanosecond || ttl == 0 {
				continue
			}
			if !first {
				if err = w.WriteByte(','); err != nil {
					return err
				}
			}
			first = false
			entry := redisKeyDump{Key: key, TTLMillis: max(0, ttl.Milliseconds()), Payload: payload}
			if !utf8.ValidString(key) {
				entry.Key = ""
				entry.BinaryKey = []byte(key)
			}
			if err = encoder.Encode(entry); err != nil {
				return err
			}
		}
		if next == 0 {
			break
		}
		cursor = next
	}
	if _, err = w.WriteString("]\n"); err != nil {
		return err
	}
	return w.Flush()
}

func readRedisArchive(r io.Reader, apply func(string, time.Duration, []byte) error) error {
	decoder := json.NewDecoder(r)
	start, err := decoder.Token()
	if err != nil || start != json.Delim('[') {
		return fmt.Errorf("expected a Redis backup array")
	}
	for decoder.More() {
		var entry redisKeyDump
		if err := decoder.Decode(&entry); err != nil {
			return err
		}
		if len(entry.Payload) == 0 || entry.TTLMillis < 0 || entry.TTLMillis > int64((1<<63-1)/time.Millisecond) {
			return fmt.Errorf("invalid Redis backup entry")
		}
		if entry.BinaryKey != nil {
			if entry.Key != "" || len(entry.BinaryKey) == 0 {
				return fmt.Errorf("ambiguous Redis key")
			}
			entry.Key = string(entry.BinaryKey)
		}
		if apply != nil {
			if err := apply(entry.Key, time.Duration(entry.TTLMillis)*time.Millisecond, entry.Payload); err != nil {
				return err
			}
		}
	}
	if end, e := decoder.Token(); e != nil || end != json.Delim(']') {
		return fmt.Errorf("incomplete Redis backup")
	}
	if _, e := decoder.Token(); e != io.EOF {
		return fmt.Errorf("trailing Redis backup data")
	}
	return nil
}
