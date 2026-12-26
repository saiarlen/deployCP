package ingress

import (
	"runtime"
	"runtime/debug"
	"sync"
	"time"
)

// Drop transient startup, template and upload buffers after traffic stops.
// No repeating ticker or GC in a request handler. Activity during the cooldown
// schedules at most one later collection per process.
type IdleTrim struct {
	mu         sync.Mutex
	active     int
	timer      *time.Timer
	last       time.Time
	generation uint64
}

func (t *IdleTrim) Begin() {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.active++
	t.generation++
	if t.timer != nil {
		t.timer.Stop()
		t.timer = nil
	}
}

func (t *IdleTrim) End() {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.active--
	if t.active != 0 {
		return
	}
	generation := t.generation
	delay := max(5*time.Second, time.Until(t.last.Add(5*time.Minute)))
	t.timer = time.AfterFunc(delay, func() {
		t.collect(generation, func() {
			// The first collection ages out sync.Pool entries. FreeOSMemory
			// collects the previous generation before returning pages to Linux.
			runtime.GC()
			debug.FreeOSMemory()
		})
	})
}

func (t *IdleTrim) collect(generation uint64, release func()) {
	t.mu.Lock()
	if generation != t.generation || t.active != 0 || time.Since(t.last) < 5*time.Minute {
		t.mu.Unlock()
		return
	}
	t.timer = nil
	t.last = time.Now()
	t.mu.Unlock()
	release()
}
