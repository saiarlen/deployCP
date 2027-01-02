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
	Kind      string            `json:"kind"`
	Title     string            `json:"title"`
	Code      string            `json:"code,omitempty"`
	Hint      string            `json:"hint,omitempty"`
	Reference string            `json:"reference,omitempty"`
	Fields    map[string]string `json:"fields,omitempty"`
	Action    string            `json:"action,omitempty"`
	Resource  string            `json:"resource,omitempty"`
}

func (n Notice) Error() string { return n.Title }
func Failure(code, title, hint string) Notice {
	return Notice{Kind: "error", Code: code, Title: title, Hint: hint}
}

// Field binds a public validation message to a form control, never its value.
func Field(name, title string) Notice {
	n := Failure("CHECK_INPUT", title, "")
	n.Fields = map[string]string{name: title}
	return n
}

func (n Notice) WithAction(action string) Notice { n.Action = action; return n }

func unknown() Notice {
	return Failure("OPERATION_FAILED", "The operation could not be completed.", "Check the resource status and panel logs before retrying.")
}

// Use fixed text when a dependency fails. Typed notices survive wrapping.
func Known(err error) (Notice, bool) {
	var n Notice
	var outcome interface{ PublicNotice() Notice }
	if errors.As(err, &outcome) {
		return Known(outcome.PublicNotice())
	}
	if errors.As(err, &n) {
		// Only the HTTP or job boundary can attach a request reference.
		n.Reference = ""
		if n.Kind != "error" && n.Kind != "warning" {
			return unknown(), true
		}
		if n.Title == "" || unsafe(n.Title) || unsafe(n.Hint) || unsafe(n.Resource) || unsafe(n.Code) || unsafe(n.Action) {
			return unknown(), true
		}
		for field, s := range n.Fields {
			if unsafe(field) || unsafe(s) {
				return unknown(), true
			}
		}
		return n, true
	}
	var path *os.PathError
	var op *net.OpError
	switch {
	case errors.Is(err, context.Canceled):
		return Failure("INTERRUPTED", "The request was interrupted.", "Check the operation status before trying again."), true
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

var privateText = regexp.MustCompile(`(?i)(://[^ /]+@|(?:mysql|postgres(?:ql)?|redis)://|@tcp\(|[[:cntrl:]]|` +
	`["']?(?:password|passwd|secret|token|authorization|cookie|dsn|credential|access_token|api[_-]?key|private[_-]?key)["']?\s*[:=]|` +
	`\b(?:sqlite|sqlstate|gorm|goroutine \d+|stack trace|basic [a-z0-9+/]{16,})\b|bearer |-----BEGIN |` +
	`\b(?:select .+ from|insert into|update .+ set|delete from|sql:|panic:|exit status|stderr:|stdout:|dial (tcp|unix)|open /|exec:))`)

func unsafe(s string) bool { return len(s) > 480 || privateText.MatchString(s) }

// Recognize legacy validation language only. Never reflect arbitrary dependency
// failures or wrapped command output as user input errors.
var validation = regexp.MustCompile(`(?i)^(?:type |start |clear |invalid |unknown (?:site|runtime|database|platform|service|user|action)|unsupported |missing |` +
	`choose |select |enter |use |keep |provide |check |refresh |enable |disable |remove |stop |save |confirm |please |cannot |you |your |only |another |no (?:active |available |matching |installed |managed |linked |valid |site |php|runtime|files|backup)|` +
	`[a-z0-9 _./()-]{1,70} (?:must |is (?:required|invalid|unavailable|not |already |disabled|too )|` +
	`are (?:required|not |unavailable)|cannot |requires? |does not |not found|unavailable|is reserved by|exceeds |has changed|changed\.|was not |needs? |could not |already |in use |failed\. ))`)

// Public converts existing single-line panel validation messages while typed
// failures are adopted. It is not a sanitizer for arbitrary programs' output.
func Public(err error) Notice {
	if err == nil {
		return unknown()
	}
	if n, ok := Known(err); ok {
		return n
	}
	msg := strings.TrimSpace(err.Error())
	if msg == "" || unsafe(msg) {
		return unknown()
	}
	lower := strings.ToLower(msg)
	switch {
	case lower == "could not revoke the selected session. refresh and try again" || lower == "verification expired. sign in again." || lower == "verification required. enter a fresh authenticator code or an unused recovery code.":
		return Failure("VERIFICATION", msg, "")
	case lower == "invalid username or password" || lower == "incorrect or expired captcha answer":
		return Failure("CHECK_INPUT", msg, "")
	case lower == "current password is incorrect" || lower == "new password and confirmation do not match" || lower == "sign-in verification is temporarily unavailable.":
		return Failure("CHECK_INPUT", msg, "")
	case lower == "already on the latest version":
		return Failure("UP_TO_DATE", "The latest version is already installed.", "Refresh Updates to see the installed version.")
	case strings.HasPrefix(lower, "update refused."):
		return Failure("UPDATE_REFUSED", "Update refused.", "Check the pinned release key, stable version and installed files.")
	case strings.HasPrefix(lower, "failed to launch updater"):
		return Failure("UPDATE_START", "The updater could not start.", "Check systemd and the update log before retrying.")
	case lower == "runtime service not available":
		return Failure("RUNTIME_UNAVAILABLE", "Runtime management is unavailable.", "Check the host service in Settings before retrying.")
	case lower == "docker helper unavailable. check installation and service status":
		return Failure("DOCKER_UNAVAILABLE", "Docker is unavailable.", "Check the installation and service status in Settings.")
	case strings.HasPrefix(lower, "cannot verify the runtime service:"):
		return Failure("RUNTIME_STATUS", "Could not verify the runtime service.", "Check Runtime and Logs before changing the configuration.").WithAction("runtime-logs")
	case strings.HasPrefix(lower, "host operation failed") || lower == "host helper unavailable":
		return Failure("HOST_OPERATION", "The server could not apply this change.", "Check the DeployCP host service and its journal. Verify the resource state before retrying.")
	case strings.HasPrefix(lower, "refusing to ") && strings.HasSuffix(lower, "the active ssh port"):
		return Failure("SSH_PROTECTED", "This firewall change would affect active SSH access.", "Keep a rule allowing the current SSH port.")
	case strings.Contains(lower, ": ") || strings.Contains(lower, "://"):
		return unknown()
	case strings.Contains(lower, "already in use") || strings.Contains(lower, "in use by") || strings.HasPrefix(lower, "port ") && (strings.Contains(lower, "already assigned") || strings.Contains(lower, "already occupied") || strings.Contains(lower, "already used")):
		return Failure("RESOURCE_IN_USE", msg, "Check the dependent platforms and port assignments before making this change.")
	case strings.Contains(lower, "already exists"):
		return Failure("ALREADY_EXISTS", msg, "Choose a different name or edit the existing resource.")
	case strings.Contains(lower, "did not listen on port") || strings.Contains(lower, "runtime did not start"):
		return Failure("RUNTIME_START", msg, "Check Runtime and Logs for this website.").WithAction("runtime-logs")
	case strings.Contains(lower, "another operation") || strings.HasPrefix(lower, "another deploycp operation"):
		return Failure("BUSY", msg, "Wait for the running job to finish before retrying.").WithAction("jobs")
	case strings.Contains(lower, "token expired"):
		return Failure("SESSION_EXPIRED", msg, "Reload this page for a fresh security token and submit again.")
	}
	if validation.MatchString(msg) {
		return Failure("CHECK_INPUT", msg, "")
	}
	return unknown()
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
	case 408, 504:
		return Failure("TIMEOUT", "The request timed out.", "Verify the current state before retrying.")
	case 413:
		return Failure("UPLOAD_LIMIT", "The upload is too large.", "Choose a smaller file or check the upload limit.")
	case 429:
		return Failure("RATE_LIMIT", "Too many requests.", "Wait before trying again.")
	case 503:
		return Failure("UNAVAILABLE", "This service is temporarily unavailable.", "Check running jobs and server health.")
	}
	return Failure("REQUEST_FAILED", "The request could not be completed.", "Check the panel logs before retrying.")
}
