package main

import (
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// The helper process crashes like the app would: a panic with deferred calls on the way out.
func TestCrashLogHelperProcess(t *testing.T) {
	dir := os.Getenv("MAILCOVE_CRASHLOG_TEST_DIR")
	if dir == "" {
		t.Skip("helper process only")
	}
	_, done := startCrashLog(dir, "9.9.9-test")
	defer func() {}()
	crashNow()
	done() // the normal return path; never reached here
}

func crashNow() {
	panic("tmp crash for crash log test")
}

func TestCrashLogKeepsPanicAndStacks(t *testing.T) {
	dir := t.TempDir()
	cmd := exec.Command(os.Args[0], "-test.run=^TestCrashLogHelperProcess$")
	cmd.Env = append(os.Environ(), "MAILCOVE_CRASHLOG_TEST_DIR="+dir)
	if err := cmd.Run(); err == nil {
		t.Fatal("helper process should have crashed")
	}
	logs, _ := filepath.Glob(filepath.Join(dir, "crash-*.log"))
	if len(logs) != 1 {
		t.Fatalf("want 1 crash log, got %v", logs)
	}
	b, _ := os.ReadFile(logs[0])
	s := string(b)
	for _, want := range []string{"mailcove 9.9.9-test", "panic: tmp crash for crash log test", "goroutine "} {
		if !strings.Contains(s, want) {
			t.Fatalf("crash log misses %q:\n%s", want, s)
		}
	}
	if fi, _ := os.Stat(logs[0]); fi.Mode().Perm()&0o077 != 0 && os.PathSeparator == '/' {
		t.Fatalf("crash log must be private, mode %v", fi.Mode().Perm())
	}
}

func TestCrashLogRemovedOnCleanExitAndPruned(t *testing.T) {
	dir := t.TempDir()
	path, done := startCrashLog(dir, "1.0.0")
	if path == "" {
		t.Fatal("no crash log started")
	}
	done()
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("clean run must not leave a crash log: %v", err)
	}

	// A killed run (header only) is dropped; only the newest real crashes are kept.
	_ = os.WriteFile(filepath.Join(dir, "crash-20260101-000000-1.log"), []byte("mailcove x started\n"), 0o600)
	for _, name := range []string{"crash-20260102-000000-2.log", "crash-20260103-000000-3.log", "crash-20260104-000000-4.log"} {
		_ = os.WriteFile(filepath.Join(dir, name), []byte("mailcove x started\npanic: boom\n"), 0o600)
	}
	pruneCrashLogs(dir, 2)
	logs, _ := filepath.Glob(filepath.Join(dir, "crash-*.log"))
	if len(logs) != 2 || filepath.Base(logs[0]) != "crash-20260103-000000-3.log" || filepath.Base(logs[1]) != "crash-20260104-000000-4.log" {
		t.Fatalf("unexpected crash logs after prune: %v", logs)
	}
}

func TestCrashLogLiveChildHelper(t *testing.T) {
	if os.Getenv("MAILCOVE_CRASHLOG_LIVE_HELPER") != "1" {
		t.Skip("helper process only")
	}
	_, _ = io.ReadAll(os.Stdin)
}

func TestCrashLogPruneKeepsLiveProcessHeaderOnlyLog(t *testing.T) {
	dir := t.TempDir()
	cmd := exec.Command(os.Args[0], "-test.run=^TestCrashLogLiveChildHelper$")
	cmd.Env = append(os.Environ(), "MAILCOVE_CRASHLOG_LIVE_HELPER=1")
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		_ = stdin.Close()
		_ = cmd.Wait()
	}()

	liveLog := filepath.Join(dir, fmt.Sprintf("crash-20261201-200000-%d.log", cmd.Process.Pid))
	if err := os.WriteFile(liveLog, []byte("mailcove x started\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	deadLog := filepath.Join(dir, "crash-20260101-000000-1.log")
	if err := os.WriteFile(deadLog, []byte("mailcove x started\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	pruneCrashLogs(dir, 10)
	if _, err := os.Stat(liveLog); err != nil {
		t.Fatalf("expected active crash log of live PID %d to be preserved: %v", cmd.Process.Pid, err)
	}
	if _, err := os.Stat(deadLog); !os.IsNotExist(err) {
		t.Fatalf("expected stale crash log of non-owned/dead PID to be removed, stat err=%v", err)
	}
}
