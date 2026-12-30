//go:build !linux

package hostops

import "context"

func stopLoginProcesses(context.Context, int) error { return denied }
