package config

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
)

func TestCorruptConfigQuarantinedAndNeverOverwritten(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.json")

	cfg := Default()
	cfg.Direct.Accounts = []DirectAccount{{ID: "acc-1", Name: "Work", Email: "me@example.org", IMAPHost: "imap.example.org", Enabled: true}}
	cfg.Mailbox.ReadOnly = false
	if err := SaveAt(path, cfg); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	broken := strings.Replace(string(raw), `"readOnly": false`, `"readOnly": true,`, 1)
	if err := os.WriteFile(path, []byte(broken), 0o600); err != nil {
		t.Fatal(err)
	}

	_, err = LoadAt(path)
	if !errors.Is(err, ErrConfigCorrupt) {
		t.Fatalf("LoadAt err = %v, want ErrConfigCorrupt", err)
	}
	var ce *CorruptConfigError
	if !errors.As(err, &ce) || ce.QuarantinePath == "" {
		t.Fatalf("expected CorruptConfigError with QuarantinePath, got %+v", err)
	}
	qBytes, err := os.ReadFile(ce.QuarantinePath)
	if err != nil {
		t.Fatalf("read quarantine file: %v", err)
	}
	if string(qBytes) != broken {
		t.Fatalf("quarantine contents mismatch")
	}

	// Second LoadAt with identical broken contents must not create duplicate quarantine files.
	if _, err := LoadAt(path); !errors.Is(err, ErrConfigCorrupt) {
		t.Fatalf("second LoadAt err = %v, want ErrConfigCorrupt", err)
	}
	matches, _ := filepath.Glob(filepath.Join(dir, "config.json.broken-*"))
	if len(matches) != 1 {
		t.Fatalf("expected 1 quarantine file, got %d: %v", len(matches), matches)
	}

	// SaveAt and UpdateAt must BOTH refuse to overwrite the broken file.
	if err := SaveAt(path, Default()); !errors.Is(err, ErrConfigCorrupt) {
		t.Fatalf("SaveAt on broken config = %v, want ErrConfigCorrupt", err)
	}
	if _, err := UpdateAt(path, func(c *Config) error {
		c.Language = "en"
		return nil
	}); !errors.Is(err, ErrConfigCorrupt) {
		t.Fatalf("UpdateAt on broken config = %v, want ErrConfigCorrupt", err)
	}

	still, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(still) != broken {
		t.Fatalf("broken config.json was overwritten!")
	}
}

func TestUpdateAtConcurrentNoLostUpdates(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.json")
	if err := SaveAt(path, Default()); err != nil {
		t.Fatal(err)
	}

	const workers = 16
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		i := i
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := UpdateAt(path, func(c *Config) error {
				c.App.AllowedImageSenders = append(c.App.AllowedImageSenders, fmt.Sprintf("user%02d@example.org", i))
				return nil
			})
			if err != nil {
				errs <- err
			}
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatalf("concurrent UpdateAt failed: %v", err)
	}

	loaded, err := LoadAt(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(loaded.App.AllowedImageSenders) != workers {
		t.Fatalf("lost updates: got %d senders, want %d (%v)", len(loaded.App.AllowedImageSenders), workers, loaded.App.AllowedImageSenders)
	}
}

func TestConfigCrossProcessLockHelper(t *testing.T) {
	path := os.Getenv("MAILCOVE_TEST_LOCK_CONFIG")
	id := os.Getenv("MAILCOVE_TEST_LOCK_ID")
	if path == "" || id == "" {
		return
	}
	for i := 0; i < 5; i++ {
		sender := fmt.Sprintf("proc-%s-iter-%d@example.org", id, i)
		if _, err := UpdateAt(path, func(c *Config) error {
			c.App.AllowedImageSenders = append(c.App.AllowedImageSenders, sender)
			return nil
		}); err != nil {
			t.Fatalf("subprocess UpdateAt: %v", err)
		}
	}
}

func TestUpdateAtCrossProcessNoLostUpdates(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.json")
	if err := SaveAt(path, Default()); err != nil {
		t.Fatal(err)
	}

	const procs = 4
	var wg sync.WaitGroup
	errs := make(chan error, procs)
	for p := 0; p < procs; p++ {
		p := p
		wg.Add(1)
		go func() {
			defer wg.Done()
			cmd := exec.Command(os.Args[0], "-test.run=^TestConfigCrossProcessLockHelper$")
			cmd.Env = append(os.Environ(),
				"MAILCOVE_TEST_LOCK_CONFIG="+path,
				"MAILCOVE_TEST_LOCK_ID="+strconv.Itoa(p),
			)
			if out, err := cmd.CombinedOutput(); err != nil {
				errs <- fmt.Errorf("proc %d: %v: %s", p, err, string(out))
			}
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatal(err)
	}

	loaded, err := LoadAt(path)
	if err != nil {
		t.Fatal(err)
	}
	want := procs * 5
	if len(loaded.App.AllowedImageSenders) != want {
		t.Fatalf("cross-process lost updates: got %d, want %d", len(loaded.App.AllowedImageSenders), want)
	}
}
