package services

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"os"
	"strconv"
	"strings"
	"time"

	"deploycp/internal/hostops"
)

// Protected by helperMu, which also serializes startup. A stop already in
// progress must finish before a new request can start the helper again.
type helperIdle struct {
	active int
	timer  *time.Timer
}

func (s *DatabaseService) BeginAdminerRequest() (func(), func(context.Context, string, string) (net.Conn, error)) {
	if !s.cfg.App.Separated {
		return func() {}, nil
	}
	return s.trackHelper(30*time.Second, func() {
		if _, err := hostops.Call(context.Background(), hostops.Request{Operation: "adminer-stop"}, nil); err != nil {
			log.Printf("stop idle database helper: %v", err)
		}
	}), s.dialHelper
}

func (s *DatabaseService) trackHelper(delay time.Duration, stop func()) func() {
	s.helperMu.Lock()
	defer s.helperMu.Unlock()
	h := &s.helperIdle
	if h.timer != nil {
		h.timer.Stop()
		h.timer = nil
	}
	h.active++
	return func() {
		s.helperMu.Lock()
		defer s.helperMu.Unlock()
		h.active--
		if h.active != 0 {
			return
		}
		var timer *time.Timer
		timer = time.AfterFunc(delay, func() {
			s.helperMu.Lock()
			defer s.helperMu.Unlock()
			if h.timer != timer || h.active != 0 {
				return
			}
			h.timer = nil
			stop()
		})
		h.timer = timer
	}
}

// Check the actual connected socket before sending any cookies or tokens.
// A different local account may have bound the port while PHP was idle.
func (s *DatabaseService) dialHelper(ctx context.Context, network, addr string) (net.Conn, error) {
	id, err := s.adminerIdentity()
	if err != nil || id == nil || network != "tcp" || addr != "127.0.0.1:8081" {
		return nil, errors.New("invalid managed database helper")
	}
	conn, err := (&net.Dialer{}).DialContext(ctx, "tcp4", addr)
	if err != nil {
		return nil, err
	}
	// TCP connect may finish before the accepted server socket shows up
	// with its owner's UID in procfs. Never send a request until verified.
	for attempt := 0; attempt < 10; attempt++ {
		if attempt > 0 {
			select {
			case <-ctx.Done():
				conn.Close()
				return nil, ctx.Err()
			case <-time.After(15 * time.Millisecond):
			}
		}
		f, err := os.Open("/proc/net/tcp")
		if err != nil {
			break
		}
		owned := helperSocketOwned(f, conn.LocalAddr().(*net.TCPAddr).Port, id.Uid)
		f.Close()
		if owned {
			return conn, nil
		}
	}
	conn.Close()
	return nil, errors.New("cannot confirm database helper identity")
}

func helperSocketOwned(r io.Reader, clientPort int, uid uint32) bool {
	peer := fmt.Sprintf("0100007F:%04X", clientPort)
	want := strconv.FormatUint(uint64(uid), 10)
	scan := bufio.NewScanner(r)
	for scan.Scan() {
		f := strings.Fields(scan.Text())
		if len(f) > 7 && f[1] == "0100007F:1F91" && f[2] == peer && f[3] == "01" {
			return uid != 0 && f[7] == want
		}
	}
	return false
}
