package mailengine

import (
	"context"
	"slices"
	"strings"
	"time"
	"unicode"
)

// traceListMessagesSQL, when set (tests only), receives the page query ListMessages runs, so
// its query plan can be checked.
var traceListMessagesSQL func(query string, args []any)

// maxMessageQueryLimit caps a single ListMessages page while allowing paged reloads past 1000 rows.
const maxMessageQueryLimit = 5000

// MessageQuery selects mails for ListMessages.
type MessageQuery struct {
	AccountID       string
	AccountIDs      []string
	FolderID        string
	Query           string
	Unread          *bool
	Flagged         *bool
	HasAttachments  bool
	UnreadOrFlagged bool
	SnoozedOnly     bool
	ExcludeSnoozed  bool
	// ExcludeMuted leaves out muted conversations, except for their starred mails.
	ExcludeMuted   bool
	NowUnix        int64
	Days           int
	BeforeUnix     int64 // when > 0, matches date_unix > 0 AND date_unix <= BeforeUnix
	OnlyRead       bool
	ExcludeFlagged bool
	OldestFirst    bool
	// ByIDs limits the list to IDs (an empty IDs then matches nothing); with OrFlagged, starred
	// mails match too. Views made of a set of mails (Action, the AI triage suggestions) filter
	// here, so paging and totals count only their mails.
	ByIDs     bool
	IDs       []string
	OrFlagged bool
	Limit     int
	Offset    int
	// HeadersOnly leaves bodies, attachments and headers out: lists don't show them, and
	// loading every body of a page was the slowest part of opening a folder.
	HeadersOnly bool
	// NoTotal saves counting all matches, which takes as long as the page itself or longer in a
	// search. The total then only says whether there is more: it is one above the mails up to the
	// end of this page.
	NoTotal bool
}

// ListMessages queries local SQLite (+ FTS5 when Query is set). It returns a page of mails and how many match in all (see MessageQuery.NoTotal).
func (s *Store) ListMessages(ctx context.Context, q MessageQuery) ([]StoredMessage, int, error) {
	limit := q.Limit
	if limit <= 0 {
		limit = 80
	} else if limit > maxMessageQueryLimit {
		limit = maxMessageQueryLimit
	}
	nowUnix := q.NowUnix
	if nowUnix <= 0 {
		nowUnix = time.Now().Unix()
	}
	var where []string
	var args []any

	if q.AccountID != "" {
		where = append(where, "m.account_id = ?")
		args = append(args, q.AccountID)
	}
	if len(q.AccountIDs) > 0 {
		where = append(where, "m.account_id IN (?"+strings.Repeat(",?", len(q.AccountIDs)-1)+")")
		for _, id := range q.AccountIDs {
			args = append(args, id)
		}
	}
	if q.FolderID != "" {
		// Resolve the ID-or-path to folder IDs first (the folders table is small): an
		// `OR lower(m.folder_path) = …` term on messages keeps SQLite off the folder indexes and
		// made every folder page scan the whole account.
		ids, err := s.resolveFolderIDs(ctx, q.AccountID, q.AccountIDs, q.FolderID)
		if err != nil {
			return nil, 0, err
		}
		switch {
		case len(ids) == 1:
			where = append(where, "m.folder_id = ?")
			args = append(args, ids[0])
		case len(ids) > 1:
			where = append(where, "m.folder_id IN (?"+strings.Repeat(",?", len(ids)-1)+")")
			for _, id := range ids {
				args = append(args, id)
			}
		default:
			// No folder row (e.g. mails cached before their folder): match as before.
			where = append(where, "(m.folder_id = ? OR lower(m.folder_path) = lower(?))")
			args = append(args, q.FolderID, strings.TrimPrefix(q.FolderID, "/"))
		}
	} else {
		// Exclude Trash/Junk from general Inbox/Recent views unless searching or explicitly viewing them.
		if strings.TrimSpace(q.Query) == "" {
			where = append(where, "COALESCE(f.type, '') NOT IN ('trash', 'junk')")
		}
	}
	if q.SnoozedOnly {
		where = append(where, "m.snoozed_until > ?")
		args = append(args, nowUnix)
	} else {
		if q.ExcludeSnoozed {
			where = append(where, "(m.snoozed_until = 0 OR m.snoozed_until <= ?)")
			args = append(args, nowUnix)
		}
		if q.ExcludeMuted {
			where = append(where, "(m.flagged = 1 OR NOT "+inMutedThread+")")
		}
		if q.UnreadOrFlagged {
			if q.Days > 0 {
				cutoff := time.Now().AddDate(0, 0, -q.Days).Unix()
				where = append(where, "((m.read = 0 AND m.date_unix >= ?) OR m.flagged = 1)")
				args = append(args, cutoff)
			} else {
				where = append(where, "(m.read = 0 OR m.flagged = 1)")
			}
		} else if q.Days > 0 {
			cutoff := time.Now().AddDate(0, 0, -q.Days).Unix()
			where = append(where, "m.date_unix >= ?")
			args = append(args, cutoff)
		}
	}
	if q.Unread != nil {
		if *q.Unread {
			where = append(where, "m.read = 0")
		} else {
			where = append(where, "m.read = 1")
		}
	}
	if q.Flagged != nil {
		if *q.Flagged {
			where = append(where, "m.flagged = 1")
		} else {
			where = append(where, "m.flagged = 0")
		}
	}
	if q.HasAttachments {
		where = append(where, "(m.attachments_json IS NOT NULL AND m.attachments_json != '' AND m.attachments_json != '[]')")
	}
	if q.OnlyRead {
		where = append(where, "m.read = 1")
	}
	if q.ExcludeFlagged {
		where = append(where, "m.flagged = 0")
	}
	if q.BeforeUnix > 0 {
		where = append(where, "m.date_unix > 0 AND m.date_unix <= ?")
		args = append(args, q.BeforeUnix)
	}
	if q.ByIDs {
		var or []string
		if len(q.IDs) > 0 {
			or = append(or, "m.id IN (?"+strings.Repeat(",?", len(q.IDs)-1)+")")
			for _, id := range q.IDs {
				args = append(args, id)
			}
		}
		if q.OrFlagged {
			or = append(or, "m.flagged = 1")
		}
		if len(or) == 0 {
			or = append(or, "0")
		}
		where = append(where, "("+strings.Join(or, " OR ")+")")
	}

	fromClause := "FROM messages m LEFT JOIN folders f ON f.id = m.folder_id"
	if trimmed := strings.TrimSpace(q.Query); trimmed != "" {
		parsed := parseSearchQuery(trimmed)
		if parsed.ftsPositive != "" {
			fromClause += " JOIN messages_fts fts ON fts.rowid = m.rowid"
			where = append(where, "messages_fts MATCH ?")
			args = append(args, parsed.ftsPositive)
		}
		for _, neg := range parsed.ftsNegatives {
			where = append(where, "m.rowid NOT IN (SELECT rowid FROM messages_fts WHERE messages_fts MATCH ?)")
			args = append(args, neg)
		}
		if len(parsed.whereSQL) > 0 {
			where = append(where, parsed.whereSQL...)
			args = append(args, parsed.whereArgs...)
		}
		if parsed.ftsPositive == "" && len(parsed.ftsNegatives) == 0 && len(parsed.whereSQL) == 0 && !parsed.hasStructured {
			like := "%" + trimmed + "%"
			where = append(where, "(m.subject LIKE ? OR m.from_addr LIKE ? OR m.body_text LIKE ?)")
			args = append(args, like, like, like)
		}
	}

	whereSQL := ""
	if len(where) > 0 {
		whereSQL = " WHERE " + strings.Join(where, " AND ")
	}

	var total int
	fetch := limit
	if q.NoTotal {
		fetch++
	} else if err := s.readDB().QueryRowContext(ctx, "SELECT COUNT(*) "+fromClause+whereSQL, args...).Scan(&total); err != nil {
		return nil, 0, err
	}

	bodyCols := `m.body_text, m.body_html, m.body_fetched, m.attachments_json, m.headers_json, NULL, m.has_ics, m.ics_body, m.snippet, m.snoozed_until`
	if q.HeadersOnly {
		bodyCols = `'', '', m.body_fetched, CASE WHEN m.attachments_json IS NOT NULL AND m.attachments_json != '' AND m.attachments_json != '[]' THEN '[{"name":""}]' ELSE '[]' END, '{}', NULL, m.has_ics, '', m.snippet, m.snoozed_until`
	}
	orderClause := "ORDER BY m.date_unix DESC"
	if q.SnoozedOnly {
		orderClause = "ORDER BY m.snoozed_until ASC, m.date_unix DESC"
	} else if q.OldestFirst {
		orderClause = "ORDER BY m.date_unix ASC"
	}
	selectSQL := `
		SELECT m.id, m.account_id, m.folder_id, m.folder_path, m.uid, m.message_id, m.thread_id, m.in_reply_to, m.references_hdr,
		       m.subject, m.from_addr, m.to_json, m.cc_json, m.date_iso, m.date_unix, m.read, m.flagged, m.size,
		       ` + bodyCols + `
		` + fromClause + whereSQL + ` ` + orderClause + ` LIMIT ? OFFSET ?`
	queryArgs := append(append([]any{}, args...), fetch, q.Offset)
	if traceListMessagesSQL != nil {
		traceListMessagesSQL(selectSQL, queryArgs)
	}
	rows, err := s.readDB().QueryContext(ctx, selectSQL, queryArgs...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	var out []StoredMessage
	for rows.Next() {
		m, err := scanStoredMessage(rows)
		if err != nil {
			return nil, 0, err
		}
		out = append(out, m)
	}
	if q.NoTotal {
		total = q.Offset + len(out)
		out = out[:min(len(out), limit)]
	}
	return out, total, rows.Err()
}

// resolveFolderIDs returns the IDs of the folders whose ID is idOrPath or whose path equals it
// case-insensitively (a leading "/" ignored), limited to accountID / accountIDs when set.
func (s *Store) resolveFolderIDs(ctx context.Context, accountID string, accountIDs []string, idOrPath string) ([]string, error) {
	q := `SELECT id FROM folders WHERE (id = ? OR lower(path) = lower(?))`
	args := []any{idOrPath, strings.TrimPrefix(idOrPath, "/")}
	if accountID != "" {
		q += ` AND account_id = ?`
		args = append(args, accountID)
	}
	if len(accountIDs) > 0 {
		q += ` AND account_id IN (?` + strings.Repeat(",?", len(accountIDs)-1) + `)`
		for _, id := range accountIDs {
			args = append(args, id)
		}
	}
	rows, err := s.readDB().QueryContext(ctx, q+` ORDER BY id`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

type parsedSearchQuery struct {
	ftsPositive   string
	ftsNegatives  []string
	whereSQL      []string
	whereArgs     []any
	hasStructured bool
}

type searchToken struct {
	negated bool
	field   string // lowercase prefix before ":", e.g. "from", "to", "subject", "is", "has", "before", "after"
	value   string
	quoted  bool
}

func tokenizeSearchQuery(raw string) []searchToken {
	var out []searchToken
	s := strings.TrimSpace(raw)
	n := len(s)
	i := 0
	for i < n {
		for i < n && (s[i] == ' ' || s[i] == '\t' || s[i] == '\n' || s[i] == '\r') {
			i++
		}
		if i >= n {
			break
		}
		var tok searchToken
		if s[i] == '-' && i+1 < n && s[i+1] != ' ' && s[i+1] != '\t' {
			tok.negated = true
			i++
		}
		if s[i] == '"' {
			tok.quoted = true
			i++
			start := i
			for i < n && s[i] != '"' {
				i++
			}
			tok.value = s[start:i]
			if i < n && s[i] == '"' {
				i++
			}
			if strings.TrimSpace(tok.value) != "" {
				out = append(out, tok)
			}
			continue
		}
		// Read until whitespace, checking for field:value or field:"quoted value".
		start := i
		colon := -1
		for i < n && s[i] != ' ' && s[i] != '\t' && s[i] != '\n' && s[i] != '\r' {
			if s[i] == ':' && colon < 0 {
				colon = i
				// Check if immediately followed by a quote: field:"..."
				if i+1 < n && s[i+1] == '"' {
					tok.field = strings.ToLower(s[start:colon])
					tok.quoted = true
					i += 2
					qStart := i
					for i < n && s[i] != '"' {
						i++
					}
					tok.value = s[qStart:i]
					if i < n && s[i] == '"' {
						i++
					}
					goto emit
				}
			}
			i++
		}
		if colon > start {
			cand := strings.ToLower(s[start:colon])
			switch cand {
			case "from", "to", "subject", "is", "has", "before", "after":
				tok.field = cand
				tok.value = s[colon+1 : i]
			default:
				tok.value = s[start:i]
			}
		} else {
			tok.value = s[start:i]
		}
	emit:
		if strings.TrimSpace(tok.value) != "" {
			out = append(out, tok)
		}
	}
	return out
}

func parseLocalSearchDate(val string) (time.Time, bool) {
	val = strings.TrimSpace(val)
	for _, layout := range []string{"2006-01-02", "2006/01/02"} {
		if t, err := time.ParseInLocation(layout, val, time.Local); err == nil {
			return t, true
		}
	}
	return time.Time{}, false
}

// joinTerms joins terms that all have to match. FTS5 wants the AND beside brackets, and then finds
// nothing for a term without a letter or digit, such as the "-" of "Straße - Bonn", which it leaves
// out otherwise.
func joinTerms(terms []string) string {
	if !slices.ContainsFunc(terms, func(t string) bool { return strings.HasPrefix(t, "(") }) {
		return strings.Join(terms, " ")
	}
	var words []string
	for _, t := range terms {
		_, val, _ := strings.Cut(t, `"`) // without the column
		if strings.ContainsFunc(val, func(r rune) bool { return unicode.IsLetter(r) || unicode.IsNumber(r) || unicode.Is(unicode.Co, r) }) {
			words = append(words, t)
		}
	}
	return strings.Join(words, " AND ")
}

// ftsTermsForToken returns the FTS5 terms of a word or phrase, all of which have to match.
func ftsTermsForToken(colPrefix, val string, quoted bool) []string {
	if folded := foldSearch(val); folded != val {
		// Also as it is: an older version of the app may have indexed mails after the rebuild.
		// Terms side by side bind tighter than OR.
		return []string{"(" + strings.Join(ftsTerms(colPrefix, folded, quoted), " ") + " OR " +
			strings.Join(ftsTerms(colPrefix, val, quoted), " ") + ")"}
	}
	return ftsTerms(colPrefix, val, quoted)
}

func ftsTerms(colPrefix, val string, quoted bool) []string {
	if quoted {
		phrase := strings.TrimSpace(strings.Map(func(r rune) rune {
			if r < 32 {
				return ' '
			}
			return r
		}, val))
		if phrase == "" {
			return nil
		}
		return []string{colPrefix + `"` + strings.ReplaceAll(phrase, `"`, `""`) + `"`}
	}
	// Replace stripped ASCII punctuation with spaces so slash/bracket tokens like "123/456" split
	// into separate searchable terms instead of gluing into "123456".
	cleaned := strings.Map(func(r rune) rune {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '@' || r == '.' || r == '_' || r == '-' || r > 127 {
			return r
		}
		return ' '
	}, val)
	var parts []string
	for _, sub := range strings.Fields(cleaned) {
		// Quote token with prefix wildcard so partial email/domain/word queries match smoothly.
		parts = append(parts, colPrefix+`"`+strings.ReplaceAll(sub, `"`, `""`)+`"*`)
	}
	return parts
}

func parseSearchQuery(raw string) parsedSearchQuery {
	tokens := tokenizeSearchQuery(raw)
	var res parsedSearchQuery
	var posParts []string
	for _, tok := range tokens {
		valLower := strings.ToLower(strings.TrimSpace(tok.value))
		switch tok.field {
		case "is":
			switch valLower {
			case "unread":
				res.hasStructured = true
				if tok.negated {
					res.whereSQL = append(res.whereSQL, "m.read = 1")
				} else {
					res.whereSQL = append(res.whereSQL, "m.read = 0")
				}
				continue
			case "read":
				res.hasStructured = true
				if tok.negated {
					res.whereSQL = append(res.whereSQL, "m.read = 0")
				} else {
					res.whereSQL = append(res.whereSQL, "m.read = 1")
				}
				continue
			case "starred", "flagged":
				res.hasStructured = true
				if tok.negated {
					res.whereSQL = append(res.whereSQL, "m.flagged = 0")
				} else {
					res.whereSQL = append(res.whereSQL, "m.flagged = 1")
				}
				continue
			}
		case "has":
			switch valLower {
			case "attachment", "attachments":
				res.hasStructured = true
				if tok.negated {
					res.whereSQL = append(res.whereSQL, "(m.attachments_json IS NULL OR m.attachments_json = '' OR m.attachments_json = '[]')")
				} else {
					res.whereSQL = append(res.whereSQL, "(m.attachments_json IS NOT NULL AND m.attachments_json != '' AND m.attachments_json != '[]')")
				}
				continue
			}
		case "before":
			if t, ok := parseLocalSearchDate(tok.value); ok {
				res.hasStructured = true
				if tok.negated {
					res.whereSQL = append(res.whereSQL, "m.date_unix >= ?")
				} else {
					res.whereSQL = append(res.whereSQL, "(m.date_unix > 0 AND m.date_unix < ?)")
				}
				res.whereArgs = append(res.whereArgs, t.Unix())
				continue
			}
		case "after":
			if t, ok := parseLocalSearchDate(tok.value); ok {
				res.hasStructured = true
				if tok.negated {
					res.whereSQL = append(res.whereSQL, "(m.date_unix > 0 AND m.date_unix < ?)")
				} else {
					res.whereSQL = append(res.whereSQL, "m.date_unix >= ?")
				}
				res.whereArgs = append(res.whereArgs, t.Unix())
				continue
			}
		}

		colPrefix := ""
		switch tok.field {
		case "from":
			colPrefix = "from_addr:"
		case "to":
			colPrefix = "to_text:"
		case "subject":
			colPrefix = "subject:"
		}
		terms := ftsTermsForToken(colPrefix, tok.value, tok.quoted)
		if len(terms) == 0 {
			continue
		}
		if tok.negated {
			res.hasStructured = true
			res.ftsNegatives = append(res.ftsNegatives, joinTerms(terms))
		} else {
			if tok.quoted {
				res.hasStructured = true
			}
			posParts = append(posParts, terms...)
		}
	}
	res.ftsPositive = joinTerms(posParts)
	return res
}

func buildFTSQuery(raw string) string {
	return parseSearchQuery(raw).ftsPositive
}
