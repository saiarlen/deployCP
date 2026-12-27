//go:build !linux

package handlers

import "os"

// The installed site worker runs only on Linux.
func copyUploadACL(_, _ *os.File) error { return nil }
