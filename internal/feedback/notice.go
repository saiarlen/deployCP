// Package feedback defines the public part of an operation result. Never attach
// command output, credentials, request bodies or an underlying error to Notice.
package feedback

import (
	"context"
	"errors"
	"net"
	"os"
	"regexp"
	"strings"
)

type Notice struct {
	Kind      string `json:"kind"`
	Title     string `json:"title"`
	Code      string `json:"code,omitempty"`
	Hint      string `json:"hint,omitempty"`
	Reference string `json:"reference,omitempty"`
}

func (n Notice) Error() string { return n.Title }
func Failure(code, title, hint string) Notice {
	return Notice{Kind: "error", Code: code, Title: title, Hint: hint}
}

// Use fixed text when a dependency fails. Typed notices survive wrapping.
func Known(err error) (Notice, bool) {
	var n Notice
	if errors.As(err, &n) {
		return n, true
	}
	var path *os.PathError
	var op *net.OpError
	switch {
	case errors.Is(err, context.DeadlineExceeded):
		return Failure("TIMEOUT", "The operation timed out.", "Check its status before retrying. It may still be running."), true
	case errors.Is(err, os.ErrPermission):
		return Failure("PERMISSION_DENIED", "Access was denied.", "Check your account permissions and file ownership."), true
	case errors.As(err, &op):
		return Failure("CONNECTION_FAILED", "Could not reach the service.", "Check that the service is running and listening on the configured address."), true
	case errors.As(err, &path):
		return Failure("FILE_OPERATION", "Could not access the file.", "Check the path, file permissions and available disk space."), true
	}
	return Notice{}, false
}

var privateText = regexp.MustCompile(`(?i)(://[^ /]+@|(?:password|passwd|secret|token|key|authorization|cookie|dsn)\s*[:=]|bearer |-----BEGIN |[[:cntrl:]]|\b(?:select .+ from|insert into|update .+ set|delete from|sql:|panic:|exit status|stderr:|stdout:|dial (tcp|unix)|open /|exec:))`)

// Public converts existing single-line panel validation messages while typed
// failures are adopted. It is not a sanitizer for arbitrary programs' output.
func Public(err error) Notice {
	if n, ok := Known(err); ok {
		return n
	}
	msg := strings.TrimSpace(err.Error())
	if msg == "" || len(msg) > 480 || privateText.MatchString(msg) {
		return Failure("OPERATION_FAILED", "The operation could not be completed.", "Check the service and activity logs before retrying.")
	}
	lower := strings.ToLower(msg)
	switch {
	case lower == "host operation failed" || lower == "host helper unavailable":
		return Failure("HOST_OPERATION", "The server could not apply this change.", "Check the DeployCP host service and its journal. Verify the resource state before retrying.")
	case strings.Contains(lower, "already in use") || strings.Contains(lower, "in use by"):
		return Failure("RESOURCE_IN_USE", msg, "Check the dependent platforms and port assignments before making this change.")
	case strings.Contains(lower, "already exists"):
		return Failure("ALREADY_EXISTS", msg, "Choose a different name or edit the existing resource.")
	case strings.Contains(lower, "did not listen on port") || strings.Contains(lower, "runtime did not start"):
		return Failure("RUNTIME_START", msg, "Check Runtime and Logs for this website.")
	case strings.Contains(lower, "another operation"):
		return Failure("BUSY", msg, "Wait for the running job to finish before retrying.")
	case strings.Contains(lower, "token expired"):
		return Failure("SESSION_EXPIRED", msg, "Reload this page for a fresh security token and submit again.")
	}
	return Failure("CHECK_INPUT", msg, "")
}

func HTTP(status int) Notice {
	switch status {
	case 400, 422:
		return Failure("INVALID_REQUEST", "Check the submitted information.", "Correct the highlighted fields and try again.")
	case 401:
		return Failure("SIGN_IN", "Sign in again to continue.", "Your session may have expired.")
	case 403:
		return Failure("ACCESS_DENIED", "Access denied.", "Check your account permissions or sign in again.")
	case 404:
		return Failure("NOT_FOUND", "This resource could not be found.", "Refresh the list to check whether it was removed.")
	case 409:
		return Failure("CONFLICT", "The resource has changed.", "Refresh the page and review the latest state.")
	case 413:
		return Failure("UPLOAD_LIMIT", "The upload is too large.", "Choose a smaller file or check the upload limit.")
	case 429:
		return Failure("RATE_LIMIT", "Too many requests.", "Wait before trying again.")
	case 503:
		return Failure("UNAVAILABLE", "This service is temporarily unavailable.", "Check running jobs and server health.")
	}
	return Failure("REQUEST_FAILED", "The request could not be completed.", "Check the panel logs using the reference below.")
}
