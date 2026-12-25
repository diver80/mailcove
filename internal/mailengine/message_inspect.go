package mailengine

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/mail"
	"net/netip"
	"path/filepath"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/emersion/go-message"
)

// MessageInspection is what the message inspector shows beside a mail's source.
type MessageInspection struct {
	MessageID string
	Parts     []MailPart
	Hops      []MailHop // in the order they happened, the sender's server first
	// AuthResults is the Authentication-Results header of the user's own mail server, "" when none is
	// certain to be. UntrustedAuth says that the mail holds others, which anyone could have written.
	AuthResults   string
	UntrustedAuth bool
}

// MailPart is one part of a mail's MIME structure as it was sent; nothing is decrypted.
type MailPart struct {
	Path        string // "" for a multipart mail itself, else "1", "1.2", …
	Depth       int
	ContentType string
	Charset     string
	Encoding    string // Content-Transfer-Encoding
	Disposition string
	Name        string
	Size        int64 // decoded
	Container   bool  // multipart: holds the parts below
}

// MailHop is one server that passed a mail on, from its Received header.
type MailHop struct {
	From, FromIP string // who handed the mail over, as this server wrote it down
	By           string
	With         string
	Time         time.Time     // zero when the header has no readable one
	Delay        time.Duration // since the last hop before that has a time; negative when clocks differ
	HasDelay     bool
	// Verified says that the header is certain to come from the user's own mail system. Everything
	// before could have been made up by whoever sent the mail.
	Verified bool
}

const (
	maxInspectParts = 300
	maxInspectDepth = 12
	maxInspectHops  = 60
	maxPartBytes    = 32 << 20
)

var errStopWalk = errors.New("stop")

// walkParts calls fn for every part of a mail in order, with the numbering of attachments' PartName.
// Reading r gives the decoded content of a part that is no container.
func walkParts(raw []byte, fn func(p MailPart, r io.Reader) error) error {
	root, err := message.Read(bytes.NewReader(raw))
	if root == nil {
		return fmt.Errorf("MIME lesen: %w", err)
	}
	seen := 0
	var walk func(e *message.Entity, path string, depth int) error
	walk = func(e *message.Entity, path string, depth int) error {
		if seen++; seen > maxInspectParts {
			return errStopWalk
		}
		ct, params := parseMIMEContentType(e.Header)
		disp, name := parseMIMEDisposition(e.Header, params)
		p := MailPart{
			Path: path, Depth: depth, ContentType: ct, Charset: strings.ToLower(params["charset"]),
			Encoding:    strings.ToLower(strings.TrimSpace(e.Header.Get("Content-Transfer-Encoding"))),
			Disposition: disp, Name: name,
		}
		var mr message.MultipartReader
		if depth < maxInspectDepth {
			mr = e.MultipartReader()
		}
		if mr == nil {
			if p.Path == "" {
				p.Path = "1"
			}
			return fn(p, e.Body)
		}
		p.Container = true
		if err := fn(p, nil); err != nil {
			return err
		}
		for i := 1; ; i++ {
			sub, err := mr.NextPart()
			if sub == nil || err != nil && !message.IsUnknownCharset(err) && !message.IsUnknownEncoding(err) {
				return nil // the end, or damaged from here on
			}
			subPath := fmt.Sprint(i)
			if path != "" {
				subPath = path + "." + subPath
			}
			if err := walk(sub, subPath, depth+1); err != nil {
				return err
			}
		}
	}
	if err := walk(root, "", 0); err != nil && !errors.Is(err, errStopWalk) {
		return err
	}
	return nil
}

func listMailParts(raw []byte) []MailPart {
	var out []MailPart
	_ = walkParts(raw, func(p MailPart, r io.Reader) error {
		if r != nil {
			p.Size, _ = io.Copy(io.Discard, r)
		}
		out = append(out, p)
		return nil
	})
	return out
}

// readMailPart returns the part at path and its decoded content.
func readMailPart(raw []byte, path string) (MailPart, []byte, error) {
	var part MailPart
	var data []byte
	found := false
	err := walkParts(raw, func(p MailPart, r io.Reader) error {
		if p.Path != path || r == nil {
			return nil
		}
		found, part = true, p
		var err error
		if data, err = io.ReadAll(io.LimitReader(r, maxPartBytes+1)); err != nil {
			return fmt.Errorf("Teil %s lesen: %w", path, err)
		}
		if len(data) > maxPartBytes {
			return fmt.Errorf("Teil %s überschreitet das Limit von %d MB", path, maxPartBytes>>20)
		}
		return errStopWalk
	})
	if err != nil {
		return part, nil, err
	}
	if !found {
		return part, nil, fmt.Errorf("Teil %s nicht gefunden", path)
	}
	part.Size = int64(len(data))
	return part, data, nil
}

// FileName is the name a part is saved under.
func (p MailPart) FileName() string {
	if p.Name != "" {
		return p.Name
	}
	ext := ".bin"
	switch p.ContentType {
	case "text/plain":
		ext = ".txt"
	case "text/html":
		ext = ".html"
	case "text/calendar":
		ext = ".ics"
	case "message/rfc822":
		ext = ".eml"
	case "image/png":
		ext = ".png"
	case "image/jpeg":
		ext = ".jpg"
	case "image/gif":
		ext = ".gif"
	default:
		if strings.HasPrefix(p.ContentType, "text/") {
			ext = ".txt"
		}
	}
	return "part-" + strings.ReplaceAll(p.Path, ".", "-") + ext
}

// InspectMessage returns the parts of a mail, the way it took and what the user's own server found
// out about its sender. It reads the mail as it was sent and does not decrypt.
func (e *Engine) InspectMessage(ctx context.Context, msgID string) (MessageInspection, error) {
	m, err := e.getOrFetchStoredMessage(ctx, msgID)
	if err != nil {
		return MessageInspection{}, err
	}
	out := MessageInspection{MessageID: m.ID}
	if len(m.RawEML) == 0 {
		return out, nil
	}
	headers := ExtractRawHeaderLines(m.RawEML)
	out.Parts = listMailParts(m.RawEML)
	out.Hops = parseHops(headers)
	out.AuthResults = e.trustedAuthResults(m)
	out.UntrustedAuth = out.AuthResults == "" && slices.ContainsFunc(headers, func(h MessageHeaderLine) bool {
		return strings.EqualFold(h.Name, "Authentication-Results")
	})
	return out, nil
}

// ReadMessagePart returns the content of one part, as sent, for the preview.
func (e *Engine) ReadMessagePart(ctx context.Context, msgID, path string) (AttachmentPreviewData, error) {
	m, err := e.getOrFetchStoredMessage(ctx, msgID)
	if err != nil {
		return AttachmentPreviewData{}, err
	}
	p, data, err := readMailPart(m.RawEML, path)
	if err != nil {
		return AttachmentPreviewData{}, err
	}
	const maxPreviewBytes = 16 << 20
	if len(data) > maxPreviewBytes {
		return AttachmentPreviewData{}, fmt.Errorf("Teil zu groß für die Vorschau (%d MB)", len(data)>>20)
	}
	out := AttachmentPreviewData{Name: p.FileName(), ContentType: p.ContentType, Data: data}
	if p.ContentType == "message/rfc822" || strings.EqualFold(filepath.Ext(p.Name), ".eml") {
		if parsed, perr := ParseRawMessage(data); perr == nil {
			out.ParsedEML = &parsed
		}
	}
	return out, nil
}

// SaveMessagePart saves one part, as sent, like SaveAttachmentToDownloads does with an attachment.
func (e *Engine) SaveMessagePart(ctx context.Context, msgID, path string) (string, error) {
	m, err := e.getOrFetchStoredMessage(ctx, msgID)
	if err != nil {
		return "", err
	}
	p, data, err := readMailPart(m.RawEML, path)
	if err != nil {
		return "", err
	}
	return writeBytesToDownloads(sanitizeDownloadFilename(p.FileName()), data)
}

// parseHops reads the Received headers, which every server puts above those it got.
func parseHops(headers []MessageHeaderLine) []MailHop {
	var hops []MailHop
	verified := true // the topmost is the user's own server's
	for _, h := range headers {
		if !strings.EqualFold(h.Name, "Received") {
			continue
		}
		if len(hops) == maxInspectHops {
			break
		}
		hop, internal := parseReceived(h.Value)
		hop.Verified = verified
		verified = verified && internal
		hops = append(hops, hop)
	}
	slices.Reverse(hops)
	var last time.Time
	for i := range hops {
		if hops[i].Time.IsZero() {
			continue
		}
		if !last.IsZero() {
			hops[i].Delay, hops[i].HasDelay = hops[i].Time.Sub(last), true
		}
		last = hops[i].Time
	}
	return hops
}

// parseReceived reads one Received header (RFC 5321, section 4.4). internal says that the server got
// the mail from its own network, so that the header below is its mail system's, too. A sender can
// choose the name it introduces itself with, also one like an address, so every address that the
// header names has to be a private one.
func parseReceived(v string) (hop MailHop, internal bool) {
	words, date := receivedWords(v)
	hop.Time = parseReceivedDate(date)
	var ips []netip.Addr
	clause, hasFrom := "", false
	for _, w := range words {
		if w.comment {
			if clause == "from" {
				ips = append(ips, addrsIn(w.text)...)
			}
			continue
		}
		switch k := strings.ToLower(w.text); k {
		case "from", "by", "with", "via", "id", "for":
			if clause != "" || k == "from" || k == "by" {
				clause = k
				hasFrom = hasFrom || k == "from"
				continue
			}
		}
		text := printable(w.text)
		switch clause {
		case "from":
			if hop.From == "" {
				hop.From = strings.Trim(text, "[]")
			}
			ips = append(ips, addrsIn(w.text)...)
		case "by":
			if hop.By == "" {
				hop.By = strings.Trim(text, "[]")
			}
		case "with":
			if hop.With == "" {
				hop.With = text
			}
		}
	}
	internal = hop.By != "" && (!hasFrom || len(ips) > 0)
	for _, ip := range ips {
		if hop.FromIP == "" || !isOwnNet(ip) {
			hop.FromIP = ip.String()
		}
		internal = internal && isOwnNet(ip)
	}
	return hop, internal
}

func isOwnNet(ip netip.Addr) bool {
	return ip.IsPrivate() || ip.IsLoopback() || ip.IsLinkLocalUnicast()
}

type receivedWord struct {
	text    string
	comment bool
}

// receivedWords splits a Received header into words and comments and cuts off the date.
func receivedWords(v string) (words []receivedWord, date string) {
	var b strings.Builder
	depth := 0
	flush := func(comment bool) {
		if b.Len() > 0 {
			words = append(words, receivedWord{b.String(), comment})
			b.Reset()
		}
	}
	cut := -1 // the words before the last ";"
	for i := 0; i < len(v); i++ {
		c := v[i]
		switch {
		case c == '\\' && depth > 0 && i+1 < len(v):
			i++
			b.WriteByte(v[i])
		case c == '(':
			if depth == 0 {
				flush(false)
			} else {
				b.WriteByte(c)
			}
			depth++
		case c == ')' && depth > 0:
			if depth--; depth == 0 {
				flush(true)
			} else {
				b.WriteByte(c)
			}
		case depth > 0:
			b.WriteByte(c)
		case c == ' ' || c == '\t' || c == '\n' || c == '\r':
			flush(false)
		case c == ';':
			flush(false)
			cut, date = len(words), v[i+1:]
		default:
			b.WriteByte(c)
		}
	}
	flush(depth > 0)
	if cut >= 0 {
		words = words[:cut]
	}
	return words, date
}

func parseReceivedDate(s string) time.Time {
	s, _, _ = strings.Cut(s, "(") // "(CET)"
	s = strings.Join(strings.Fields(s), " ")
	if t, err := mail.ParseDate(s); err == nil {
		return t
	}
	return time.Time{}
}

// addrsIn returns the IP addresses in s, such as "mail.example.org [192.0.2.1]".
func addrsIn(s string) []netip.Addr {
	var out []netip.Addr
	for _, f := range strings.FieldsFunc(s, func(r rune) bool { return unicode.IsSpace(r) || strings.ContainsRune("[]()<>,;=\"'", r) }) {
		if len(f) > 5 && strings.EqualFold(f[:5], "IPv6:") {
			f = f[5:]
		}
		if ip, err := netip.ParseAddr(f); err == nil {
			out = append(out, ip.Unmap().WithZone(""))
		} else if ap, err := netip.ParseAddrPort(f); err == nil {
			out = append(out, ap.Addr().Unmap())
		}
	}
	return out
}

// printable drops characters that could disguise a name, such as those that reverse its direction.
func printable(s string) string {
	return strings.Map(func(r rune) rune {
		if !unicode.IsPrint(r) {
			return -1
		}
		return r
	}, s)
}
