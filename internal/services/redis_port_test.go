package services

import (
	"testing"

	"deploycp/internal/models"
)

func TestDedicatedRedisPort(t *testing.T) {
	connections := []models.RedisConnection{{Host: "localhost", Port: 6380}, {Host: "::1", Port: 6381}, {Host: "external.test", Port: 6383}}
	busy := func(port int) bool { return port == 6382 || port == 65535 }
	for _, start := range []int{0, 6379, 6380, 6381, 6382, 6383} {
		if got, err := availableRedisPort(start, connections, busy); err != nil || got != 6383 {
			t.Fatalf("start %d: %d %v", start, got, err)
		}
	}
	if _, err := availableRedisPort(65535, nil, busy); err == nil {
		t.Fatal("no unallocated port")
	}
}
