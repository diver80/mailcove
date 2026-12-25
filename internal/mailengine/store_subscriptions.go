package mailengine

import (
	"cmp"
	"context"
	"encoding/json"
	"net/mail"
	"slices"
	"strings"
)

// subscriptionHeaderTerm selects mails carrying a List-Unsubscribe header. It is shared verbatim by
// the idx_messages_unsub partial index and ListSubscriptions so SQLite can use the index.
const subscriptionHeaderTerm = `headers_json LIKE '%List-Unsubscribe%'`

// ListSubscriptions groups local non-archived/non-trash emails carrying a List-Unsubscribe header by sender.
// subscriptionsQuery builds the newest-first newsletter scan used by ListSubscriptions.
func subscriptionsQuery(accountID string) (string, []any) {
	var where []string
	var args []any
	where = append(where, `COALESCE(f.type, '') NOT IN ('trash', 'junk', 'sent', 'drafts', 'archive', 'archives')`)
	where = append(where, `lower(m.folder_path) NOT IN ('archive', 'archives', 'archiv')`)
	where = append(where, `lower(m.folder_path) NOT LIKE 'archives/%' AND lower(m.folder_path) NOT LIKE 'archive/%' AND lower(m.folder_path) NOT LIKE 'archiv/%'`)
	where = append(where, `lower(m.folder_path) NOT LIKE 'archives.%' AND lower(m.folder_path) NOT LIKE 'archive.%' AND lower(m.folder_path) NOT LIKE 'archiv.%'`)
	where = append(where, `lower(m.folder_path) NOT LIKE 'inbox.archive%' AND lower(m.folder_path) NOT LIKE 'inbox.archiv%'`)
	where = append(where, subscriptionHeaderTerm)
	if strings.TrimSpace(accountID) != "" {
		where = append(where, `m.account_id = ?`)
		args = append(args, accountID)
	}
	return `
		SELECT m.id, m.account_id, m.from_addr, m.date_iso, m.date_unix, m.read, m.headers_json
		FROM messages m INDEXED BY idx_messages_unsub LEFT JOIN folders f ON f.id = m.folder_id
		WHERE ` + strings.Join(where, " AND ") + `
		ORDER BY m.date_unix DESC LIMIT 2000`, args
}

func (s *Store) ListSubscriptions(ctx context.Context, accountID string) ([]SubscriptionSummary, error) {
	singleAccount := strings.TrimSpace(accountID) != ""
	query, args := subscriptionsQuery(accountID)
	rows, err := s.readDB().QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	type agg struct {
		summary    SubscriptionSummary
		latestUnix int64
	}
	bySender := map[string]*agg{}
	for rows.Next() {
		var id, accID, from, dateISO, hdrJSON string
		var dateUnix int64
		var readInt int
		if serr := rows.Scan(&id, &accID, &from, &dateISO, &dateUnix, &readInt, &hdrJSON); serr != nil {
			return nil, serr
		}
		var hdrs map[string]string
		_ = json.Unmarshal([]byte(hdrJSON), &hdrs)
		httpsURL, mailtoURI, oneClick := ParseUnsubscribeHeaders(hdrs)
		if httpsURL == "" && mailtoURI == "" {
			continue
		}
		emailAddr, dispName := parseStoreAddress(from)
		if emailAddr == "" {
			continue
		}
		groupKey := emailAddr
		if !singleAccount {
			groupKey = accID + "\x00" + emailAddr
		}
		a, ok := bySender[groupKey]
		if !ok {
			a = &agg{
				summary: SubscriptionSummary{
					AccountID:         accID,
					SenderEmail:       emailAddr,
					SenderName:        dispName,
					LatestDateISO:     dateISO,
					LatestMsgID:       id,
					UnsubscribeHTTPS:  httpsURL,
					UnsubscribeMailto: mailtoURI,
					OneClick:          httpsURL != "" && oneClick,
				},
				latestUnix: dateUnix,
			}
			bySender[groupKey] = a
		}
		a.summary.Count++
		if readInt == 0 {
			a.summary.UnreadCount++
		}
		a.summary.MessageIDs = append(a.summary.MessageIDs, id)
		if dateUnix > a.latestUnix {
			a.latestUnix = dateUnix
			a.summary.LatestDateISO = dateISO
			a.summary.LatestMsgID = id
		}
		if a.summary.SenderName == "" && dispName != "" {
			a.summary.SenderName = dispName
		}
		if (a.summary.UnsubscribeHTTPS == "" && httpsURL != "") || (!a.summary.OneClick && httpsURL != "" && oneClick) {
			a.summary.UnsubscribeHTTPS = httpsURL
			a.summary.OneClick = oneClick
		}
		if a.summary.UnsubscribeMailto == "" && mailtoURI != "" {
			a.summary.UnsubscribeMailto = mailtoURI
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	items := make([]*agg, 0, len(bySender))
	for _, a := range bySender {
		items = append(items, a)
	}
	slices.SortFunc(items, func(a, b *agg) int {
		if c := cmp.Compare(b.summary.Count, a.summary.Count); c != 0 {
			return c
		}
		if c := cmp.Compare(b.latestUnix, a.latestUnix); c != 0 {
			return c
		}
		return cmp.Compare(a.summary.SenderEmail, b.summary.SenderEmail)
	})
	out := make([]SubscriptionSummary, 0, len(items))
	for _, a := range items {
		out = append(out, a.summary)
	}
	return out, nil
}

func parseStoreEmail(raw string) string {
	em, _ := parseStoreAddress(raw)
	return em
}

func parseStoreAddress(raw string) (emailAddr, name string) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", ""
	}
	if addr, err := mail.ParseAddress(raw); err == nil && strings.TrimSpace(addr.Address) != "" {
		return strings.ToLower(strings.TrimSpace(addr.Address)), strings.TrimSpace(addr.Name)
	}
	return strings.ToLower(raw), ""
}

// extractUnsubscribeURIs parses RFC 2369 comma-separated <URI> values without splitting on commas inside URLs.
func extractUnsubscribeURIs(raw string) []string {
	var uris []string
	rest := raw
	for {
		lo := strings.IndexByte(rest, '<')
		if lo < 0 {
			break
		}
		rest = rest[lo+1:]
		hi := strings.IndexByte(rest, '>')
		if hi < 0 {
			break
		}
		if u := strings.TrimSpace(rest[:hi]); u != "" {
			uris = append(uris, u)
		}
		rest = rest[hi+1:]
	}
	if len(uris) > 0 {
		return uris
	}
	for _, part := range strings.Split(raw, ",") {
		if s := strings.TrimSpace(strings.TrimSuffix(strings.TrimPrefix(strings.TrimSpace(part), "<"), ">")); s != "" {
			uris = append(uris, s)
		}
	}
	return uris
}

// ParseUnsubscribeHeaders extracts https:// and mailto: URIs from List-Unsubscribe and checks RFC 8058 one-click support.
func ParseUnsubscribeHeaders(hdrs map[string]string) (httpsURL, mailtoURI string, oneClick bool) {
	if len(hdrs) == 0 {
		return "", "", false
	}
	var raw, postHdr string
	for k, v := range hdrs {
		switch strings.ToLower(k) {
		case "list-unsubscribe":
			raw = strings.TrimSpace(v)
		case "list-unsubscribe-post":
			postHdr = strings.ToLower(v)
		}
	}
	if raw == "" {
		return "", "", false
	}
	oneClick = strings.Contains(postHdr, "list-unsubscribe=one-click")
	for _, s := range extractUnsubscribeURIs(raw) {
		low := strings.ToLower(s)
		if strings.HasPrefix(low, "https://") && httpsURL == "" {
			httpsURL = s
		} else if strings.HasPrefix(low, "mailto:") && mailtoURI == "" {
			mailtoURI = s
		}
	}
	return httpsURL, mailtoURI, oneClick
}
