//go:build !linux || !cgo

package hostops

func GuardRuntime(unit, port string) error { return denied }
