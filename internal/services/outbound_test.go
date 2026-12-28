package services

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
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

func TestRuntimeHealthDoesNotFollowRedirect(t *testing.T) {
	var hits atomic.Int32
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hits.Add(1)
		w.WriteHeader(http.StatusOK)
	}))
	defer target.Close()
	app := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, target.URL, http.StatusFound)
	}))
	defer app.Close()
	port := app.Listener.Addr().(*net.TCPAddr).Port
	code, err := probeRuntime(t.Context(), "127.0.0.1", port, "/health")
	if err != nil || code != http.StatusFound || hits.Load() != 0 {
		t.Fatalf("health probe returned %d, %v and made %d redirected requests", code, err, hits.Load())
	}
}
