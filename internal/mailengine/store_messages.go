package mailengine

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"maps"
	"strings"
)

func (s *Store) UpdateMessageFlagsByUID(ctx context.Context, folderID string, uid uint32, read, flagged bool) error {
	_, err := s.db.ExecContext(ctx, `UPDATE messages SET read=?, flagged=? WHERE folder_id=? AND uid=? AND id NOT IN (SELECT id FROM pending_actions)`, boolInt(read), boolInt(flagged), folderID, uid)
	return err
}

func (s *Store) UpsertMessage(ctx context.Context, m StoredMessage) error {
	if m.ID == "" {
		m.ID = MessageStoreID(m.AccountID, m.FolderPath, m.UID)
	}
	if m.FolderID == "" {
		m.FolderID = FolderID(m.AccountID, m.FolderPath)
	}
	if m.ThreadID == "" {
		m.ThreadID = resolveThreadID(ctx, s.db, m)
	}
	toJSON, _ := json.Marshal(nonNilStrings(m.To))
	ccJSON, _ := json.Marshal(nonNilStrings(m.CC))
	attJSON, _ := json.Marshal(m.Attachments)
	if m.Attachments == nil {
		attJSON = []byte("[]")
	}
	hdrJSON := headersJSON(m)

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()

	_, err = tx.ExecContext(ctx, `
		INSERT INTO messages(
			id, account_id, folder_id, folder_path, uid, message_id, thread_id, in_reply_to, references_hdr,
			subject, from_addr, to_json, cc_json, date_iso, date_unix, read, flagged, size,
			body_text, body_html, body_fetched, attachments_json, headers_json, raw_eml, has_ics, ics_body, snippet, snoozed_until
		) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)
		ON CONFLICT(id) DO UPDATE SET
			read=CASE WHEN messages.id IN (SELECT id FROM pending_actions) THEN messages.read ELSE excluded.read END,
			flagged=CASE WHEN messages.id IN (SELECT id FROM pending_actions) THEN messages.flagged ELSE excluded.flagged END,
			subject=CASE WHEN excluded.subject != '' THEN excluded.subject ELSE messages.subject END,
			from_addr=CASE WHEN excluded.from_addr != '' THEN excluded.from_addr ELSE messages.from_addr END,
			to_json=CASE WHEN excluded.to_json != '[]' THEN excluded.to_json ELSE messages.to_json END,
			cc_json=CASE WHEN excluded.cc_json != '[]' THEN excluded.cc_json ELSE messages.cc_json END,
			message_id=CASE WHEN excluded.message_id != '' THEN excluded.message_id ELSE messages.message_id END,
			in_reply_to=CASE WHEN excluded.in_reply_to != '' THEN excluded.in_reply_to ELSE messages.in_reply_to END,
			references_hdr=CASE WHEN excluded.references_hdr != '' THEN excluded.references_hdr ELSE messages.references_hdr END,
			body_text=CASE WHEN excluded.body_fetched=1 THEN excluded.body_text ELSE messages.body_text END,
			body_html=CASE WHEN excluded.body_fetched=1 THEN excluded.body_html ELSE messages.body_html END,
			body_fetched=CASE WHEN excluded.body_fetched=1 THEN 1 ELSE messages.body_fetched END,
			attachments_json=CASE WHEN excluded.body_fetched=1 THEN excluded.attachments_json ELSE messages.attachments_json END,
			headers_json=CASE WHEN excluded.body_fetched=1 OR (messages.body_fetched=0 AND excluded.headers_json != '{}') THEN excluded.headers_json ELSE messages.headers_json END,
			raw_eml=CASE WHEN length(excluded.raw_eml) > 0 THEN excluded.raw_eml ELSE messages.raw_eml END,
			has_ics=CASE WHEN excluded.body_fetched=1 THEN excluded.has_ics ELSE messages.has_ics END,
			ics_body=CASE WHEN excluded.body_fetched=1 THEN excluded.ics_body ELSE messages.ics_body END,
			snippet=CASE WHEN excluded.body_fetched=1 THEN excluded.snippet ELSE messages.snippet END,
			snoozed_until=CASE WHEN excluded.snoozed_until > 0 THEN excluded.snoozed_until ELSE messages.snoozed_until END`,
		m.ID, m.AccountID, m.FolderID, m.FolderPath, m.UID, m.MessageID, m.ThreadID, m.InReplyTo, m.References,
		m.Subject, m.From, string(toJSON), string(ccJSON), m.DateISO, m.DateUnix, boolInt(m.Read), boolInt(m.Flagged),
		m.Size, m.BodyText, m.BodyHTML, boolInt(m.BodyFetched), string(attJSON), string(hdrJSON),
		m.RawEML, boolInt(m.HasICS), m.ICSBody, listSnippet(m), m.SnoozedUntil,
	)
	if err != nil {
		return err
	}

	// Keep FTS5 index synchronized via messages.rowid (O(log N) lookup, no full-table FTS scan).
	var msgRowID int64
	var existingBody string
	if err := tx.QueryRowContext(ctx, `SELECT rowid, body_text FROM messages WHERE id=?`, m.ID).Scan(&msgRowID, &existingBody); err != nil {
		return err
	}
	_, _ = tx.ExecContext(ctx, `DELETE FROM messages_fts WHERE rowid=?`, msgRowID)
	bodyForFTS := m.BodyText
	if !m.BodyFetched && existingBody != "" {
		// Preserve existing fetched body in FTS if this was a header-only refresh.
		bodyForFTS = existingBody
	}
	_, err = tx.ExecContext(ctx,
		`INSERT INTO messages_fts(rowid, id, subject, from_addr, to_text, body_text) VALUES(?, ?, ?, ?, ?, ?)`,
		msgRowID, m.ID, foldSearch(m.Subject), foldSearch(m.From), foldSearch(strings.Join(m.To, " ")), foldSearch(bodyForFTS),
	)
	if err != nil {
		return err
	}
	return tx.Commit()
}

// querier is *sql.DB or *sql.Tx.
type querier interface {
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
}

// resolveThreadID finds the conversation of m. References names the root first, In-Reply-To
// the direct parent; a reply that arrived before m (its In-Reply-To is m) counts too. When m
// links conversations that were apart so far (a missing middle mail arrived), they are merged.
// Without any match the root is the ID, so mails arriving in any order agree on it.
func resolveThreadID(ctx context.Context, q querier, m StoredMessage) string {
	candidates := extractMessageIDs(m.References + " " + m.InReplyTo)
	var found []string
	seen := map[string]bool{}
	add := func(tid string) {
		if tid != "" && !seen[tid] {
			seen[tid] = true
			found = append(found, tid)
		}
	}
	for _, cid := range candidates {
		var tid string
		if err := q.QueryRowContext(ctx, `SELECT thread_id FROM messages WHERE message_id=? AND thread_id!='' LIMIT 1`, cid).Scan(&tid); err == nil {
			add(tid)
		}
	}
	if m.MessageID != "" {
		var tid string
		if err := q.QueryRowContext(ctx, `SELECT thread_id FROM messages WHERE in_reply_to=? AND thread_id!='' LIMIT 1`, m.MessageID).Scan(&tid); err == nil {
			add(tid)
		}
	}
	if len(found) > 0 {
		for _, other := range found[1:] {
			_, _ = q.ExecContext(ctx, `UPDATE messages SET thread_id=? WHERE thread_id=?`, found[0], other)
			_, _ = q.ExecContext(ctx, `INSERT OR IGNORE INTO muted_threads(thread_id, muted_at) SELECT ?, muted_at FROM muted_threads WHERE thread_id=?`, found[0], other)
			_, _ = q.ExecContext(ctx, `DELETE FROM muted_threads WHERE thread_id=?`, other)
		}
		return found[0]
	}
	switch {
	case len(candidates) > 0:
		return "th:" + candidates[0]
	case m.MessageID != "":
		return "th:" + m.MessageID
	}
	if norm := normalizeThreadSubject(m.Subject); norm != "" {
		return "th:subj:" + norm
	}
	return "th:" + m.ID
}

// threadVersion changes when resolveThreadID groups differently; stored mails are then grouped
// again once. muted_threads has to follow a change of the IDs then.
const threadVersion = "2"

// rethreadOnce regroups all stored mails, oldest first, after the thread logic changed.
func (s *Store) rethreadOnce() error {
	ctx := context.Background()
	var v string
	_ = s.db.QueryRowContext(ctx, `SELECT v FROM kv_meta WHERE k='thread_version'`).Scan(&v)
	if v == threadVersion {
		return nil
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	rows, err := tx.QueryContext(ctx, `SELECT id, message_id, in_reply_to, references_hdr, subject FROM messages ORDER BY date_unix ASC, id ASC`)
	if err != nil {
		return err
	}
	var all []StoredMessage
	for rows.Next() {
		var m StoredMessage
		if err := rows.Scan(&m.ID, &m.MessageID, &m.InReplyTo, &m.References, &m.Subject); err != nil {
			rows.Close()
			return err
		}
		all = append(all, m)
	}
	rows.Close()
	if _, err := tx.ExecContext(ctx, `UPDATE messages SET thread_id=''`); err != nil {
		return err
	}
	for _, m := range all {
		tid := resolveThreadID(ctx, tx, m)
		if _, err := tx.ExecContext(ctx, `UPDATE messages SET thread_id=? WHERE id=?`, tid, m.ID); err != nil {
			return err
		}
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO kv_meta(k, v) VALUES('thread_version', ?) ON CONFLICT(k) DO UPDATE SET v=excluded.v`, threadVersion); err != nil {
		return err
	}
	return tx.Commit()
}

func extractMessageIDs(raw string) []string {
	var out []string
	seen := map[string]bool{}
	for _, tok := range strings.Fields(raw) {
		clean := strings.Trim(strings.TrimSpace(tok), "<>,;")
		if clean == "" || seen[clean] {
			continue
		}
		seen[clean] = true
		out = append(out, clean)
	}
	return out
}

func normalizeThreadSubject(subj string) string {
	s := strings.TrimSpace(strings.ToLower(subj))
	for {
		trimmed := s
		for _, p := range []string{"re:", "aw:", "fwd:", "fw:", "wg:", "sv:"} {
			if strings.HasPrefix(trimmed, p) {
				trimmed = strings.TrimSpace(trimmed[len(p):])
			}
		}
		if trimmed == s {
			break
		}
		s = trimmed
	}
	return s
}

func (s *Store) GetMessage(ctx context.Context, id string) (StoredMessage, error) {
	row := s.readDB().QueryRowContext(ctx, `
		SELECT id, account_id, folder_id, folder_path, uid, message_id, thread_id, in_reply_to, references_hdr,
		       subject, from_addr, to_json, cc_json, date_iso, date_unix, read, flagged, size,
		       body_text, body_html, body_fetched, attachments_json, headers_json, raw_eml, has_ics, ics_body, snippet, snoozed_until
		FROM messages WHERE id=?`, id)
	m, err := scanStoredMessage(row)
	if newID, ok := s.renamedID(id); ok && errors.Is(err, sql.ErrNoRows) {
		return s.GetMessage(ctx, newID)
	}
	return m, err
}

// GetMessageHeader loads metadata and headers for a single message without reading raw_eml,
// body_html, body_text, or ics_body. Use this for mail actions and batch operations to avoid
// loading large message payloads into memory.
func (s *Store) GetMessageHeader(ctx context.Context, id string) (StoredMessage, error) {
	row := s.readDB().QueryRowContext(ctx, `
		SELECT id, account_id, folder_id, folder_path, uid, message_id, thread_id, in_reply_to, references_hdr,
		       subject, from_addr, to_json, cc_json, date_iso, date_unix, read, flagged, size,
		       '', '', body_fetched, '[]', '{}', NULL, has_ics, '', snippet, snoozed_until
		FROM messages WHERE id=?`, id)
	m, err := scanStoredMessage(row)
	if newID, ok := s.renamedID(id); ok && errors.Is(err, sql.ErrNoRows) {
		return s.GetMessageHeader(ctx, newID)
	}
	return m, err
}

// authResultsKey stores StoredMessage.AuthResults in headers_json. No mail can bring it along: a
// header name has no colon.
const authResultsKey = "mailcove:auth-results"

func headersJSON(m StoredMessage) []byte {
	if m.AuthResults != "" {
		m.Headers = maps.Clone(m.Headers)
		if m.Headers == nil {
			m.Headers = map[string]string{}
		}
		m.Headers[authResultsKey] = m.AuthResults
	}
	if m.Headers == nil {
		return []byte("{}")
	}
	b, _ := json.Marshal(m.Headers)
	return b
}

func scanStoredMessage(row interface{ Scan(dest ...any) error }) (StoredMessage, error) {
	var m StoredMessage
	var toJSON, ccJSON, attJSON, hdrJSON string
	var rd, fl, bf, hasICS int
	err := row.Scan(
		&m.ID, &m.AccountID, &m.FolderID, &m.FolderPath, &m.UID, &m.MessageID, &m.ThreadID, &m.InReplyTo, &m.References,
		&m.Subject, &m.From, &toJSON, &ccJSON, &m.DateISO, &m.DateUnix, &rd, &fl, &m.Size,
		&m.BodyText, &m.BodyHTML, &bf, &attJSON, &hdrJSON, &m.RawEML, &hasICS, &m.ICSBody, &m.Snippet, &m.SnoozedUntil,
	)
	if err != nil {
		return StoredMessage{}, err
	}
	m.Read = rd != 0
	m.Flagged = fl != 0
	m.BodyFetched = bf != 0
	m.HasICS = hasICS != 0
	_ = json.Unmarshal([]byte(toJSON), &m.To)
	_ = json.Unmarshal([]byte(ccJSON), &m.CC)
	_ = json.Unmarshal([]byte(attJSON), &m.Attachments)
	_ = json.Unmarshal([]byte(hdrJSON), &m.Headers)
	m.AuthResults = m.Headers[authResultsKey]
	delete(m.Headers, authResultsKey)
	return m, nil
}

// ThreadSizes returns how many distinct mails each of the given conversations holds (a mail in
// several folders counts once).
func (s *Store) ThreadSizes(ctx context.Context, threadIDs []string) (map[string]int, error) {
	out := map[string]int{}
	var ids []any
	seen := map[string]bool{}
	for _, id := range threadIDs {
		if id != "" && !seen[id] {
			seen[id] = true
			ids = append(ids, id)
		}
	}
	if len(ids) == 0 {
		return out, nil
	}
	rows, err := s.readDB().QueryContext(ctx, `
		SELECT m.thread_id, COUNT(DISTINCT CASE WHEN m.message_id != '' THEN m.message_id ELSE m.id END)
		FROM messages m LEFT JOIN folders f ON f.id = m.folder_id
		WHERE COALESCE(f.type, '') NOT IN ('trash', 'junk') AND m.thread_id IN (?`+strings.Repeat(",?", len(ids)-1)+`)
		GROUP BY m.thread_id`, ids...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var tid string
		var n int
		if err := rows.Scan(&tid, &n); err != nil {
			return nil, err
		}
		out[tid] = n
	}
	return out, rows.Err()
}

// ConversationMessages returns the mails of a conversation newest first, each mail once (a
// copy outside trash and junk preferred), without bodies.
func (s *Store) ConversationMessages(ctx context.Context, threadID string, limit int) ([]StoredMessage, error) {
	if limit <= 0 || limit > 200 {
		limit = 100
	}
	rows, err := s.readDB().QueryContext(ctx, `
		SELECT m.id, m.account_id, m.folder_id, m.folder_path, m.uid, m.message_id, m.thread_id, m.in_reply_to, m.references_hdr,
		       m.subject, m.from_addr, m.to_json, m.cc_json, m.date_iso, m.date_unix, m.read, m.flagged, m.size,
		       substr(m.body_text, 1, 400), '', m.body_fetched, '[]', '{}', NULL, m.has_ics, '',
		       COALESCE(f.type, '')
		FROM messages m LEFT JOIN folders f ON f.id = m.folder_id
		WHERE m.thread_id=? ORDER BY m.date_unix DESC, m.id ASC LIMIT ?`, threadID, limit*3)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	type entry struct {
		m      StoredMessage
		binned bool
	}
	var order []string
	best := map[string]entry{}
	for rows.Next() {
		var m StoredMessage
		var toJSON, ccJSON, attJSON, hdrJSON, ftype string
		var rd, fl, bf, hasICS int
		var raw []byte
		if err := rows.Scan(&m.ID, &m.AccountID, &m.FolderID, &m.FolderPath, &m.UID, &m.MessageID, &m.ThreadID, &m.InReplyTo, &m.References,
			&m.Subject, &m.From, &toJSON, &ccJSON, &m.DateISO, &m.DateUnix, &rd, &fl, &m.Size,
			&m.BodyText, &m.BodyHTML, &bf, &attJSON, &hdrJSON, &raw, &hasICS, &m.ICSBody, &ftype); err != nil {
			return nil, err
		}
		_ = json.Unmarshal([]byte(toJSON), &m.To)
		_ = json.Unmarshal([]byte(ccJSON), &m.CC)
		m.Read, m.Flagged, m.BodyFetched, m.HasICS = rd != 0, fl != 0, bf != 0, hasICS != 0
		key := m.MessageID
		if key == "" {
			key = m.ID
		}
		binned := ftype == "trash" || ftype == "junk"
		prev, ok := best[key]
		switch {
		case !ok:
			order = append(order, key)
			best[key] = entry{m, binned}
		case prev.binned && !binned:
			best[key] = entry{m, binned}
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	out := make([]StoredMessage, 0, min(len(order), limit))
	for _, k := range order {
		if len(out) == limit {
			break
		}
		out = append(out, best[k].m)
	}
	return out, nil
}

func (s *Store) ListThreadMessages(ctx context.Context, threadID string, limit int) ([]StoredMessage, error) {
	if limit <= 0 || limit > 100 {
		limit = 20
	}
	rows, err := s.readDB().QueryContext(ctx, `
		SELECT id, account_id, folder_id, folder_path, uid, message_id, thread_id, in_reply_to, references_hdr,
		       subject, from_addr, to_json, cc_json, date_iso, date_unix, read, flagged, size,
		       body_text, body_html, body_fetched, attachments_json, headers_json, NULL, has_ics, ics_body, snippet, snoozed_until
		FROM messages WHERE thread_id=? ORDER BY date_unix DESC LIMIT ?`, threadID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []StoredMessage
	for rows.Next() {
		m, err := scanStoredMessage(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	// The newest `limit` mails, returned oldest first (the order a conversation is read in).
	for i, j := 0, len(out)-1; i < j; i, j = i+1, j-1 {
		out[i], out[j] = out[j], out[i]
	}
	return out, rows.Err()
}

// UpdateMessageLocal stores the read/flagged state of a cached mail (nil keeps the value).
// It writes just the two columns: reading the whole row first (bodies, raw EML) made a
// "mark 500 as read" allocate hundreds of MB. A missing mail is sql.ErrNoRows, as before.
func (s *Store) UpdateMessageLocal(ctx context.Context, id string, read, flagged *bool) error {
	res, err := s.db.ExecContext(ctx, updateMessageFlagsSQL, nullBoolInt(read), nullBoolInt(flagged), id)
	if err != nil {
		return err
	}
	if n, err := res.RowsAffected(); err == nil && n == 0 {
		return sql.ErrNoRows
	}
	return nil
}

// UpdateMessagesLocal stores the same read/flagged state (nil keeps the value) for many cached
// mails in one transaction; IDs no longer cached are skipped.
func (s *Store) UpdateMessagesLocal(ctx context.Context, ids []string, read, flagged *bool) error {
	if len(ids) == 0 || (read == nil && flagged == nil) {
		return nil
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	stmt, err := tx.PrepareContext(ctx, updateMessageFlagsSQL)
	if err != nil {
		return err
	}
	defer stmt.Close()
	r, f := nullBoolInt(read), nullBoolInt(flagged)
	for _, id := range ids {
		if _, err := stmt.ExecContext(ctx, r, f, id); err != nil {
			return err
		}
	}
	return tx.Commit()
}

const updateMessageFlagsSQL = `UPDATE messages SET read=COALESCE(?, read), flagged=COALESCE(?, flagged) WHERE id=?`

// nullBoolInt is b as 0/1, or NULL for nil (COALESCE keeps the column).
func nullBoolInt(b *bool) any {
	if b == nil {
		return nil
	}
	return boolInt(*b)
}

func (s *Store) DeleteMessage(ctx context.Context, id string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	_, _ = tx.ExecContext(ctx, `DELETE FROM messages_fts WHERE rowid = (SELECT rowid FROM messages WHERE id=?)`, id)
	_, err = tx.ExecContext(ctx, `DELETE FROM messages WHERE id=?`, id)
	if err != nil {
		return err
	}
	return tx.Commit()
}
