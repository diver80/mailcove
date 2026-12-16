package safe

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

func TestRecoverAndRunCatchPanic(t *testing.T) {
	stateDir := t.TempDir()
	t.Setenv("XDG_STATE_HOME", stateDir)

	// Simulate an active crash log matching cmd/mailcove/crashlog.go naming.
	appState := filepath.Join(stateDir, "mailcove")
	if err := os.MkdirAll(appState, 0o700); err != nil {
		t.Fatal(err)
	}
	crashPath := filepath.Join(appState, fmt.Sprintf("crash-20260101-000000-%d.log", os.Getpid()))
	if err := os.WriteFile(crashPath, []byte("mailcove test started\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	var mu sync.Mutex
	var gotName string
	var gotVal any
	var gotStack []byte
	SetPanicHook(func(name string, recovered any, stack []byte) {
		mu.Lock()
		gotName = name
		gotVal = recovered
		gotStack = stack
		mu.Unlock()
	})
	defer SetPanicHook(nil)

	err := Run("test-worker", func() {
		panic("boom-123")
	})
	if err == nil || !strings.Contains(err.Error(), "boom-123") {
		t.Fatalf("Run error = %v, want boom-123", err)
	}

	mu.Lock()
	if gotName != "test-worker" || gotVal != "boom-123" || len(gotStack) == 0 {
		mu.Unlock()
		t.Fatalf("hook got name=%q val=%v stackLen=%d", gotName, gotVal, len(gotStack))
	}
	mu.Unlock()

	data, err := os.ReadFile(crashPath)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), "recovered panic in test-worker") || !strings.Contains(string(data), "boom-123") {
		t.Fatalf("crash log did not receive recovered panic: %s", string(data))
	}
}

func TestGoRecoversPanicWithoutCrashing(t *testing.T) {
	done := make(chan struct{})
	SetPanicHook(func(name string, recovered any, _ []byte) {
		if name == "async-boom" && recovered == "kaboom" {
			close(done)
		}
	})
	defer SetPanicHook(nil)

	Go("async-boom", func() {
		panic("kaboom")
	})
	<-done
}
