package mailengine

import (
	"context"
	"fmt"
	"strings"
	"time"
)

// SetMessageSnooze stores a snooze wake timestamp (Unix seconds) on a message; 0 unsnoozes.
func (s *Store) SetMessageSnooze(ctx context.Context, msgID string, untilUnix int64) error {
	res, err := s.db.ExecContext(ctx, `UPDATE messages SET snoozed_until=? WHERE id=?`, max(int64(0), untilUnix), msgID)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return fmt.Errorf("not_found: message %q", msgID)
	}
	return nil
}

// CountSnoozed returns the number of messages currently snoozed past nowUnix.
func (s *Store) CountSnoozed(ctx context.Context, accountID string, nowUnix int64) int {
	if nowUnix <= 0 {
		nowUnix = time.Now().Unix()
	}
	var count int
	if strings.TrimSpace(accountID) != "" {
		_ = s.readDB().QueryRowContext(ctx,
			`SELECT COUNT(*) FROM messages m LEFT JOIN folders f ON f.id = m.folder_id
			 WHERE m.account_id=? AND m.snoozed_until > ? AND COALESCE(f.type, '') NOT IN ('trash', 'junk')`,
			accountID, nowUnix).Scan(&count)
		return count
	}
	_ = s.readDB().QueryRowContext(ctx,
		`SELECT COUNT(*) FROM messages m LEFT JOIN folders f ON f.id = m.folder_id
		 WHERE m.snoozed_until > ? AND COALESCE(f.type, '') NOT IN ('trash', 'junk')`,
		nowUnix).Scan(&count)
	return count
}

// WakeExpiredSnoozed finds messages whose snooze timer has expired, resets snoozed_until=0 and
// marks them unread so previously read snoozed mails resurface reliably in Focus.
func (s *Store) WakeExpiredSnoozed(ctx context.Context, nowUnix int64) ([]StoredMessage, error) {
	woke, _, err := s.wakeExpiredSnoozed(ctx, nowUnix)
	return woke, err
}

func (s *Store) wakeExpiredSnoozed(ctx context.Context, nowUnix int64) ([]StoredMessage, map[string]bool, error) {
	if nowUnix <= 0 {
		nowUnix = time.Now().Unix()
	}
	rows, err := s.db.QueryContext(ctx, `
		SELECT m.id, m.account_id, m.folder_id, m.folder_path, m.uid, m.message_id, m.thread_id, m.in_reply_to, m.references_hdr,
		       m.subject, m.from_addr, m.to_json, m.cc_json, m.date_iso, m.date_unix, m.read, m.flagged, m.size,
		       '', '', m.body_fetched, CASE WHEN m.attachments_json IS NOT NULL AND m.attachments_json != '' AND m.attachments_json != '[]' THEN '[{"name":""}]' ELSE '[]' END, '{}', NULL, m.has_ics, '', m.snippet, m.snoozed_until
		FROM messages m LEFT JOIN folders f ON f.id = m.folder_id
		WHERE m.snoozed_until > 0 AND m.snoozed_until <= ? AND COALESCE(f.type, '') NOT IN ('trash', 'junk')`,
		nowUnix)
	if err != nil {
		return nil, nil, err
	}
	var woke []StoredMessage
	for rows.Next() {
		m, serr := scanStoredMessage(rows)
		if serr != nil {
			_ = rows.Close()
			return nil, nil, serr
		}
		woke = append(woke, m)
	}
	if err := rows.Close(); err != nil {
		return nil, nil, err
	}
	if err := rows.Err(); err != nil || len(woke) == 0 {
		return woke, nil, err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, nil, err
	}
	defer tx.Rollback()
	wasRead := make(map[string]bool, len(woke))
	actuallyWoke := make([]StoredMessage, 0, len(woke))
	for i := range woke {
		res, err := tx.ExecContext(ctx, `UPDATE messages SET snoozed_until=0, read=0 WHERE id=? AND snoozed_until > 0 AND snoozed_until <= ?`, woke[i].ID, nowUnix)
		if err != nil {
			return nil, nil, err
		}
		n, _ := res.RowsAffected()
		if n <= 0 {
			continue
		}
		if woke[i].Read {
			wasRead[woke[i].ID] = true
		}
		woke[i].SnoozedUntil = 0
		woke[i].Read = false
		actuallyWoke = append(actuallyWoke, woke[i])
	}
	if err := tx.Commit(); err != nil {
		return nil, nil, err
	}
	return actuallyWoke, wasRead, nil
}

// ListWaitingReplyMessages returns recent Sent messages (aged between minAge and maxAge)
// whose thread has no newer reply or follow-up (100% local SQLite, zero AI tokens).
func (s *Store) ListWaitingReplyMessages(ctx context.Context, accountID string, ownEmails []string, minAge, maxAge time.Duration) ([]StoredMessage, error) {
	now := time.Now()
	maxDate := now.Add(-minAge).Unix()
	minDate := now.Add(-maxAge).Unix()
	if maxDate <= minDate {
		return nil, nil
	}
	var where []string
	var args []any
	where = append(where, `(f.type = 'sent' OR lower(m.folder_path) IN ('sent', 'gesendet', 'sent items', 'sent messages', 'sent mail', 'gesendete', 'gesendete objekte', 'gesendete elemente'))`)
	where = append(where, `m.thread_id != ''`)
	where = append(where, `m.date_unix >= ? AND m.date_unix <= ?`)
	args = append(args, minDate, maxDate)
	if strings.TrimSpace(accountID) != "" {
		where = append(where, `m.account_id = ?`)
		args = append(args, accountID)
	}
	// No newer message exists in the same thread (excluding trash/drafts) after this sent mail.
	where = append(where, `NOT EXISTS (
		SELECT 1 FROM messages r LEFT JOIN folders rf ON rf.id = r.folder_id
		WHERE r.thread_id = m.thread_id
		  AND r.date_unix > m.date_unix
		  AND COALESCE(rf.type, '') NOT IN ('trash', 'drafts')
	)`)

	query := `
		SELECT m.id, m.account_id, m.folder_id, m.folder_path, m.uid, m.message_id, m.thread_id, m.in_reply_to, m.references_hdr,
		       m.subject, m.from_addr, m.to_json, m.cc_json, m.date_iso, m.date_unix, m.read, m.flagged, m.size,
		       '', '', m.body_fetched, CASE WHEN m.attachments_json IS NOT NULL AND m.attachments_json != '' AND m.attachments_json != '[]' THEN '[{"name":""}]' ELSE '[]' END, '{}', NULL, m.has_ics, '', m.snippet, m.snoozed_until
		FROM messages m LEFT JOIN folders f ON f.id = m.folder_id
		WHERE ` + strings.Join(where, " AND ") + `
		ORDER BY m.date_unix DESC LIMIT 250`
	rows, err := s.readDB().QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	ownSet := make(map[string]bool, len(ownEmails))
	for _, em := range ownEmails {
		if k := strings.ToLower(strings.TrimSpace(em)); k != "" {
			ownSet[k] = true
		}
	}
	seenThreads := map[string]bool{}
	var out []StoredMessage
	for rows.Next() {
		m, serr := scanStoredMessage(rows)
		if serr != nil {
			return nil, serr
		}
		if seenThreads[m.ThreadID] {
			continue
		}
		// Skip self-only notes or mails without external recipients (To or CC).
		hasExternal := false
		for _, list := range [][]string{m.To, m.CC} {
			for _, r := range list {
				if addr := parseStoreEmail(r); addr != "" && !ownSet[addr] {
					hasExternal = true
					break
				}
			}
			if hasExternal {
				break
			}
		}
		if !hasExternal {
			continue
		}
		seenThreads[m.ThreadID] = true
		out = append(out, m)
		if len(out) >= 100 {
			break
		}
	}
	return out, rows.Err()
}
