package nativeui

import (
	"net/netip"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	xhtml "golang.org/x/net/html"
	"golang.org/x/net/html/atom"
	"golang.org/x/net/idna"
	"golang.org/x/net/publicsuffix"
	"golang.org/x/text/unicode/norm"

	"github.com/diver80/mailcove/internal/backend"
)

// A link whose text names one site and that leads to another ("https://bank.example" going to
// evil.example) is the oldest phishing trick. Such a link opens only after a question that shows
// both. The check is local: a mail's links are listed when it is opened, and looked up
// when one is clicked.

// linkWarnState is the question before a misleading link opens (UI thread only).
type linkWarnState struct {
	open  bool
	shown string // the site the link's text names
	host  string // the host it leads to
	next  string // the site the target passes on to, when its address says so (click trackers)
	run   func() // opens the link
}

// readerLink is a link of a mail whose text names another site than the one it leads to.
type readerLink struct {
	host  string // where it leads
	key   string // its address, see mailLinkKey
	shown string // the host its text names
}

// mailLinks are the web links of one mail.
type mailLinks struct {
	misleading []readerLink
	honest     map[string]bool // host + key of the others
	// odd: a misleading link's host is written in a way asciiHost cannot read, so an address
	// that is in neither list may be that one.
	odd bool
}

var (
	schemeRe      = regexp.MustCompile(`(?i)^https?:[/\\]+`)
	labelURLRe    = regexp.MustCompile(`(?i)https?://|\bwww\.`) // where an address begins
	labelGapRe    = regexp.MustCompile(`://\s+`)
	labelDomainRe = regexp.MustCompile(`^(?:[\pL\d](?:[\pL\d-]*[\pL\d])?\.)+[\pL\d-]{2,}$`)
	plainHostRe   = regexp.MustCompile(`^[a-z0-9_.-]+$`)
	// labelFileRe are the usual files whose ending is a top-level domain, too.
	labelFileRe = regexp.MustCompile(`\.(?:md|sh|zip|mov)$`)
	// labelArchiveRe are names that are files, not sites, unless written as an address.
	labelArchiveRe = regexp.MustCompile(`^[^.]+\.(?:zip|mov)$`)
	// labelCodeRe are source files with such an ending. Code hosts link their names to
	// discussions; elsewhere "allegro.pl" is a site.
	labelCodeRe = regexp.MustCompile(`\.(?:md|sh|zip|mov|py|rs|pl|pm|cc|ps|so|ml|mk|mm|java|swift|app|do|in|ac|am|bz|gz|vi|st|sc|la|lib|properties)$`)
	// labelScriptRe are the ones that file hosts give share links without the name.
	labelScriptRe = regexp.MustCompile(`\.(?:md|sh|zip|mov|py)$`)
	hostNames     = idna.New(idna.MapForLookup(), idna.StrictDomainName(false), idna.CheckHyphens(false), idna.CheckJoiners(true), idna.Transitional(false))
)

var (
	codeHosts = map[string]bool{"github.com": true, "gitlab.com": true, "bitbucket.org": true, "atlassian.net": true, "codeberg.org": true}
	// Without google.com: it passes on to any address, and anyone can make a page there.
	fileHosts = map[string]bool{"dropbox.com": true, "drive.google.com": true, "sharepoint.com": true, "onedrive.live.com": true, "1drv.ms": true, "box.com": true}
)

const maxHostLen = 253

// readHost returns h as browsers name it: lower case, punycode, no trailing dot, addresses in
// their usual form. It is false for names that a browser may still read in some way.
func readHost(h string) (string, bool) {
	h = strings.TrimSuffix(strings.ToLower(strings.TrimSpace(h)), ".")
	if len(h) > maxHostLen {
		return h[:maxHostLen], false
	}
	if strings.Contains(h, ":") {
		ip, err := netip.ParseAddr(h)
		if err != nil {
			return h, false
		}
		return ip.String(), true
	}
	if !plainHostRe.MatchString(h) || strings.Contains(h, "xn--") {
		a, err := hostNames.ToASCII(h)
		if err != nil {
			return h, false
		}
		h = strings.TrimSuffix(a, ".")
	}
	if ip := numericIPv4(h); ip != "" {
		return ip, true
	}
	return h, true
}

func asciiHost(h string) string {
	h, _ = readHost(h)
	return h
}

// numericIPv4 reads the short and odd ways browsers accept an address in: 3405803783,
// 0xcb.0.0x7107, 0313.0.0161.07.
func numericIPv4(h string) string {
	parts := strings.Split(h, ".")
	if len(parts) > 4 {
		return ""
	}
	var ip uint64
	for i, p := range parts {
		n, err := strconv.ParseUint(p, 0, 32)
		if err != nil || strings.Contains(p, "_") || strings.HasPrefix(p, "0b") || strings.HasPrefix(p, "0o") {
			return ""
		}
		if i < len(parts)-1 {
			if n > 255 {
				return ""
			}
			ip |= n << (8 * (3 - i))
		} else {
			if n >= 1<<(8*(4-i)) {
				return ""
			}
			ip |= n
		}
	}
	return netip.AddrFrom4([4]byte{byte(ip >> 24), byte(ip >> 16), byte(ip >> 8), byte(ip)}).String()
}

// siteOf is the registrable domain of a host ("example.co.uk"), the host itself for addresses
// and names without one.
func siteOf(host string) string {
	if _, err := netip.ParseAddr(host); err == nil {
		return host
	}
	if site, err := publicsuffix.EffectiveTLDPlusOne(host); err == nil {
		return site
	}
	return host
}

// lenientUnescape undoes %xx where it is valid and leaves the rest.
func lenientUnescape(s string) string {
	if !strings.Contains(s, "%") {
		return s
	}
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == '%' && i+2 < len(s) {
			if n, err := strconv.ParseUint(s[i+1:i+3], 16, 8); err == nil {
				b.WriteByte(byte(n))
				i += 2
				continue
			}
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

// tidyURL leaves out what browsers ignore in an address: control characters and space around it,
// tabs and line breaks anywhere.
func tidyURL(raw string) string {
	raw = strings.TrimFunc(raw, func(r rune) bool { return r <= ' ' }) // as safeHref
	return strings.Map(func(r rune) rune {
		if r == '\t' || r == '\n' || r == '\r' {
			return -1
		}
		return r
	}, raw)
}

// splitWebURL takes a web address apart the way browsers read it, however oddly it is written:
// url.Parse refuses some that they open. user is what stands before an "@".
func splitWebURL(raw string) (user, host, rest string, ok bool) {
	raw = tidyURL(raw)
	scheme := schemeRe.FindString(raw)
	if scheme == "" {
		return "", "", "", false
	}
	auth := raw[len(scheme):]
	if i := strings.IndexAny(auth, `/\?#`); i >= 0 {
		auth, rest = auth[:i], auth[i:]
	}
	if i := strings.LastIndexByte(auth, '@'); i >= 0 {
		user, auth = auth[:i], auth[i+1:]
	}
	if strings.HasPrefix(auth, "[") {
		auth, _, _ = strings.Cut(auth[1:], "]")
	} else {
		auth, _, _ = strings.Cut(auth, ":")
	}
	host = asciiHost(lenientUnescape(auth))
	return user, host, rest, host != ""
}

// urlPath splits what follows the host into its path, with dot segments resolved the way
// browsers do ("//" stays), and its query.
func urlPath(rest string) (p, query string) {
	rest, _, _ = strings.Cut(rest, "#")
	p, query, _ = strings.Cut(rest, "?")
	segs := strings.Split(strings.TrimPrefix(strings.ReplaceAll(p, `\`, "/"), "/"), "/")
	out := segs[:0]
	for _, s := range segs {
		dots := s
		if len(s) <= 6 {
			dots = strings.ReplaceAll(strings.ToLower(s), "%2e", ".")
		}
		switch dots {
		case ".":
		case "..":
			if len(out) > 0 {
				out = out[:len(out)-1]
			}
		default:
			out = append(out, s)
		}
	}
	return strings.Join(out, "/"), query
}

// mailLinkKey compares addresses that a view has rewritten: only letters and digits count, with
// escapes and dot segments resolved.
func mailLinkKey(rest string) string {
	p, query := urlPath(rest)
	return strings.Map(func(r rune) rune {
		if r != unicode.ReplacementChar && (unicode.IsLetter(r) || unicode.IsDigit(r)) {
			return unicode.ToLower(r)
		}
		return -1
	}, lenientUnescape(p)+lenientUnescape(query))
}

// cleanLabel is a link's text as the reader sees it: look-alike letters and dots in their plain
// form, nothing invisible, white space collapsed.
func cleanLabel(s string) string {
	ascii := true
	for i := 0; i < len(s) && ascii; i++ {
		ascii = s[i] < utf8.RuneSelf && s[i] >= ' '
	}
	if !ascii {
		s = norm.NFKC.String(strings.Map(func(r rune) rune {
			switch {
			case unicode.IsSpace(r):
				return ' '
			case unicode.Is(unicode.Cf, r) || invisibleRune(r):
				return -1
			case r == '。':
				return '.'
			}
			return r
		}, s))
	}
	return labelGapRe.ReplaceAllString(strings.TrimSpace(s), "://")
}

// domainOf returns the host when label is a domain name, with or without a path.
func domainOf(label string) string {
	label = strings.TrimFunc(label, func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) })
	if i := strings.IndexAny(label, `/\?#:`); i >= 0 {
		label = label[:i]
	}
	if len(label) > maxHostLen || !labelDomainRe.MatchString(label) {
		return ""
	}
	host := asciiHost(label)
	if !fullDomain(host) {
		return ""
	}
	return host
}

// fullDomain reports whether host has a real top-level domain ("v1.2" and "Node.js" have none)
// or a shared one ("github.io") and a name before it.
func fullDomain(host string) bool {
	suffix, icann := publicsuffix.PublicSuffix(host)
	return (icann || strings.Contains(suffix, ".")) && suffix != host
}

// namedHost is a host that a link's text names.
type namedHost struct {
	host, rest string // rest is what follows it in an address
	scheme     bool   // written with https://
	bare       bool   // only a name, neither https:// nor www.
	cut        bool   // the text breaks off in it ("https://www.exam…")
}

// Of one text, so many addresses are looked at, and so much of each.
const maxLabelHosts, maxLabelURL = 20, 2000

// labelHosts returns the hosts that a link's text (see cleanLabel) names, none when the text is
// an ordinary label.
func labelHosts(label string) []namedHost {
	var out []namedHost
	// The text itself, also when there is an address further on: "bank.example/www.x".
	if !strings.Contains(strings.TrimFunc(label, func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) }), " ") {
		if h := domainOf(label); h != "" {
			cut := strings.HasSuffix(label, "...") && !strings.ContainsAny(label, `/\?#:`)
			out = append(out, namedHost{host: h, bare: true, cut: cut})
		}
	}
	if !strings.Contains(label, ":/") && !strings.Contains(strings.ToLower(label), "www.") {
		return out
	}
	for range maxLabelHosts {
		loc := labelURLRe.FindStringIndex(label)
		if loc == nil {
			break
		}
		start := loc[1]
		label = label[loc[0]:]
		start -= loc[0]
		m := label[:min(len(label), maxLabelURL)]
		if i := strings.IndexFunc(m[start:], func(r rune) bool { return unicode.IsSpace(r) || strings.ContainsRune(`<>"'()[]`, r) }); i >= 0 {
			m = m[:start+i]
		}
		if len(m) == start {
			label = label[start:]
			continue
		}
		n, end := addressHost(m)
		if n.host != "" {
			out = append(out, n)
		}
		label = label[max(end, start):]
	}
	return out
}

// addressHost reads the host of an address in a text. The search for the next address goes on
// at end: behind the address, or behind the host when that names no site or the address ends with it
// ("https://a.example–https://b.example" are two).
func addressHost(m string) (n namedHost, end int) {
	prefix := len(schemeRe.FindString(m))
	n.scheme = prefix > 0
	full := m
	if !n.scheme {
		full = "https://" + m
	}
	user, _, _, ok := splitWebURL(full)
	if !ok {
		return namedHost{}, prefix
	}
	// "https://bank.example@…": the reader sees the first part.
	if h := domainOf(lenientUnescape(user)); h != "" {
		return namedHost{host: h, scheme: n.scheme}, len(m)
	}
	auth := m[prefix:]
	if user != "" {
		if _, after, ok := strings.Cut(auth, user+"@"); ok {
			auth = after
		}
	}
	i := strings.IndexFunc(auth, func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r) && !unicode.Is(unicode.M, r) && r != '-' && r != '.'
	})
	if i < 0 {
		i = len(auth)
	}
	n.host, n.rest = asciiHost(strings.TrimRight(auth[:i], ".-")), auth[i:]
	n.cut = strings.HasSuffix(auth[:i], "...")
	if fullDomain(n.host) && (n.rest == "" || strings.ContainsRune(`/\?#:`, rune(n.rest[0]))) {
		return n, len(m)
	}
	return n, len(m) - len(n.rest)
}

// linkTarget is where a link leads. It is worked out once per link, however many texts it has.
type linkTarget struct {
	host, rest       string // behind a mail filter's rewriting
	ownHost, ownRest string // as the link says
	file             string // the path in lower case, with a slash in front
}

func newLinkTarget(host, rest string) *linkTarget {
	t := &linkTarget{host: host, rest: rest, ownHost: host, ownRest: rest}
	for range 3 { // two companies' filters may both have rewritten it
		h, r := rewrittenTarget(t.host, t.rest)
		if h == "" {
			break
		}
		t.host, t.rest = h, r
	}
	p, _ := urlPath(t.rest)
	t.file = "/" + strings.ToLower(lenientUnescape(p))
	return t
}

// rewrittenTarget returns the address behind a link that a company's mail filter has rewritten
// (Microsoft Safe Links, Proofpoint), "" for other links. These filters rewrite every link of a
// mail and lead to the address they name.
func rewrittenTarget(host, rest string) (realHost, realRest string) {
	target := ""
	switch {
	case strings.HasSuffix(host, ".safelinks.protection.outlook.com"):
		_, query := urlPath(rest)
		for part := range strings.SplitSeq(query, "&") {
			if k, v, _ := strings.Cut(part, "="); strings.EqualFold(lenientUnescape(k), "url") {
				if target != "" {
					return "", "" // which one counts?
				}
				target = lenientUnescape(v)
			}
		}
	case host == "urldefense.com":
		if t, ok := strings.CutPrefix(rest, "/v3/__"); ok {
			target, _, _ = strings.Cut(t, "__;")
			// "*" stands for a special character that is listed at the end. Before the path it
			// could be one that ends the host.
			target = tidyURL(target)
			auth := target[len(schemeRe.FindString(target)):]
			if i := strings.IndexAny(auth, `/\?#`); i >= 0 {
				auth = auth[:i]
			}
			if strings.Contains(auth, "*") {
				return "", ""
			}
		}
	}
	_, realHost, realRest, _ = splitWebURL(target)
	return realHost, realRest
}

// misledBy returns the host that label names when it is another site than t's. whole says that
// label is all of the link's text, not a piece of it.
func (t *linkTarget) misledBy(label string, whole bool) string {
	label = cleanLabel(label)
	for _, n := range labelHosts(label) {
		if n.host == t.ownHost && t.host != t.ownHost && strings.HasPrefix(t.ownRest, strings.TrimRight(n.rest, ".")) {
			continue // the text is the rewritten address itself
		}
		if real, _ := rewrittenTarget(n.host, n.rest); real != "" {
			n.host = real
		}
		if siteOf(n.host) == siteOf(t.host) {
			continue
		}
		if n.partOf(t.host, whole) ||
			n.cut && t.ownHost != t.host && strings.HasPrefix(t.ownHost, n.host) { // a mail filter's address, broken off
			continue
		}
		if n.bare && t.isFile(label) {
			continue
		}
		return n.host
	}
	return ""
}

// partOf reports whether n is no site by itself, or broken off, and does not hide where the link leads.
func (n namedHost) partOf(host string, whole bool) bool {
	name, host := strings.TrimPrefix(n.host, "www."), strings.TrimPrefix(host, "www.")
	if fullDomain(n.host) {
		more, ok := strings.CutPrefix(host, name)
		return n.cut && ok && !strings.Contains(more, ".")
	}
	if name == "www" {
		return true
	}
	i := strings.Index("."+host, "."+name)
	if i < 0 {
		return !n.scheme
	}
	// "www.firma" of "www.<b>firma</b>.de" is only a piece. As the whole text it has to reach into the
	// link's site: "https://bank.d…" hides that of bank.de.evil.example.
	return !n.cut && !whole || i+len(name) > len(host)-len(siteOf(host))
}

// isFile reports whether label, which could be a site as well, is the name of a file.
func (t *linkTarget) isFile(label string) bool {
	if len(label) > maxHostLen || strings.ContainsAny(label, `/\:`) {
		return false
	}
	name := strings.ToLower(label)
	return labelArchiveRe.MatchString(name) ||
		labelFileRe.MatchString(name) && strings.HasSuffix(t.file, "/"+name) ||
		labelCodeRe.MatchString(name) && codeHosts[siteOf(t.host)] ||
		labelScriptRe.MatchString(name) && (fileHosts[siteOf(t.host)] || fileHosts[t.host])
}

// collectMailLinks lists the web links of msg and what their texts name. It parses the whole
// mail: buildReaderBody runs it with the rest of the conversion.
func collectMailLinks(msg *backend.MessageDetail) *mailLinks {
	out := &mailLinks{honest: map[string]bool{}}
	rows := maxLinkRows
	add := func(href string, misleads func(t *linkTarget) string) {
		_, host, rest, ok := splitWebURL(href)
		if !ok {
			return
		}
		key := mailLinkKey(rest)
		if shown := misleads(newLinkTarget(host, rest)); shown != "" {
			out.misleading = append(out.misleading, readerLink{host: host, key: key, shown: shown})
			if _, ok := readHost(host); !ok {
				out.odd = true
			}
			return
		}
		out.honest[host+"\x00"+key] = true
	}
	bare := func(text string) { // addresses in the text, which the views make links of
		if strings.Contains(text, "://") {
			for _, u := range plainURLRe.FindAllString(text, -1) {
				add(u, func(*linkTarget) string { return "" })
			}
		}
	}
	if h := msg.BodyHtml; strings.TrimSpace(h) != "" {
		if len(h) > maxReaderHTMLInputBytes {
			h = h[:maxReaderHTMLInputBytes] // as the HTML view does
		}
		if doc, err := xhtml.Parse(strings.NewReader(h)); err == nil {
			for n := range doc.Descendants() {
				switch {
				case n.Type == xhtml.TextNode:
					bare(n.Data)
				case n.Type == xhtml.ElementNode && (n.DataAtom == atom.A || n.DataAtom == atom.Area):
					add(attrVal(n, "href"), func(t *linkTarget) string { return linkMisleads(n, t, &rows) })
				}
			}
		}
	}
	// Text mails: "bank.example" with "[https://evil.example]" on the next line becomes a link.
	bare(msg.BodyText)
	lines := strings.Split(strings.ReplaceAll(msg.BodyText, "\r\n", "\n"), "\n")
	for i := 1; i < len(lines); i++ {
		if !strings.Contains(lines[i], "://") {
			continue
		}
		_, next := quoteDepth(lines[i])
		if m := bracketURLRe.FindStringSubmatch(next); m != nil {
			_, label := quoteDepth(lines[i-1])
			add(m[1], func(t *linkTarget) string { return t.misledBy(label, true) })
		}
	}
	return out
}

// maxLinkRows bounds the work on a mail that is made to be slow; ordinary newsletters need a few
// thousand.
const maxLinkRows = 10000

// fontSizeRe finds a font size, also in the short form.
var fontSizeRe = regexp.MustCompile(`(?:^|;)font(?:-size:|:(?:[a-z]+)?)([\d.]+)(px|pt|em|rem|%)?`)

// tinyFont reports whether n sets a font size (ok) and nobody can read it.
func tinyFont(n *xhtml.Node) (tiny, ok bool) {
	m := fontSizeRe.FindAllStringSubmatch(normStyle(n), -1)
	if len(m) == 0 {
		return false, strings.Contains(normStyle(n), "font-size:")
	}
	last := m[len(m)-1]
	size, err := strconv.ParseFloat(last[1], 64)
	limit := map[string]float64{"px": 2, "pt": 2, "em": 0.15, "rem": 0.15, "%": 15}[last[2]]
	return err == nil && size <= limit, true
}

// linkMisleads tries every text a reader may take for the link's: all of it, only what is not
// hidden (the views differ in what they hide), each piece alone, the first pieces in every row, and
// what stands for its pictures. rows is how many rows of pieces may still be tried in this mail.
func linkMisleads(n *xhtml.Node, t *linkTarget, rows *int) string {
	const maxStarts, maxStartLen = 12, 1000
	var all, visible, readable strings.Builder
	var starts []int // where the first pieces begin in all
	shown := ""
	try := func(s string, whole bool) {
		if shown == "" {
			shown = t.misledBy(s, whole)
		}
	}
	var walk func(n *xhtml.Node, hidden, tiny bool)
	walk = func(n *xhtml.Node, hidden, tiny bool) {
		switch n.Type {
		case xhtml.TextNode:
			if len(starts) < maxStarts && strings.TrimSpace(n.Data) != "" {
				starts = append(starts, all.Len())
			}
			all.WriteString(n.Data)
			if !hidden {
				visible.WriteString(n.Data)
				if !tiny {
					readable.WriteString(n.Data)
				}
			}
			try(n.Data, false)
		case xhtml.ElementNode:
			if skipTags[n.DataAtom] && n.DataAtom != atom.Img {
				return
			}
			hidden = hidden || hiddenNode(n)
			if t, ok := tinyFont(n); ok {
				tiny = t
			}
			if alt := attrVal(n, "alt"); alt != "" {
				try(alt, false)
			}
		}
		for c := n.FirstChild; c != nil && shown == ""; c = c.NextSibling {
			walk(c, hidden, tiny)
		}
	}
	walk(n, false, false)
	text := all.String()
	try(text, true)
	v := visible.String()
	if v != text {
		try(v, true)
	}
	if r := readable.String(); r != v {
		try(r, true)
	}
	if len(text) <= maxStartLen && len(starts) > 1 {
		ends := append(starts[1:len(starts):len(starts)], len(text))
		for i, from := range starts {
			for _, to := range ends[i:] {
				if *rows <= 0 || shown != "" {
					return shown
				}
				*rows--
				try(text[from:to], false)
			}
		}
	}
	return shown
}

// misleadingLabel returns the host that the text of target's link names when it leads to another
// site, else "". An address that none of the mails has was rewritten in a way mailLinkKey does
// not know; it counts as the misleading link of its host.
func misleadingLabel(target string, mails ...*mailLinks) string {
	_, host, rest, ok := splitWebURL(target)
	if !ok {
		return ""
	}
	key, known, same := mailLinkKey(rest), false, ""
	for _, m := range mails {
		for _, l := range m.misleading {
			if l.host == host && l.key == key {
				return l.shown
			}
			if l.host == host || m.odd {
				same = l.shown
			}
		}
		known = known || m.honest[host+"\x00"+key]
	}
	if known {
		return ""
	}
	return same
}

// openMailMisleads is misleadingLabel for a link in the open mail or in the mails unfolded in
// its conversation (UI thread).
func (a *App) openMailMisleads(target string) string {
	msg := a.selectedMsg
	if msg == nil {
		return ""
	}
	var mails []*mailLinks
	if a.readerBody.MsgID == msg.ID && a.readerBody.Links != nil {
		mails = append(mails, a.readerBody.Links)
	} else {
		mails = append(mails, collectMailLinks(msg))
	}
	for _, it := range a.conversation.open {
		if it.body.Links != nil {
			mails = append(mails, it.body.Links)
		}
	}
	return misleadingLabel(target, mails...)
}

// showReaderImages converts the open mail again, with or without its remote images (UI thread).
func (a *App) showReaderImages(msg *backend.MessageDetail, showRemote bool) {
	links := a.readerBody.Links
	if a.readerBody.MsgID != msg.ID {
		links = nil
	}
	a.readerBody = convertReaderBody(msg, showRemote, links)
}

// passedOnSite returns the site that a click tracker's address names as its real target.
func passedOnSite(target string) string {
	u, err := url.Parse(target)
	if err != nil {
		return ""
	}
	own := siteOf(asciiHost(u.Hostname()))
	for _, part := range strings.FieldsFunc(u.RawQuery, func(r rune) bool { return r == '&' || r == ';' }) {
		_, v, _ := strings.Cut(part, "=")
		for range 2 { // some encode twice
			if d, err := url.QueryUnescape(v); err == nil {
				v = d
			}
		}
		if t, err := url.Parse(v); err == nil && (t.Scheme == "https" || t.Scheme == "http") && t.Hostname() != "" && siteOf(asciiHost(t.Hostname())) != own {
			return asciiHost(t.Hostname())
		}
	}
	return ""
}

// checkedMailLink runs open for a link of the open mail, after a question when the link's text
// names another site (UI thread). open gets the address without tracking parameters.
func (a *App) checkedMailLink(target string, open func(link string)) {
	link := a.mailLinkTarget(a.selectedMsg, target)
	shown := a.openMailMisleads(target)
	if shown == "" {
		open(link)
		return
	}
	_, host, _, _ := splitWebURL(target)
	a.linkWarn = linkWarnState{open: true, shown: shown, host: host, next: passedOnSite(target), run: func() { open(link) }}
	a.notifyUI()
}

func (a *App) renderLinkWarnModal() {
	a.modal(&a.linkWarn.open, func() {
		w, phone := a.linkWarn, phoneTouchTargets()
		line := func(label, host string, c style.Color) {
			ui.Column().Style(style.Width(style.Fill), style.Gap(2)).Children(func() {
				ui.Text(label).Style(style.FontSize(11.5), style.TextColor(style.Palette.TextMuted))
				ui.Text(host).Style(style.FontSize(14), style.FontWeight(style.Bold), style.TextColor(c)).Selectable()
			})
		}
		ui.Column().Style(style.Width(a.modalW(420)), style.Padding(18), style.Radius(12), style.Background(style.Palette.Surface), style.BorderWidth(1), style.BorderColor(style.Palette.Border), style.Gap(12)).Children(func() {
			ui.Text(a.tr("Dieser Link führt woanders hin", "This link leads elsewhere")).Style(style.FontSize(15), style.FontWeight(style.Bold))
			line(a.tr("Der Link öffnet", "The link opens"), w.host, style.Palette.Danger)
			line(a.tr("Sein Text nennt", "Its text says"), w.shown, style.Palette.Text)
			if w.next != "" {
				line(a.tr("Laut Adresse leitet er weiter zu", "Its address says it passes on to"), w.next, style.Palette.Text)
			}
			ui.Text(a.tr("Betrüger tarnen Links so. Öffne ihn nur, wenn du dem Absender und der Zieladresse vertraust.",
				"Scammers disguise links this way. Open it only if you trust the sender and the address it leads to.")).Style(style.FontSize(12.5))
			buttons := func() {
				if !phone {
					ui.Spacer()
				}
				ui.Button(a.tr("Abbrechen", "Cancel")).Key("link-warn-cancel").Style(a.confirmBtnStyle(phone, false)...).OnClick(func() {
					a.linkWarn = linkWarnState{}
					a.notifyUI()
				})
				ui.Button(a.tr("Trotzdem öffnen", "Open anyway")).Key("link-warn-open").Style(a.confirmBtnStyle(phone, true)...).OnClick(func() {
					a.linkWarn = linkWarnState{}
					w.run()
					a.notifyUI()
				})
			}
			if phone {
				ui.Column().Style(style.Width(style.Fill), style.Gap(8)).Children(buttons)
			} else {
				ui.Row().Style(style.Width(style.Fill), style.Gap(8), style.Align(style.Center)).Children(buttons)
			}
		})
	}, func() { a.linkWarn = linkWarnState{} })
}
