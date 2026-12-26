//go:build !linux

package hostops

import (
	"context"
	"os"
)

func Serve() error                                            { return denied }
func Call(context.Context, Request, *os.File) (string, error) { return "", denied }

func managedApp(context.Context, string) bool { return false }

func GitWorker(mode string) error { return denied }

func RestoreWorker() error { return denied }

func exchangeDirs(a, b string) error { return denied }
