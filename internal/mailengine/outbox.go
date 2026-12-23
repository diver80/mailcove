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
	} {
		_, _ = s.db.Exec(ddl)
	}
	return nil
}

func (s *Store) EnqueueOutbox(ctx context.Context, item OutboxItem) error {
	if err := s.ensureOutboxTable(); err != nil {
		return err
	}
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
		`INSERT OR REPLACE INTO outbox (id, account_id, from_email, recipients_json, subject, draft_message_id, status, raw_eml, attempts, last_error, created_at, next_retry_at, scheduled_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		item.ID, item.AccountID, item.FromEmail, string(rcptJSON), item.Subject, item.DraftMessageID, item.Status, item.RawEML,
		item.Attempts, item.LastError, item.CreatedAt, item.NextRetryAt, item.ScheduledAt,
	)
	return err
}

// ListOutbox returns every entry without its message (RawEML is nil): the 30 s flush loop and
// the outbox list only need the metadata, and loading every queued blob each time added up to
// hundreds of MB with a few large attachments. GetOutbox / outboxRaw load one message.
func (s *Store) ListOutbox(ctx context.Context) ([]OutboxItem, error) {
	if err := s.ensureOutboxTable(); err != nil {
		return nil, err
	}
	rows, err := s.db.QueryContext(ctx, `SELECT `+outboxMetaCols+` FROM outbox ORDER BY created_at ASC`)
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

const outboxMetaCols = `id, account_id, from_email, recipients_json, subject, draft_message_id, status, attempts, last_error, created_at, next_retry_at, scheduled_at`

func scanOutboxMeta(row interface{ Scan(dest ...any) error }) (OutboxItem, error) {
	var it OutboxItem
	var rcptJSON string
	if err := row.Scan(&it.ID, &it.AccountID, &it.FromEmail, &rcptJSON, &it.Subject, &it.DraftMessageID, &it.Status, &it.Attempts, &it.LastError, &it.CreatedAt, &it.NextRetryAt, &it.ScheduledAt); err != nil {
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
	if err := s.ensureOutboxTable(); err != nil {
		return 0, err
	}
	var n int
	err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM outbox`).Scan(&n)
	return n, err
}

// GetOutbox returns one outbox entry with its message.
func (s *Store) GetOutbox(ctx context.Context, id string) (OutboxItem, error) {
	if err := s.ensureOutboxTable(); err != nil {
		return OutboxItem{}, err
	}
	it, err := scanOutboxMeta(s.db.QueryRowContext(ctx, `SELECT `+outboxMetaCols+` FROM outbox WHERE id = ?`, id))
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
	err := s.db.QueryRowContext(ctx, `SELECT raw_eml FROM outbox WHERE id = ?`, id).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, fmt.Errorf("not_found: Postausgang-Eintrag %q", id)
	}
	return raw, err
}

// RescheduleOutbox moves a scheduled entry's time to at (send now: at = now) and lets it be
// tried at once.
func (s *Store) RescheduleOutbox(ctx context.Context, id string, at int64) error {
	if err := s.ensureOutboxTable(); err != nil {
		return err
	}
	_, err := s.db.ExecContext(ctx, `UPDATE outbox SET scheduled_at = ?, next_retry_at = ?, status = 'queued' WHERE id = ? AND scheduled_at > 0`, at, at, id)
	return err
}

func (s *Store) DeleteOutbox(ctx context.Context, id string) error {
	if err := s.ensureOutboxTable(); err != nil {
		return err
	}
	_, err := s.db.ExecContext(ctx, `DELETE FROM outbox WHERE id = ?`, id)
	return err
}

func (s *Store) UpdateOutboxRetry(ctx context.Context, id string, attempts int, lastErr string, nextRetryAt int64) error {
	return s.UpdateOutboxStatus(ctx, id, attempts, "queued", lastErr, nextRetryAt)
}

func (s *Store) UpdateOutboxStatus(ctx context.Context, id string, attempts int, status, lastErr string, nextRetryAt int64) error {
	if err := s.ensureOutboxTable(); err != nil {
		return err
	}
	if status == "" {
		status = OutboxStatusQueued
	}
	_, err := s.db.ExecContext(ctx, `UPDATE outbox SET attempts = ?, status = ?, last_error = ?, next_retry_at = ? WHERE id = ?`, attempts, status, lastErr, nextRetryAt, id)
	return err
}

// ClaimOutboxItem atomically transitions an outbox row from one of allowedStatuses to 'sending'
// and returns true only if this caller won the claim (RowsAffected == 1).
func (s *Store) ClaimOutboxItem(ctx context.Context, id string, allowedStatuses ...string) (bool, error) {
	if err := s.ensureOutboxTable(); err != nil {
		return false, err
	}
	if len(allowedStatuses) == 0 {
		allowedStatuses = []string{OutboxStatusQueued}
	}
	placeholders := make([]string, len(allowedStatuses))
	args := make([]any, 0, len(allowedStatuses)+2)
	args = append(args, OutboxStatusSending, id)
	for i, st := range allowedStatuses {
		placeholders[i] = "?"
		args = append(args, st)
	}
	query := fmt.Sprintf(`UPDATE outbox SET status = ? WHERE id = ? AND status IN (%s)`, strings.Join(placeholders, ","))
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
// 'outcome_unknown' so they are never automatically resent after restart.
func (s *Store) RecoverInterruptedOutbox(ctx context.Context) (int64, error) {
	if err := s.ensureOutboxTable(); err != nil {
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
	return e.flushOutbox(ctx, false, "")
}

// FlushOutboxNow immediately attempts transmission of all queued/failed items in the Offline
// Outbox. Mails scheduled for later keep waiting for their time.
func (e *Engine) FlushOutboxNow(ctx context.Context) (sent int, remaining int) {
	return e.flushOutbox(ctx, true, "")
}

// SendOutboxNow sends one outbox entry at once – a scheduled one before its time, too.
func (e *Engine) SendOutboxNow(ctx context.Context, id string) error {
	it, err := e.store.GetOutbox(ctx, id)
	if err != nil {
		return err
	}
	if it.ScheduledAt > 0 {
		if err := e.store.RescheduleOutbox(ctx, id, time.Now().Unix()); err != nil {
			return err
		}
	}
	e.flushOutbox(ctx, true, id)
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
	e.emitOutboxChanged()
	e.emitMailSync(acc.ID)
	return nil
}

// outboxDue reports whether flushing (force: "send all now") tries item now.
// Rows in 'sending' or 'outcome_unknown' are never eligible for automatic or bulk sends.
func outboxDue(it OutboxItem, now int64, force bool) bool {
	if it.ScheduledAt > now {
		return false // "send later" waits for its time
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

// flushOutbox sends the due entries (only: just that one). One flush at a time, so the
// periodic loop and "send now" never send the same mail twice.
func (e *Engine) flushOutbox(ctx context.Context, force bool, only string) (sent int, remaining int) {
	e.outboxMu.Lock()
	defer e.outboxMu.Unlock()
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
		if only != "" && it.ID != only {
			continue
		}
		if only == "" {
			if !outboxDue(it, now, force) {
				remaining++
				continue
			}
		} else {
			// Explicit per-item SendOutboxNow can retry 'queued', 'failed', or 'outcome_unknown',
			// but never an item actively in 'sending'.
			if it.Status == OutboxStatusSending || it.ScheduledAt > now {
				remaining++
				continue
			}
		}

		allowed := []string{OutboxStatusQueued}
		if only != "" {
			allowed = []string{OutboxStatusQueued, OutboxStatusFailed, OutboxStatusOutcomeUnknown}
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
			changed = true
			remaining++
			continue
		}
		pass, perr := e.accountPasswordCtx(ctx, acc.ID)
		if perr != nil {
			postCtx, postCancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
			_ = e.store.UpdateOutboxStatus(postCtx, it.ID, it.Attempts+1, OutboxStatusFailed, fmt.Sprintf("Kein Passwort für %s", acc.Email), now+3600)
			postCancel()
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
			changed = true
			remaining++
			continue
		}
		// Post-SMTP bookkeeping runs on a detached short-timeout context so app quit,
		// SIGTERM, or a background task deadline right after SMTP 250 OK cannot leave
		// the outbox row behind and cause duplicate deliveries.
		postCtx, postCancel := context.WithTimeout(context.WithoutCancel(ctx), 15*time.Second)
		_ = e.appendToSentFolder(postCtx, acc, it.RawEML, "")
		if it.DraftMessageID != "" {
			e.deleteDraftIfExists(postCtx, acc.ID, it.DraftMessageID)
		}
		_ = e.store.DeleteOutbox(postCtx, it.ID)
		postCancel()
		sent++
		changed = true
		e.emitMailSync(acc.ID)
	}
	if changed {
		e.emitOutboxChanged()
	}
	return sent, remaining
}

// QueueComposeOutbox builds (and signs/encrypts when requested) a compose message locally and
// persists it into the local SQLite outbox using a detached context, without attempting SMTP.
// Used on app quit and mobile suspend so pending Undo-Send mails (including encrypted ones) are
// never lost or uploaded as unencrypted IMAP drafts.
func (e *Engine) QueueComposeOutbox(ctx context.Context, req backend.ComposeRequest) (string, error) {
	qCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 15*time.Second)
	defer cancel()

	idemKey := ""
	if strings.TrimSpace(req.IdempotencyKey) != "" {
		idemKey = "send:" + strings.TrimSpace(req.IdempotencyKey)
		if prev, ok := e.store.GetIdempotency(qCtx, idemKey); ok {
			res := backend.ParseComposeResult(prev)
			return res.OutboxID, nil
		}
	}
	acc, err := e.pickOutgoingAccount(req.AccountID)
	if err != nil {
		return "", err
	}
	if bad := InvalidAddresses(req.To, req.CC, req.BCC); len(bad) > 0 {
		return "", fmt.Errorf("invalid_argument: keine gültige E-Mail-Adresse: %s", strings.Join(bad, ", "))
	}
	recipients := ExtractAddresses(req.To, req.CC, req.BCC)
	if len(recipients) == 0 {
		return "", fmt.Errorf("invalid_argument: bitte mindestens einen Empfänger angeben")
	}
	fromEmail, msgID, raw, compSec, err := e.buildComposeRaw(qCtx, acc, req, false)
	if err != nil {
		return "", err
	}
	obID := "ob-" + randomHex(8)
	now := time.Now().Unix()
	if err := e.store.EnqueueOutbox(qCtx, OutboxItem{
		ID:             obID,
		AccountID:      acc.ID,
		FromEmail:      fromEmail,
		Recipients:     recipients,
		Subject:        req.Subject,
		DraftMessageID: req.DraftMessageID,
		Status:         OutboxStatusQueued,
		RawEML:         raw,
		CreatedAt:      now,
		NextRetryAt:    now,
	}); err != nil {
		return "", err
	}
	act := ActivityEntry{
		Kind:      ActivitySend,
		AccountID: acc.ID,
		MessageID: msgID,
		Subject:   req.Subject,
		Peer:      strings.Join(req.To, ", "),
		Target:    "outbox",
	}
	e.logActivity(qCtx, act)
	e.emitOutboxChanged()
	if idemKey != "" {
		resPayload := map[string]any{"ok": true, "queued": true, "outboxId": obID, "messageId": msgID}
		if compSec != nil {
			resPayload["security"] = compSec
		}
		if res, merr := marshalJSON(resPayload); merr == nil {
			e.store.PutIdempotency(qCtx, idemKey, res)
		}
	}
	return obID, nil
}
