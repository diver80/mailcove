package nativeui

import (
	"testing"
	"time"
)

// pinDocClock fixes the UI clock to 09:36 today (running forward from there)
// for documentation renders, so screenshots and the tour video look the same
// whenever they are produced.
func pinDocClock(t *testing.T) {
	t.Helper()
	real := time.Now()
	fixed := time.Date(real.Year(), real.Month(), real.Day(), 9, 36, 0, 0, time.Local)
	clockNow = func() time.Time { return fixed.Add(time.Since(real)) }
	t.Cleanup(func() { clockNow = time.Now })
}
