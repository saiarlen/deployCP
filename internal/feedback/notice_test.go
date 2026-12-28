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
