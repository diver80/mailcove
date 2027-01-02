package nativeui

import (
	"context"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"
	"github.com/egoist/mygo/ui/markdown/parser"
	xhtml "golang.org/x/net/html"
	"golang.org/x/net/html/atom"

	"github.com/diver80/mailcove/internal/backend"
	"github.com/diver80/mailcove/internal/mailengine"
)

// Mail body
// ---------
// The reading pane shows a mail as Markdown in a markdown.View: it sizes to its content, keeps
// the text selectable (so single-key shortcuts keep working), opens only http/https/mailto links
// on click, shows a link's address on hover, and loads nothing from the network.
//
// HTML mails are converted here rather than with richtext.ParseHTML, which turns every <br> into
// a paragraph of its own. This converter is made for mail:
//   - it keeps line breaks and drops what the mail hides (preheaders), scripts and styles;
//   - images are never loaded: tracking pixels vanish, other images are counted for a note, and
//     an image inside a link leaves its alt text so the link stays clickable;
//   - layout tables are flattened, a row of short cells becomes one line;
//   - a link whose text is its own URL gets a short label (host/…), and bare URLs in text become
//     such links too.
//
// Every character of the sender's text is escaped, so nothing in a mail becomes Markdown or HTML
// formatting; the converter itself only emits links and the inline tags <b>, <i>, <code>, <br>.
// Plain-text mails go through the same writer: URLs become short links, "> " lines quotes.

// maxBodyHTMLBytes caps the HTML converted; larger mails show their text version.
const maxBodyHTMLBytes = 2 << 20

// readerBody is the converted body of the open mail.
type readerBody struct {
	MsgID          string
	Markdown       string // what the pane shows by default
	Plain          string // the text version as Markdown
	FromHTML       bool   // Markdown was made from the HTML part
	BlockedImages  int    // remote images currently withheld; tracking pixels and cid: images are not counted
	RemoteImages   int    // total non-pixel remote http(s) images in this mail
	TrackingPixels int    // remote 1x1 tracking pixels / spacers stripped from HTML
	ShowRemote     bool   // whether Markdown was built with remote images enabled

	// MarkdownSig / PlainSig cut Markdown / Plain around the sender's signature (empty when
	// none was recognized), so the view shows it smaller and muted.
	MarkdownSig, PlainSig sigSplit

	// Links are the mail's web links and what their texts name (nil: not collected).
	Links *mailLinks
}

func buildReaderBody(msg *backend.MessageDetail) readerBody {
	return buildReaderBodyWithImages(msg, false)
}

func buildReaderBodyWithImages(msg *backend.MessageDetail, showRemote bool) readerBody {
	return convertReaderBody(msg, showRemote, nil)
}

// convertReaderBody takes the links of an earlier conversion of the same mail, or collects them.
func convertReaderBody(msg *backend.MessageDetail, showRemote bool, links *mailLinks) readerBody {
	b := readerBody{MsgID: msg.ID, Plain: plainMailMarkdown(msg.BodyText), ShowRemote: showRemote}
	b.PlainSig = plainMailSigSplit(msg.BodyText)
	b.Markdown, b.MarkdownSig = b.Plain, b.PlainSig
	if b.Links = links; links == nil {
		b.Links = collectMailLinks(msg)
	}
	if h := msg.BodyHtml; strings.TrimSpace(h) != "" && len(h) <= maxBodyHTMLBytes {
		if md, split, blocked, remote, pixels := htmlReaderMarkdownSig(h, showRemote); strings.TrimSpace(md) != "" || pixels > 0 || remote > 0 {
			if strings.TrimSpace(md) != "" {
				b.Markdown, b.MarkdownSig, b.FromHTML = md, split, true
			}
			b.BlockedImages, b.RemoteImages, b.TrackingPixels = blocked, remote, pixels
		}
	}
	return b
}

// mdWriter builds Markdown from a mail's blocks and inline text.
type mdWriter struct {
	out  strings.Builder    // finished blocks
	bufs []*strings.Builder // inline buffers: bufs[0] the block's, more inside a link or <b>

	space    bool // whitespace seen since the last character written
	lineText bool // the current block has text
	collapse bool // collapse whitespace (HTML); plain text keeps it

	quote   int // block quote depth
	heading int // the current block is a heading of this Markdown level
	item    bool
	mark    string // the current list item's marker
	lists   []mdList
	inItem  int // depth of <li> elements around
	link    int // depth of links around
	pre     int

	listSeq        int // numbers the lists, so that two lists in a row stay apart
	itemRoot       int // the outermost list of the item being written
	lastRoot       int
	lastItem       bool
	lastQuote      int
	lastRule       bool
	ruleAt         int // where the last rule's block starts in out
	blocked        int
	remoteImgs     int
	trackingPixels int
	showRemote     bool
	// imageParagraphs: a picture mixed with text gets a paragraph of its own (reading pane).
	imageParagraphs bool
	drawn           map[*xhtml.Node]bool // pictures of a link, written before its text

	// markSig records where the sender's signature (isSignatureNode) is written to out, so
	// the reading view can show it apart; sigState: 0 not seen, 1 inside, 2 done.
	markSig          bool
	sigState         int
	sigStart, sigEnd int

	// histStart is where quoted reply history (isReplyHistoryNode) begins in out, -1 while
	// none was seen; everything written after it belongs to the history.
	histStart int

	// Where the last link ended: a link right after it (whitespace aside) gets " · " between
	// them, so that "Manage Notifications Give feedback" stays two links.
	linkBuf *strings.Builder
	linkEnd int
}

type mdList struct {
	ordered bool
	n       int
	id      int
}

func newMDWriter(collapse bool) *mdWriter {
	return &mdWriter{bufs: []*strings.Builder{{}}, collapse: collapse, histStart: -1}
}

func (m *mdWriter) cur() *strings.Builder { return m.bufs[len(m.bufs)-1] }
func (m *mdWriter) inline() bool          { return len(m.bufs) > 1 }

func (m *mdWriter) push() { m.bufs = append(m.bufs, &strings.Builder{}) }

func (m *mdWriter) pop() string {
	s := m.cur().String()
	m.bufs = m.bufs[:len(m.bufs)-1]
	return s
}

// invisibleRune reports characters mails use as filler (preheader padding, tracking markers).
func invisibleRune(r rune) bool {
	switch r {
	case '\u200b', '\u200c', '\u200d', '\u2060', '\ufeff', '\u034f', '\u00ad', '\u180e':
		return true
	}
	return r < ' ' && r != '\n' && r != '\t' && r != '\r'
}

// mdEscapable are the ASCII characters that could start Markdown or HTML syntax with the
// extensions the body view turns on (bodyMarkdownOpts: strikethrough only).
const mdEscapable = "\\`*_{}[]<>#+-.!|~&$"

func writeEscaped(b *strings.Builder, r rune) {
	if r < utf8.RuneSelf && strings.ContainsRune(mdEscapable, r) {
		b.WriteByte('\\')
	}
	b.WriteRune(r)
}

func escapeMarkdown(s string) string {
	var b strings.Builder
	for _, r := range s {
		if !invisibleRune(r) {
			writeEscaped(&b, r)
		}
	}
	return b.String()
}

// textRun writes text, escaped, collapsing whitespace when the writer does.
func (m *mdWriter) textRun(s string) {
	b := m.cur()
	for _, r := range s {
		if invisibleRune(r) {
			continue
		}
		if m.collapse && unicode.IsSpace(r) {
			m.space = true
			continue
		}
		m.spaceBefore()
		if !m.collapse && (r == ' ' || r == '\t') && m.atLineStart() {
			// Keep a plain-text line's indentation: Markdown drops leading spaces.
			if r == '\t' {
				b.WriteString("\u00a0\u00a0\u00a0\u00a0")
			} else {
				b.WriteRune('\u00a0')
			}
			continue
		}
		writeEscaped(b, r)
		m.lineText = true
	}
}

// atLineStart reports that the current line has no text yet (indentation aside).
func (m *mdWriter) atLineStart() bool {
	s := strings.TrimRight(m.cur().String(), "\u00a0")
	return !m.lineText || strings.HasSuffix(s, "<br>")
}

// spaceBefore writes the collapsed whitespace before the next character, unless the block or the
// line has just begun.
func (m *mdWriter) spaceBefore() {
	if m.space && m.lineText && !m.afterBreak() {
		m.cur().WriteByte(' ')
	}
	m.space = false
}

// afterBreak reports that the last thing written to the line, looking through the inline buffers
// of <b>, links and the like into the block's own, is a line break.
func (m *mdWriter) afterBreak() bool {
	for i := len(m.bufs) - 1; i >= 0; i-- {
		if s := m.bufs[i].String(); s != "" {
			return strings.HasSuffix(s, "<br>")
		}
	}
	return false
}

// urlRe finds URLs in text, with the brackets some mails put around them ("[https://…]").
var urlRe = regexp.MustCompile(`(?i)([\[<]?)((?:https?://|www\.)[^\s<>"\[\]{}|\\^` + "`" + `]+)([\]>]?)`)

// text writes text with its URLs as short links.
func (m *mdWriter) text(s string) {
	if m.link > 0 {
		m.textRun(s)
		return
	}
	last := 0
	for _, loc := range urlRe.FindAllStringSubmatchIndex(s, -1) {
		open, raw, closing := s[loc[2]:loc[3]], s[loc[4]:loc[5]], s[loc[6]:loc[7]]
		trimmed := trimURLTail(raw)
		// "[https://…]" and "<https://…>" lose their brackets; a lone bracket stays text.
		paired := trimmed == raw && ((open == "[" && closing == "]") || (open == "<" && closing == ">"))
		start, end := loc[4], loc[4]+len(trimmed)
		if paired {
			start, end = loc[2], loc[7]
		}
		m.textRun(s[last:start])
		href := trimmed
		if strings.HasPrefix(strings.ToLower(href), "www.") {
			href = "https://" + href
		}
		m.writeLink(escapeMarkdown(shortURL(href)), href, m.space && m.lineText)
		last = end
	}
	m.textRun(s[last:])
}

// trimURLTail drops punctuation that ends the sentence around a URL, keeping a closing parenthesis
// the URL opened.
func trimURLTail(u string) string {
	for len(u) > 0 {
		c := u[len(u)-1]
		if strings.IndexByte(".,;:!?'\"*", c) >= 0 {
			u = u[:len(u)-1]
			continue
		}
		if c == ')' && strings.Count(u, "(") < strings.Count(u, ")") {
			u = u[:len(u)-1]
			continue
		}
		break
	}
	return u
}

// writeLink writes a Markdown link, after a space when lead (not at the start of a line), or after
// " · " when only whitespace separates it from the link before.
func (m *mdWriter) writeLink(label, href string, lead bool) {
	if label == "" {
		return
	}
	b := m.cur()
	switch {
	case m.linkBuf == b && b.Len() == m.linkEnd && m.lineText:
		b.WriteString(" · ")
	case lead && m.lineText && !strings.HasSuffix(b.String(), "<br>"):
		b.WriteByte(' ')
	}
	m.space = false
	b.WriteString("[" + label + "](" + markdownDest(href) + ")")
	m.lineText = true
	m.linkBuf, m.linkEnd = b, b.Len()
}

// markdownDest encodes what would end or break a link destination.
func markdownDest(u string) string {
	r := strings.NewReplacer(" ", "%20", "(", "%28", ")", "%29", "<", "%3C", ">", "%3E", "\\", "%5C", "\n", "", "\r", "", "\t", "")
	// "&amp;" in an address stays one: the Markdown parser would undo it.
	return destEntityRe.ReplaceAllString(r.Replace(u), "&amp;$1")
}

var destEntityRe = regexp.MustCompile(`&(#?[0-9A-Za-z]+;)`)

// safeHref returns href when a click may open it (http, https, mailto), else "".
func safeHref(href string) string {
	h := strings.TrimFunc(href, func(r rune) bool { return r <= ' ' })
	if strings.ContainsAny(h, "\n\r\t") {
		return ""
	}
	lower := strings.ToLower(h)
	for _, p := range []string{"https://", "http://", "mailto:"} {
		if strings.HasPrefix(lower, p) && len(h) > len(p) {
			return h
		}
	}
	return ""
}

// shortURL is the label of a link whose text is its address: the host, with "/…" when the
// address goes further.
func shortURL(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return truncateRunes(raw, 48)
	}
	if strings.EqualFold(u.Scheme, "mailto") {
		return truncateRunes(u.Opaque, 64)
	}
	host := strings.TrimPrefix(strings.ToLower(u.Hostname()), "www.")
	if host == "" {
		return truncateRunes(raw, 48)
	}
	host = truncateRunes(host, 48)
	if strings.Trim(u.Path, "/") != "" || u.RawQuery != "" || u.Fragment != "" {
		return host + "/…"
	}
	return host
}

func truncateRunes(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	r := []rune(s)
	return string(r[:n-1]) + "…"
}

func looksLikeURL(s string) bool {
	s = strings.TrimSpace(s)
	if s == "" || strings.ContainsAny(s, " \t\n") {
		return false
	}
	l := strings.ToLower(s)
	return strings.HasPrefix(l, "http://") || strings.HasPrefix(l, "https://") || strings.HasPrefix(l, "www.")
}

// lineBreak ends a line within the block (<br>), at most one empty line in a row.
func (m *mdWriter) lineBreak() {
	if !m.lineText {
		return
	}
	if m.inline() {
		m.space = true
		return
	}
	b := m.cur()
	if !strings.HasSuffix(b.String(), "<br><br>") {
		b.WriteString("<br>")
	}
	m.space = false
}

// trimBreaks strips spaces and line breaks around a block's text (indentation, as non-breaking
// spaces, stays).
func trimBreaks(s string) string {
	for {
		t := strings.Trim(strings.TrimPrefix(strings.TrimSuffix(s, "<br>"), "<br>"), " ")
		if t == s {
			return s
		}
		s = t
	}
}

// flush ends the current block and writes it.
func (m *mdWriter) flush() {
	s := trimBreaks(m.bufs[0].String())
	m.bufs = m.bufs[:1]
	m.bufs[0].Reset()
	heading, item, mark := m.heading, m.item, m.mark
	m.heading, m.item, m.mark = 0, false, ""
	m.space, m.lineText = false, false
	if s == "" {
		return
	}
	prefix := strings.Repeat("> ", m.quote)
	var line string
	switch {
	case heading > 0:
		line = prefix + strings.Repeat("#", heading) + " " + s
	case item:
		line = prefix + strings.Repeat("    ", max(len(m.lists)-1, 0)) + mark + s
	default:
		line = prefix + s
	}
	m.writeBlock(line, item)
}

func (m *mdWriter) writeBlock(line string, item bool) {
	m.ruleAt = m.out.Len()
	if m.out.Len() > 0 {
		switch {
		case item && m.lastItem && m.quote == m.lastQuote && m.itemRoot == m.lastRoot:
			m.out.WriteString("\n") // a tight list
		case m.quote > 0 && m.quote == m.lastQuote:
			m.out.WriteString("\n" + strings.TrimSpace(strings.Repeat("> ", m.quote)) + "\n")
		default:
			m.out.WriteString("\n\n")
		}
	}
	m.out.WriteString(line)
	m.lastItem, m.lastQuote, m.lastRule, m.lastRoot = item, m.quote, false, m.itemRoot
}

func (m *mdWriter) rule() {
	m.flush()
	if m.out.Len() == 0 || m.lastRule {
		return
	}
	m.writeBlock(strings.Repeat("> ", m.quote)+"---", false)
	m.lastRule = true
}

func (m *mdWriter) result() string {
	m.flush()
	s := m.out.String()
	if m.lastRule {
		s = s[:m.ruleAt] // a rule closing the mail separates nothing
	}
	return s
}

// HTML
// ----

var skipTags = map[atom.Atom]bool{
	atom.Script: true, atom.Style: true, atom.Head: true, atom.Title: true, atom.Noscript: true,
	atom.Template: true, atom.Iframe: true, atom.Object: true, atom.Embed: true, atom.Svg: true,
	atom.Math: true, atom.Canvas: true, atom.Video: true, atom.Audio: true, atom.Select: true,
	atom.Textarea: true, atom.Input: true, atom.Map: true, atom.Meta: true, atom.Link: true,
	atom.Base: true, atom.Frameset: true, atom.Frame: true,
}

var blockTags = map[atom.Atom]bool{
	atom.P: true, atom.Div: true, atom.Section: true, atom.Article: true, atom.Header: true,
	atom.Footer: true, atom.Main: true, atom.Aside: true, atom.Nav: true, atom.Figure: true,
	atom.Figcaption: true, atom.Address: true, atom.Center: true, atom.Table: true, atom.Thead: true,
	atom.Tbody: true, atom.Tfoot: true, atom.Tr: true, atom.Td: true, atom.Th: true, atom.Caption: true,
	atom.Dl: true, atom.Dt: true, atom.Dd: true, atom.Ul: true, atom.Ol: true, atom.Li: true,
	atom.H1: true, atom.H2: true, atom.H3: true, atom.H4: true, atom.H5: true, atom.H6: true,
	atom.Blockquote: true, atom.Pre: true, atom.Hr: true, atom.Form: true, atom.Fieldset: true,
	atom.Details: true, atom.Summary: true, atom.Body: true, atom.Html: true,
}

func attrOf(n *xhtml.Node, key string) (string, bool) {
	for _, a := range n.Attr {
		if a.Namespace == "" && strings.EqualFold(a.Key, key) {
			return a.Val, true
		}
	}
	return "", false
}

func attrVal(n *xhtml.Node, key string) string {
	v, _ := attrOf(n, key)
	return v
}

// normStyle returns a style attribute lower-cased without whitespace ("display:none;…").
func normStyle(n *xhtml.Node) string {
	s := attrVal(n, "style")
	if s == "" {
		return ""
	}
	return strings.Map(func(r rune) rune {
		if unicode.IsSpace(r) {
			return -1
		}
		return unicode.ToLower(r)
	}, s)
}

// hiddenStyleRe matches the styles mails hide preheaders with. font-size:0 is left out: layouts
// put it on containers whose columns set their own size.
var hiddenStyleRe = regexp.MustCompile(`(^|;)(display:none|visibility:hidden|mso-hide:all|max-height:0(px|em|pt|%)?(;|!|$)|opacity:0(\.0+)?(;|!|$))`)

// hiddenNode reports what a mail shows nobody: preheaders and other hidden text.
func hiddenNode(n *xhtml.Node) bool {
	if _, ok := attrOf(n, "hidden"); ok {
		return true
	}
	if st := normStyle(n); st != "" && hiddenStyleRe.MatchString(st) {
		return true
	}
	for _, cls := range strings.Fields(strings.ToLower(attrVal(n, "class"))) {
		if strings.Contains(cls, "preheader") {
			return true
		}
	}
	return false
}

func hasBlockDescendant(n *xhtml.Node) bool {
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		if c.Type == xhtml.ElementNode && (blockTags[c.DataAtom] || hasBlockDescendant(c)) {
			return true
		}
	}
	return false
}

func textContent(n *xhtml.Node) string {
	var b strings.Builder
	var walk func(*xhtml.Node)
	walk = func(n *xhtml.Node) {
		if n.Type == xhtml.TextNode {
			b.WriteString(n.Data)
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(n)
	return strings.Join(strings.Fields(b.String()), " ")
}

// pixelImage reports tracking pixels and spacers (at most 3 px in a dimension).
func pixelImage(n *xhtml.Node) bool {
	small := func(v string) bool {
		v = strings.TrimSuffix(strings.TrimSpace(v), "px")
		f, err := strconv.ParseFloat(v, 64)
		return err == nil && f <= 3
	}
	if small(attrVal(n, "width")) || small(attrVal(n, "height")) {
		return true
	}
	st := normStyle(n)
	for _, key := range []string{"width:", "height:"} {
		if i := strings.Index(st, key); i >= 0 {
			v := st[i+len(key):]
			if j := strings.IndexByte(v, ';'); j >= 0 {
				v = v[:j]
			}
			if small(v) {
				return true
			}
		}
	}
	return false
}

// htmlMailMarkdown converts a mail's HTML (with remote images blocked) and counts the remote
// images left out. Embedded cid: and data:image/ images are always included.
func htmlMailMarkdown(src string) (string, int) {
	md, blocked, _ := htmlMailMarkdownWithImages(src, false)
	return md, blocked
}

func htmlMailMarkdownWithImages(src string, showRemote bool) (string, int, int) {
	md, blocked, remote, _ := htmlMailMarkdownFull(src, showRemote)
	return md, blocked, remote
}

func htmlMailMarkdownFull(src string, showRemote bool) (string, int, int, int) {
	md, _, blocked, remote, pixels := htmlMailMarkdownSig(src, showRemote)
	return md, blocked, remote, pixels
}

// htmlMailMarkdownSig is htmlMailMarkdownFull that also cuts the Markdown around the sender's
// signature, when the HTML marks one (isSignatureNode).
func htmlMailMarkdownSig(src string, showRemote bool) (string, sigSplit, int, int, int) {
	return htmlMailMarkdownSigMode(src, showRemote, false)
}

// htmlReaderMarkdownSig is htmlMailMarkdownSig for the reading pane: pictures mixed with
// text get a paragraph of their own so that the Markdown view shows them (see writeImage).
// Compose keeps pictures in their line, as the sender wrote them.
func htmlReaderMarkdownSig(src string, showRemote bool) (string, sigSplit, int, int, int) {
	return htmlMailMarkdownSigMode(src, showRemote, true)
}

func htmlMailMarkdownSigMode(src string, showRemote, imageParagraphs bool) (string, sigSplit, int, int, int) {
	root, err := xhtml.Parse(strings.NewReader(src))
	if err != nil {
		return "", sigSplit{}, 0, 0, 0
	}
	m := newMDWriter(true)
	m.showRemote = showRemote
	m.imageParagraphs = imageParagraphs
	m.markSig = true
	m.node(root)
	md := m.result()
	main, history := md, ""
	if m.histStart >= 0 && m.histStart < len(md) {
		main, history = splitReplyHistory(md[:m.histStart], md[m.histStart:])
	}
	var split sigSplit
	if m.sigState == 2 && m.sigStart <= m.sigEnd && m.sigEnd <= len(md) && (m.histStart < 0 || m.sigEnd <= m.histStart) {
		// A signature inside the quoted history is the quoted sender's: it stays in History.
		end := min(m.sigEnd, len(main))
		start := min(m.sigStart, end)
		split = newSigSplit(main[:start], main[start:end], main[end:])
	}
	if history != "" {
		if !split.ok() {
			split = sigSplit{Before: strings.TrimSpace(main)}
		}
		split.History = history
	}
	return md, split, m.blocked, m.remoteImgs, m.trackingPixels
}

func (m *mdWriter) children(n *xhtml.Node) {
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		m.node(c)
	}
}

func (m *mdWriter) node(n *xhtml.Node) {
	switch n.Type {
	case xhtml.TextNode:
		m.text(n.Data)
		return
	case xhtml.DocumentNode:
		m.children(n)
		return
	case xhtml.ElementNode:
	default:
		return
	}
	if skipTags[n.DataAtom] || hiddenNode(n) {
		return
	}
	if m.markSig && m.histStart < 0 && m.sigState != 1 && m.quote == 0 && !m.inline() && isReplyHistoryNode(n) {
		m.flush()
		m.histStart = m.out.Len()
	}
	if m.markSig && m.sigState == 0 && m.quote == 0 && !m.inline() && isSignatureNode(n) {
		m.flush()
		m.sigState, m.sigStart = 1, m.out.Len()
		m.node(n) // sigState 1: not detected again
		m.flush()
		m.sigState, m.sigEnd = 2, m.out.Len()
		return
	}
	switch n.DataAtom {
	case atom.Br:
		m.lineBreak()
		return
	case atom.Img:
		m.image(n)
		return
	case atom.A:
		m.anchor(n)
		return
	}
	if tag := inlineTags[n.DataAtom]; tag != "" {
		m.wrap(n, "<"+tag+">", "</"+tag+">")
		return
	}
	if blockTags[n.DataAtom] {
		m.block(n)
		return
	}
	if st := normStyle(n); st != "" {
		if open, closing := styleTags(st); open != "" {
			m.wrap(n, open, closing)
			return
		}
	}
	m.children(n)
}

var boldStyleRe = regexp.MustCompile(`(^|;)font-weight:(bold|bolder|[6-9]00)`)

var strikeStyleRe = regexp.MustCompile(`(^|;)text-decoration(-line)?:[^;]*line-through`)

// styleTags returns the inline tags a span's style asks for (bold, italic, struck through).
func styleTags(st string) (string, string) {
	open, closing := "", ""
	if boldStyleRe.MatchString(st) {
		open, closing = "<b>", "</b>"
	}
	if strings.Contains(st, "font-style:italic") {
		open, closing = open+"<i>", "</i>"+closing
	}
	if strikeStyleRe.MatchString(st) {
		open, closing = open+"<s>", "</s>"+closing
	}
	return open, closing
}

// wrap writes n's content between inline tags; content with blocks is written without them.
func (m *mdWriter) wrap(n *xhtml.Node, open, closing string) {
	if hasBlockDescendant(n) {
		m.children(n)
		return
	}
	if m.ownParagraphs() && m.hasOwnPicture(n) {
		m.wrapAround(n, open, closing)
		return
	}
	m.wrapInline(open, closing, func() { m.children(n) })
}

// wrapAround is wrap for content with pictures that get paragraphs of their own: the text on
// either side of them, and that of links around them, is wrapped by itself.
func (m *mdWriter) wrapAround(n *xhtml.Node, open, closing string) {
	for c := n.FirstChild; c != nil; {
		if c.DataAtom == atom.Img || m.hasOwnPicture(c) {
			switch c.DataAtom {
			case atom.Img:
				m.node(c)
			case atom.A:
				m.linkPictures(c, safeHref(attrVal(c, "href")))
				m.wrapInline(open, closing, func() { m.node(c) })
			default:
				if skipTags[c.DataAtom] || hiddenNode(c) {
					break
				}
				own, ownClosing := styleTags(normStyle(c))
				if tag := inlineTags[c.DataAtom]; tag != "" {
					own, ownClosing = "<"+tag+">", "</"+tag+">"
				}
				m.wrapAround(c, open+own, ownClosing+closing)
			}
			c = c.NextSibling
			continue
		}
		from := c
		for c != nil && c.DataAtom != atom.Img && !m.hasOwnPicture(c) {
			c = c.NextSibling
		}
		to := c
		m.wrapInline(open, closing, func() {
			for t := from; t != to; t = t.NextSibling {
				m.node(t)
			}
		})
	}
}

// inlineTags are the elements written as inline tags of the same meaning.
var inlineTags = map[atom.Atom]string{
	atom.B: "b", atom.Strong: "b", atom.I: "i", atom.Em: "i", atom.Cite: "i", atom.Dfn: "i",
	atom.Code: "code", atom.Kbd: "code", atom.Samp: "code", atom.Tt: "code",
	atom.S: "s", atom.Strike: "s", atom.Del: "s",
}

// wrapInline writes what write writes between inline tags.
func (m *mdWriter) wrapInline(open, closing string, write func()) {
	m.push()
	write()
	inner := m.pop()
	core := strings.TrimSpace(inner)
	if core == "" || core == "<br>" {
		m.cur().WriteString(inner)
		return
	}
	if strings.HasPrefix(inner, " ") {
		m.cur().WriteByte(' ')
	}
	m.cur().WriteString(open + core + closing)
}

func (m *mdWriter) anchor(n *xhtml.Node) {
	href := safeHref(attrVal(n, "href"))
	if href == "" || m.link > 0 {
		m.children(n)
		return
	}
	m.linkPictures(n, href)
	pending, hadText := m.space, m.lineText
	m.space = false
	m.push()
	m.link++
	m.children(n)
	m.link--
	label := trimBreaks(m.pop())
	if label == "" {
		m.space = pending || m.space
		return
	}
	if looksLikeURL(textContent(n)) {
		label = escapeMarkdown(shortURL(href))
	}
	m.writeLink(label, href, pending && hadText)
}

// linkPictures writes the pictures of a link, each in a paragraph of its own that leads to href;
// the link's text follows them. Within its line a picture would show as "[alt]" only.
func (m *mdWriter) linkPictures(n *xhtml.Node, href string) {
	if href == "" || !m.ownParagraphs() {
		return
	}
	bare := strings.TrimSpace(textContent(n)) == ""
	var walk func(*xhtml.Node)
	walk = func(c *xhtml.Node) {
		if c.Type != xhtml.ElementNode || skipTags[c.DataAtom] || hiddenNode(c) {
			return
		}
		if c.DataAtom == atom.Img {
			// An icon stays in the line with its description; without one, the link would be empty.
			alt := altText(c)
			if !m.drawn[c] && m.showsPicture(c) && (!smallInlineImage(c) || (bare && alt == "")) {
				if src := strings.TrimSpace(attrVal(c, "src")); isSafeWebURL(src) {
					m.remoteImgs++
				}
				m.writePicture(c, href)
				if m.drawn == nil {
					m.drawn = map[*xhtml.Node]bool{}
				}
				m.drawn[c] = true
			}
			return
		}
		for c := c.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(n)
}

// ownParagraphs reports whether a picture here can get a paragraph of its own.
func (m *mdWriter) ownParagraphs() bool {
	return m.imageParagraphs && !m.inline() && !m.item && m.pre == 0
}

// showsPicture reports an image that the reading view loads: embedded, or remote and allowed.
func (m *mdWriter) showsPicture(n *xhtml.Node) bool {
	src := strings.TrimSpace(attrVal(n, "src"))
	low := strings.ToLower(src)
	if pixelImage(n) {
		return false
	}
	return strings.HasPrefix(low, "cid:") || strings.HasPrefix(low, "data:image/") || (m.showRemote && isSafeWebURL(src))
}

// hasOwnPicture reports a picture inside n that is to get a paragraph of its own.
func (m *mdWriter) hasOwnPicture(n *xhtml.Node) bool {
	if !m.imageParagraphs {
		return false
	}
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		if c.Type != xhtml.ElementNode || skipTags[c.DataAtom] || hiddenNode(c) {
			continue
		}
		if (c.DataAtom == atom.Img && m.showsPicture(c) && !smallInlineImage(c)) || m.hasOwnPicture(c) {
			return true
		}
	}
	return false
}

// pictureWidthPrefix starts the title of a picture whose HTML gives its width: mails for sharp
// screens send pictures of twice the size they show. Only renderMailMarkdownBlock reads it.
const pictureWidthPrefix = "width="

// pictureWidth is the width an <img> asks for in pixels, 0 for none (or one in percent).
func pictureWidth(n *xhtml.Node) int {
	px := func(v string) int {
		w, err := strconv.ParseFloat(strings.TrimSuffix(strings.TrimSpace(v), "px"), 64)
		if err != nil || !(w >= 1 && w <= 4000) {
			return 0
		}
		return int(w)
	}
	for _, decl := range strings.Split(normStyle(n), ";") {
		if v, ok := strings.CutPrefix(strings.TrimSpace(decl), "width:"); ok {
			if w := px(v); w > 0 {
				return w
			}
		}
	}
	return px(attrVal(n, "width"))
}

// altText is a picture's description on one line: an empty line in it would end the paragraph.
func altText(n *xhtml.Node) string { return strings.Join(strings.Fields(attrVal(n, "alt")), " ") }

// writePicture writes a picture as a paragraph of its own, leading to href unless that is empty.
func (m *mdWriter) writePicture(n *xhtml.Node, href string) {
	heading := m.heading
	m.flush()
	title := ""
	if w := pictureWidth(n); w > 0 {
		title = ` "` + pictureWidthPrefix + strconv.Itoa(w) + `"`
	}
	img := "![" + escapeMarkdown(altText(n)) + "](" + markdownDest(strings.TrimSpace(attrVal(n, "src"))) + title + ")"
	if href != "" {
		img = "[" + img + "](" + markdownDest(href) + ")"
	}
	m.cur().WriteString(img)
	m.lineText = true
	m.flush()
	m.heading = heading
}

func (m *mdWriter) writeImage(n *xhtml.Node, alt, src string) {
	// The Markdown view shows a picture only in a paragraph of images alone; within text it
	// shows just "[alt]". So a picture mixed with text (Thunderbird writes
	// <p><img><br><br>Text</p>) gets a paragraph of its own; small icons stay in the line.
	if m.ownParagraphs() && !smallInlineImage(n) {
		m.writePicture(n, "")
		return
	}
	img := "![" + escapeMarkdown(alt) + "](" + markdownDest(src) + ")"
	b := m.cur()
	m.spaceBefore()
	b.WriteString(img)
	m.lineText = true
	m.space = true
}

// smallInlineImage reports an icon-sized image by its width and height attributes (at most 48 px,
// each that is given): such an image belongs in its line of text.
func smallInlineImage(n *xhtml.Node) bool {
	given, small := false, true
	for _, key := range []string{"width", "height"} {
		v := strings.TrimSuffix(strings.TrimSpace(attrVal(n, key)), "px")
		if f, err := strconv.ParseFloat(v, 64); err == nil && f > 0 {
			given = true
			small = small && f <= 48
		}
	}
	return given && small
}

func (m *mdWriter) image(n *xhtml.Node) {
	if m.drawn[n] {
		return
	}
	src := strings.TrimSpace(attrVal(n, "src"))
	alt := altText(n)
	low := strings.ToLower(src)
	isEmbedded := strings.HasPrefix(low, "cid:") || strings.HasPrefix(low, "data:image/")
	isRemote := strings.HasPrefix(low, "http://") || strings.HasPrefix(low, "https://")

	if isEmbedded && !pixelImage(n) {
		if m.link > 0 && alt != "" {
			m.text(alt)
			return
		}
		m.writeImage(n, alt, src)
		return
	}

	if m.link > 0 && alt != "" {
		switch {
		case !isRemote:
		case pixelImage(n):
			m.trackingPixels++
		case m.imageParagraphs && !m.item && !smallInlineImage(n) && isSafeWebURL(src):
			// It would show as a picture (linkPictures): the reader offers to load it.
			m.remoteImgs++
			if !m.showRemote {
				m.blocked++
			}
		}
		m.text(alt)
		return
	}
	// An image between words (an arrow in "old → new", an icon) keeps them apart.
	m.space = true
	if pixelImage(n) || src == "" {
		if isRemote && pixelImage(n) {
			m.trackingPixels++
		}
		return
	}
	if isRemote {
		m.remoteImgs++
		if m.showRemote && isSafeWebURL(src) {
			m.writeImage(n, alt, src)
			return
		}
		m.blocked++
		return
	}
	m.blocked++
}

func headingLevel(a atom.Atom) int {
	switch a {
	case atom.H1, atom.H2:
		return 3
	case atom.H3:
		return 4
	}
	return 5
}

func (m *mdWriter) block(n *xhtml.Node) {
	if m.inline() {
		// A block inside a link or <b>: a space keeps the words apart.
		m.space = true
		m.children(n)
		m.space = true
		return
	}
	switch n.DataAtom {
	case atom.Html, atom.Body:
		m.children(n)
		return
	case atom.Hr:
		m.rule()
		return
	case atom.Pre:
		m.flush()
		m.preBlock(n)
		return
	case atom.H1, atom.H2, atom.H3, atom.H4, atom.H5, atom.H6:
		m.flush()
		m.heading = headingLevel(n.DataAtom)
		m.children(n)
		m.flush()
		return
	case atom.Blockquote:
		m.flush()
		m.quote++
		m.children(n)
		m.flush()
		m.quote--
		return
	case atom.Ul, atom.Ol:
		m.flush()
		m.listSeq++
		m.lists = append(m.lists, mdList{ordered: n.DataAtom == atom.Ol, id: m.listSeq})
		m.children(n)
		m.flush()
		m.lists = m.lists[:len(m.lists)-1]
		return
	case atom.Li:
		m.flush()
		m.item, m.mark, m.itemRoot = true, "- ", 0
		if len(m.lists) > 0 {
			m.itemRoot = m.lists[0].id
		}
		if k := len(m.lists); k > 0 && m.lists[k-1].ordered {
			m.lists[k-1].n++
			m.mark = strconv.Itoa(m.lists[k-1].n) + ". "
		}
		m.inItem++
		m.children(n)
		m.inItem--
		m.flush()
		return
	case atom.Table:
		if rows := dataTableRows(n); rows != nil {
			m.flush()
			m.table(rows)
			return
		}
	case atom.Tr:
		if cells := simpleRowCells(n); cells != nil && !m.hasOwnPicture(n) {
			m.flush()
			m.row(cells)
			m.flush()
			return
		}
	}
	if m.inItem > 0 && m.item {
		// Paragraphs inside a list item stay in the item, on lines of their own.
		m.lineBreak()
		m.children(n)
		m.lineBreak()
		return
	}
	m.flush()
	if open, closing := styleTags(normStyle(n)); open != "" && !hasBlockDescendant(n) {
		m.wrap(n, open, closing)
	} else {
		m.children(n)
	}
	m.flush()
}

// dataTableRows returns the cells of a table that holds data – rows of the same number of cells
// (two or more, in two rows or more), no table inside and no pictures – so that it shows as a
// table. Mails lay themselves out with tables too; those return nil and read as text.
func dataTableRows(t *xhtml.Node) [][]*xhtml.Node {
	var rows [][]*xhtml.Node
	ok := true
	var walk func(n *xhtml.Node)
	walk = func(n *xhtml.Node) {
		for c := n.FirstChild; c != nil && ok; c = c.NextSibling {
			if c.Type != xhtml.ElementNode {
				continue
			}
			switch c.DataAtom {
			case atom.Thead, atom.Tbody, atom.Tfoot:
				walk(c)
			case atom.Caption, atom.Colgroup, atom.Col:
			case atom.Tr:
				if hiddenNode(c) {
					continue
				}
				var cells []*xhtml.Node
				for cell := c.FirstChild; cell != nil; cell = cell.NextSibling {
					if cell.Type != xhtml.ElementNode {
						continue
					}
					if (cell.DataAtom != atom.Td && cell.DataAtom != atom.Th) || hasLayoutContent(cell) {
						ok = false
						return
					}
					cells = append(cells, cell)
				}
				rows = append(rows, cells)
			default:
				ok = false
			}
		}
	}
	walk(t)
	if !ok || len(rows) < 2 {
		return nil
	}
	cols := len(rows[0])
	headerRow, anyHeader := true, false
	for i, r := range rows {
		if len(r) != cols || cols < 2 {
			return nil
		}
		for _, cell := range r {
			if cell.DataAtom == atom.Th {
				anyHeader = true
			} else if i == 0 {
				headerRow = false
			}
		}
	}
	// A header row on top makes a table. Header cells elsewhere (on the left: "Status | Open")
	// make a list of fields, which reads better as lines; so do two columns without headers.
	switch {
	case headerRow && anyHeader:
		return rows
	case !anyHeader && cols >= 3:
		return rows
	}
	return nil
}

// hasLayoutContent reports a table or a picture inside a cell: the table lays out a mail.
func hasLayoutContent(n *xhtml.Node) bool {
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		if c.Type != xhtml.ElementNode {
			continue
		}
		if c.DataAtom == atom.Table || (c.DataAtom == atom.Img && !pixelImage(c)) || hasLayoutContent(c) {
			return true
		}
	}
	return false
}

// table writes rows as a Markdown table, the first row as its header.
func (m *mdWriter) table(rows [][]*xhtml.Node) {
	prefix := strings.Repeat("> ", m.quote)
	var b strings.Builder
	for i, r := range rows {
		if i > 0 {
			b.WriteString("\n")
		}
		b.WriteString(prefix + "|")
		for _, cell := range r {
			m.push()
			m.lineText, m.space = false, false
			m.children(cell)
			txt := trimBreaks(strings.Join(strings.Fields(m.pop()), " "))
			b.WriteString(" " + txt + " |") // the text arrives escaped, "|" as "\|"
		}
		if i == 0 {
			b.WriteString("\n" + prefix + "|" + strings.Repeat(" --- |", len(r)))
		}
	}
	m.space, m.lineText = false, false
	m.writeBlock(b.String(), false)
}

// simpleRowCells returns the cells of a table row that holds only inline content (a row of
// short cells, as "Status | Open"), else nil.
func simpleRowCells(tr *xhtml.Node) []*xhtml.Node {
	var cells []*xhtml.Node
	for c := tr.FirstChild; c != nil; c = c.NextSibling {
		if c.Type != xhtml.ElementNode {
			continue
		}
		if c.DataAtom != atom.Td && c.DataAtom != atom.Th {
			return nil
		}
		if hiddenNode(c) {
			continue
		}
		if hasBlockDescendant(c) {
			return nil
		}
		cells = append(cells, c)
	}
	if len(cells) < 2 {
		return nil
	}
	return cells
}

// row writes the cells of a simple row on one line, apart by " · ".
func (m *mdWriter) row(cells []*xhtml.Node) {
	var parts []string
	for _, cell := range cells {
		m.push()
		m.lineText = false
		m.space = false
		if cell.DataAtom == atom.Th {
			m.wrap(cell, "<b>", "</b>")
		} else {
			m.children(cell)
		}
		if s := trimBreaks(m.pop()); s != "" {
			parts = append(parts, s)
		}
	}
	m.space = false
	if len(parts) > 0 {
		m.cur().WriteString(strings.Join(parts, " · "))
		m.lineText = true
	}
}

// preBlock writes preformatted text as a fenced code block.
func (m *mdWriter) preBlock(n *xhtml.Node) {
	var b strings.Builder
	var walk func(*xhtml.Node)
	walk = func(n *xhtml.Node) {
		switch {
		case n.Type == xhtml.TextNode:
			b.WriteString(n.Data)
		case n.Type == xhtml.ElementNode && n.DataAtom == atom.Br:
			b.WriteByte('\n')
		case n.Type == xhtml.ElementNode && (skipTags[n.DataAtom] || hiddenNode(n)):
			return
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(n)
	code := strings.Map(func(r rune) rune {
		if invisibleRune(r) && r != '\n' {
			return -1
		}
		return r
	}, strings.Trim(b.String(), "\n"))
	if strings.TrimSpace(code) == "" {
		return
	}
	fence := "```"
	for strings.Contains(code, fence) {
		fence += "`"
	}
	prefix := strings.Repeat("> ", m.quote)
	lines := strings.Split(code, "\n")
	for i, l := range lines {
		lines[i] = prefix + l
	}
	m.writeBlock(prefix+fence+"\n"+strings.Join(lines, "\n")+"\n"+prefix+fence, false)
}

// Plain text
// ----------

// bracketURLRe matches a line that is only a URL in brackets, as Atlassian writes a link's
// address on the line after its text.
var bracketURLRe = regexp.MustCompile(`^\s*[\[<](https?://[^\s<>\[\]]+)[\]>]\s*$`)

// quoteDepth splits a plain-text line into its quote depth ("> > ") and its text.
func quoteDepth(line string) (int, string) {
	depth := 0
	rest := line
	for {
		t := strings.TrimLeft(rest, " ")
		if !strings.HasPrefix(t, ">") {
			break
		}
		depth++
		rest = strings.TrimPrefix(t[1:], " ")
	}
	if depth == 0 {
		return 0, line
	}
	return depth, rest
}

// plainMailMarkdown converts a plain-text mail: paragraphs at blank lines, line breaks kept,
// quotes as block quotes, URLs as short links.
func plainMailMarkdown(src string) string {
	src = strings.ReplaceAll(strings.ReplaceAll(src, "\r\n", "\n"), "\r", "\n")
	lines := strings.Split(strings.TrimSpace(src), "\n")
	m := newMDWriter(false)
	for i := 0; i < len(lines); i++ {
		depth, text := quoteDepth(strings.TrimRight(lines[i], " \t"))
		if depth != m.quote {
			m.flush()
			m.quote = depth
		}
		if strings.TrimSpace(text) == "" {
			m.flush()
			continue
		}
		m.lineBreak()
		// "Title" followed by a line "[https://…]": the title becomes the link.
		if i+1 < len(lines) && !urlRe.MatchString(text) {
			nd, next := quoteDepth(strings.TrimRight(lines[i+1], " \t"))
			if sub := bracketURLRe.FindStringSubmatch(next); nd == depth && sub != nil && utf8.RuneCountInString(strings.TrimSpace(text)) <= 200 {
				label := strings.TrimSpace(text)
				lead := text[:len(text)-len(strings.TrimLeft(text, " \t"))]
				m.textRun(lead)
				m.writeLink(escapeMarkdown(label), sub[1], false)
				i++
				continue
			}
		}
		m.text(text)
	}
	return m.result()
}

// Rendering
// ---------

func (a *App) bodyMarkdownOpts() *markdown.Options {
	if a.widgets.mdBody.Theme == nil {
		a.widgets.mdBody.Theme = &markdown.Theme{FontSize: 13.5, BlockSpacing: 0.7}
		a.widgets.mdBody.WrapCode = true
		// Only what the converter writes: no math (\( \) would read as TeX), footnotes, tables
		// or autolinks.
		a.widgets.mdBody.Extensions = parser.ExtStrikethrough
		a.widgets.mdBody.LoadImage = a.loadMailImage
		a.widgets.mdBody.Block = a.renderMailMarkdownBlock
		a.widgets.mdBody.LinkMenu = a.buildMarkdownLinkMenu
		// OnLink reports whether it handled the link. Only in-document #anchors fall back to
		// mygo's own scrolling; every other link (including unsafe schemes, which are dropped)
		// is handled here so mygo never opens it on its own.
		a.widgets.mdBody.OnLink = func(u string) bool {
			u = strings.TrimSpace(u)
			if strings.HasPrefix(u, "#") {
				return false
			}
			a.openSafeMailLink(u)
			return true
		}
	}
	// The body stays selectable on phones too: with mygo 1.0 finger taps still reach links, and a
	// long press offers Copy / Select All (the old mygo 0.10 ShareSelection workaround is gone).
	a.widgets.mdBody.ShareSelection = false
	return &a.widgets.mdBody
}

// openSafeMailLink handles a link clicked inside a mail body (Markdown or sandboxed HTML).
// Only mailto: and safe http(s):// URLs are dispatched; all other schemes are silently dropped.
func (a *App) openSafeMailLink(rawURL string) bool {
	u := strings.TrimSpace(rawURL)
	if u == "" || strings.ContainsAny(u, "\r\n\t\x00") {
		return false
	}
	if len(u) >= 7 && strings.EqualFold(u[:7], "mailto:") {
		a.emitUpdate(func() {
			a.OpenComposeFromMailto(u)
		})
		return true
	}
	if isSafeWebURL(u) {
		a.emitUpdate(func() { a.checkedMailLink(u, a.openInBrowser) })
		return true
	}
	return false
}

// openInBrowser opens a web address in the system's browser, off the UI thread.
func (a *App) openInBrowser(target string) {
	go func() {
		if err := openExternalURLFn(target); err != nil {
			a.emitUpdate(func() {
				a.toast(a.tr("Link konnte nicht geöffnet werden: ", "Could not open link: ")+err.Error(), "error")
			})
		}
	}()
}

// mailtoAddressForCopy extracts the clean recipient email address(es) from a mailto: URI.
func mailtoAddressForCopy(rawURL string) string {
	s := strings.TrimSpace(rawURL)
	if len(s) < 7 || !strings.EqualFold(s[:7], "mailto:") {
		return s
	}
	addr := s[7:]
	if q := strings.IndexByte(addr, '?'); q >= 0 {
		addr = addr[:q]
	}
	if dec, err := url.PathUnescape(addr); err == nil && strings.TrimSpace(dec) != "" {
		addr = dec
	}
	return strings.TrimSpace(addr)
}

// buildMarkdownLinkMenu provides a right-click context menu on links inside mail bodies and AI
// markdown output so users can copy link URLs / email addresses directly without selecting text.
func (a *App) buildMarkdownLinkMenu(m *ui.Menu, rawURL string) {
	a.linkMenuItems(m, rawURL)
	m.Separator()
	m.EditItems()
}

// linkMenuItems adds what can be done with a link of a mail.
func (a *App) linkMenuItems(m *ui.Menu, rawURL string) {
	u := strings.TrimSpace(rawURL)
	if len(u) >= 7 && strings.EqualFold(u[:7], "mailto:") {
		addr := mailtoAddressForCopy(u)
		if addr != "" {
			m.Item(a.tr("E-Mail-Adresse kopieren", "Copy Email Address")).OnClick(func() {
				clipboardWriteTextFn(addr)
				a.toast(a.tr("E-Mail-Adresse kopiert", "Email address copied"), "success")
				a.notifyUI()
			})
		}
		m.Item(a.tr("E-Mail schreiben", "Compose Email")).OnClick(func() {
			a.OpenComposeFromMailto(u)
			a.notifyUI()
		})
		return
	}
	if isSafeWebURL(u) {
		m.Item(a.tr("Link-Adresse kopieren", "Copy Link Address")).OnClick(func() {
			clipboardWriteTextFn(a.mailLinkTarget(a.selectedMsg, u))
			a.toast(a.tr("Link in Zwischenablage kopiert", "Link copied to clipboard"), "success")
			a.notifyUI()
		})
		m.Item(a.tr("Im Browser öffnen", "Open in Browser")).OnClick(func() {
			a.checkedMailLink(u, a.openInBrowser)
		})
		if !a.isPhone() && a.preview.host != nil {
			m.Item(a.tr("In Web-Vorschau öffnen", "Open in Web Preview")).OnClick(func() {
				a.checkedMailLink(u, func(link string) {
					a.preview.open = true
					a.LoadPreviewURL(link, "")
				})
				a.notifyUI()
			})
		}
	}
}

// renderMailBody shows the open mail's body, formatted from its HTML or from its text version.
func (a *App) renderMailBody(msg *backend.MessageDetail) {
	senderAllowed := a.senderRemoteImagesAllowed(msg.From)
	showRemote := a.readerRemoteImagesAllowedForMsg(msg)
	if a.readerBody.MsgID != msg.ID || a.readerBody.ShowRemote != showRemote {
		a.resetReaderImages(msg.ID)
		a.showReaderImages(msg, showRemote)
	}
	body := &a.readerBody
	md, split := body.Markdown, body.MarkdownSig
	plain := body.FromHTML && a.readerPlain && !a.readerSource && !a.readerHTML
	if plain {
		md, split = body.Plain, body.PlainSig
	}
	a.renderSecurityNote(msg)
	imagesRow := !plain && !a.readerSource && (body.BlockedImages > 0 || (body.ShowRemote && body.RemoteImages > 0))
	// The view mode sits in the ⋯ menu (desktop toolbar, phone sheet); a chip leads back from
	// the HTML, text, or source view.
	if imagesRow || a.readerMode() != 0 {
		ui.Row().Style(style.Width(style.Fill), style.Align(style.Center), style.Gap(6), style.Wrap(true)).Children(func() {
			if body.BlockedImages > 0 && !plain && !a.readerSource {
				ui.Icon(iconImageOff).Style(style.Width(13), style.Height(13), style.TextColor(style.Palette.TextMuted))
				ui.Text(blockedImagesLabel(a, body.BlockedImages)).Style(style.FontSize(11.5), style.TextColor(style.Palette.TextMuted)).
					Tooltip(a.tr("Externe Bilder sind aus Datenschutzgründen blockiert, bis du sie für diese Mail erlaubst.", "Remote images are blocked for privacy until you allow them for this email."))
				softBtn("img-show", iconImage, a.tr("Bilder anzeigen", "Show Images"), a.tr("Externe Bilder für diese Mail laden", "Load remote images for this email")).OnClick(func() {
					a.setReaderRemoteImagesAllowed(msg.ID, true)
					a.showReaderImages(msg, true)
					if a.readerHTML {
						a.loadReaderHTML(context.Background(), msg)
					}
					a.notifyUI()
				})
				if extractSenderEmail(msg.From) != "" {
					softBtn("img-allow-sender", nil, a.tr("Absender immer erlauben", "Always allow sender"), "").OnClick(func() {
						a.SetSenderRemoteImagesAllowed(msg.From, true)
						a.setReaderRemoteImagesAllowed(msg.ID, true)
						a.showReaderImages(msg, true)
						if a.readerHTML {
							a.loadReaderHTML(context.Background(), msg)
						}
						a.toast(a.trf("Bilder von %s werden ab jetzt immer geladen", "Remote images from %s will always load", extractSenderEmail(msg.From)), "success")
						a.notifyUI()
					})
				}
			} else if body.ShowRemote && body.RemoteImages > 0 && !plain && !a.readerSource {
				ui.Icon(iconImage).Style(style.Width(13), style.Height(13), style.TextColor(style.Palette.Accent))
				lbl := a.tr("Externe Bilder geladen", "Remote images shown")
				if senderAllowed {
					lbl = a.tr("Bilder erlaubt (Absender-Allowlist)", "Images allowed (sender allowlist)")
				}
				ui.Text(lbl).Style(style.FontSize(11.5), style.TextColor(style.Palette.TextMuted))
				if senderAllowed {
					softBtn("img-revoke-sender", nil, a.tr("Bilder nicht mehr laden", "Stop loading images"), "").OnClick(func() {
						a.SetSenderRemoteImagesAllowed(msg.From, false)
						a.setReaderRemoteImagesAllowed(msg.ID, false)
						a.showReaderImages(msg, false)
						if a.readerHTML {
							a.loadReaderHTML(context.Background(), msg)
						}
						a.notifyUI()
					})
				} else {
					softBtn("img-hide", nil, a.tr("Ausblenden", "Hide"), "").OnClick(func() {
						a.setReaderRemoteImagesAllowed(msg.ID, false)
						a.showReaderImages(msg, false)
						if a.readerHTML {
							a.loadReaderHTML(context.Background(), msg)
						}
						a.notifyUI()
					})
				}
			}
			ui.Spacer()
			if mode := a.readerMode(); mode != 0 && (body.FromHTML || mode == 2) {
				lbl := a.tr("Textansicht", "Plain text view")
				switch mode {
				case 2:
					lbl = a.tr("Quelltext", "Source view")
				case 3:
					lbl = a.tr("HTML (Original)", "HTML (Original)")
				}
				back := a.tr("Formatiert", "Formatted")
				if !body.FromHTML {
					back = a.tr("Text", "Text")
				}
				chip := ui.ButtonBase().Key("body-view-chip").Style(style.Padding(3, 9), style.Radius(999), style.Gap(6), style.Align(style.Center),
					style.Background(withAlpha(style.Palette.Accent, 0.12)), style.BorderWidth(1), style.BorderColor(withAlpha(style.Palette.Accent, 0.35)),
					style.Hover(style.Background(withAlpha(style.Palette.Accent, 0.2)))).
					Label(lbl).Tooltip(a.tr("Zurück zur Ansicht „", "Back to the ") + back + a.tr("“", " view"))
				chip.Children(func() {
					ui.Text(lbl).Style(style.FontSize(11.5), style.TextColor(style.Palette.Accent), style.SingleLine(true))
					ui.Icon(iconX).Style(style.Width(11), style.Height(11), style.TextColor(style.Palette.Accent))
				})
				chip.OnClick(func() {
					a.setReaderMode(context.Background(), msg, 0)
					a.notifyUI()
				})
			}
		})
	}
	if a.readerSource {
		a.renderSourceInspector(msg)
		return
	}
	if a.readerHTML {
		a.renderMailHTML(msg)
		return
	}
	if strings.TrimSpace(md) == "" {
		if !msg.Security.Readable() {
			ui.Text(a.tr("(Inhalt verschlüsselt)", "(Content encrypted)")).Style(style.FontSize(13), style.TextColor(style.Palette.TextMuted))
			return
		}
		ui.Text(a.tr("(Kein Textinhalt)", "(No text content)")).Style(style.FontSize(13), style.TextColor(style.Palette.TextMuted))
		return
	}
	if plain && a.isPhone() {
		// Touch selection of words with handles works in text fields only: show the text view as
		// a read-only field so a long press picks a word and drags out the selection.
		a.readerSelectText = phoneSelectableBodyText(msg, body.Plain)
		ui.Text(a.tr("Lange drücken, um Text zu markieren", "Long-press to select text")).Style(style.FontSize(11.5), style.TextColor(style.Palette.TextMuted))
		a.textArea(&a.readerSelectText).ReadOnly(true).Key("mail-body-sel-"+msg.ID).
			Style(style.Width(style.Fill), style.FontSize(14), style.MinHeight(200), style.Padding(8, 0, 0, 0))
		return
	}
	mv := a.renderBodyMarkdown("mail-body-"+msg.ID, md, split)
	if a.isPhone() {
		// Keep the first line clear of the view-mode buttons above (> 14 DIPs touchReach).
		mv.Style(style.Padding(8, 0, 0, 0))
	}
}

func buildFallbackMessageSource(msg *backend.MessageDetail) mailengine.MessageSource {
	if msg == nil {
		return mailengine.MessageSource{}
	}
	var hdrs []mailengine.MessageHeaderLine
	add := func(name, val string) {
		val = strings.TrimSpace(val)
		if val != "" {
			hdrs = append(hdrs, mailengine.MessageHeaderLine{Name: name, Value: val})
		}
	}
	add("From", msg.From)
	if len(msg.To) > 0 {
		add("To", strings.Join(msg.To, ", "))
	}
	if len(msg.CC) > 0 {
		add("Cc", strings.Join(msg.CC, ", "))
	}
	if len(msg.BCC) > 0 {
		add("Bcc", strings.Join(msg.BCC, ", "))
	}
	add("Date", msg.Date)
	add("Subject", msg.Subject)
	if msg.MessageID != "" {
		add("Message-ID", "<"+msg.MessageID+">")
	}
	if len(msg.Headers) > 0 {
		keys := make([]string, 0, len(msg.Headers))
		for k := range msg.Headers {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			add(k, msg.Headers[k])
		}
	}
	var sb strings.Builder
	for _, h := range hdrs {
		sb.WriteString(h.Name)
		sb.WriteString(": ")
		sb.WriteString(h.Value)
		sb.WriteByte('\n')
	}
	sb.WriteByte('\n')
	body := msg.BodyText
	if strings.TrimSpace(body) == "" {
		body = msg.BodyHtml
	}
	sb.WriteString(body)
	raw := sb.String()
	return mailengine.MessageSource{
		MessageID:  msg.ID,
		Headers:    hdrs,
		RawSource:  raw,
		TotalBytes: len(raw),
	}
}

func (a *App) ensureMessageSourceLoaded(ctx context.Context, msg *backend.MessageDetail) {
	if msg == nil || msg.ID == "" {
		return
	}
	if a.readerSourceMsgID == msg.ID && (a.readerSourceBusy || a.readerSourceData.MessageID == msg.ID || a.readerSourceErr != "") {
		return
	}
	a.readerSourceMsgID = msg.ID
	a.readerSourceErr = ""
	a.readerSourceData = mailengine.MessageSource{}
	dc := a.opts.Direct
	if dc == nil {
		a.readerSourceBusy = false
		a.readerSourceData = buildFallbackMessageSource(msg)
		return
	}
	msgID := msg.ID
	a.readerSourceBusy = true
	go func() {
		c, cancel := context.WithTimeout(ctx, 20*time.Second)
		defer cancel()
		src, err := dc.ReadMessageSource(c, msgID)
		a.emitUpdate(func() {
			if a.readerSourceMsgID != msgID {
				return
			}
			a.readerSourceBusy = false
			if err != nil {
				a.readerSourceErr = a.errText(err)
				return
			}
			a.readerSourceData = src
		})
	}()
}

// fencedCodeMarkdown wraps text in a Markdown tilde code fence longer than any tilde run in text.
func fencedCodeMarkdown(text string) string {
	maxRun := 2
	run := 0
	for i := 0; i < len(text); i++ {
		if text[i] == '~' {
			run++
			if run > maxRun {
				maxRun = run
			}
		} else {
			run = 0
		}
	}
	fence := strings.Repeat("~", maxRun+1)
	if !strings.HasSuffix(text, "\n") {
		text += "\n"
	}
	return fence + "text\n" + text + fence
}

func formatSourceDisplayText(src mailengine.MessageSource, onlyHeaders bool, filter string) (text string, matchedCount int, totalCount int) {
	q := strings.ToLower(strings.TrimSpace(filter))
	if onlyHeaders {
		totalCount = len(src.Headers)
		var sb strings.Builder
		for _, h := range src.Headers {
			line := h.Name + ": " + h.Value
			if q != "" && !strings.Contains(strings.ToLower(line), q) {
				continue
			}
			matchedCount++
			sb.WriteString(line)
			sb.WriteByte('\n')
		}
		return sb.String(), matchedCount, totalCount
	}
	raw := src.RawSource
	if q == "" {
		return raw, 0, len(src.Headers)
	}
	lines := strings.Split(raw, "\n")
	totalCount = len(lines)
	var sb strings.Builder
	for _, ln := range lines {
		if strings.Contains(strings.ToLower(ln), q) {
			matchedCount++
			sb.WriteString(ln)
			sb.WriteByte('\n')
		}
	}
	return sb.String(), matchedCount, totalCount
}

func (a *App) renderMailSource(msg *backend.MessageDetail) {
	a.ensureMessageSourceLoaded(context.Background(), msg)

	src := a.readerSourceData
	if src.MessageID != msg.ID && !a.readerSourceBusy {
		src = buildFallbackMessageSource(msg)
	}
	onlyHdr := a.readerSourceOnlyHdr
	filterSig := a.strSig(&a.readerSourceFilter)

	ui.Column().Key("mail-src-box-"+msg.ID).Style(style.Width(style.Fill), style.Gap(8)).Children(func() {
		// Compact toolbar: Full Raw vs Headers-Only, live filter, and 1-click Copy.
		ui.Row().Style(style.Width(style.Fill), style.Gap(6), style.Wrap(true), style.Align(style.Center)).Children(func() {
			subIdx := 0
			if a.readerSourceOnlyHdr {
				subIdx = 1
			}
			subSig := ui.NewSignal(subIdx)
			ui.Segmented(subSig, a.tr("Header + Quelltext", "Headers + Raw"), a.tr("Nur Header", "Headers only")).Key("src-submode").OnChange(func() {
				a.readerSourceOnlyHdr = subSig.Peek() == 1
				a.notifyUI()
			})
			// Typing re-renders only the filtered view below (its signal), not the window.
			a.textInput(&a.readerSourceFilter).
				Placeholder(a.tr("Header / Text filtern (z. B. X-, List-Id, Received)…", "Filter headers / text (e.g. X-, List-Id, Received)…")).Key("src-filter").
				Style(style.Grow(1))
			ui.Button(a.tr("Kopieren", "Copy")).Key("src-copy").Style(tapStyle(style.Padding(3, 9))...).OnClick(func() {
				defer a.notifyUI()
				displayText, _, _ := formatSourceDisplayText(src, onlyHdr, a.readerSourceFilter)
				if displayText != "" {
					mygo.Clipboard.WriteText(displayText)
					a.toast(a.tr("Quelltext / Header in Zwischenablage kopiert", "Source / headers copied to clipboard"), "success")
				}
			})
			if a.opts.Direct != nil {
				ui.Button(a.tr("Als .eml speichern", "Save as .eml")).Key("src-eml").Style(tapStyle(style.Padding(3, 9))...).OnClick(func() {
					a.SaveSelectedMessageEML(context.Background())
				})
			}
		})

		if a.readerSourceBusy {
			ui.Row().Style(style.Width(style.Fill), style.Gap(8), style.Align(style.Center), style.Padding(8, 0)).Children(func() {
				ui.Spinner()
				ui.Text(a.tr("Lade vollständige Header & Quelltext…", "Loading full headers & raw source…")).Style(style.FontSize(12), style.TextColor(style.Palette.TextMuted))
			})
			return
		}
		if a.readerSourceErr != "" {
			ui.Row().Style(style.Width(style.Fill), style.Padding(8, 10), style.Radius(6), style.Background(withAlpha(style.Palette.Danger, 0.12)), style.BorderWidth(1), style.BorderColor(withAlpha(style.Palette.Danger, 0.35))).Children(func() {
				ui.Text(a.tr("Quelltext konnte nicht geladen werden: ", "Could not load raw source: ")+a.readerSourceErr).Style(style.FontSize(12), style.TextColor(style.Palette.Danger), style.Grow(1))
				softBtn("src-retry", nil, a.tr("Erneut versuchen", "Try again"), "").OnClick(func() {
					a.readerSourceMsgID, a.readerSourceErr = "", ""
					a.notifyUI()
				})
			})
		}

		ui.DynamicOn(filterSig.Get, func(filter string) {
			displayText, matchedCount, totalCount := formatSourceDisplayText(src, onlyHdr, filter)
			// Summary metadata line
			metaParts := []string{
				a.trf("%d Header", "%d headers", len(src.Headers)),
				formatByteSize(int64(src.TotalBytes)),
			}
			if strings.TrimSpace(filter) != "" {
				if onlyHdr {
					metaParts = append(metaParts, a.trf("%d / %d Treffer", "%d / %d matches", matchedCount, totalCount))
				} else {
					metaParts = append(metaParts, a.trf("%d passende Zeilen", "%d matching lines", matchedCount))
				}
			}
			if src.Truncated {
				metaParts = append(metaParts, a.tr("Gekürzt ab 128 KB (komplett über „Als .eml speichern“)", "Truncated at 128 KB (use “Save as .eml” for full file)"))
			}
			ui.Text(strings.Join(metaParts, " · ")).Style(style.FontSize(11), style.TextColor(style.Palette.TextMuted))

			if strings.TrimSpace(displayText) == "" {
				ui.Text(a.tr("Keine passenden Header oder Zeilen gefunden.", "No matching headers or lines found.")).Style(style.FontSize(12.5), style.TextColor(style.Palette.TextMuted))
				return
			}
			markdown.View(fencedCodeMarkdown(displayText), a.bodyMarkdownOpts()).Key("mail-src-view-"+msg.ID).Style(style.Width(style.Fill), style.MaxWidth(980))
		})
	})
}

// renderSecurityNote says that a mail is encrypted or signed.
func (a *App) renderSecurityNote(msg *backend.MessageDetail) {
	sec := msg.Security
	if !sec.Encrypted && !sec.Signed {
		return
	}

	var lines []string
	if sec.Encrypted {
		switch {
		case sec.Readable():
			if sec.PGP {
				lines = append(lines, a.tr("OpenPGP-verschlüsselt & lokal entschlüsselt. Aus Datenschutzgründen werden verschlüsselte Mails nie an KI-Anbieter gesendet.",
					"OpenPGP encrypted & decrypted locally. For privacy, encrypted emails are never sent to AI providers."))
			} else if sec.SMIME {
				lines = append(lines, a.tr("S/MIME-verschlüsselt & lokal entschlüsselt. Aus Datenschutzgründen werden verschlüsselte Mails nie an KI-Anbieter gesendet.",
					"S/MIME encrypted & decrypted locally. For privacy, encrypted emails are never sent to AI providers."))
			} else {
				lines = append(lines, a.tr("Verschlüsselt & lokal entschlüsselt. Aus Datenschutzgründen werden verschlüsselte Mails nie an KI-Anbieter gesendet.",
					"Encrypted & decrypted locally. For privacy, encrypted emails are never sent to AI providers."))
			}
		case sec.PGP:
			msgErr := a.tr("OpenPGP-verschlüsselt. MailCove konnte den Inhalt nicht entschlüsseln (Schlüssel unter Einstellungen → Konten → S/MIME & PGP importieren).",
				"OpenPGP encrypted. MailCove could not decrypt this email (import secret key under Settings → Accounts → S/MIME & PGP).")
			if sec.Error != "" {
				msgErr += " (" + sec.Error + ")"
			}
			lines = append(lines, msgErr)
		default:
			msgErr := a.tr("S/MIME-verschlüsselt. MailCove konnte den Inhalt nicht entschlüsseln (Zertifikat unter Einstellungen → Konten → S/MIME & PGP importieren).",
				"S/MIME encrypted. MailCove could not decrypt this email (import certificate under Settings → Accounts → S/MIME & PGP).")
			if sec.Error != "" {
				msgErr += " (" + sec.Error + ")"
			}
			lines = append(lines, msgErr)
		}
	}
	if sec.Signed {
		switch {
		case sec.PGP && !sec.SMIME && sec.SignatureValid && sec.SignerAddressMismatch:
			lines = append(lines, a.trf("WARNUNG: OpenPGP-Signatur gültig für %s, weicht aber von der Absender-Adresse ab!",
				"WARNING: OpenPGP signature valid for %s, but does not match the From address!", sec.SignerEmail))
		case sec.PGP && !sec.SMIME && sec.SignatureValid:
			who := sec.SignerEmail
			if sec.SignerSubject != "" && !strings.EqualFold(sec.SignerSubject, who) {
				who = sec.SignerSubject
			}
			lines = append(lines, a.trf("OpenPGP-Signatur gültig (%s · %s)",
				"OpenPGP signature valid (%s · %s)", who, sec.SignerIssuer))
		case sec.PGP && !sec.SMIME && sec.SignatureError != "":
			lines = append(lines, a.trf("OpenPGP-Signatur nicht verifizierbar (%s)",
				"OpenPGP signature could not be verified (%s)", sec.SignatureError))
		case sec.PGP && !sec.SMIME:
			lines = append(lines, a.tr("Mit OpenPGP signiert — Absender-Public-Key nicht im Schlüsselbund.",
				"Signed with OpenPGP — sender public key not in keyring."))
		case sec.SMIME && sec.SignatureValid && sec.SignerAddressMismatch:
			lines = append(lines, a.trf("WARNUNG: S/MIME-Signatur gültig für %s, weicht aber von der Absender-Adresse ab!",
				"WARNING: S/MIME signature valid for %s, but does not match the From address!", sec.SignerEmail))
		case sec.SMIME && sec.SignatureValid && sec.SignatureTrusted:
			who := sec.SignerEmail
			if sec.SignerSubject != "" && !strings.EqualFold(sec.SignerSubject, who) {
				who = sec.SignerSubject + " <" + who + ">"
			}
			lines = append(lines, a.trf("S/MIME-Signatur gültig & vertrauenswürdig (%s · Aussteller: %s)",
				"S/MIME signature valid & trusted (%s · Issuer: %s)", who, sec.SignerIssuer))
		case sec.SMIME && sec.SignatureValid:
			lines = append(lines, a.trf("S/MIME-Signatur kryptografisch gültig (%s), Zertifikatskette nicht im System-Vertrauensspeicher.",
				"S/MIME signature cryptographically valid (%s), certificate chain not in system trust store.", sec.SignerEmail))
		case sec.SMIME && !sec.SignatureValid:
			lines = append(lines, a.tr("WARNUNG: S/MIME-Signatur ungültig — Nachricht wurde möglicherweise verändert!",
				"WARNING: S/MIME signature invalid — message may have been tampered with!"))
		default:
			lines = append(lines, a.tr("Signiert (PGP/S/MIME).", "Signed (PGP/S/MIME)."))
		}
	}
	secTint := style.Color{}
	secIcon := iconSignature
	switch {
	case (sec.SMIME || sec.PGP) && sec.Signed && (!sec.SignatureValid || sec.SignerAddressMismatch):
		secTint = style.Palette.Danger
	case sec.Encrypted && !sec.Readable():
		secTint = style.Palette.Warning
		secIcon = iconLock
	case sec.Encrypted || (sec.SignatureValid && (sec.SignatureTrusted || sec.PGP)):
		secTint = style.Palette.Success
		secIcon = iconLock
	case sec.SMIME && sec.SignatureValid:
		secTint = style.Palette.Warning
	}
	boxBg := style.Palette.Surface
	boxBorder := style.Palette.Border
	iconClr := style.Palette.TextMuted
	lineClr := style.Palette.TextMuted
	if secTint.IsSet() {
		boxBg = withAlpha(secTint, 0.08)
		boxBorder = withAlpha(secTint, 0.32)
		iconClr = secTint
		if secTint == style.Palette.Danger || secTint == style.Palette.Warning {
			lineClr = style.Palette.Text
		}
	}
	ui.Row().Key("sec-note").Style(style.Width(style.Fill), style.Align(style.Center), style.Gap(8), style.Padding(7, 10), style.Radius(8), style.Background(boxBg), style.BorderWidth(1), style.BorderColor(boxBorder)).Children(func() {
		ui.Icon(secIcon).Style(style.Width(14), style.Height(14), style.TextColor(iconClr), style.NoShrink(true))
		ui.Column().Style(style.Grow(1), style.Gap(2)).Children(func() {
			for _, line := range lines {
				ui.Text(line).Style(style.FontSize(11.5), style.TextColor(lineClr))
			}
		})
	})
}

func blockedImagesLabel(a *App, n int) string {
	if n == 1 {
		return a.tr("1 Bild nicht geladen", "1 image not loaded")
	}
	return a.trf("%d Bilder nicht geladen", "%d images not loaded", n)
}

// phoneSelectableBodyText is the mail's plain text for the phone's selectable text view.
func phoneSelectableBodyText(msg *backend.MessageDetail, plainMarkdown string) string {
	if t := strings.TrimSpace(msg.BodyText); t != "" {
		return t
	}
	return strings.TrimSpace(plainMarkdown)
}
