package services

import (
	"strings"
	"testing"
	"time"
)

func TestRedisArchiveStream(t *testing.T) {
	const data = `[{"key":"first","payload":"AAH/","ttl_millis":3200},{"key":"","key_base64":"/wA=","ttl_millis":0,"payload":"eA=="}]`
	if err := readRedisArchive(strings.NewReader(data), nil); err != nil {
		t.Fatal(err)
	}
	count := 0
	err := readRedisArchive(strings.NewReader(data), func(key string, ttl time.Duration, payload []byte) error {
		count++
		if count == 1 && (key != "first" || ttl != 3200*time.Millisecond || string(payload) != "\x00\x01\xff") {
			t.Fatal("legacy key or expiry changed")
		}
		if count == 2 && (key != "\xff\x00" || ttl != 0 || string(payload) != "x") {
			t.Fatal("binary key changed")
		}
		return nil
	})
	if count != 2 || err != nil {
		t.Fatalf("got %d keys, err=%v", count, err)
	}
	for _, bad := range []string{"", "null", data + "{}", data[:len(data)-1], `[{"payload":"!!"}]`, `[{"payload":"eA==","ttl_millis":9223372036854775807}]`, `[{"key":"k","key_base64":"/wA=","payload":"eA=="}]`} {
		if err := readRedisArchive(strings.NewReader(bad), nil); err == nil {
			t.Fatalf("accepted %s", bad)
		}
	}
}
