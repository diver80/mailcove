package mailengine

import (
	"bufio"
	"bytes"
	"strings"

	"github.com/emersion/go-message/textproto"
)

// trustedAuthResults returns the Authentication-Results header the user's own mail server wrote,
// "" when that is not certain. Anyone can put such a header into a mail, and a server that adds
// none leaves the forged one on top. A server adds its lines above what it received, so one above
// the first Received is its own. Gmail puts its header below its own Received lines, but adds one
// to every mail, so there the topmost is Google's.
func (e *Engine) trustedAuthResults(m StoredMessage) string {
	if len(m.RawEML) == 0 {
		return ""
	}
	gmail := false
	if acc, ok := e.findAccount(m.AccountID); ok {
		switch strings.ToLower(strings.TrimSpace(acc.IMAPHost)) {
		case "imap.gmail.com", "imap.googlemail.com":
			gmail = true
		}
	}
	return authResultsOf(m.RawEML, gmail)
}

func authResultsOf(raw []byte, gmail bool) string {
	h, err := textproto.ReadHeader(bufio.NewReader(bytes.NewReader(raw)))
	if err != nil {
		return ""
	}
	received := false
	for f := h.Fields(); f.Next(); {
		switch strings.ToLower(f.Key()) {
		case "received":
			received = true
		case "authentication-results":
			v := strings.Join(strings.Fields(f.Value()), " ")
			id, _, _ := strings.Cut(v, ";")
			if !received || gmail && strings.EqualFold(strings.TrimSpace(id), "mx.google.com") {
				return v
			}
			return "" // only the topmost can be the server's
		}
	}
	return ""
}
