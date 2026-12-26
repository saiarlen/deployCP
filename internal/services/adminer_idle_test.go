package services

import (
	"strings"
	"testing"
	"time"

	"deploycp/internal/config"
)

func TestDatabaseHelperIdle(t *testing.T) {
	s := &DatabaseService{cfg: &config.Config{}}
	done, dial := s.BeginAdminerRequest()
	if dial != nil {
		t.Fatal("legacy proxy unexpectedly changed")
	}
	done()
	if s.helperIdle.timer != nil {
		t.Fatal("legacy helper scheduled for shutdown")
	}
	stopped := make(chan struct{}, 2)
	stop := func() { stopped <- struct{}{} }
	a := s.trackHelper(0, stop)
	b := s.trackHelper(time.Hour, stop)
	a()
	if s.helperIdle.timer != nil {
		t.Fatal("active request lost its helper")
	}
	b()
	if s.helperIdle.timer == nil {
		t.Fatal("no idle shutdown")
	}
	c := s.trackHelper(0, stop)
	if s.helperIdle.timer != nil {
		t.Fatal("new request failed to cancel shutdown")
	}
	c()
	select {
	case <-stopped:
	case <-time.After(time.Second):
		t.Fatal("idle helper was not stopped")
	}
}

func TestManagedDBConnectionOwner(t *testing.T) {
	const established = "0: 0100007F:1F91 0100007F:ABCD 01 0000:0000 00:0000 0000 995 0 9\n"
	for _, tc := range []struct {
		row  string
		port int
		uid  uint32
		want bool
	}{
		{established, 0xabcd, 995, true},
		{established, 0xabce, 995, false},
		{established, 0xabcd, 996, false},
		{strings.Replace(established, "995", "0", 1), 0xabcd, 0, false},
		{strings.Replace(established, " 01 ", " 0A ", 1), 0xabcd, 995, false},
		{strings.Replace(established, "1F91", "1F92", 1), 0xabcd, 995, false},
		{"invalid", 0xabcd, 995, false},
	} {
		if helperSocketOwned(strings.NewReader(tc.row), tc.port, tc.uid) != tc.want {
			t.Errorf("unexpected ownership for %+v", tc)
		}
	}
}
