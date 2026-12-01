package mailengine

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/diver80/mailcove/internal/config"
)

func TestMigrateDBAndSidecarDirsFromPostDive(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	legacyDir := filepath.Join(root, "postdive")
	targetDir := filepath.Join(root, "mailcove")
	legacyDB := filepath.Join(legacyDir, "postdive.db")
	targetDB := filepath.Join(targetDir, "mailcove.db")

	if err := os.MkdirAll(filepath.Join(legacyDir, "smime"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(legacyDir, "pgp"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(legacyDir, "smime", "certs.json"), []byte(`{"identities":{"a@b.de":{}}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(legacyDir, "pgp", "pgp-keys.json"), []byte(`{"identities":{"a@b.de":{}}}`), 0o600); err != nil {
		t.Fatal(err)
	}

	st, err := OpenStore(legacyDB)
	if err != nil {
		t.Fatalf("OpenStore legacy: %v", err)
	}
	if err := st.UpsertFolder(ctx, StoredFolder{
		ID: "acc-1:INBOX", AccountID: "acc-1", Path: "INBOX", Name: "INBOX", Type: "inbox",
	}); err != nil {
		t.Fatal(err)
	}
	if err := st.UpsertMessage(ctx, StoredMessage{
		ID: "m-mig", AccountID: "acc-1", FolderID: "acc-1:INBOX", FolderPath: "INBOX",
		UID: 1, MessageID: "<mig@example.org>", Subject: "Migrated Mail",
	}); err != nil {
		t.Fatal(err)
	}
	_ = st.Close()

	migrateDBIfNeeded(legacyDB, targetDB)

	if _, err := os.Stat(targetDB); err != nil {
		t.Fatalf("expected migrated DB at %s: %v", targetDB, err)
	}
	st2, err := OpenStore(targetDB)
	if err != nil {
		t.Fatalf("OpenStore target: %v", err)
	}
	defer st2.Close()
	got, err := st2.GetMessage(ctx, "m-mig")
	if err != nil || got.Subject != "Migrated Mail" {
		t.Fatalf("expected migrated message, got %+v err=%v", got, err)
	}
	if raw, err := os.ReadFile(filepath.Join(targetDir, "smime", "certs.json")); err != nil || len(raw) == 0 {
		t.Fatalf("expected smime/certs.json carried over: err=%v", err)
	}
	if raw, err := os.ReadFile(filepath.Join(targetDir, "pgp", "pgp-keys.json")); err != nil || len(raw) == 0 {
		t.Fatalf("expected pgp/pgp-keys.json carried over: err=%v", err)
	}

	// ConfigDir fallback loads legacy postdive/config.json transparently.
	cfgRoot := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", cfgRoot)
	legacyCfgDir := filepath.Join(cfgRoot, "postdive")
	if err := os.MkdirAll(legacyCfgDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(legacyCfgDir, "config.json"), []byte(`{"language":"de","mailbox":{"readOnly":false}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	loaded, err := config.Load()
	if err != nil {
		t.Fatalf("config.Load legacy postdive fallback: %v", err)
	}
	if loaded.Language != "de" || loaded.Mailbox.ReadOnly {
		t.Fatalf("expected legacy postdive config loaded, got lang=%q readOnly=%v", loaded.Language, loaded.Mailbox.ReadOnly)
	}
}
