package mailengine

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"
	"time"
)

// --- Folders ---

func FolderID(accountID, path string) string {
	return accountID + "::" + path
}

func MessageStoreID(accountID, folderPath string, uid uint32) string {
	return fmt.Sprintf("%s::%s::%d", accountID, folderPath, uid)
}

func (s *Store) UpsertFolder(ctx context.Context, f StoredFolder) error {
	if f.ID == "" {
		f.ID = FolderID(f.AccountID, f.Path)
	}
	su, _ := json.Marshal(nonNilStrings(f.SpecialUse))
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO folders(id, account_id, name, path, delimiter, type, special_use_json, uid_validity, uid_next, last_sync)
		VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET
			name=excluded.name,
			delimiter=excluded.delimiter,
			type=excluded.type,
			special_use_json=excluded.special_use_json,
			uid_validity=CASE WHEN excluded.uid_validity > 0 THEN excluded.uid_validity ELSE folders.uid_validity END,
			uid_next=CASE WHEN excluded.uid_next > 0 THEN excluded.uid_next ELSE folders.uid_next END,
			last_sync=CASE WHEN excluded.last_sync != '' THEN excluded.last_sync ELSE folders.last_sync END`,
		f.ID, f.AccountID, f.Name, f.Path, f.Delimiter, f.Type, string(su), f.UIDValidity, f.UIDNext, f.LastSync,
	)
	return err
}

func (s *Store) UpdateFolderSyncState(ctx context.Context, folderID string, uidValidity, uidNext uint32) error {
	_, err := s.db.ExecContext(ctx,
		`UPDATE folders SET uid_validity=?, uid_next=?, last_sync=? WHERE id=?`,
		uidValidity, uidNext, time.Now().UTC().Format(time.RFC3339), folderID,
	)
	return err
}

func (s *Store) ListFolders(ctx context.Context, accountID string) ([]StoredFolder, error) {
	var q string
	var args []any
	if accountID != "" {
		q = `SELECT f.id, f.account_id, f.name, f.path, f.delimiter, f.type, f.special_use_json, f.uid_validity, f.uid_next, f.last_sync,
		            COALESCE(u.cnt, 0)
		     FROM folders f
		     LEFT JOIN (SELECT folder_id, COUNT(*) AS cnt FROM messages
		                WHERE read = 0 AND folder_id IN (SELECT id FROM folders WHERE account_id = ?)
		                GROUP BY folder_id) u ON u.folder_id = f.id
		     WHERE f.account_id = ?`
		args = append(args, accountID, accountID)
	} else {
		q = `SELECT f.id, f.account_id, f.name, f.path, f.delimiter, f.type, f.special_use_json, f.uid_validity, f.uid_next, f.last_sync,
		            COALESCE(u.cnt, 0)
		     FROM folders f
		     LEFT JOIN (SELECT folder_id, COUNT(*) AS cnt FROM messages WHERE read = 0 GROUP BY folder_id) u ON u.folder_id = f.id`
	}
	q += ` ORDER BY CASE WHEN lower(f.type)='inbox' OR upper(f.path)='INBOX' THEN 0 ELSE 1 END, lower(f.path)`
	rows, err := s.readDB().QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []StoredFolder
	for rows.Next() {
		var f StoredFolder
		var su string
		if err := rows.Scan(&f.ID, &f.AccountID, &f.Name, &f.Path, &f.Delimiter, &f.Type, &su, &f.UIDValidity, &f.UIDNext, &f.LastSync, &f.UnreadCount); err != nil {
			return nil, err
		}
		_ = json.Unmarshal([]byte(su), &f.SpecialUse)
		out = append(out, f)
	}
	return out, rows.Err()
}

// listFoldersMeta returns folders without computing per-folder unread counts (fast path for lookups).
func (s *Store) listFoldersMeta(ctx context.Context, accountID string) ([]StoredFolder, error) {
	q := `SELECT id, account_id, name, path, delimiter, type, special_use_json, uid_validity, uid_next, last_sync FROM folders`
	var args []any
	if accountID != "" {
		q += ` WHERE account_id = ?`
		args = append(args, accountID)
	}
	q += ` ORDER BY CASE WHEN lower(type)='inbox' OR upper(path)='INBOX' THEN 0 ELSE 1 END, lower(path)`
	rows, err := s.readDB().QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []StoredFolder
	for rows.Next() {
		var f StoredFolder
		var su string
		if err := rows.Scan(&f.ID, &f.AccountID, &f.Name, &f.Path, &f.Delimiter, &f.Type, &su, &f.UIDValidity, &f.UIDNext, &f.LastSync); err != nil {
			return nil, err
		}
		_ = json.Unmarshal([]byte(su), &f.SpecialUse)
		out = append(out, f)
	}
	return out, rows.Err()
}

func (s *Store) FindFolderByType(ctx context.Context, accountID, folderType string) (StoredFolder, bool) {
	folders, err := s.listFoldersMeta(ctx, accountID)
	if err != nil {
		return StoredFolder{}, false
	}
	want := strings.ToLower(strings.TrimSpace(folderType))
	isSelectable := func(f StoredFolder) bool {
		for _, su := range f.SpecialUse {
			if strings.EqualFold(su, "noselect") || strings.EqualFold(su, "nonexistent") {
				return false
			}
		}
		return true
	}
	// Pass 1: prefer RFC 6154 server-declared Special-Use (\Sent, \Drafts, \Trash, \Junk, \Archive)
	// over name-heuristic legacy folders (e.g. "Gesendet" sorting before "Sent" / "Gesendete Objekte").
	for _, f := range folders {
		if !isSelectable(f) {
			continue
		}
		for _, su := range f.SpecialUse {
			if strings.EqualFold(su, want) {
				return f, true
			}
		}
	}
	// Pass 2: fall back to name-based folder type classification.
	for _, f := range folders {
		if !isSelectable(f) {
			continue
		}
		if strings.ToLower(f.Type) == want {
			return f, true
		}
	}
	return StoredFolder{}, false
}

func (s *Store) FindFolderByIDOrPath(ctx context.Context, accountID, idOrPath string) (StoredFolder, bool) {
	folders, err := s.listFoldersMeta(ctx, accountID)
	if err != nil {
		return StoredFolder{}, false
	}
	clean := strings.TrimPrefix(strings.TrimSpace(idOrPath), "/")
	for _, f := range folders {
		if f.ID == idOrPath || strings.EqualFold(f.Path, clean) || strings.EqualFold(strings.TrimPrefix(f.Path, "/"), clean) {
			return f, true
		}
	}
	return StoredFolder{}, false
}

// DeleteMissingAccountFolders removes locally cached folders (and their cached messages)
// for accountID whose path is not in keepPaths.
func (s *Store) DeleteMissingAccountFolders(ctx context.Context, accountID string, keepPaths map[string]bool) error {
	if accountID == "" || len(keepPaths) == 0 {
		return nil
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	rows, err := tx.QueryContext(ctx, `SELECT id, path FROM folders WHERE account_id=?`, accountID)
	if err != nil {
		return err
	}
	var staleIDs []string
	for rows.Next() {
		var id, path string
		if err := rows.Scan(&id, &path); err != nil {
			_ = rows.Close()
			return err
		}
		if !keepPaths[path] {
			staleIDs = append(staleIDs, id)
		}
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return err
	}
	_ = rows.Close()
	if len(staleIDs) == 0 {
		return nil
	}
	for _, fid := range staleIDs {
		if _, err := tx.ExecContext(ctx, `DELETE FROM messages_fts WHERE rowid IN (SELECT rowid FROM messages WHERE folder_id=?)`, fid); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM messages WHERE folder_id=?`, fid); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM folders WHERE id=?`, fid); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (s *Store) DeleteAccountData(ctx context.Context, accountID string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `DELETE FROM messages_fts WHERE rowid IN (SELECT rowid FROM messages WHERE account_id=?)`, accountID); err != nil {
		return err
	}
	for _, tbl := range []string{"messages", "folders", "filters", "activity", "pending_actions"} {
		if _, err := tx.ExecContext(ctx, `DELETE FROM `+tbl+` WHERE account_id=?`, accountID); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// --- Messages ---

// ClearFolderMessages forgets the mails of a folder, except those just moved there that the server
// does not know of yet.
func (s *Store) ClearFolderMessages(ctx context.Context, folderID string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `DELETE FROM messages_fts WHERE rowid IN (SELECT rowid FROM messages WHERE folder_id=? AND uid<?)`, folderID, int64(localUIDs)); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM messages WHERE folder_id=? AND uid<?`, folderID, int64(localUIDs)); err != nil {
		return err
	}
	return tx.Commit()
}

// FolderUIDFlags returns cached UID -> (read, flagged, bodyFetched) for incremental diffing.
func (s *Store) FolderUIDFlags(ctx context.Context, folderID string) (map[uint32][3]bool, error) {
	rows, err := s.readDB().QueryContext(ctx, `SELECT uid, read, flagged, body_fetched FROM messages WHERE folder_id=? AND uid<?`, folderID, int64(localUIDs))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[uint32][3]bool{}
	for rows.Next() {
		var uid uint32
		var rd, fl, bf int
		if err := rows.Scan(&uid, &rd, &fl, &bf); err != nil {
			return nil, err
		}
		out[uid] = [3]bool{rd != 0, fl != 0, bf != 0}
	}
	return out, rows.Err()
}

func (s *Store) DeleteFolderUIDs(ctx context.Context, folderID string, uids []uint32) error {
	if len(uids) == 0 {
		return nil
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, uid := range uids {
		var rowID int64
		if err := tx.QueryRowContext(ctx, `SELECT rowid FROM messages WHERE folder_id=? AND uid=?`, folderID, uid).Scan(&rowID); err == nil {
			_, _ = tx.ExecContext(ctx, `DELETE FROM messages_fts WHERE rowid=?`, rowID)
			_, _ = tx.ExecContext(ctx, `DELETE FROM messages WHERE rowid=?`, rowID)
		}
	}
	return tx.Commit()
}

// MarkFolderReadLocal marks all unread messages in folderID as read locally.
func (s *Store) MarkFolderReadLocal(ctx context.Context, folderID string) (int, error) {
	res, err := s.db.ExecContext(ctx, `UPDATE messages SET read=1 WHERE folder_id=? AND read=0`, folderID)
	if err != nil {
		return 0, err
	}
	n, _ := res.RowsAffected()
	return int(n), nil
}

// UnreadFolders returns distinct folders that currently have at least one unread local message.
func (s *Store) UnreadFolders(ctx context.Context, accountID string) ([]StoredFolder, error) {
	all, err := s.ListFolders(ctx, accountID)
	if err != nil {
		return nil, err
	}
	var out []StoredFolder
	for _, f := range all {
		if f.UnreadCount > 0 && f.Type != "trash" && f.Type != "junk" {
			out = append(out, f)
		}
	}
	return out, nil
}

// CountFolderMessages counts the cached messages of one folder.
func (s *Store) CountFolderMessages(ctx context.Context, folderID string) int {
	var n int
	_ = s.readDB().QueryRowContext(ctx, `SELECT COUNT(*) FROM messages WHERE folder_id=?`, folderID).Scan(&n)
	return n
}

func (s *Store) CountAccountMessages(ctx context.Context, accountID string) int {
	var n int
	_ = s.readDB().QueryRowContext(ctx, `SELECT COUNT(*) FROM messages WHERE account_id=?`, accountID).Scan(&n)
	return n
}

func (s *Store) UnfetchedRecentUIDs(ctx context.Context, folderID string, limit int) ([]uint32, error) {
	return s.UnfetchedRecentUIDsMaxSize(ctx, folderID, limit, maxFetchRawEMLBytes)
}

// UnfetchedRecentUIDsMaxSize returns recent unfetched message UIDs in folderID whose known
// RFC822 size does not exceed maxSize (0 means no size limit).
func (s *Store) UnfetchedRecentUIDsMaxSize(ctx context.Context, folderID string, limit int, maxSize int64) ([]uint32, error) {
	if limit <= 0 {
		limit = 25
	}
	var (
		rows *sql.Rows
		err  error
	)
	if maxSize > 0 {
		rows, err = s.readDB().QueryContext(ctx, `SELECT uid FROM messages WHERE folder_id=? AND uid<? AND body_fetched=0 AND (size <= 0 OR size <= ?) ORDER BY date_unix DESC LIMIT ?`, folderID, int64(localUIDs), maxSize, limit)
	} else {
		rows, err = s.readDB().QueryContext(ctx, `SELECT uid FROM messages WHERE folder_id=? AND uid<? AND body_fetched=0 ORDER BY date_unix DESC LIMIT ?`, folderID, int64(localUIDs), limit)
	}
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []uint32
	for rows.Next() {
		var u uint32
		if err := rows.Scan(&u); err != nil {
			return nil, err
		}
		out = append(out, u)
	}
	return out, rows.Err()
}
