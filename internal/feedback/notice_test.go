package feedback

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"strings"
	"testing"
)

func TestPublicNotices(t *testing.T) {
	for _, tc := range []struct {
		err  error
		code string
	}{
		{fmt.Errorf("wrapped: %w", Failure("TEST", "Retry later.", "")), "TEST"},
		{fmt.Errorf("wrapped: %w", context.DeadlineExceeded), "TIMEOUT"},
		{&os.PathError{Path: "private", Err: os.ErrPermission}, "PERMISSION_DENIED"},
		{&net.OpError{Op: "dial", Err: errors.New("private")}, "CONNECTION_FAILED"},
		{errors.New("Port 7722 already in use"), "RESOURCE_IN_USE"},
		{errors.New("name already exists"), "ALREADY_EXISTS"},
		{errors.New("password: private"), "OPERATION_FAILED"},
		{errors.New("command failed\nprivate"), "OPERATION_FAILED"},
		{errors.New("mysql://user:private@host"), "OPERATION_FAILED"},
		{errors.New("SELECT private FROM users"), "OPERATION_FAILED"},
		{errors.New("Domain is required"), "CHECK_INPUT"},
	} {
		got := Public(tc.err)
		if got.Kind != "error" || got.Code != tc.code || got.Title == "" || strings.Contains(got.Title+got.Hint, "private") {
			t.Errorf("want %s, got %+v", tc.code, got)
		}
	}
}

func TestNoticeBoundaries(t *testing.T) {
	for _, err := range []error{
		errors.New("invalid token=private"), errors.New("unexpected diagnostic"), errors.New("status: panic: private"), errors.New("invalid Authorization: private"), errors.New("name already exists postgres://private"), errors.New("invalid value: private"),
		Failure("BAD", "Invalid input", "password=private"), Field("username", "cookie: private"),
		errors.New("invalid input\x00private"), errors.New("invalid " + strings.Repeat("x", 500)),
	} {
		if n := Public(err); n.Code != "OPERATION_FAILED" || n.Fields != nil || strings.Contains(n.Title+n.Hint, "private") {
			t.Fatal(n)
		}
	}
	if n := Public(fmt.Errorf("wrapped: %w", Field("site_username", "Choose another username."))); n.Fields["site_username"] != n.Title || n.Code != "CHECK_INPUT" {
		t.Fatal(n)
	}
	for status, code := range map[int]string{401: "SIGN_IN", 403: "ACCESS_DENIED", 409: "CONFLICT", 413: "UPLOAD_LIMIT", 429: "RATE_LIMIT", 503: "UNAVAILABLE", 504: "TIMEOUT"} {
		if n := HTTP(status); n.Code != code || n.Hint == "" {
			t.Fatal(status, n)
		}
	}
}

func TestPublicFailureMetadata(t *testing.T) {
	n := Public(Notice{Kind: "success", Title: "Saved"})
	if n.Kind != "error" || n.Code != "OPERATION_FAILED" {
		t.Fatal(n)
	}
	n = Public(Notice{Kind: "warning", Title: "Partial result", Reference: "private"})
	if n.Kind != "warning" || n.Reference != "" {
		t.Fatal(n)
	}
	if n = Public(errors.New("invalid request https://example.test/?key=private")); n.Code != "OPERATION_FAILED" {
		t.Fatal(n)
	}
}
