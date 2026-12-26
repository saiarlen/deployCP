package ingress

import "testing"

func TestIdleTrim(t *testing.T) {
	var trim IdleTrim
	count := 0
	release := func() { count++ }
	trim.Begin()
	trim.Begin()
	trim.End()
	trim.collect(2, release)
	if count != 0 || trim.timer != nil {
		t.Fatal("collected during request")
	}
	trim.End()
	trim.Begin()
	trim.End()
	trim.timer.Stop()
	trim.collect(2, release)
	if count != 0 {
		t.Fatal("stale timer collected")
	}
	trim.collect(3, release)
	trim.collect(3, release)
	if count != 1 {
		t.Fatal("cooldown did not suppress repeated collections")
	}
}
