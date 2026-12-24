package mailengine

import (
	"context"
	"database/sql"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// ftsUpgradeWord is planted in every 1000th generated message.
const ftsUpgradeWord = "quillabyrinth"

var ftsBulkVocab = strings.Fields("project budget meeting review invoice schedule release planning design customer feedback report")

// TestUpgradeFTSMigrationInterrupted runs the fts_rowid_v1 migration on a small pre-0.10.31
// database and on a copy taken while a migration was half done (the app killed mid-way): both
// must end fully migrated. The large variant (50k messages, memory bound) needs -tags slow.
func TestUpgradeFTSMigrationInterrupted(t *testing.T) {
	old := ftsMigrateBatch
	ftsMigrateBatch = 64
	t.Cleanup(func() { ftsMigrateBatch = old })
	runFTSMigrationUpgrade(t, 2000, 0)
}

// runFTSMigrationUpgrade builds a pre-fts_rowid_v1 database (the v0.10.20 fixture's real schema,
// grown to extra+200 messages whose FTS rows do not share the message rowids, as older releases
// wrote them), then checks the migration after a simulated crash and on a clean start.
// maxHeapGrowth > 0 also asserts the Go heap stays below that growth during the migration.
func runFTSMigrationUpgrade(t *testing.T, extra int, maxHeapGrowth uint64) {
	dir := t.TempDir()
	base := filepath.Join(dir, "old.db")
	gunzipTo(t, filepath.Join("testdata", "dbfixtures", "v0.10.20.db.gz"), base)
	growPreFTSRowIDDB(t, base, extra)
	total := extra + 200

	// 1) Crash mid-migration: copy the files while a migration transaction holds half the rows.
	crashed := filepath.Join(dir, "crashed", "mailcove.db")
	snapshotMidMigration(t, base, crashed, total/2)
	checkFTSMigrated(t, "after crash", crashed, total, 0)

	// 2) Clean upgrade of the untouched old DB, optionally with a heap bound.
	checkFTSMigrated(t, "clean start", base, total, maxHeapGrowth)
}

func growPreFTSRowIDDB(t *testing.T, path string, extra int) {
	t.Helper()
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	var flag int
	_ = db.QueryRow(`SELECT COUNT(*) FROM kv_meta WHERE k='fts_rowid_v1'`).Scan(&flag)
	if flag != 0 {
		t.Fatal("fixture already has fts_rowid_v1; the test needs a pre-0.10.31 database")
	}
	tx, err := db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	ins, err := tx.Prepare(`INSERT INTO messages(id, account_id, folder_id, folder_path, uid, message_id, thread_id,
		subject, from_addr, to_json, date_iso, date_unix, read, body_text, body_fetched)
		VALUES(?, 'acc-bulk', 'acc-bulk:INBOX', 'INBOX', ?, ?, ?, ?, ?, '["me@bulk.example.net"]', ?, ?, 1, ?, 1)`)
	if err != nil {
		t.Fatal(err)
	}
	defer ins.Close()
	var body strings.Builder
	for i := 0; i < 40; i++ {
		body.WriteString(ftsBulkVocab[i%len(ftsBulkVocab)] + " lorem ipsum dolor sit amet consectetur adipiscing elit ")
	}
	filler := body.String() // ~2.6 KB per message
	start := time.Date(2025, 1, 1, 0, 0, 0, 0, time.UTC).Unix()
	type ftsRow struct{ id, subject, from, body string }
	rows := make([]ftsRow, 0, extra)
	for i := 0; i < extra; i++ {
		id := fmt.Sprintf("acc-bulk::INBOX::%d", i+1)
		subj := fmt.Sprintf("Bulk message %d %s", i, ftsBulkVocab[i%len(ftsBulkVocab)])
		from := fmt.Sprintf("Sender %d <s%d@bulk.example.org>", i%97, i%97)
		b := filler + fmt.Sprintf(" message %d", i)
		if i%1000 == 0 {
			b += " " + ftsUpgradeWord
		}
		d := start + int64(i)*60
		if _, err := ins.Exec(id, i+1, fmt.Sprintf("bulk-%d@example.org", i), "th:bulk-"+fmt.Sprint(i), subj, from,
			time.Unix(d, 0).UTC().Format(time.RFC3339), d, b); err != nil {
			t.Fatal(err)
		}
		rows = append(rows, ftsRow{id, subj, from, b})
	}
	// Older releases inserted FTS rows with their own rowids (delete + re-insert on every update):
	// write them in reverse so no FTS rowid matches its message.
	fts, err := tx.Prepare(`INSERT INTO messages_fts(id, subject, from_addr, to_text, body_text) VALUES(?, ?, ?, 'me@bulk.example.net', ?)`)
	if err != nil {
		t.Fatal(err)
	}
	defer fts.Close()
	for i := len(rows) - 1; i >= 0; i-- {
		r := rows[i]
		if _, err := fts.Exec(r.id, r.subject, r.from, r.body); err != nil {
			t.Fatal(err)
		}
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`PRAGMA wal_checkpoint(TRUNCATE)`); err != nil {
		t.Fatal(err)
	}
}

// snapshotMidMigration starts the same work migrateFTSRowID does (clear the index, re-insert
// rows by rowid) and copies the database files while that transaction is still open, which is
// what a killed process leaves behind (uncommitted pages may already sit in the WAL).
func snapshotMidMigration(t *testing.T, src, dst string, rowsDone int) {
	t.Helper()
	db, err := sql.Open("sqlite", src)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	if _, err := db.Exec(`PRAGMA journal_mode=WAL`); err != nil {
		t.Fatal(err)
	}
	tx, err := db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(`DELETE FROM messages_fts`); err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(`INSERT INTO messages_fts(rowid, id, subject, from_addr, to_text, body_text)
		SELECT rowid, id, subject, from_addr, '', body_text FROM messages ORDER BY rowid LIMIT ?`, rowsDone); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(dst), 0o700); err != nil {
		t.Fatal(err)
	}
	if fi, err := os.Stat(src + "-wal"); err == nil {
		t.Logf("crash snapshot: %d bytes of WAL (uncommitted migration pages)", fi.Size())
	}
	// The -shm index is left out: SQLite rebuilds it from the WAL on open, and Windows keeps
	// it locked while this connection is open, so copying it fails there.
	for _, suffix := range []string{"", "-wal"} {
		copyFileIfExists(t, src+suffix, dst+suffix)
	}
	_ = tx.Rollback()
}

func copyFileIfExists(t *testing.T, src, dst string) {
	t.Helper()
	in, err := os.Open(src)
	if os.IsNotExist(err) {
		return
	}
	if err != nil {
		t.Fatal(err)
	}
	defer in.Close()
	out, err := os.Create(dst)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := io.Copy(out, in); err != nil {
		t.Fatal(err)
	}
	if err := out.Close(); err != nil {
		t.Fatal(err)
	}
}

func checkFTSMigrated(t *testing.T, label, path string, total int, maxHeapGrowth uint64) {
	t.Helper()
	var peak atomic.Uint64
	var wg sync.WaitGroup
	stop := make(chan struct{})
	var baseHeap uint64
	if maxHeapGrowth > 0 {
		runtime.GC()
		var ms runtime.MemStats
		runtime.ReadMemStats(&ms)
		baseHeap = ms.HeapAlloc
		wg.Add(1)
		go func() {
			defer wg.Done()
			tick := time.NewTicker(10 * time.Millisecond)
			defer tick.Stop()
			for {
				var ms runtime.MemStats
				runtime.ReadMemStats(&ms)
				if ms.HeapAlloc > peak.Load() {
					peak.Store(ms.HeapAlloc)
				}
				select {
				case <-stop:
					return
				case <-tick.C:
				}
			}
		}()
	}
	began := time.Now()
	st, err := OpenStore(path)
	close(stop)
	wg.Wait()
	if err != nil {
		t.Fatalf("OpenStore (%s): %v", path, err)
	}
	defer st.Close()
	t.Logf("%s: migrated %d messages in %s", label, total, time.Since(began).Round(time.Millisecond))
	if maxHeapGrowth > 0 {
		growth := uint64(0)
		if p := peak.Load(); p > baseHeap {
			growth = p - baseHeap
		}
		t.Logf("peak Go heap growth during migration: %d MB", growth>>20)
		if growth > maxHeapGrowth {
			t.Errorf("FTS migration grew the heap by %d MB, want <= %d MB (batches not bounded?)", growth>>20, maxHeapGrowth>>20)
		}
	}

	var flag string
	_ = st.db.QueryRow(`SELECT v FROM kv_meta WHERE k='fts_rowid_v1'`).Scan(&flag)
	if flag != "1" {
		t.Fatalf("fts_rowid_v1 = %q after migration", flag)
	}
	var msgs, ftsRows, aligned int
	_ = st.db.QueryRow(`SELECT COUNT(*) FROM messages`).Scan(&msgs)
	_ = st.db.QueryRow(`SELECT COUNT(*) FROM messages_fts`).Scan(&ftsRows)
	_ = st.db.QueryRow(`SELECT COUNT(*) FROM messages_fts f JOIN messages m ON m.rowid = f.rowid AND m.id = f.id`).Scan(&aligned)
	if msgs != total || ftsRows != total || aligned != total {
		t.Fatalf("messages=%d fts=%d aligned=%d, want %d each", msgs, ftsRows, aligned, total)
	}
	wantHits := (total - 200 + 999) / 1000
	if _, n, err := st.ListMessages(context.Background(), MessageQuery{Query: ftsUpgradeWord, Limit: 1000}); err != nil || n != wantHits {
		t.Fatalf("search %q = %d (err %v), want %d", ftsUpgradeWord, n, err, wantHits)
	}
	if _, n, err := st.ListMessages(context.Background(), MessageQuery{Query: "zephyrquartz", Limit: 1000}); err != nil || n != 20 {
		t.Fatalf("fixture search after migration = %d (err %v), want 20", n, err)
	}
}
