package utils

import (
	"sync/atomic"
	"time"
)

// The HTTP server and database drivers read time.Local concurrently. Panel
// preferences must never replace that process-wide pointer.
var panelLocation atomic.Pointer[time.Location]

func SetPanelLocation(loc *time.Location) { panelLocation.Store(loc) }
func PanelLocation() *time.Location {
	if loc := panelLocation.Load(); loc != nil {
		return loc
	}
	return time.UTC
}
