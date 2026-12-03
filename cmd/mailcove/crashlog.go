package main

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"sort"
	"strconv"
	"strings"
	"time"
)

// crashLogKeep is how many crash logs of earlier runs are kept.
const crashLogKeep = 10

// startCrashLog makes the Go runtime write a fatal panic (message and all goroutine stacks) to
// a per-run file in dir, besides stderr: started from Finder/Dock or a launcher, stderr is lost
// and a crash leaves no trace. The returned func ends the run cleanly and removes the file, so
// only runs that crashed leave a log; call it on the normal return path only, never deferred
// (a panic runs deferred calls before the crash is written). Older crash logs beyond
// crashLogKeep are deleted.
func startCrashLog(dir, version string) (path string, done func()) {
	noop := func() {}
	if dir == "" {
		return "", noop
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", noop
	}
	pruneCrashLogs(dir, crashLogKeep)
	now := time.Now()
	path = filepath.Join(dir, fmt.Sprintf("crash-%s-%d.log", now.Format("20060102-150405"), os.Getpid()))
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND|os.O_EXCL, 0o600)
	if err != nil {
		return "", noop
	}
	header := fmt.Sprintf("mailcove %s %s/%s %s started %s\n", version, runtime.GOOS, runtime.GOARCH, runtime.Version(), now.Format(time.RFC3339))
	if _, err := f.WriteString(header); err != nil {
		_ = f.Close()
		_ = os.Remove(path)
		return "", noop
	}
	if err := debug.SetCrashOutput(f, debug.CrashOptions{}); err != nil {
		_ = f.Close()
		_ = os.Remove(path)
		return "", noop
	}
	// SetCrashOutput keeps its own duplicate of the descriptor.
	_ = f.Close()
	return path, func() {
		_ = debug.SetCrashOutput(nil, debug.CrashOptions{})
		if !crashLogHasCrash(path) {
			_ = os.Remove(path)
		}
	}
}

// rearmCrashLog re-binds debug.SetCrashOutput to path after mygo.App.Run (which since mygo
// v0.11 installs its own PathLogs/crash.log before WhenReady) so packaged builds keep writing
// crashes to MailCove's per-run crash log.
func rearmCrashLog(path string) {
	if path == "" {
		return
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return
	}
	_ = debug.SetCrashOutput(f, debug.CrashOptions{})
	_ = f.Close()
}

func crashLogPID(path string) int {
	base := strings.TrimSuffix(filepath.Base(path), ".log")
	idx := strings.LastIndexByte(base, '-')
	if idx < 0 || idx+1 >= len(base) {
		return 0
	}
	pid, err := strconv.Atoi(base[idx+1:])
	if err != nil || pid <= 0 {
		return 0
	}
	return pid
}

// pruneCrashLogs removes logs of runs that ended without a crash but could not clean up (killed,
// power loss), and keeps only the newest keep real crash logs. Logs owned by another still-running
// user process are left untouched so secondary launches cannot unlink an active crash log.
func pruneCrashLogs(dir string, keep int) {
	matches, _ := filepath.Glob(filepath.Join(dir, "crash-*.log"))
	var crashes []string
	myPID := os.Getpid()
	for _, p := range matches {
		if !crashLogHasCrash(p) {
			if pid := crashLogPID(p); pid > 0 && pid != myPID && sameUserProcessAlive(pid) {
				continue
			}
			_ = os.Remove(p)
			continue
		}
		crashes = append(crashes, p)
	}
	// Names start with a sortable timestamp: newest last.
	sort.Strings(crashes)
	for len(crashes) > keep {
		_ = os.Remove(crashes[0])
		crashes = crashes[1:]
	}
}

// crashLogHasCrash reports whether the runtime wrote anything after the one-line header.
func crashLogHasCrash(path string) bool {
	b, err := os.ReadFile(path)
	if err != nil {
		return false
	}
	_, rest, _ := bytes.Cut(b, []byte("\n"))
	return len(bytes.TrimSpace(rest)) > 0
}
