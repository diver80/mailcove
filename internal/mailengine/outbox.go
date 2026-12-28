package mailengine

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"strings"
	"time"

	"github.com/emersion/go-imap/v2"

	"github.com/diver80/mailcove/internal/backend"
)

const (
	OutboxStatusQueued         = "queued"
	OutboxStatusSending        = "sending"
	OutboxStatusFailed         = "failed"
	OutboxStatusOutcomeUnknown = "outcome_unknown"
)

// OutboxItem represents an email queued locally while offline or during transient SMTP outages.
type OutboxItem struct {
	ID             string   `json:"id"`
	AccountID      string   `json:"accountId"`
	FromEmail      string   `json:"fromEmail"`
	Recipients     []string `json:"recipients"`
	Subject        string   `json:"subject"`
	DraftMessageID string   `json:"draftMessageId,omitempty"`
	Status         string   `json:"status"` // "queued" | "sending" | "failed" | "outcome_unknown"
	RawEML         []byte   `json:"-"`
	Attempts       int      `json:"attempts"`
	LastError      string   `json:"lastError,omitempty"`
	CreatedAt      int64    `json:"createdAt"`
	NextRetryAt    int64    `json:"nextRetryAt"`
	// ScheduledAt (unix seconds, 0 = at once) is when a "send later" mail goes out: never before,
	// not even with "send all now".
	ScheduledAt int64 `json:"scheduledAt,omitempty"`
	// Undo: ScheduledAt is the end of the undo countdown of a mail sent now. Until a flush claims
	// the entry, ReclaimOutbox takes it back.
	Undo bool `json:"undo,omitempty"`
	// HeldAt (unix seconds, 0 = running) is when the countdown was stopped, e.g. by the question
	// before quitting. A held entry is not sent.
	HeldAt int64 `json:"heldAt,omitempty"`
	// IdemKey is the idempotency key the entry was made with; taking the mail back frees it, so
	// that sending the same text again is a new send.
	IdemKey string `json:"-"`
	// ArchiveID is the answered mail to archive once this one was sent.
	ArchiveID string `json:"-"`
}

func (s *Store) ensureOutboxTable() error {
	_, err := s.db.Exec(`CREATE TABLE IF NOT EXISTS outbox (
		id TEXT PRIMARY KEY,
		account_id TEXT NOT NULL,
		from_email TEXT NOT NULL,
		recipients_json TEXT NOT NULL,
		subject TEXT NOT NULL,
		draft_message_id TEXT NOT NULL DEFAULT '',
		status TEXT NOT NULL DEFAULT 'queued',
		raw_eml BLOB NOT NULL,
		attempts INTEGER NOT NULL DEFAULT 0,
		last_error TEXT NOT NULL DEFAULT '',
		created_at INTEGER NOT NULL,
		next_retry_at INTEGER NOT NULL
	)`)
	if err != nil {
		return err
	}
	// Migrate older databases created before draft_message_id / status existed.
	for _, ddl := range []string{
		`ALTER TABLE outbox ADD COLUMN draft_message_id TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE outbox ADD COLUMN status TEXT NOT NULL DEFAULT 'queued'`,
		`ALTER TABLE outbox ADD COLUMN scheduled_at INTEGER NOT NULL DEFAULT 0`,
		`ALTER TABLE outbox ADD COLUMN undo INTEGER NOT NULL DEFAULT 0`,
		`ALTER TABLE outbox ADD COLUMN held_at INTEGER NOT NULL DEFAULT 0`,
		`ALTER TABLE outbox ADD COLUMN idem_key TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE outbox ADD COLUMN archive_id TEXT NOT NULL DEFAULT ''`,
	} {
		_, _ = s.db.Exec(ddl)
	}
	return nil
}

func (s *Store) EnqueueOutbox(ctx context.Context, item OutboxItem) error {
	rcptJSON, _ := json.Marshal(item.Recipients)
	now := time.Now().Unix()
	if item.CreatedAt == 0 {
		item.CreatedAt = now
	}
	if item.NextRetryAt == 0 {
		item.NextRetryAt = now + 30
	}
	if item.Status == "" {
		item.Status = "queued"
	}
	_, err := s.db.ExecContext(ctx,
		`INSERT OR REPLACE INTO outbox (id, account_id, from_email, recipients_json, subject, draft_message_id, status, raw_eml, attempts, last_error, created_at, next_retry_at, scheduled_at, undo, idem_key, archive_id)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		item.ID, item.AccountID, item.FromEmail, string(rcptJSON), item.Subject, item.DraftMessageID, item.Status, item.RawEML,
		item.Attempts, item.LastError, item.CreatedAt, item.NextRetryAt, item.ScheduledAt, item.Undo, item.IdemKey, item.ArchiveID,
	)
	return err
}

// ListOutbox returns every entry without its message (RawEML is nil): the 30 s flush loop and
// the outbox list only need the metadata, and loading every queued blob each time added up to
// hundreds of MB with a few large attachments. GetOutbox / outboxRaw load one message.
func (s *Store) ListOutbox(ctx context.Context) ([]OutboxItem, error) {
	rows, err := s.readDB().QueryContext(ctx, `SELECT `+outboxMetaCols+` FROM outbox ORDER BY created_at ASC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []OutboxItem
	for rows.Next() {
		it, err := scanOutboxMeta(rows)
		if err != nil {
			continue
		}
		out = append(out, it)
	}
	return out, nil
}

const outboxMetaCols = `id, account_id, from_email, recipients_json, subject, draft_message_id, status, attempts, last_error, created_at, next_retry_at, scheduled_at, undo, held_at, archive_id`

func scanOutboxMeta(row interface{ Scan(dest ...any) error }) (OutboxItem, error) {
	var it OutboxItem
	var rcptJSON string
	if err := row.Scan(&it.ID, &it.AccountID, &it.FromEmail, &rcptJSON, &it.Subject, &it.DraftMessageID, &it.Status, &it.Attempts, &it.LastError, &it.CreatedAt, &it.NextRetryAt, &it.ScheduledAt, &it.Undo, &it.HeldAt, &it.ArchiveID); err != nil {
		return OutboxItem{}, err
	}
	if it.Status == "" {
		it.Status = "queued"
	}
	_ = json.Unmarshal([]byte(rcptJSON), &it.Recipients)
	return it, nil
}

// CountOutbox returns the number of outbox entries.
func (s *Store) CountOutbox(ctx context.Context) (int, error) {
	var n int
	err := s.readDB().QueryRowContext(ctx, `SELECT COUNT(*) FROM outbox`).Scan(&n)
	return n, err
}

// GetOutbox returns one outbox entry with its message.
func (s *Store) GetOutbox(ctx context.Context, id string) (OutboxItem, error) {
	it, err := scanOutboxMeta(s.readDB().QueryRowContext(ctx, `SELECT `+outboxMetaCols+` FROM outbox WHERE id = ?`, id))
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return OutboxItem{}, fmt.Errorf("not_found: Postausgang-Eintrag %q", id)
		}
		return OutboxItem{}, err
	}
	if it.RawEML, err = s.outboxRaw(ctx, id); err != nil {
		return OutboxItem{}, err
	}
	return it, nil
}

// outboxRaw loads the message of one outbox entry.
func (s *Store) outboxRaw(ctx context.Context, id string) ([]byte, error) {
	var raw []byte
	err := s.readDB().QueryRowContext(ctx, `SELECT raw_eml FROM outbox WHERE id = ?`, id).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, fmt.Errorf("not_found: Postausgang-Eintrag %q", id)
	}
	return raw, err
}

// RescheduleOutbox moves a scheduled entry's time to at (send now: at = now), if it still has the
// status the caller saw: one being sent, or that may have arrived meanwhile, is left alone.
func (s *Store) RescheduleOutbox(ctx context.Context, id string, at int64, status string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE outbox SET scheduled_at = ?, next_retry_at = ?, held_at = 0 WHERE id = ? AND scheduled_at > 0 AND status = ? AND status != 'sending'`, at, at, id, status)
	return err
}

// ReclaimOutbox takes an undo entry out of the outbox, unless it is on its way (or may have
// arrived) already. It and ClaimOutboxItem decide on the same row, so exactly one of them wins.
func (s *Store) ReclaimOutbox(ctx context.Context, id string) (bool, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer func() { _ = tx.Rollback() }()
	var idemKey string
	err = tx.QueryRowContext(ctx, `DELETE FROM outbox WHERE id = ? AND undo = 1 AND status IN ('queued', 'failed') RETURNING idem_key`, id).Scan(&idemKey)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if idemKey != "" {
		if _, err := tx.ExecContext(ctx, `DELETE FROM idempotency_keys WHERE key = ?`, idemKey); err != nil {
			return false, err
		}
	}
	return true, tx.Commit()
}

// HoldOutbox stops the countdowns of all undo entries, or lets them run on with the time they
// had left.
func (s *Store) HoldOutbox(ctx context.Context, hold bool, now int64) error {
	query := `UPDATE outbox SET held_at = ?1 WHERE undo = 1 AND held_at = 0 AND status = 'queued' AND attempts = 0`
	if !hold {
		query = `UPDATE outbox SET scheduled_at = scheduled_at + max(0, ?1 - held_at), next_retry_at = scheduled_at + max(0, ?1 - held_at), held_at = 0 WHERE held_at > 0`
	}
	_, err := s.db.ExecContext(ctx, query, now)
	return err
}

// nextUndoAt is when the next undo countdown ends, 0 for none. It is in the past for a mail whose
// countdown ended while another one was being sent.
func (s *Store) nextUndoAt(ctx context.Context) int64 {
	var at sql.NullInt64
	_ = s.db.QueryRowContext(ctx, `SELECT MIN(scheduled_at) FROM outbox WHERE undo = 1 AND held_at = 0 AND status = 'queued' AND attempts = 0`).Scan(&at)
	return at.Int64
}

func (s *Store) DeleteOutbox(ctx context.Context, id string) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM outbox WHERE id = ?`, id)
	return err
}

func (s *Store) UpdateOutboxRetry(ctx context.Context, id string, attempts int, lastErr string, nextRetryAt int64) error {
	return s.UpdateOutboxStatus(ctx, id, attempts, "queued", lastErr, nextRetryAt)
}

func (s *Store) UpdateOutboxStatus(ctx context.Context, id string, attempts int, status, lastErr string, nextRetryAt int64) error {
	if status == "" {
		status = OutboxStatusQueued
	}
	_, err := s.db.ExecContext(ctx, `UPDATE outbox SET attempts = ?, status = ?, last_error = ?, next_retry_at = ? WHERE id = ?`, attempts, status, lastErr, nextRetryAt, id)
	return err
}

// ClaimOutboxItem atomically transitions an outbox row from one of allowedStatuses to 'sending'
// and returns true only if this caller won the claim (RowsAffected == 1). A held entry, or one
// whose time has not come, is never claimed.
func (s *Store) ClaimOutboxItem(ctx context.Context, id string, allowedStatuses ...string) (bool, error) {
	if len(allowedStatuses) == 0 {
		allowedStatuses = []string{OutboxStatusQueued}
	}
	placeholders := make([]string, len(allowedStatuses))
	args := make([]any, 0, len(allowedStatuses)+3)
	args = append(args, OutboxStatusSending, id)
	for i, st := range allowedStatuses {
		placeholders[i] = "?"
		args = append(args, st)
	}
	args = append(args, time.Now().Unix())
	query := fmt.Sprintf(`UPDATE outbox SET status = ? WHERE id = ? AND status IN (%s) AND held_at = 0 AND scheduled_at <= ?`, strings.Join(placeholders, ","))
	res, err := s.db.ExecContext(ctx, query, args...)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return false, err
	}
	return n == 1, nil
}

// RecoverInterruptedOutbox marks any rows left in 'sending' from a previous interrupted run as
// 'outcome_unknown' so they are never automatically resent after restart. Countdowns the last run
// left held, waiting for an answer, end: their mails go out.
func (s *Store) RecoverInterruptedOutbox(ctx context.Context) (int64, error) {
	if _, err := s.db.ExecContext(ctx, `UPDATE outbox SET held_at = 0 WHERE held_at > 0`); err != nil {
		return 0, err
	}
	res, err := s.db.ExecContext(ctx, `
		UPDATE outbox
		SET status = ?,
		    last_error = CASE WHEN last_error = '' THEN 'delivery outcome unknown after restart' ELSE last_error END
		WHERE status = ?`,
		OutboxStatusOutcomeUnknown, OutboxStatusSending,
	)
	if err != nil {
		return 0, err
	}
	n, _ := res.RowsAffected()
	return n, nil
}

// isTransientNetworkError distinguishes offline/DNS/timeout dial errors (safe to queue in Outbox)
// from permanent auth/recipient rejections and DATA-phase outcome-unknown errors.
func isTransientNetworkError(err error) bool {
	if err == nil || IsSMTPOutcomeUnknown(err) {
		return false
	}
	var netErr net.Error
	if errors.As(err, &netErr) {
		return true
	}
	low := strings.ToLower(err.Error())
	for _, kw := range []string{"no such host", "network is unreachable", "connection refused", "i/o timeout", "dial tcp", "temporary failure", "eof"} {
		if strings.Contains(low, kw) {
			return true
		}
	}
	return false
}

func isPermanentSMTPError(err error) bool {
	if err == nil {
		return false
	}
	low := strings.ToLower(err.Error())
	for _, kw := range []string{
		"535 ", "535-", "550 ", "550-", "551 ", "552 ", "553 ", "554 ",
		"authentication failed", "auth failed", "invalid address", "recipient rejected",
		"relay access denied", "sender rejected",
	} {
		if strings.Contains(low, kw) {
			return true
		}
	}
	return false
}

// FlushOutbox attempts to transmit all due queued emails in the local Offline Outbox.
func (e *Engine) FlushOutbox(ctx context.Context) (sent int, remaining int) {
	return e.flushOutbox(ctx, false, nil)
}

// FlushOutboxNow immediately attempts transmission of all queued/failed items in the Offline
// Outbox. Mails scheduled for later keep waiting for their time.
func (e *Engine) FlushOutboxNow(ctx context.Context) (sent int, remaining int) {
	return e.flushOutbox(ctx, true, nil)
}

// SendOutboxNow sends one outbox entry at once – a scheduled one before its time, too. With
// firstTry only one that was never tried: what became of the others needs a look first.
func (e *Engine) SendOutboxNow(ctx context.Context, id string, firstTry bool) error {
	it, err := e.store.GetOutbox(ctx, id)
	if err != nil {
		return err
	}
	if it.Status == OutboxStatusSending || (firstTry && (it.Status != OutboxStatusQueued || it.Attempts > 0)) {
		return fmt.Errorf("wird schon gesendet")
	}
	if it.ScheduledAt > 0 {
		if err := e.store.RescheduleOutbox(ctx, id, time.Now().Unix(), it.Status); err != nil {
			return err
		}
	}
	e.flushOutbox(ctx, true, &it)
	if after, gerr := e.store.GetOutbox(ctx, id); gerr == nil {
		if after.LastError != "" {
			return errors.New(after.LastError)
		}
		return fmt.Errorf("nicht gesendet")
	}
	return nil
}

// UnscheduleOutbox takes a mail out of the outbox and puts it back into the account's Drafts
// folder (with its Bcc recipients, which the mail as sent leaves out).
func (e *Engine) UnscheduleOutbox(ctx context.Context, id string) error {
	// Under the flush lock: a flush sending this very mail finishes first and removes it (the
	// lookup below then fails), and no flush can send it while it moves to Drafts.
	e.outboxMu.Lock()
	defer e.outboxMu.Unlock()
	it, err := e.store.GetOutbox(ctx, id)
	if err != nil {
		return err
	}
	acc, ok := e.findAccount(it.AccountID)
	if !ok {
		return fmt.Errorf("not_found: Konto %q", it.AccountID)
	}
	draftsPath := "Drafts"
	draftsFolderID := FolderID(acc.ID, draftsPath)
	if f, ok := e.store.FindFolderByType(ctx, acc.ID, "drafts"); ok {
		draftsPath, draftsFolderID = f.Path, f.ID
	}
	raw := withBccHeader(it.RawEML, it.Recipients)
	parsed, _ := ParseRawMessage(raw)
	uid, err := e.appendMessageIMAP(ctx, acc, draftsPath, raw, []imap.Flag{imap.FlagDraft, imap.FlagSeen}, parsed.MessageID)
	if err != nil {
		return err
	}
	if uid > 0 {
		now := time.Now().UTC()
		sm := StoredMessage{
			ID: MessageStoreID(acc.ID, draftsPath, uid), AccountID: acc.ID, FolderID: draftsFolderID, FolderPath: draftsPath,
			UID: uid, MessageID: parsed.MessageID, DateISO: now.Format(time.RFC3339), DateUnix: now.Unix(), Read: true, Size: int64(len(raw)),
		}
		mergeParsedIntoStored(&sm, raw)
		_ = e.store.UpsertMessage(ctx, sm)
	}
	if err := e.store.DeleteOutbox(ctx, id); err != nil {
		return err
	}
	if it.DraftMessageID != "" { // the draft it was sent from is the older copy
		e.deleteDraftIfExists(ctx, acc.ID, it.DraftMessageID)
	}
	e.emitOutboxChanged()
	e.emitMailSync(acc.ID)
	return nil
}

// outboxDue reports whether flushing (force: "send all now") tries item now.
// Rows in 'sending' or 'outcome_unknown' are never eligible for automatic or bulk sends.
func outboxDue(it OutboxItem, now int64, force bool) bool {
	if it.ScheduledAt > now || it.HeldAt > 0 {
		return false // "send later" and undo countdowns wait for their time
	}
	if it.Status == OutboxStatusSending || it.Status == OutboxStatusOutcomeUnknown {
		return false
	}
	if force {
		return true
	}
	return it.Status != OutboxStatusFailed && (it.NextRetryAt <= now || it.Attempts == 0)
}

// withDateHeader sets the Date header of raw to t: a mail sent later carries the time it went
// out, not the time it was written. The header is outside any signed or encrypted part.
func withDateHeader(raw []byte, t time.Time) []byte {
	return replaceHeader(raw, "Date", t.Format(time.RFC1123Z))
}

// withBccHeader adds a Bcc header naming the recipients that are neither in To nor Cc (raw as
// sent has none), so a draft made from it keeps them.
func withBccHeader(raw []byte, recipients []string) []byte {
	parsed, err := ParseRawMessage(raw)
	if err != nil {
		return raw
	}
	shown := map[string]bool{}
	for _, a := range ExtractAddresses(parsed.To, parsed.CC) {
		shown[strings.ToLower(a)] = true
	}
	var bcc []string
	for _, r := range recipients {
		if !shown[strings.ToLower(strings.TrimSpace(r))] {
			bcc = append(bcc, strings.TrimSpace(r))
		}
	}
	if len(bcc) == 0 {
		return raw
	}
	return replaceHeader(raw, "Bcc", strings.Join(bcc, ", "))
}

// replaceHeader sets header name in raw's header block to value (added in front when absent);
// folded continuation lines of the old value go with it.
func replaceHeader(raw []byte, name, value string) []byte {
	s := string(raw)
	end := strings.Index(s, "\r\n\r\n")
	nl := "\r\n"
	if end < 0 {
		end = strings.Index(s, "\n\n")
		nl = "\n"
	}
	if end < 0 {
		return raw
	}
	lines := strings.Split(s[:end], nl)
	out := make([]string, 0, len(lines)+1)
	prefix := strings.ToLower(name) + ":"
	replaced, skipping := false, false
	for _, ln := range lines {
		if skipping && (strings.HasPrefix(ln, " ") || strings.HasPrefix(ln, "\t")) {
			continue
		}
		skipping = false
		if strings.HasPrefix(strings.ToLower(ln), prefix) {
			skipping = true
			if !replaced {
				out = append(out, name+": "+value)
				replaced = true
			}
			continue
		}
		out = append(out, ln)
	}
	if !replaced {
		out = append([]string{name + ": " + value}, out...)
	}
	return []byte(strings.Join(out, nl) + s[end:])
}

// ListOutbox returns all queued and failed outgoing messages in the local Outbox.
func (e *Engine) ListOutbox(ctx context.Context) ([]OutboxItem, error) {
	return e.store.ListOutbox(ctx)
}

// DeleteOutbox deletes a pending or failed entry from the local Outbox.
func (e *Engine) DeleteOutbox(ctx context.Context, id string) error {
	e.outboxMu.Lock() // not while a flush is sending it
	defer e.outboxMu.Unlock()
	err := e.store.DeleteOutbox(ctx, id)
	if err == nil {
		e.emitOutboxChanged()
	}
	return err
}

// flushOutbox sends the due entries (only: just that one, as the caller saw it). One flush at a
// time, so the periodic loop and "send now" never send the same mail twice.
func (e *Engine) flushOutbox(ctx context.Context, force bool, only *OutboxItem) (sent int, remaining int) {
	e.outboxMu.Lock()
	defer e.outboxMu.Unlock()
	release, err := e.holdForSend(ctx)
	if err != nil {
		// Nothing was sent, but what waits still does: the caller must not report an empty outbox.
		rctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		waiting, _ := e.store.ListOutbox(rctx)
		return 0, len(waiting)
	}
	defer release()
	items, err := e.store.ListOutbox(ctx)
	if err != nil || len(items) == 0 {
		return 0, 0
	}
	if e.loadConfig().Mailbox.ReadOnly {
		return 0, len(items)
	}
	now := time.Now().Unix()
	changed := false
	for _, it := range items {
		if ctx.Err() != nil {
			remaining++
			continue
		}
		if only != nil && it.ID != only.ID {
			continue
		}
		if only == nil {
			if !outboxDue(it, now, force) {
				remaining++
				continue
			}
		} else {
			// SendOutboxNow can also retry 'failed' and 'outcome_unknown', but only when that is
			// what the user saw: while it waited for the lock, another flush may have tried this
			// very mail, and it may have arrived.
			triedSince := it.Status != OutboxStatusQueued && (it.Status != only.Status || it.Attempts != only.Attempts)
			if triedSince || it.Status == OutboxStatusSending || it.ScheduledAt > now || it.HeldAt > 0 {
				remaining++
				continue
			}
		}

		allowed := []string{OutboxStatusQueued}
		if only != nil {
			allowed = []string{it.Status}
		} else if force {
			allowed = []string{OutboxStatusQueued, OutboxStatusFailed}
		}
		claimed, cerr := e.store.ClaimOutboxItem(ctx, it.ID, allowed...)
		if cerr != nil || !claimed {
			remaining++
			continue
		}

		// The list carries no message: load just this one, now that it is ours to send.
		raw, rerr := e.store.outboxRaw(ctx, it.ID)
		if rerr != nil {
			// Give the claim back (not sent); a missing row means it was deleted meanwhile.
			postCtx, postCancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
			_ = e.store.UpdateOutboxStatus(postCtx, it.ID, it.Attempts, it.Status, it.LastError, it.NextRetryAt)
			postCancel()
			remaining++
			continue
		}
		it.RawEML = raw
		if it.ScheduledAt > 0 {
			it.RawEML = withDateHeader(it.RawEML, time.Now())
		}
		acc, ok := e.findAccount(it.AccountID)
		if !ok {
			postCtx, postCancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
			_ = e.store.UpdateOutboxStatus(postCtx, it.ID, it.Attempts+1, OutboxStatusFailed, "Konto nicht mehr vorhanden", now+3600)
			postCancel()
			e.emitOutboxResult(it, OutboxStatusFailed, "Konto nicht mehr vorhanden", false)
			changed = true
			remaining++
			continue
		}
		pass, perr := e.accountPasswordCtx(ctx, acc.ID)
		if perr != nil {
			postCtx, postCancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
			_ = e.store.UpdateOutboxStatus(postCtx, it.ID, it.Attempts+1, OutboxStatusFailed, fmt.Sprintf("Kein Passwort für %s", acc.Email), now+3600)
			postCancel()
			e.emitOutboxResult(it, OutboxStatusFailed, fmt.Sprintf("Kein Passwort für %s", acc.Email), false)
			changed = true
			remaining++
			continue
		}
		if serr := SendSMTP(ctx, acc, pass, it.FromEmail, it.Recipients, it.RawEML); serr != nil {
			attempts := it.Attempts + 1
			status := OutboxStatusQueued
			if IsSMTPOutcomeUnknown(serr) {
				status = OutboxStatusOutcomeUnknown
			} else if isPermanentSMTPError(serr) || attempts >= 8 {
				status = OutboxStatusFailed
			}
			backoff := int64(min(3600, 30*(1<<min(attempts, 7))))
			postCtx, postCancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
			_ = e.store.UpdateOutboxStatus(postCtx, it.ID, attempts, status, serr.Error(), now+backoff)
			postCancel()
			e.emitOutboxResult(it, status, serr.Error(), false)
			changed = true
			remaining++
			continue
		}
		// Post-SMTP bookkeeping runs on a detached short-timeout context so app quit,
		// SIGTERM, or a background task deadline right after SMTP 250 OK cannot leave
		// the outbox row behind and cause duplicate deliveries.
		postCtx, postCancel := context.WithTimeout(context.WithoutCancel(ctx), 15*time.Second)
		copyErr := e.appendToSentFolder(postCtx, acc, it.RawEML, "")
		if it.DraftMessageID != "" {
			e.deleteDraftIfExists(postCtx, acc.ID, it.DraftMessageID)
		}
		_ = e.store.DeleteOutbox(postCtx, it.ID)
		if it.Undo { // others were logged when they were queued
			parsed, _ := ParseRawMessage(it.RawEML)
			e.logActivity(postCtx, ActivityEntry{Kind: ActivitySend, AccountID: acc.ID, MessageID: parsed.MessageID, Subject: it.Subject, Peer: strings.Join(parsed.To, ", ")})
		}
		postCancel()
		e.archiveAnswered(it.ArchiveID, it.RawEML) // before the app hears of it, and may close
		e.emitOutboxResult(it, outboxResultSent, "", copyErr != nil)
		sent++
		changed = true
		e.emitMailSync(acc.ID)
	}
	if changed {
		e.emitOutboxChanged()
	}
	return sent, remaining
}

// ReclaimOutbox takes a mail sent with an undo countdown back and reports whether it was still
// there to take: false means it is being sent or was sent.
func (e *Engine) ReclaimOutbox(ctx context.Context, id string) (bool, error) {
	ok, err := e.store.ReclaimOutbox(ctx, id) // no outboxMu: a slow send of another mail must not eat the countdown
	if ok {
		e.emitOutboxChanged()
	}
	return ok, err
}

// HoldOutbox stops all undo countdowns (hold), or lets them run on.
func (e *Engine) HoldOutbox(ctx context.Context, hold bool) error {
	if err := e.store.HoldOutbox(ctx, hold, time.Now().Unix()); err != nil {
		return err
	}
	e.emitOutboxChanged()
	e.wakeOutbox()
	return nil
}

const outboxResultSent = "sent"

// emitOutboxResult tells the app how the first try to send a mail after its undo countdown went.
func (e *Engine) emitOutboxResult(it OutboxItem, status, errText string, copyFailed bool) {
	if e.events == nil || !it.Undo || it.Attempts > 0 {
		return
	}
	e.events.Publish("outbox.result", backend.OutboxResult{ID: it.ID, Subject: it.Subject, Status: status, Error: errText, SentCopyFailed: copyFailed})
}
