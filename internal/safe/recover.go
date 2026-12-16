package safe

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime/debug"
	"sync"
	"testing"
	"time"

	"github.com/diver80/mailcove/internal/config"
)

var (
	hookMu  sync.RWMutex
	onPanic func(name string, recovered any, stack []byte)
)

// SetPanicHook registers an optional callback invoked whenever Recover catches a panic.
// Passing nil clears the hook. Intended primarily for tests and diagnostics.
func SetPanicHook(fn func(name string, recovered any, stack []byte)) {
	hookMu.Lock()
	onPanic = fn
	hookMu.Unlock()
}

// Recover catches a panic in the calling goroutine, logs it with a stack trace to stderr
// and the active crash log (if present), and keeps the process alive.
// Always invoke directly via defer: `defer safe.Recover("worker-name")`.
func Recover(name string) {
	r := recover()
	if r == nil {
		return
	}
	handleRecovered(name, r, debug.Stack())
}

// Go starts fn in a new goroutine guarded by Recover(name).
func Go(name string, fn func()) {
	go func() {
		defer Recover(name)
		fn()
	}()
}

// Run executes fn synchronously, recovering any panic and returning it as an error.
func Run(name string, fn func()) (err error) {
	defer func() {
		if r := recover(); r != nil {
			stack := debug.Stack()
			handleRecovered(name, r, stack)
			err = fmt.Errorf("recovered panic in %s: %v", name, r)
		}
	}()
	fn()
	return nil
}

func handleRecovered(name string, r any, stack []byte) {
	if name == "" {
		name = "goroutine"
	}
	entry := fmt.Sprintf("[mailcove] recovered panic in %s at %s: %v\n%s\n",
		name, time.Now().UTC().Format(time.RFC3339), r, stack)

	_, _ = os.Stderr.WriteString(entry)
	appendToCrashLog(entry)

	hookMu.RLock()
	hook := onPanic
	hookMu.RUnlock()
	if hook != nil {
		hook(name, r, stack)
	}
}

// appendToCrashLog writes recovered panic entries to the active per-run crash log created
// by cmd/mailcove/crashlog.go (if one exists for this PID) or to recovered-panics.log in
// the state directory, so recovered panics from Finder/Dock launches are never lost.
func appendToCrashLog(entry string) {
	dir, err := config.StateDir()
	if err != nil || dir == "" {
		return
	}
	pattern := filepath.Join(dir, fmt.Sprintf("crash-*-%d.log", os.Getpid()))
	matches, _ := filepath.Glob(pattern)
	target := ""
	if len(matches) > 0 {
		target = matches[len(matches)-1]
	} else if !testing.Testing() {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return
		}
		target = filepath.Join(dir, "recovered-panics.log")
	}
	if target == "" {
		return
	}
	// Cap recovered-panics.log at 1 MiB so a repeated panic cannot fill the disk.
	if info, err := os.Stat(target); err == nil && info.Size() > 1<<20 && filepath.Base(target) == "recovered-panics.log" {
		return
	}
	f, err := os.OpenFile(target, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return
	}
	_, _ = f.WriteString(entry)
	_ = f.Close()
}
