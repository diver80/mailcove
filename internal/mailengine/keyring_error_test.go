package mailengine

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"github.com/diver80/mailcove/internal/config"
	"github.com/diver80/mailcove/internal/secretstore"
)

type lockedSecrets struct{}

func (lockedSecrets) Get(string) (string, error) {
	return "", fmt.Errorf("secret key: %w: system keyring cannot be read", secretstore.ErrKeyringUnavailable)
}
func (lockedSecrets) Set(string, string) error { return secretstore.ErrKeyringUnavailable }
func (lockedSecrets) Delete(string) error      { return nil }

// A locked keyring is not a missing password: sync reports it in both languages and keeps the
// cause for errors.Is.
func TestSyncReportsLockedKeyring(t *testing.T) {
	cfg := config.Default()
	acc := config.DirectAccount{ID: "acc1", Email: "me@example.org", IMAPHost: "imap.example.org"}
	cfg.Direct.Accounts = []config.DirectAccount{acc}
	eng, err := New(Options{
		DBPath:       filepath.Join(t.TempDir(), "mailcove.db"),
		Secrets:      lockedSecrets{},
		ConfigLoader: func() (config.Config, error) { return cfg, nil },
		ConfigSaver:  func(c config.Config) error { cfg = c; return nil },
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = eng.Close() })
	_, err = eng.syncAccountIMAP(context.Background(), acc, true)
	if !errors.Is(err, secretstore.ErrKeyringUnavailable) {
		t.Fatalf("sync error = %v, want ErrKeyringUnavailable", err)
	}
	msg := err.Error()
	if !strings.Contains(msg, "Schlüsselbund") || !strings.Contains(msg, "keyring") || strings.Contains(msg, "kein Passwort") {
		t.Fatalf("sync error message = %q", msg)
	}
}
