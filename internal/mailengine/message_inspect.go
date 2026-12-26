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
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/emersion/go-message"
)

// MessageInspection is what the message inspector shows beside a mail's source.
type MessageInspection struct {
	MessageID string
	HasRaw    bool       // false: only the parsed mail is there
	Parts     []MailPart // empty when the structure cannot be read
	PartsCut  bool       // there are more
	Hops      []MailHop  // in the order they happened, the sender's server first
	HopsCut   bool       // there are older ones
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
	// Name is what the machine that handed the mail over calls itself, which can be anything. Host and
	// IP are what this server found out about it.
	Name, Host, IP string
	By             string
	With           string
	Time           time.Time     // zero when the header has no readable one
	Delay          time.Duration // since the last hop before that has a time; negative when clocks differ
	HasDelay       bool
	// Verified says that the header is from the user's own mail system, as far as the headers above
	// show. Everything before could have been made up by whoever sent the mail.
	Verified bool
}

const (
	maxInspectParts = 300
	maxInspectDepth = 12
	maxInspectHops  = 60
	maxPartBytes    = 32 << 20
	maxInspectText  = 200 // of a name or type, which is a line of the view
)

var errStopWalk = errors.New("stop")

// walkParts calls fn for every part of a mail in order, with the numbering of attachments' PartName.
// Reading r gives the decoded content of a part that is no container.
func walkParts(raw []byte, fn func(p MailPart, r io.Reader) error) (cut bool, err error) {
	root, err := message.Read(bytes.NewReader(raw))
	if root == nil {
		return false, fmt.Errorf("MIME lesen: %w", err)
	}
	seen := 0
	var walk func(e *message.Entity, path string, depth int) error
	walk = func(e *message.Entity, path string, depth int) error {
		if seen++; seen > maxInspectParts {
			cut = true
			return errStopWalk
		}
		ct, params := parseMIMEContentType(e.Header)
		disp, name := parseMIMEDisposition(e.Header, params)
		if len(name) > maxInspectText {
			name = SanitizeDownloadFilename(name) // keeps the extension
		}
		name = printable(name)
		p := MailPart{
			Path: path, Depth: depth, ContentType: ct, Charset: shortText(strings.ToLower(params["charset"])),
			Encoding:    shortText(strings.ToLower(strings.TrimSpace(e.Header.Get("Content-Transfer-Encoding")))),
			Disposition: shortText(disp), Name: name,
		}
		var mr message.MultipartReader
		if depth < maxInspectDepth {
			mr = e.MultipartReader()
		}
		if mr == nil {
			if p.Path == "" {
				p.Path = "1"
			}
			p.ContentType = shortText(ct)
			return fn(p, e.Body)
		}
		p.Container = true
		p.ContentType = shortText(ct)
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
		return cut, err
	}
	return cut, nil
}

func listMailParts(raw []byte) (out []MailPart, cut bool) {
	cut, _ = walkParts(raw, func(p MailPart, r io.Reader) error {
		if r != nil {
			p.Size, _ = io.Copy(io.Discard, r)
		}
		out = append(out, p)
		return nil
	})
	return out, cut
}

// readMailPart returns the part at path and its decoded content.
func readMailPart(raw []byte, path string) (MailPart, []byte, error) {
	var part MailPart
	var data []byte
	found := false
	_, err := walkParts(raw, func(p MailPart, r io.Reader) error {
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
	out.HasRaw = true
	headers := rawHeaderLines(m.RawEML)
	out.Parts, out.PartsCut = listMailParts(m.RawEML)
	out.Hops, out.HopsCut = parseHops(headers)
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
	switch p.Charset {
	case "", "utf-8", "utf8", "us-ascii":
	default:
		if p.ContentType == "text/html" && utf8.Valid(data) {
			// Reading made it UTF-8, but its own <meta> may still name the old charset. The mark wins.
			data = append([]byte("\uFEFF"), data...)
		}
	}
	return writeBytesToDownloads(sanitizeDownloadFilename(p.FileName()), data)
}

// parseHops reads the Received headers, which every server puts above those it got. headers must not
// be decoded: an encoded word in the name a sender gives itself could bring in a whole entry.
func parseHops(headers []MessageHeaderLine) (hops []MailHop, cut bool) {
	verified := true // the topmost is the user's own server's
	for _, h := range headers {
		if !strings.EqualFold(h.Name, "Received") {
			continue
		}
		if len(hops) == maxInspectHops {
			cut = true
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
	return hops, cut
}

var (
	// receivedPeerRe matches what a server writes about the machine it got the mail from:
	// "host.example [192.0.2.1]" and "[192.0.2.1]", with more after it at some servers, or the address
	// alone.
	receivedPeerRe = regexp.MustCompile(`^(?:(\S+) )?\[([^\]\s]+)\](.*)$`)
	// relayRe matches the entry of a server that got the mail from another: "from name (host [address]) by
	// host". It is compared as a whole, so that no name can bring in a part of its own.
	relayRe = regexp.MustCompile(`(?i)^from [^\s()\\]+ \([^()\\]+\) by [^\s()\\]+ `)
	// relayProtocols pass mail on between servers. Others, such as ESMTPSA, are for people's devices,
	// which can hand over any headers.
	relayProtocols = map[string]bool{"smtp": true, "esmtp": true, "esmtps": true, "lmtp": true, "lmtps": true, "utf8smtp": true, "utf8smtps": true, "microsoft": true}
)

// parseReceived reads one Received header (RFC 5321, section 4.4). internal says that the server got
// the mail from its own network, so that the header below is its mail system's, too. It is false for
// every form that is not known to keep what the server found out apart from what the sender says.
func parseReceived(v string) (hop MailHop, internal bool) {
	words, date, open := receivedWords(v)
	hop.Time = parseReceivedDate(date)
	clause := ""
	count := map[string]int{}
	var peers []string // the comments of the from clause
	for _, w := range words {
		if w.comment {
			if clause == "from" {
				peers = append(peers, w.text)
			}
			continue
		}
		switch k := strings.ToLower(w.text); k {
		case "from", "by", "with", "via", "id", "for":
			clause = k
			count[k]++
			continue
		}
		text := strings.Trim(shortText(w.text), "[]")
		switch {
		case clause == "from" && hop.Name == "":
			hop.Name = text
		case clause == "by" && hop.By == "":
			hop.By = text
		case clause == "with" && hop.With == "":
			hop.With = text
		}
	}
	plain := false
	var ip netip.Addr
	if len(peers) > 0 {
		hop.Host, ip, plain = receivedPeer(peers[0])
		if ip.IsValid() {
			hop.IP = ip.String()
		}
		hop.takeHelo(peers)
	}
	is := func(i int, keyword string) bool {
		return i < len(words) && !words[i].comment && strings.EqualFold(words[i].text, keyword)
	}
	internal = !open && hop.By != "" && count["by"] == 1 && relayProtocols[strings.ToLower(hop.With)]
	switch {
	case is(0, "by"):
		internal = internal && count["from"] == 0
	case is(0, "from"): // "from name (host [address]) by"
		internal = internal && count["from"] == 1 && len(peers) == 1 && plain && is(3, "by") && relayRe.MatchString(strings.Join(strings.FieldsFunc(v, isHeaderSpace), " ")) &&
			(ip.IsPrivate() || ip.IsLoopback() || ip.IsLinkLocalUnicast())
	default:
		internal = false
	}
	return hop, internal
}

var receivedHeloRe = regexp.MustCompile(`(?i)(?:^|\s)(helo=|(?:helo|ehlo) )\[?([^\]\s]+)`)

// takeHelo sorts out the servers that write what they found out first and the name given to them into
// a comment: Exim "host ([address] helo=name)", qmail "host (HELO name) (address)". For display only.
func (h *MailHop) takeHelo(peers []string) {
	m := receivedHeloRe.FindStringSubmatch(peers[0])
	if m == nil || len(peers) > 2 || len(peers) == 2 && strings.HasSuffix(m[1], "=") {
		return
	}
	found, _, _ := strings.Cut(h.Name, "]") // "[address]:port"
	h.Name = shortText(m[2])
	if ip, err := netip.ParseAddr(found); err == nil {
		h.IP = ip.Unmap().String()
	} else if !strings.EqualFold(found, "unknown") {
		h.Host = strings.TrimSuffix(found, ".")
	}
	if len(peers) == 2 {
		addr := peers[1][strings.LastIndex(peers[1], "@")+1:] // "user@address"
		if ip, err := netip.ParseAddr(strings.Trim(addr, "[]")); err == nil {
			h.IP = ip.Unmap().String()
		}
	}
}

// receivedPeer reads the comment about the machine that handed the mail over. plain says that it
// holds nothing else, such as the name that machine gave.
func receivedPeer(s string) (host string, ip netip.Addr, plain bool) {
	s = strings.TrimSpace(s)
	addr := s
	plain = true
	if m := receivedPeerRe.FindStringSubmatch(s); m != nil {
		if strings.EqualFold(m[1], "HELO") || strings.EqualFold(m[1], "EHLO") {
			return "", ip, false // qmail: the name, not the address
		}
		host, addr, plain = strings.TrimSuffix(m[1], "."), m[2], m[3] == ""
	}
	if len(addr) > 5 && strings.EqualFold(addr[:5], "IPv6:") {
		addr = addr[5:]
	}
	ip, err := netip.ParseAddr(addr)
	if err != nil {
		return "", netip.Addr{}, false
	}
	if strings.EqualFold(host, "unknown") {
		host = ""
	}
	return shortText(host), ip.Unmap().WithZone(""), plain
}

// isHeaderSpace knows only the spaces that separate words in a header, not others that a name may hold.
func isHeaderSpace(r rune) bool { return r == ' ' || r == '\t' || r == '\n' || r == '\r' }

type receivedWord struct {
	text    string
	comment bool
}

// receivedWords splits a Received header into words and comments and cuts off the date. open says that
// the last comment does not end.
func receivedWords(v string) (words []receivedWord, date string, open bool) {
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
		case isHeaderSpace(rune(c)):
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
	return words, date, depth > 0
}

func parseReceivedDate(s string) time.Time {
	s, _, _ = strings.Cut(s, "(") // "(CET)"
	s = strings.Join(strings.Fields(s), " ")
	if t, err := mail.ParseDate(s); err == nil {
		return t
	}
	return time.Time{}
}

// shortText makes s fit for one line of the view.
func shortText(s string) string {
	if len(s) > 4*maxInspectText {
		s = s[:4*maxInspectText]
	}
	r := []rune(printable(strings.ToValidUTF8(s, "")))
	if len(r) > maxInspectText {
		return string(r[:maxInspectText]) + "…"
	}
	return string(r)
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
