package mailengine

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"time"

	"github.com/diver80/mailcove/internal/pgp"
	"github.com/diver80/mailcove/internal/safe"
)

// The original of a mail (raw_eml) holds its attachments and is by far the largest part of the
// database. It is kept for config.MailboxPolicy.KeepOriginalsDays; text and HTML stay for reading
// and searching. Whoever needs the original of an older mail fetches it from the server again, and
// it then stays until the next daily run.

const (
	storageFirstRun  = 3 * time.Minute
	storageTick      = time.Minute
	storageEvery     = 24 * time.Hour
	storageQuiet     = 5 * time.Minute // no mail opened or written for this long: a moment to shrink the database
	originalsTrimKey = "originals_trim"
	// originalsSyncedWithin: only folders the server showed us lately are trimmed. An account that no
	// longer syncs may be the only place its mails are left.
	originalsSyncedWithin = 7 * 24 * time.Hour
)

// Variables for tests.
var (
	originalsBatch       = 50
	shrinkMinFree  int64 = 512 << 20
	diskFreeOf           = diskFree
	sameVolumeOf         = sameVolume
)

// originalsPolicy says which mails keep their original.
type originalsPolicy struct {
	cutoff int64 // Unix time; older mails lose it. 0 = none does.
	// authResults reads what outlives the original (StoredMessage.AuthResults).
	authResults func(accountID string, raw []byte) string
}

func (e *Engine) originalsPolicy(now time.Time) originalsPolicy {
	cfg, err := e.loadConfigStrict()
	if err != nil {
		return originalsPolicy{}
	}
	days := cfg.Mailbox.EffectiveKeepOriginalsDays()
	if days < 0 {
		return originalsPolicy{}
	}
	return originalsPolicy{cutoff: now.AddDate(0, 0, -days).Unix()}
}

func (p originalsPolicy) keeps(m StoredMessage) bool {
	return p.cutoff == 0 || m.DateUnix <= 0 || m.DateUnix >= p.cutoff || m.Flagged || needsOriginal(m.RawEML)
}

// needsOriginal reports whether a mail is encrypted or signed: it can only be decrypted or verified
// from its original. A mail that merely mentions one of the markers keeps it, too.
func needsOriginal(raw []byte) bool {
	low := bytes.ToLower(raw)
	for _, marker := range []string{"multipart/signed", "multipart/encrypted", "pkcs7", "smime.p7", "pgp-encrypted", "pgp-signature", "-----begin pgp"} {
		if bytes.Contains(low, []byte(marker)) {
			return true
		}
	}
	enc, signed := pgp.HasInlinePGP(raw)
	return enc || signed
}

// mcpBusyTimeout is how long a write of the MCP server waits for the app.
const mcpBusyTimeout = time.Minute

// lockOriginal makes sure that the original of a mail is fetched once at a time.
func (e *Engine) lockOriginal(ctx context.Context, msgID string) (unlock func(), err error) {
	for {
		e.originalsMu.Lock()
		busy, ok := e.originalLocks[msgID]
		if !ok {
			done := make(chan struct{})
			if e.originalLocks == nil {
				e.originalLocks = map[string]chan struct{}{}
			}
			e.originalLocks[msgID] = done
			e.originalsMu.Unlock()
			return func() {
				e.originalsMu.Lock()
				delete(e.originalLocks, msgID)
				e.originalsMu.Unlock()
				close(done)
			}, nil
		}
		e.originalsMu.Unlock()
		select {
		case <-busy:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
}

// runStorageLoop drops the originals of old mails once a day (and soon after the setting changed) and
// shrinks the database file when that left much of it empty.
func (e *Engine) runStorageLoop(ctx context.Context) {
	e.lastUse.Store(time.Now().Unix())
	timer := time.NewTimer(storageFirstRun)
	defer timer.Stop()
	var retryShrink time.Time
	for {
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
		}
		timer.Reset(storageTick)
		if e.IsWorkersPaused() {
			continue
		}
		_ = safe.Run("engine.storage", func() {
			now := time.Now()
			if err := e.trimOriginalsIfDue(ctx, now); err != nil {
				if ctx.Err() == nil {
					log.Printf("storage: dropping old originals: %v", err)
				}
				return
			}
			if now.Before(retryShrink) || now.Unix()-e.lastUse.Load() < int64(storageQuiet/time.Second) || !e.store.worthShrinking(ctx) {
				return
			}
			if ran, err := e.shrinkBetweenSends(ctx); ran {
				retryShrink = now.Add(storageEvery)
				if err != nil && ctx.Err() == nil {
					log.Printf("storage: shrinking the database: %v", err)
				}
			}
		})
	}
}

// shrinkBetweenSends shrinks the database unless a mail is being sent (ran false: try again soon).
// Every write waits meanwhile. A mail on its way out would arrive and then fail to say so: it goes
// first, and the next one waits for this.
func (e *Engine) shrinkBetweenSends(ctx context.Context) (ran bool, err error) {
	if !e.sendMu.TryLock() {
		return false, nil
	}
	defer e.sendMu.Unlock()
	return true, e.store.shrink(ctx)
}

// trimOriginalsIfDue runs trimOriginals unless it finished within a day with the same setting.
func (e *Engine) trimOriginalsIfDue(ctx context.Context, now time.Time) error {
	cfg, err := e.loadConfigStrict()
	if err != nil {
		return nil // never judge by default settings
	}
	days := cfg.Mailbox.EffectiveKeepOriginalsDays()
	if days < 0 {
		return nil
	}
	var last string
	_ = e.store.readDB().QueryRowContext(ctx, `SELECT v FROM kv_meta WHERE k=?`, originalsTrimKey).Scan(&last)
	var lastDays int
	var at int64
	if n, _ := fmt.Sscanf(last, "%d %d", &lastDays, &at); n == 2 && lastDays == days {
		if since := now.Sub(time.Unix(at, 0)); since >= 0 && since < storageEvery {
			return nil
		}
	}
	policy := originalsPolicy{cutoff: now.AddDate(0, 0, -days).Unix()}
	policy.authResults = func(accountID string, raw []byte) string {
		return e.trustedAuthResults(StoredMessage{AccountID: accountID, RawEML: raw})
	}
	for _, acc := range cfg.Direct.Accounts {
		if _, err := e.store.trimOriginals(ctx, acc.ID, policy, now.Add(-originalsSyncedWithin)); err != nil {
			return err
		}
	}
	_, err = e.store.db.ExecContext(ctx, `INSERT INTO kv_meta(k, v) VALUES(?, ?) ON CONFLICT(k) DO UPDATE SET v=excluded.v`,
		originalsTrimKey, fmt.Sprintf("%d %d", days, now.Unix()))
	return err
}

// trimOriginals drops the originals policy does not keep, in the folders of the account synced since
// syncedSince, and returns how many.
func (s *Store) trimOriginals(ctx context.Context, accountID string, policy originalsPolicy, syncedSince time.Time) (int, error) {
	if policy.cutoff == 0 {
		return 0, nil
	}
	folders, err := s.ListFolders(ctx, accountID)
	if err != nil {
		return 0, err
	}
	total := 0
	for _, f := range folders {
		// A draft is edited, and saved again with what is here. In trash and junk the sync does not
		// notice when the server purges an older mail.
		if slices.Contains(untrimmedFolders, f.Type) || slices.ContainsFunc(f.SpecialUse, func(u string) bool { return slices.Contains(untrimmedFolders, u) }) {
			continue
		}
		if synced, err := time.Parse(time.RFC3339, f.LastSync); err != nil || synced.Before(syncedSince) {
			continue
		}
		n, err := s.trimFolderOriginals(ctx, accountID, f.ID, policy)
		total += n
		if err != nil {
			return total, err
		}
	}
	return total, nil
}

func (s *Store) trimFolderOriginals(ctx context.Context, accountID, folderID string, policy originalsPolicy) (int, error) {
	total := 0
	beforeDate, beforeRow := policy.cutoff, int64(0)
	for {
		var ids []string
		// Walks idx_messages_folder_date. A mail with a waiting action, or one whose UID is not known
		// yet, cannot be fetched again just now.
		rows, err := s.readDB().QueryContext(ctx, `
			SELECT id, rowid, date_unix FROM messages
			WHERE folder_id=? AND date_unix>0 AND (date_unix<? OR (date_unix=? AND rowid<?)) AND uid>0 AND uid<?
			  AND body_fetched=1 AND flagged=0 AND length(raw_eml)>0
			  AND headers_json NOT LIKE '%multipart/signed%' AND headers_json NOT LIKE '%multipart/encrypted%' AND headers_json NOT LIKE '%pkcs7%'
			  AND id NOT IN (SELECT id FROM pending_actions)
			ORDER BY date_unix DESC, rowid DESC LIMIT ?`,
			folderID, beforeDate, beforeDate, beforeRow, int64(localUIDs), originalsBatch)
		if err != nil {
			return total, err
		}
		for rows.Next() {
			var id string
			if err := rows.Scan(&id, &beforeRow, &beforeDate); err != nil {
				_ = rows.Close()
				return total, err
			}
			ids = append(ids, id)
		}
		if err := errors.Join(rows.Err(), rows.Close()); err != nil {
			return total, err
		}
		if len(ids) == 0 {
			return total, nil
		}
		n, err := s.dropOriginals(ctx, accountID, ids, policy)
		total += n
		if err != nil {
			return total, err
		}
		// Leave the only writer to the sync and the user in between.
		select {
		case <-ctx.Done():
			return total, ctx.Err()
		case <-time.After(20 * time.Millisecond):
		}
	}
}

// dropOriginals drops the originals of ids, but not of encrypted and signed mails.
func (s *Store) dropOriginals(ctx context.Context, accountID string, ids []string, policy originalsPolicy) (int, error) {
	type drop struct {
		id, headers string
		size        int
	}
	var drops []drop
	for _, id := range ids {
		var raw []byte
		var hdrJSON string
		if err := s.readDB().QueryRowContext(ctx, `SELECT raw_eml, headers_json FROM messages WHERE id=?`, id).Scan(&raw, &hdrJSON); err != nil {
			if ctx.Err() != nil {
				return 0, ctx.Err()
			}
			continue // gone meanwhile
		}
		if needsOriginal(raw) {
			continue
		}
		m := StoredMessage{}
		_ = json.Unmarshal([]byte(hdrJSON), &m.Headers)
		delete(m.Headers, authResultsKey) // of an earlier original; this one is judged anew
		if policy.authResults != nil {
			m.AuthResults = policy.authResults(accountID, raw)
		}
		drops = append(drops, drop{id, string(headersJSON(m)), len(raw)})
	}
	if len(drops) == 0 {
		return 0, nil
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	// Checked again: the mail may have been starred, moved or replaced by another one since.
	stmt, err := tx.PrepareContext(ctx, `UPDATE messages SET raw_eml=NULL, headers_json=? WHERE id=? AND length(raw_eml)=? AND flagged=0 AND id NOT IN (SELECT id FROM pending_actions)`)
	if err != nil {
		return 0, err
	}
	defer stmt.Close()
	total := 0
	for _, d := range drops {
		res, err := stmt.ExecContext(ctx, d.headers, d.id, d.size)
		if err != nil {
			return 0, err
		}
		n, _ := res.RowsAffected()
		total += int(n)
	}
	return total, tx.Commit()
}

var untrimmedFolders = []string{"drafts", "trash", "junk"}

// pageStats returns the size of the database and of its unused pages in bytes.
func (s *Store) pageStats(ctx context.Context) (total, free int64, err error) {
	var size, pages, unused int64
	for q, v := range map[string]*int64{`PRAGMA page_size`: &size, `PRAGMA page_count`: &pages, `PRAGMA freelist_count`: &unused} {
		if err := s.readDB().QueryRowContext(ctx, q).Scan(v); err != nil {
			return 0, 0, err
		}
	}
	return size * pages, size * unused, nil
}

// worthShrinking reports whether a quarter of the database, and at least shrinkMinFree, is unused.
func (s *Store) worthShrinking(ctx context.Context) bool {
	total, free, err := s.pageStats(ctx)
	return err == nil && s.rdb != s.db && free >= shrinkMinFree && free*4 >= total
}

// shrink gives the unused pages back to the system. Writes wait meanwhile (about 5 s per GB left on a
// laptop), reads do not. A process that is killed on the way leaves the database as it was.
func (s *Store) shrink(ctx context.Context) error {
	total, unused, err := s.pageStats(ctx)
	if err != nil {
		return err
	}
	if need, free, dir, err := s.shrinkSpace(total - unused); err != nil {
		return err
	} else if free < need {
		return fmt.Errorf("needs %d MB of free disk space in %s, there are %d MB", need>>20, dir, free>>20)
	}
	// SQLite does not promise that rowids survive a VACUUM, and the search index finds its mails by
	// them. The flag makes the next start check that if this one does not get to it.
	if _, err := s.db.ExecContext(ctx, `INSERT OR REPLACE INTO kv_meta(k, v) VALUES(?, '1')`, ftsCheckKey); err != nil {
		return err
	}
	_, err = s.db.ExecContext(ctx, `VACUUM`)
	if ctx.Err() != nil {
		return errors.Join(ctx.Err(), err) // quitting should not wait for the check
	}
	// Checked after an error, too: it does not mean that nothing changed.
	return errors.Join(err, s.recheckFTS(true), s.truncateWAL())
}

// shrinkSpace returns the free disk space shrinking a database with live bytes in use needs, and
// what there is, for the directory that is shortest of it. VACUUM writes the new database into a
// temporary file and then into the WAL next to the database.
func (s *Store) shrinkSpace(live int64) (need, free uint64, dir string, err error) {
	const spare = 1 << 30
	dbDir, tmpDir := filepath.Dir(s.path), sqliteTempDir()
	needs := map[string]uint64{dbDir: uint64(live) + spare, tmpDir: uint64(live) + spare}
	if dbDir == tmpDir || sameVolumeOf(dbDir, tmpDir) {
		needs = map[string]uint64{dbDir: 2*uint64(live) + spare}
	}
	short := int64(math.MinInt64)
	for d, n := range needs {
		f, err := diskFreeOf(d)
		if err != nil {
			return 0, 0, "", err
		}
		if miss := int64(n) - int64(f); miss > short {
			short, need, free, dir = miss, n, f, d
		}
	}
	return need, free, dir, nil
}

// StorageStatus is what Settings → Storage shows of the database file.
type StorageStatus struct {
	Bytes  int64 // size of the database file
	Unused int64 // of it not in use, which shrinking gives back
	// Shrinks says that the file gets smaller at the next quiet moment. If it does not although
	// much is unused, NeedFree and Free say how much free disk space that takes and how much
	// there is.
	Shrinks        bool
	NeedFree, Free uint64
}

// StorageStatus reports the size of the database and whether it can shrink.
func (e *Engine) StorageStatus(ctx context.Context) StorageStatus {
	total, unused, err := e.store.pageStats(ctx)
	if err != nil {
		return StorageStatus{}
	}
	st := StorageStatus{Bytes: total, Unused: unused}
	if !e.store.worthShrinking(ctx) {
		return st
	}
	need, free, _, err := e.store.shrinkSpace(total - unused)
	if err != nil {
		return st
	}
	if st.Shrinks = free >= need; !st.Shrinks {
		st.NeedFree, st.Free = need, free
	}
	return st
}

// sqliteTempDir is where SQLite puts the temporary copy of a VACUUM.
func sqliteTempDir() string {
	if runtime.GOOS != "windows" && os.Getenv("TMPDIR") == "" {
		if fi, err := os.Stat("/var/tmp"); err == nil && fi.IsDir() {
			return "/var/tmp"
		}
	}
	return os.TempDir()
}

const ftsCheckKey = "fts_check"

// recheckFTS rebuilds the search index if its rows no longer belong to their mails. Unless forced
// it only looks when a VACUUM left its flag.
func (s *Store) recheckFTS(force bool) error {
	if !force {
		var due int
		if err := s.db.QueryRow(`SELECT COUNT(*) FROM kv_meta WHERE k=?`, ftsCheckKey).Scan(&due); err != nil || due == 0 {
			return err
		}
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	// First, as it waits for another process that is just now doing the VACUUM. What is read next is
	// the database after it.
	if _, err := tx.Exec(`DELETE FROM kv_meta WHERE k=?`, ftsCheckKey); err != nil {
		return err
	}
	var moved bool
	if err := tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM messages m LEFT JOIN messages_fts f ON f.rowid=m.rowid WHERE f.id IS NOT m.id)`).Scan(&moved); err != nil {
		return err
	}
	if moved {
		if _, err := tx.Exec(`DELETE FROM kv_meta WHERE k='fts_rowid_v1'`); err != nil {
			return err
		}
	}
	if err := tx.Commit(); err != nil || !moved {
		return err
	}
	return s.migrateFTS()
}

// truncateWAL moves the WAL, which holds the whole database after a VACUUM, into the file. While
// another process still reads the old state that waits; the writer's journal_size_limit then cuts
// the WAL down at a later checkpoint.
func (s *Store) truncateWAL() error {
	var busy, log, done int
	if err := s.db.QueryRow(`PRAGMA wal_checkpoint(TRUNCATE)`).Scan(&busy, &log, &done); err != nil {
		return err
	}
	if busy != 0 {
		return errors.New("another process reads the database: its space is given back later")
	}
	return nil
}

// holdForSend keeps the database from being shrunk while a mail is sent and its outcome written
// down; the returned function lets go. A shrink that is running is waited for, at most as long as
// ctx allows. Callers may nest (a send that flushes the outbox): the shrinker only ever tries the
// lock (TryLock) and never waits for it, so a reader inside a reader cannot deadlock.
func (e *Engine) holdForSend(ctx context.Context) (func(), error) {
	for !e.sendMu.TryRLock() {
		select {
		case <-ctx.Done():
			return nil, fmt.Errorf("die Datenbank wird gerade aufgeräumt – bitte gleich noch einmal senden: %w", ctx.Err())
		case <-time.After(100 * time.Millisecond):
		}
	}
	return e.sendMu.RUnlock, nil
}
