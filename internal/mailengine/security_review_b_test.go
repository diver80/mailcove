package mailengine

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/diver80/mailcove/internal/config"
	"github.com/diver80/mailcove/internal/secretstore"
)

func TestFTSRowIDMigrationAndCRUD(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "fts_rowid.db")
	st, err := OpenStore(dbPath)
	if err != nil {
		t.Fatalf("OpenStore: %v", err)
	}
	ctx := context.Background()

	m1 := StoredMessage{
		ID:          "acc1|INBOX|1",
		AccountID:   "acc1",
		FolderID:    "acc1|INBOX",
		FolderPath:  "INBOX",
		UID:         1,
		Subject:     "Alpha Proposal",
		From:        "alice@example.org",
		To:          []string{"bob@example.org"},
		DateISO:     "2026-12-20T05:00:00Z",
		DateUnix:    1797742800,
		BodyText:    "Contains unicorntoken in body",
		BodyFetched: true,
	}
	m2 := StoredMessage{
		ID:          "acc1|INBOX|2",
		AccountID:   "acc1",
		FolderID:    "acc1|INBOX",
		FolderPath:  "INBOX",
		UID:         2,
		Subject:     "Beta Report",
		From:        "carol@example.org",
		To:          []string{"bob@example.org"},
		DateISO:     "2026-12-20T05:01:00Z",
		DateUnix:    1797742860,
		BodyText:    "Contains dragontoken and unicorntoken",
		BodyFetched: true,
	}
	if err := st.UpsertMessage(ctx, m1); err != nil {
		t.Fatalf("UpsertMessage m1: %v", err)
	}
	if err := st.UpsertMessage(ctx, m2); err != nil {
		t.Fatalf("UpsertMessage m2: %v", err)
	}

	// Verify FTS search and exclude work via messages_fts.rowid = messages.rowid.
	got, total, err := st.ListMessages(ctx, MessageQuery{
		AccountID: "acc1",
		Query:     "unicorntoken",
		Limit:     10,
	})
	if err != nil || total != 2 || len(got) != 2 {
		t.Fatalf("ListMessages query unicorntoken: got=%d total=%d err=%v", len(got), total, err)
	}
	got, total, err = st.ListMessages(ctx, MessageQuery{
		AccountID: "acc1",
		Query:     "unicorntoken -dragontoken",
		Limit:     10,
	})
	if err != nil || total != 1 || len(got) != 1 || got[0].ID != m1.ID {
		t.Fatalf("ListMessages exclude dragontoken: got=%+v total=%d err=%v", got, total, err)
	}

	// Header-only refresh must keep fetched body in FTS and update headers when body_fetched=0.
	m1Refresh := m1
	m1Refresh.BodyFetched = false
	m1Refresh.BodyText = ""
	if err := st.UpsertMessage(ctx, m1Refresh); err != nil {
		t.Fatalf("header-only UpsertMessage: %v", err)
	}
	got, total, err = st.ListMessages(ctx, MessageQuery{AccountID: "acc1", Query: "unicorntoken", Limit: 10})
	if err != nil || total != 2 {
		t.Fatalf("expected body preserved in FTS after header-only refresh, got total=%d err=%v", total, err)
	}

	// Delete m1 and verify FTS row is removed.
	if err := st.DeleteMessage(ctx, m1.ID); err != nil {
		t.Fatalf("DeleteMessage: %v", err)
	}
	got, total, err = st.ListMessages(ctx, MessageQuery{AccountID: "acc1", Query: "unicorntoken", Limit: 10})
	if err != nil || total != 1 || len(got) != 1 || got[0].ID != m2.ID {
		t.Fatalf("expected only m2 after deleting m1, got=%+v total=%d err=%v", got, total, err)
	}

	// Simulate an unmigrated legacy database where messages_fts has mismatched rowids
	// and kv_meta lacks fts_rowid_v1, then reopen to verify automatic migration.
	if _, err := st.db.ExecContext(ctx, `DELETE FROM messages_fts`); err != nil {
		t.Fatalf("clear fts: %v", err)
	}
	if _, err := st.db.ExecContext(ctx, `INSERT INTO messages_fts(rowid, id, subject, from_addr, to_text, body_text) VALUES(99999, ?, 'Legacy', 'x', 'y', 'legacyonly')`, m2.ID); err != nil {
		t.Fatalf("insert mismatched fts: %v", err)
	}
	if _, err := st.db.ExecContext(ctx, `DELETE FROM kv_meta WHERE k='fts_rowid_v1'`); err != nil {
		t.Fatalf("clear kv_meta flag: %v", err)
	}
	_ = st.Close()

	st2, err := OpenStore(dbPath)
	if err != nil {
		t.Fatalf("reopen OpenStore: %v", err)
	}
	defer st2.Close()

	got, total, err = st2.ListMessages(ctx, MessageQuery{AccountID: "acc1", Query: "dragontoken", Limit: 10})
	if err != nil || total != 1 || len(got) != 1 || got[0].ID != m2.ID {
		t.Fatalf("expected migrated FTS rowid search to find m2, got=%+v total=%d err=%v", got, total, err)
	}
	got, total, err = st2.ListMessages(ctx, MessageQuery{AccountID: "acc1", Query: "legacyonly", Limit: 10})
	if err != nil || total != 0 {
		t.Fatalf("expected stale legacy FTS entry purged after migration, got total=%d err=%v", total, err)
	}
}

func TestFlushOutboxBlockedInReadOnly(t *testing.T) {
	eng, err := New(Options{
		DBPath:  filepath.Join(t.TempDir(), "ob_ro.db"),
		Secrets: secretstore.NewMemoryStore(),
		ConfigLoader: func() (config.Config, error) {
			c := config.Default()
			c.Mailbox.ReadOnly = true
			return c, nil
		},
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	defer eng.Close()

	ctx := context.Background()
	if err := eng.store.EnqueueOutbox(ctx, OutboxItem{
		ID:         "ob-ro-1",
		AccountID:  "missing-acc",
		FromEmail:  "alex@example.org",
		Recipients: []string{"sam@example.org"},
		Subject:    "Must Not Send",
		RawEML:     []byte("Subject: Must Not Send\r\n\r\nBody"),
	}); err != nil {
		t.Fatalf("EnqueueOutbox: %v", err)
	}
	sent, rem := eng.FlushOutbox(ctx)
	if sent != 0 || rem != 1 {
		t.Fatalf("FlushOutbox in read-only: sent=%d rem=%d, want 0/1", sent, rem)
	}
	items, err := eng.ListOutbox(ctx)
	if err != nil || len(items) != 1 || items[0].Status != "queued" || items[0].Attempts != 0 {
		t.Fatalf("expected outbox item untouched in read-only mode, got %+v err=%v", items, err)
	}
}

func TestHeaderOnlyEncryptedContentTypePersisted(t *testing.T) {
	st, err := OpenStore(filepath.Join(t.TempDir(), "enc_hdr.db"))
	if err != nil {
		t.Fatalf("OpenStore: %v", err)
	}
	defer st.Close()
	ctx := context.Background()

	// Initial header-only upsert without Content-Type (simulating older cache).
	base := StoredMessage{
		ID:          "acc1|INBOX|10",
		AccountID:   "acc1",
		FolderID:    "acc1|INBOX",
		FolderPath:  "INBOX",
		UID:         10,
		Subject:     "Secret Contract",
		From:        "counsel@example.org",
		BodyFetched: false,
		Headers:     map[string]string{},
	}
	if err := st.UpsertMessage(ctx, base); err != nil {
		t.Fatalf("initial UpsertMessage: %v", err)
	}

	// Subsequent header-only sync brings Content-Type header for multipart/encrypted.
	withCT := base
	withCT.Headers = map[string]string{
		"content-type": `multipart/encrypted; protocol="application/pgp-encrypted"; boundary="b1"`,
	}
	if err := st.UpsertMessage(ctx, withCT); err != nil {
		t.Fatalf("header refresh UpsertMessage: %v", err)
	}

	got, err := st.GetMessage(ctx, base.ID)
	if err != nil {
		t.Fatalf("GetMessage: err=%v", err)
	}
	if !isMessageEncrypted(got) {
		t.Fatalf("expected header-only multipart/encrypted message to be detected as encrypted; headers=%+v", got.Headers)
	}
}
