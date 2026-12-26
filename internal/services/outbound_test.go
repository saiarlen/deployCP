package services

import (
	"context"
	"net/http"
	"testing"
)

func TestOutboundBoundary(t *testing.T) {
	for _, addr := range []string{"127.0.0.1:80", "[::1]:443", "[::ffff:10.1.2.3]:80", "169.254.169.254:80", "[fc00::1]:80", "100.64.2.3:443", "[64:ff9b::7f00:1]:80", "[fe80::1%lo0]:80", "example.test:80"} {
		if publicDestination("tcp", addr, nil) == nil {
			t.Errorf("accepted %s", addr)
		}
	}
	if err := publicDestination("tcp", "1.1.1.1:443", nil); err != nil {
		t.Fatal(err)
	}
	if externalClient.CheckRedirect(nil, nil) != http.ErrUseLastResponse {
		t.Fatal("followed redirect")
	}
	if _, err := probeRuntime(context.Background(), "other.test", 8080, "/"); err == nil {
		t.Fatal("nonlocal runtime")
	}
}
