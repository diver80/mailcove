package mailengine

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestStoreWALReadWriteSplit_NonBlockingReadsDuringWriteTx(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "mailcove.db")
	st, err := OpenStore(dbPath)
	if err != nil {
		t.Fatalf("OpenStore: %v", err)
	}
	defer st.Close()

	if st.rdb == nil || st.rdb == st.db {
		t.Fatalf("expected dedicated read pool for file-backed WAL store")
	}

	// Read pool must enforce read-only mode on every connection.
	if _, err := st.rdb.Exec(`INSERT INTO kv_meta(k, v) VALUES('should_fail', '1')`); err == nil {
		t.Fatalf("expected write through read-only pool to fail")
	}

	ctx := context.Background()
	if err := st.UpsertFolder(ctx, StoredFolder{
		ID:        FolderID("acc1", "INBOX"),
		AccountID: "acc1",
		Name:      "INBOX",
		Path:      "INBOX",
		Type:      "inbox",
	}); err != nil {
		t.Fatalf("UpsertFolder: %v", err)
	}
	if err := st.UpsertMessage(ctx, StoredMessage{
		ID:          MessageStoreID("acc1", "INBOX", 1),
		AccountID:   "acc1",
		FolderID:    FolderID("acc1", "INBOX"),
		FolderPath:  "INBOX",
		UID:         1,
		MessageID:   "<m1@example.com>",
		Subject:     "Quarterly planning",
		From:        "alice@example.com",
		DateUnix:    time.Now().Unix(),
		BodyText:    "Agenda for next week",
		BodyFetched: true,
	}); err != nil {
		t.Fatalf("UpsertMessage: %v", err)
	}

	// Hold an open write transaction on the single writer handle (simulating an active sync write).
	tx, err := st.db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatalf("BeginTx: %v", err)
	}
	if _, err := tx.ExecContext(ctx, `INSERT OR REPLACE INTO kv_meta(k, v) VALUES('sync_in_progress', '1')`); err != nil {
		_ = tx.Rollback()
		t.Fatalf("tx write: %v", err)
	}

	// While the writer transaction is open, UI read queries must complete immediately via rdb.
	readCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()

	var wg sync.WaitGroup
	errCh := make(chan error, 5)
	runRead := func(name string, fn func() error) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := fn(); err != nil {
				errCh <- fmt.Errorf("%s: %w", name, err)
			}
		}()
	}

	runRead("ListMessages", func() error {
		msgs, total, err := st.ListMessages(readCtx, MessageQuery{Query: "planning", HeadersOnly: true})
		if err != nil {
			return err
		}
		if total != 1 || len(msgs) != 1 {
			return fmt.Errorf("got total=%d len=%d, want 1", total, len(msgs))
		}
		return nil
	})
	runRead("GetMessage", func() error {
		m, err := st.GetMessage(readCtx, MessageStoreID("acc1", "INBOX", 1))
		if err != nil {
			return err
		}
		if m.Subject != "Quarterly planning" {
			return fmt.Errorf("unexpected subject %q", m.Subject)
		}
		return nil
	})
	runRead("ListFolders", func() error {
		f, err := st.ListFolders(readCtx, "acc1")
		if err != nil {
			return err
		}
		if len(f) != 1 {
			return fmt.Errorf("got %d folders, want 1", len(f))
		}
		return nil
	})
	runRead("ListCalendars", func() error {
		cals, err := st.ListCalendars(readCtx)
		if err != nil {
			return err
		}
		if len(cals) == 0 {
			return fmt.Errorf("expected default local calendar")
		}
		return nil
	})
	runRead("ListOutbox", func() error {
		_, err := st.ListOutbox(readCtx)
		return err
	})

	wg.Wait()
	close(errCh)
	for rerr := range errCh {
		_ = tx.Rollback()
		t.Fatal(rerr)
	}

	if err := tx.Commit(); err != nil {
		t.Fatalf("Commit: %v", err)
	}

	// Committed writes must be immediately visible on the read pool.
	var v string
	if err := st.readDB().QueryRowContext(ctx, `SELECT v FROM kv_meta WHERE k='sync_in_progress'`).Scan(&v); err != nil || v != "1" {
		t.Fatalf("read pool did not see committed write: v=%q err=%v", v, err)
	}
}

func TestStoreWALReadWriteSplit_SpecialPathCharsAndMemory(t *testing.T) {
	// Path with spaces and URL-special characters (# and %).
	dir := filepath.Join(t.TempDir(), "mail cove #1 %20")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatalf("MkdirAll: %v", err)
	}
	st, err := OpenStore(filepath.Join(dir, "mail#cove.db"))
	if err != nil {
		t.Fatalf("OpenStore special path: %v", err)
	}
	if _, err := st.CountOutbox(context.Background()); err != nil {
		_ = st.Close()
		t.Fatalf("CountOutbox on special path: %v", err)
	}
	if err := st.Close(); err != nil {
		t.Fatalf("Close special path: %v", err)
	}

	// In-memory, empty-path, and URI stores share a single connection and leave no file behind.
	t.Chdir(t.TempDir())
	for _, special := range []string{":memory:", "", "file::memory:?cache=shared"} {
		st, err := OpenStore(special)
		if err != nil {
			t.Fatalf("OpenStore(%q): %v", special, err)
		}
		if st.rdb != st.db {
			_ = st.Close()
			t.Fatalf("OpenStore(%q): expected single shared db handle", special)
		}
		if _, err := st.ListCalendars(context.Background()); err != nil {
			_ = st.Close()
			t.Fatalf("ListCalendars(%q): %v", special, err)
		}
		if err := st.Close(); err != nil {
			t.Fatalf("Close(%q): %v", special, err)
		}
		if left, err := os.ReadDir("."); err != nil || len(left) > 0 {
			t.Fatalf("OpenStore(%q) left %v behind (%v)", special, left, err)
		}
	}
}

func TestSqliteReadDSNForSlash(t *testing.T) {
	// Windows drive path gets a leading slash and proper encoding.
	dsn, ok := sqliteReadDSNForSlash("C:/Users/Alice/Mail Cove/mail?1#2.db")
	if !ok {
		t.Fatalf("expected ok=true for Windows drive path")
	}
	if !strings.HasPrefix(dsn, "file:///C:/Users/Alice/Mail%20Cove/mail%3F1%232.db?") {
		t.Fatalf("unexpected Windows DSN: %q", dsn)
	}
	if !strings.Contains(dsn, "mode=ro") || !strings.Contains(dsn, "query_only") || !strings.Contains(dsn, "busy_timeout") {
		t.Fatalf("missing read-only pragmas in DSN: %q", dsn)
	}

	// Windows UNC and extended-length paths fall back to single-pool (ok=false).
	for _, unc := range []string{"//server/share/mailcove.db", "//?/C:/Users/Alice/mailcove.db"} {
		if got, ok := sqliteReadDSNForSlash(unc); ok {
			t.Fatalf("expected ok=false for UNC path %q, got %q", unc, got)
		}
	}
}

func TestStoreWALReadWriteSplit_CloseAndNilSafety(t *testing.T) {
	var nilStore *Store
	if err := nilStore.Close(); err != nil {
		t.Fatalf("nil Store.Close: %v", err)
	}

	dbPath := filepath.Join(t.TempDir(), "close.db")
	st, err := OpenStore(dbPath)
	if err != nil {
		t.Fatalf("OpenStore: %v", err)
	}
	ctx := context.Background()
	if err := st.UpsertFolder(ctx, StoredFolder{
		ID: FolderID("acc1", "INBOX"), AccountID: "acc1", Name: "INBOX", Path: "INBOX", Type: "inbox",
	}); err != nil {
		t.Fatalf("UpsertFolder: %v", err)
	}
	if _, err := st.ListFolders(ctx, "acc1"); err != nil {
		t.Fatalf("ListFolders: %v", err)
	}
	if err := st.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	// Double close must be safe.
	if err := st.Close(); err != nil {
		t.Fatalf("second Close: %v", err)
	}
	// Closing rdb before db lets SQLite checkpoint and clean up WAL sidecar files.
	for _, suffix := range []string{"-wal", "-shm"} {
		if _, err := os.Stat(dbPath + suffix); !os.IsNotExist(err) {
			t.Fatalf("expected %s to be removed after clean Close, stat err=%v", suffix, err)
		}
	}
}

func TestStoreWALReadWriteSplit_ConcurrentReadWriteStress(t *testing.T) {
	st, err := OpenStore(filepath.Join(t.TempDir(), "stress.db"))
	if err != nil {
		t.Fatalf("OpenStore: %v", err)
	}
	defer st.Close()

	ctx := context.Background()
	fid := FolderID("acc1", "INBOX")
	if err := st.UpsertFolder(ctx, StoredFolder{
		ID: fid, AccountID: "acc1", Name: "INBOX", Path: "INBOX", Type: "inbox",
	}); err != nil {
		t.Fatalf("UpsertFolder: %v", err)
	}

	var wg sync.WaitGroup
	errCh := make(chan error, 16)

	// Writer goroutine performing continuous upserts & flag updates.
	wg.Add(1)
	go func() {
		defer wg.Done()
		for i := 1; i <= 40; i++ {
			id := MessageStoreID("acc1", "INBOX", uint32(i))
			if err := st.UpsertMessage(ctx, StoredMessage{
				ID:          id,
				AccountID:   "acc1",
				FolderID:    fid,
				FolderPath:  "INBOX",
				UID:         uint32(i),
				MessageID:   fmt.Sprintf("<msg-%d@example.com>", i),
				Subject:     fmt.Sprintf("Invoice batch %d", i),
				From:        "billing@example.com",
				DateUnix:    time.Now().Unix() + int64(i),
				BodyText:    fmt.Sprintf("Payment details for invoice %d", i),
				BodyFetched: true,
			}); err != nil {
				errCh <- fmt.Errorf("UpsertMessage %d: %w", i, err)
				return
			}
			read := i%2 == 0
			if err := st.UpdateMessageLocal(ctx, id, &read, nil); err != nil {
				errCh <- fmt.Errorf("UpdateMessageLocal %d: %w", i, err)
				return
			}
		}
	}()

	// 4 concurrent reader goroutines exercising FTS5 search, folder counts, and outbox reads.
	for r := 0; r < 4; r++ {
		wg.Add(1)
		go func(worker int) {
			defer wg.Done()
			for i := 0; i < 30; i++ {
				if _, _, err := st.ListMessages(ctx, MessageQuery{Query: "Invoice", HeadersOnly: true}); err != nil {
					errCh <- fmt.Errorf("reader %d ListMessages: %w", worker, err)
					return
				}
				if _, err := st.ListFolders(ctx, "acc1"); err != nil {
					errCh <- fmt.Errorf("reader %d ListFolders: %w", worker, err)
					return
				}
				if _, err := st.CountOutbox(ctx); err != nil {
					errCh <- fmt.Errorf("reader %d CountOutbox: %w", worker, err)
					return
				}
			}
		}(r)
	}

	wg.Wait()
	close(errCh)
	for e := range errCh {
		t.Fatal(e)
	}
}
