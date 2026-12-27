//go:build !linux && !darwin

package handlers

import "errors"

func renameNoReplace(src, dst string) error { return errors.ErrUnsupported }
