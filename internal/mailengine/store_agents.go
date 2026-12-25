package mailengine

import (
	"context"
	"strings"

	"github.com/diver80/mailcove/internal/signin"
)

// listMessagesForAgents is ListMessages for AI and MCP clients. Mails that let their reader into an
// account (signin.Secret) come without subject and snippet. A search leaves them out altogether,
// total included: whoever may search for "4", "44", "444"… reads a code from what matches. The
// total of a search only says whether there is more.
func (s *Store) listMessagesForAgents(ctx context.Context, q MessageQuery) ([]StoredMessage, int, error) {
	if strings.TrimSpace(q.Query) == "" {
		list, total, err := s.ListMessages(ctx, q)
		if err != nil {
			return nil, 0, err
		}
		hidden, err := s.signInMails(ctx, list)
		if err != nil {
			return nil, 0, err
		}
		for i := range list {
			if hidden[list[i].ID] {
				list[i].Subject, list[i].Snippet = signin.Hidden, ""
			}
		}
		return list, total, nil
	}
	const batch = 100
	want := q.Offset + q.Limit + 1
	page := q
	page.NoTotal = true
	page.Offset, page.Limit = 0, min(batch, want)
	var seen []StoredMessage
	for len(seen) < want {
		list, _, err := s.ListMessages(ctx, page)
		if err != nil {
			return nil, 0, err
		}
		hidden, err := s.signInMails(ctx, list)
		if err != nil {
			return nil, 0, err
		}
		for _, m := range list {
			if !hidden[m.ID] {
				seen = append(seen, m)
			}
		}
		if len(list) < page.Limit {
			break
		}
		page.Offset += len(list)
		page.Limit = batch
	}
	total := min(len(seen), want)
	return seen[min(q.Offset, total):min(q.Offset+q.Limit, total)], total, nil
}

// signInMails returns the IDs of those mails that signin.Secret says yes to, going by their whole text.
func (s *Store) signInMails(ctx context.Context, list []StoredMessage) (map[string]bool, error) {
	out := map[string]bool{}
	for len(list) > 0 {
		n := min(len(list), 50)
		args := make([]any, n)
		for i, m := range list[:n] {
			args[i] = m.ID
		}
		list = list[n:]
		rows, err := s.readDB().QueryContext(ctx, `SELECT id, subject, snippet, substr(body_text, 1, 20000), substr(body_html, 1, 300000)
			FROM messages WHERE id IN (?`+strings.Repeat(",?", n-1)+`)`, args...)
		if err != nil {
			return nil, err
		}
		type mail struct{ id, subject, snippet, text, html string }
		mails := make([]mail, 0, n) // read first: the scan below must not hold a connection
		for rows.Next() {
			var m mail
			if err := rows.Scan(&m.id, &m.subject, &m.snippet, &m.text, &m.html); err != nil {
				rows.Close()
				return nil, err
			}
			mails = append(mails, m)
		}
		if err := rows.Close(); err != nil {
			return nil, err
		}
		if err := rows.Err(); err != nil {
			return nil, err
		}
		for _, m := range mails {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			out[m.id] = signin.Secret(m.subject, m.snippet) || signin.Secret(m.subject, m.text) || m.html != "" && signin.Secret(m.subject, signin.HTMLText(m.html))
		}
	}
	return out, nil
}
