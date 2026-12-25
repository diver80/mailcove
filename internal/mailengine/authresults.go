package mailengine

import (
	"bufio"
	"bytes"
	"strings"

	"github.com/emersion/go-message/textproto"
)

// trustedAuthResults returns the Authentication-Results the user's own mail server wrote, "" when that
// is not certain. Anyone can put such a header into a mail, and a server that adds none leaves the
// forged one on top. A server adds its lines above what it received, so those above the first
// Received are its own; several (one for DKIM, one for DMARC) are joined. Gmail puts its header below
// its own Received lines, but adds one to every mail, so there the topmost is Google's.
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
	own := ""
	for f := h.Fields(); f.Next(); {
		switch strings.ToLower(f.Key()) {
		case "received":
			received = true
		case "authentication-results":
			v := strings.Join(strings.Fields(f.Value()), " ")
			id, _, _ := strings.Cut(v, ";")
			switch {
			case !received && own == "":
				own = v
			case !received:
				if _, results, ok := strings.Cut(v, ";"); ok && len(own) < 64<<10 {
					own += "; " + strings.TrimSpace(results)
				}
			case own == "" && gmail && strings.EqualFold(strings.TrimSpace(id), "mx.google.com"):
				return v
			default:
				return own // only the topmost can be the server's
			}
		}
	}
	return own
}
