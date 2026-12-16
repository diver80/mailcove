package nativeui

import (
	"os"
	"runtime"

	"github.com/egoist/mygo"
)

// needsSingleInstanceLock reports whether a launch on goos takes mygo's single-instance lock:
// the desktops, where a second process (a mailto: handler, `mailcove &`, a second desktop entry,
// the binary started from a terminal) would otherwise run a second mail engine beside the first
// – syncing twice and delivering the outbox twice. Android and iOS start the app once and hand
// later launches to it themselves (OnOpenURL).
func needsSingleInstanceLock(goos string) bool {
	return goos == "linux" || goos == "windows" || goos == "darwin"
}

var (
	requestSingleInstanceLock = func() bool {
		// The lock is keyed by the app's name: the same one Run sets.
		mygo.App.SetName("MailCove")
		return mygo.App.RequestSingleInstanceLock()
	}
	exitSecondInstance = func() { os.Exit(0) }
)

// ensureSingleInstance takes the single-instance lock on the desktops. In a second instance
// mygo has handed this launch's command line (mailto: and mailcove-pair:// links) to the running
// one (OnSecondInstance/OnOpenURL) when the lock is refused, and the process exits at once,
// before it starts an engine.
func ensureSingleInstance(goos string, request func() bool, exit func()) bool {
	if !needsSingleInstanceLock(goos) || request == nil {
		return true
	}
	if request() {
		return true
	}
	if exit != nil {
		exit()
	}
	return false
}

// EnsureSingleInstance exits a second desktop instance after it forwarded its command line to
// the running one. Call it first, before anything opens the database or starts the engine.
func EnsureSingleInstance() {
	ensureSingleInstance(runtime.GOOS, requestSingleInstanceLock, exitSecondInstance)
}
