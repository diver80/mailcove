package mailengine

import (
	"bufio"
	"bytes"
	"regexp"
	"strings"

	"github.com/emersion/go-message/textproto"
)

// trustedAuthResults returns the Authentication-Results the user's own mail server wrote, "" when that
// is not certain. Anyone can put such a header into a mail, and a server that adds none leaves the
// forged one on top. A server adds its lines above what it received, so the topmost, if above the
// first Received, is its own. From others there (some servers write one for DKIM and one for DMARC)
// only what speaks against the sender is added, so that a forged one gains nothing. Gmail puts its
// header below its own Received lines, but adds one to every mail, so there the topmost is Google's.
func (e *Engine) trustedAuthResults(m StoredMessage) string {
	if len(m.RawEML) == 0 {
		return m.AuthResults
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
	own, ownID, gmailOnly := "", "", false
	ownReadable, more := false, 0
	for f := h.Fields(); f.Next(); {
		switch strings.ToLower(f.Key()) {
		case "received":
			if own != "" || !gmail {
				return own
			}
			gmailOnly = true
		case "authentication-results":
			v := strings.Join(strings.Fields(f.Value()), " ")
			id, _, _ := strings.Cut(v, ";")
			id = strings.TrimSpace(id)
			switch {
			case gmailOnly:
				if strings.EqualFold(id, "mx.google.com") {
					return v
				}
				return "" // only the topmost can be the server's
			case own == "":
				own, ownID = v, id
				_, ownReadable = splitAuthHeader(v)
			case strings.EqualFold(id, ownID):
				if more++; more > 20 || !ownReadable || len(own)+len(v) > 64<<10 {
					return "" // no server writes that, or it could be read in more than one way
				}
				results, ok := splitAuthHeader(v)
				if !ok {
					return ""
				}
				for _, r := range results[1:] {
					if authNoPassRe.MatchString(r) {
						r, _, _ = strings.Cut(r, `"`)
						own += "; " + strings.TrimSpace(r)
					}
				}
			}
		}
	}
	return own
}

// authNoPassRe matches the results that speak for nobody.
var authNoPassRe = regexp.MustCompile(`(?i)^[a-z0-9-]+(?:\s*/\s*\d+)?\s*=\s*(?:fail|hardfail|softfail|none|neutral|policy|temperror|permerror)(?:\s|$)`)

// splitAuthHeader splits an Authentication-Results value at its semicolons and leaves out comments.
// ok is false when a quote or comment is open at the end, or a quote is inside a comment.
func splitAuthHeader(v string) (parts []string, ok bool) {
	var b strings.Builder
	depth, quoted := 0, false
	for i := 0; i < len(v); i++ {
		c := v[i]
		switch {
		case c == '\\' && (quoted || depth > 0) && i+1 < len(v):
			if quoted {
				b.WriteString(v[i : i+2])
			}
			i++
		case c == '"' && depth > 0:
			return nil, false
		case c == '"':
			quoted = !quoted
			b.WriteByte(c)
		case quoted:
			b.WriteByte(c)
		case c == '(':
			depth++
		case c == ')' && depth > 0:
			depth--
		case depth > 0:
		case c == ';':
			parts = append(parts, strings.Join(strings.Fields(b.String()), " "))
			b.Reset()
		default:
			b.WriteByte(c)
		}
	}
	return append(parts, strings.Join(strings.Fields(b.String()), " ")), !quoted && depth == 0
}
