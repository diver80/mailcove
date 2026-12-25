package mailengine

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"time"
)

// Sign-in code mails are useless once their code was copied. When the user wants it
// (config.App.ArchiveCopiedCodes), such a mail goes to the archive some minutes later. The list
// of waiting mails is in kv_meta, so it survives a restart.

const (
	codeArchiveKey = "code_archive"
	// CodeArchiveDelay is how long a mail stays after its code was copied.
	CodeArchiveDelay = 10 * time.Minute
	// codeArchiveGiveUp drops mails that could not be archived for so long (server not reachable).
	codeArchiveGiveUp = 24 * time.Hour
	maxCodeArchive    = 100
)

type codeArchiveItem struct {
	ID        string `json:"id"`
	MessageID string `json:"messageId,omitempty"`
	Due       int64  `json:"due"` // Unix seconds
}

// NoteCodeCopied remembers that the user copied the code of mail id. It does nothing when the
// setting is off or the account is read-only.
func (e *Engine) NoteCodeCopied(ctx context.Context, id string, now time.Time) error {
	cfg, err := e.loadConfigStrict()
	if err != nil || !cfg.App.ArchiveCopiedCodes {
		return err
	}
	m, err := e.store.GetMessageHeader(ctx, id)
	if err != nil {
		return err
	}
	if m.MessageID == "" || !cfg.Mailbox.CanWrite(m.AccountID) || !e.inInbox(ctx, m) { // no Message-ID: no undo
		return nil
	}
	return e.changeCodeArchive(ctx, func(items []codeArchiveItem) []codeArchiveItem {
		items = slices.DeleteFunc(items, func(it codeArchiveItem) bool { return it.ID == id })
		items = append(items, codeArchiveItem{ID: id, MessageID: m.MessageID, Due: now.Add(CodeArchiveDelay).Unix()})
		return items[max(0, len(items)-maxCodeArchive):]
	})
}

// ArchiveCopiedCodes archives the mails that are due, except the one the user has open, and
// returns how many. A mail that was moved, flagged or replied to meanwhile stays where it is.
func (e *Engine) ArchiveCopiedCodes(ctx context.Context, now time.Time, openID string) (int, error) {
	if !e.codeArchiveMu.TryLock() {
		return 0, nil // still running
	}
	defer e.codeArchiveMu.Unlock()
	items, err := e.codeArchiveItems(ctx)
	if err != nil || len(items) == 0 {
		return 0, err
	}
	n := 0
	var firstErr error
	for _, it := range items {
		if it.Due > now.Unix() || it.ID == openID {
			continue
		}
		// Read again for every mail: the user may switch it off in between.
		cfg, err := e.loadConfigStrict()
		if err != nil {
			return n, err
		}
		done := true
		if m, ok := e.codeMailToArchive(ctx, it); ok && cfg.App.ArchiveCopiedCodes && cfg.Mailbox.CanWrite(m.AccountID) {
			_, err := e.rpcMessagesActions(WithActivitySource(ctx, ActivityByAuto, ""), map[string]any{
				"id": m.ID, "expectedMessageId": m.MessageID, "archive": true,
			})
			switch {
			case err == nil:
				n++
			case now.Unix()-it.Due < int64(codeArchiveGiveUp/time.Second):
				done = false
				if firstErr == nil {
					firstErr = err
				}
			}
		}
		if done {
			if err := e.changeCodeArchive(ctx, func(items []codeArchiveItem) []codeArchiveItem {
				return slices.DeleteFunc(items, func(o codeArchiveItem) bool { return o == it })
			}); err != nil {
				return n, err
			}
		}
	}
	return n, firstErr
}

// codeMailToArchive returns the mail of it. ok is false when the mail must stay: gone or moved,
// flagged, replied to, or no archive folder, which an automation does not create.
func (e *Engine) codeMailToArchive(ctx context.Context, it codeArchiveItem) (m StoredMessage, ok bool) {
	m, err := e.store.GetMessageHeader(ctx, it.ID)
	if err != nil || m.MessageID != it.MessageID || m.Flagged || !e.inInbox(ctx, m) || e.store.repliedTo(ctx, m.MessageID) {
		return m, false
	}
	if _, ok = e.store.FindFolderByType(ctx, m.AccountID, "archive"); !ok { // as rpcMessagesActions
		_, ok = e.store.FindFolderByIDOrPath(ctx, m.AccountID, "Archive")
	}
	return m, ok
}

func (e *Engine) inInbox(ctx context.Context, m StoredMessage) bool {
	f, ok := e.store.FindFolderByIDOrPath(ctx, m.AccountID, m.FolderPath)
	return ok && f.Type == "inbox"
}

// repliedTo reports whether a stored or waiting mail answers messageID. In doubt it says yes.
func (s *Store) repliedTo(ctx context.Context, messageID string) bool {
	mid := strings.Trim(messageID, "<> ")
	if mid == "" {
		return false
	}
	var n int
	err := s.readDB().QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM messages WHERE in_reply_to IN (?1, '<' || ?1 || '>'))
		OR EXISTS(SELECT 1 FROM outbox WHERE instr(raw_eml, CAST(?1 AS BLOB)) > 0)`, mid).Scan(&n)
	return err != nil || n != 0
}

func (e *Engine) codeArchiveItems(ctx context.Context) ([]codeArchiveItem, error) {
	var raw string
	err := e.store.readDB().QueryRowContext(ctx, `SELECT v FROM kv_meta WHERE k=?`, codeArchiveKey).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var items []codeArchiveItem
	_ = json.Unmarshal([]byte(raw), &items) // unreadable: start over
	return items, nil
}

func (e *Engine) changeCodeArchive(ctx context.Context, change func([]codeArchiveItem) []codeArchiveItem) error {
	tx, err := e.store.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	var raw string
	if err := tx.QueryRowContext(ctx, `SELECT v FROM kv_meta WHERE k=?`, codeArchiveKey).Scan(&raw); err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	var items []codeArchiveItem
	_ = json.Unmarshal([]byte(raw), &items)
	b, err := json.Marshal(change(items))
	if err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO kv_meta(k, v) VALUES(?, ?) ON CONFLICT(k) DO UPDATE SET v=excluded.v`, codeArchiveKey, string(b)); err != nil {
		return err
	}
	return tx.Commit()
}
