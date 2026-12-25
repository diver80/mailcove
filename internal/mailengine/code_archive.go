package mailengine

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/emersion/go-imap/v2"

	"github.com/diver80/mailcove/internal/config"
)

// Sign-in code mails are useless once their code was copied. When the user wants it
// (config.App.ArchiveCopiedCodes), such a mail goes to the archive some minutes later. The list
// of waiting mails is in kv_meta, so it survives a restart.

const (
	codeArchiveKey = "code_archive"
	// CodeArchiveDelay is how long a mail stays after its code was copied.
	CodeArchiveDelay = 10 * time.Minute
	// A mail that could not be archived (server not reachable) is tried again after
	// codeArchiveRetry, and stays for good after codeArchiveGiveUp.
	codeArchiveRetry  = 15 * time.Minute
	codeArchiveGiveUp = 24 * time.Hour
	maxCodeArchive    = 100
)

type codeArchiveItem struct {
	ID        string `json:"id"`
	MessageID string `json:"messageId,omitempty"`
	Due       int64  `json:"due"`              // Unix seconds
	Failed    int64  `json:"failed,omitempty"` // the first failure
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
// returns how many. A mail that was moved, flagged, snoozed or replied to meanwhile stays where it is.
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
	unreachable := map[string]bool{}
	for _, it := range items {
		if it.Due > now.Unix() || it.ID == openID {
			continue
		}
		// Read again for every mail: the user may switch it off in between.
		cfg, err := e.loadConfigStrict()
		if err != nil {
			return n, err
		}
		next := codeArchiveItem{} // empty: done with it
		if m, ok := e.codeMailToArchive(ctx, it); ok && cfg.App.ArchiveCopiedCodes && cfg.Mailbox.CanWrite(m.AccountID) {
			if unreachable[m.AccountID] {
				err = errCodeArchiveSkipped
			} else {
				var moved bool
				if moved, err = e.archiveCodeMail(ctx, m); moved {
					n++
				}
			}
			if ctx.Err() != nil {
				return n, ctx.Err()
			}
			if err != nil {
				unreachable[m.AccountID] = true
				if firstErr == nil {
					firstErr = err
				}
				next = it
				next.Due = now.Add(codeArchiveRetry).Unix()
				if next.Failed == 0 {
					next.Failed = now.Unix()
				} else if now.Unix()-next.Failed >= int64(codeArchiveGiveUp/time.Second) {
					next = codeArchiveItem{}
				}
			}
		}
		if err := e.changeCodeArchive(ctx, func(items []codeArchiveItem) []codeArchiveItem {
			i := slices.Index(items, it) // not when the code was copied again meanwhile
			if i >= 0 && next.ID != "" {
				items[i] = next
			} else if i >= 0 {
				items = slices.Delete(items, i, i+1)
			}
			return items
		}); err != nil {
			return n, err
		}
	}
	return n, firstErr
}

var errCodeArchiveSkipped = errors.New("account not reachable")

// archiveCodeMail moves m to the archive unless the server knows better than the local copy:
// starred or answered in another mail program, or gone.
func (e *Engine) archiveCodeMail(ctx context.Context, m StoredMessage) (bool, error) {
	acc, ok := e.findAccount(m.AccountID)
	if !ok || !acc.Enabled {
		return false, nil
	}
	flags, found, err := e.serverFlags(ctx, acc, m)
	if err != nil || !found || slices.Contains(flags, imap.FlagFlagged) || slices.Contains(flags, imap.FlagAnswered) {
		return false, err
	}
	_, err = e.rpcMessagesActions(WithActivitySource(ctx, ActivityByAuto, ""), map[string]any{
		"id": m.ID, "expectedMessageId": m.MessageID, "archive": true,
	})
	return err == nil, err
}

// serverFlags reads the flags m has on the server now. found is false when it is not there.
func (e *Engine) serverFlags(ctx context.Context, acc config.DirectAccount, m StoredMessage) (flags []imap.Flag, found bool, err error) {
	f, ok := e.store.FindFolderByIDOrPath(ctx, acc.ID, m.FolderPath)
	if !ok || m.UID == 0 {
		return nil, false, nil
	}
	pass, err := e.accountPassword(acc.ID)
	if err != nil {
		return nil, false, err
	}
	c, err := dialIMAP(ctx, acc, pass, nil)
	if err != nil {
		return nil, false, err
	}
	stopWatch := watchIMAPCtx(ctx, c)
	defer func() {
		stopWatch()
		_ = c.Logout().Wait()
		_ = c.Close()
	}()
	sel, err := c.Select(m.FolderPath, &imap.SelectOptions{ReadOnly: true}).Wait()
	if err != nil {
		return nil, false, err
	}
	if f.UIDValidity != 0 && sel.UIDValidity != f.UIDValidity {
		return nil, false, nil
	}
	got, err := c.Fetch(imap.UIDSetNum(imap.UID(m.UID)), &imap.FetchOptions{UID: true, Flags: true}).Collect()
	if err != nil || len(got) == 0 {
		return nil, false, err
	}
	return got[0].Flags, true, nil
}

// codeMailToArchive returns the mail of it. ok is false when the mail must stay: gone or moved,
// flagged, snoozed, replied to, or no archive folder, which an automation does not create.
func (e *Engine) codeMailToArchive(ctx context.Context, it codeArchiveItem) (m StoredMessage, ok bool) {
	m, err := e.store.GetMessageHeader(ctx, it.ID)
	if err != nil || m.MessageID != it.MessageID || m.Flagged || m.SnoozedUntil > 0 || !e.inInbox(ctx, m) || e.store.repliedTo(ctx, m.MessageID) {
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
