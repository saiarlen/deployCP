package services

import (
	"net"
	"strconv"
	"strings"
	"testing"

	"deploycp/internal/models"
	"deploycp/internal/platform"
)

func TestSettingsPortInfo(t *testing.T) {
	s := &PortInfoService{}
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	port := strconv.Itoa(ln.Addr().(*net.TCPAddr).Port)
	if check := s.checkPort(t.Context(), port, nil); check.Available || !strings.Contains(check.Message, "occupied") {
		t.Fatal(check)
	}

	for _, q := range []string{"0", "80", "1023", "65536", "invalid"} {
		if result := s.checkPort(t.Context(), q, nil); result.Available || !strings.Contains(result.Message, "1024") {
			t.Fatal(q, result)
		}
	}
	if !validRuntimePort(1024) || !validRuntimePort(65535) {
		t.Fatal("runtime port boundaries excluded")
	}
	result := s.checkPort(t.Context(), "8080", []models.GoApp{{Name: "demo", Port: 8080}})
	if result.Available || !strings.Contains(result.Message, "demo") {
		t.Fatal(result)
	}
	for _, tc := range []struct {
		status platform.ServiceStatus
		want   string
	}{
		{platform.ServiceStatus{Active: true}, "Running"},
		{platform.ServiceStatus{ActiveState: "inactive", RawOutput: "ActiveState=inactive\nFragmentPath=/unit"}, "Stopped"},
		{platform.ServiceStatus{ActiveState: "failed"}, "Failed"},
		{platform.ServiceStatus{LoadState: "not-found", ActiveState: "inactive"}, "Unknown"},
		{platform.ServiceStatus{RawOutput: "unrecognized response"}, "Unknown"},
	} {
		if got := runtimePortStatus(tc.status); got != tc.want {
			t.Errorf("got %s, want %s", got, tc.want)
		}
	}
}
