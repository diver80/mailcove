package mailengine

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log"
	"path/filepath"
	"strings"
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
	storageQuiet     = 5 * time.Minute // no mail opened for this long: a moment to shrink the database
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
)

// originalsPolicy says which mails keep their original.
type originalsPolicy struct {
	cutoff int64 // Unix time; older mails lose it. 0 = none does.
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
	for _, marker := range []string{"multipart/signed", "multipart/encrypted", "pkcs7", "smime.p7", "pgp-encrypted", "-----begin pgp"} {
		if bytes.Contains(low, []byte(marker)) {
			return true
		}
	}
	enc, signed := pgp.HasInlinePGP(raw)
	return enc || signed
}

// runStorageLoop drops the originals of old mails once a day (and soon after the setting changed) and
// shrinks the database file when that left much of it empty.
func (e *Engine) runStorageLoop(ctx context.Context) {
	e.lastRead.Store(time.Now().Unix())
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
			if now.Before(retryShrink) || now.Unix()-e.lastRead.Load() < int64(storageQuiet/time.Second) || !e.store.worthShrinking(ctx) {
				return
			}
			retryShrink = now.Add(storageEvery)
			if err := e.store.shrink(ctx); err != nil && ctx.Err() == nil {
				log.Printf("storage: shrinking the database: %v", err)
			}
		})
	}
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
		if synced, err := time.Parse(time.RFC3339, f.LastSync); err != nil || synced.Before(syncedSince) {
			continue
		}
		n, err := s.trimFolderOriginals(ctx, f.ID, policy)
		total += n
		if err != nil {
			return total, err
		}
	}
	return total, nil
}

func (s *Store) trimFolderOriginals(ctx context.Context, folderID string, policy originalsPolicy) (int, error) {
	total := 0
	beforeDate, beforeRow := policy.cutoff, int64(0)
	for {
		type cand struct {
			id          string
			rowid, date int64
		}
		var batch []cand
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
			var c cand
			if err := rows.Scan(&c.id, &c.rowid, &c.date); err != nil {
				_ = rows.Close()
				return total, err
			}
			batch = append(batch, c)
		}
		if err := errors.Join(rows.Err(), rows.Close()); err != nil {
			return total, err
		}
		if len(batch) == 0 {
			return total, nil
		}
		last := batch[len(batch)-1]
		beforeDate, beforeRow = last.date, last.rowid

		var drop []any
		for _, c := range batch {
			var raw []byte
			if err := s.readDB().QueryRowContext(ctx, `SELECT raw_eml FROM messages WHERE id=?`, c.id).Scan(&raw); err != nil {
				if ctx.Err() != nil {
					return total, ctx.Err()
				}
				continue // gone meanwhile
			}
			if !needsOriginal(raw) {
				drop = append(drop, c.id)
			}
		}
		if len(drop) > 0 {
			// Checked again: the mail may have been starred or moved since.
			res, err := s.db.ExecContext(ctx, `UPDATE messages SET raw_eml=NULL WHERE flagged=0 AND id NOT IN (SELECT id FROM pending_actions) AND id IN (?`+strings.Repeat(",?", len(drop)-1)+`)`,
				drop...)
			if err != nil {
				return total, err
			}
			n, _ := res.RowsAffected()
			total += int(n)
		}
		// Leave the only writer to the sync and the user in between.
		select {
		case <-ctx.Done():
			return total, ctx.Err()
		case <-time.After(20 * time.Millisecond):
		}
	}
}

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
	// VACUUM writes the new database into a temporary file and then into the WAL.
	need := uint64(2*(total-unused)) + 1<<30
	free, err := diskFreeOf(filepath.Dir(s.path))
	if err != nil {
		return err
	}
	if free < need {
		return fmt.Errorf("needs %d MB of free disk space, there are %d MB", need>>20, free>>20)
	}
	// SQLite does not promise that rowids survive a VACUUM, and the search index finds its mails by
	// them. Until that is checked the index counts as outdated, so that even after a crash right here
	// the next start rebuilds it.
	const flag = `INSERT INTO kv_meta(k, v) VALUES('fts_rowid_v1', ?) ON CONFLICT(k) DO UPDATE SET v=excluded.v`
	if _, err := s.db.ExecContext(ctx, flag, "0"); err != nil {
		return err
	}
	if _, err := s.db.ExecContext(ctx, `VACUUM`); err != nil {
		_, ferr := s.db.Exec(flag, "1") // nothing changed
		return errors.Join(err, ferr)
	}
	return errors.Join(s.recheckFTS(), s.truncateWAL())
}

// recheckFTS marks the search index as current when its rows still belong to their mails, else it
// rebuilds it. Not cancelled when the app quits: that would leave the rebuild to the next start.
func (s *Store) recheckFTS() error {
	var moved bool
	err := s.db.QueryRow(`SELECT EXISTS(SELECT 1 FROM messages m LEFT JOIN messages_fts f ON f.rowid=m.rowid WHERE f.id IS NOT m.id)`).Scan(&moved)
	if err != nil {
		return err
	}
	if moved {
		return s.migrateFTS()
	}
	_, err = s.db.Exec(`UPDATE kv_meta SET v='1' WHERE k='fts_rowid_v1'`)
	return err
}

func (s *Store) truncateWAL() error {
	_, err := s.db.Exec(`PRAGMA wal_checkpoint(TRUNCATE)`)
	return err
}
