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
	labelURLRe    = regexp.MustCompile(`(?i)(?:https?://|\bwww\.)[^\s<>"'()\[\]]+`)
	labelWWWRe    = regexp.MustCompile(`(?i)www\.`)
	labelGapRe    = regexp.MustCompile(`://\s+`)
	labelDomainRe = regexp.MustCompile(`^(?:[\pL\d](?:[\pL\d-]*[\pL\d])?\.)+[\pL\d-]{2,}$`)
	plainHostRe   = regexp.MustCompile(`^[a-z0-9_.-]+$`)
	// labelFileRe are the usual files whose ending is a top-level domain, too.
	labelFileRe = regexp.MustCompile(`(?i)\.(?:md|sh)$`)
	// labelArchiveRe are names that are files, not sites, unless written as an address.
	labelArchiveRe = regexp.MustCompile(`(?i)^[^./:]+\.(?:zip|mov)$`)
	// labelCodeRe are source files with such an ending. Code and file hosts link their names to
	// discussions and share links; elsewhere "allegro.pl" is a site.
	labelCodeRe = regexp.MustCompile(`(?i)\.(?:md|sh|zip|mov|py|rs|pl|pm|cc|ps|so|ml|mk|mm|java|swift|app|do|in|ac|am|bz|gz|vi|st|sc|la|lib|properties)$`)
	hostNames   = idna.New(idna.MapForLookup(), idna.StrictDomainName(false), idna.CheckHyphens(false), idna.CheckJoiners(true), idna.Transitional(false))
)

var fileHosts = map[string]bool{
	"github.com": true, "gitlab.com": true, "bitbucket.org": true, "atlassian.net": true, "codeberg.org": true,
	"dropbox.com": true, "google.com": true, "sharepoint.com": true, "onedrive.live.com": true, "1drv.ms": true, "box.com": true,
}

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

// splitWebURL takes a web address apart the way browsers read it, however oddly it is written:
// url.Parse refuses some that they open. user is what stands before an "@".
func splitWebURL(raw string) (user, host, rest string, ok bool) {
	raw = strings.TrimFunc(raw, func(r rune) bool { return r <= ' ' }) // as safeHref
	raw = strings.Map(func(r rune) rune {
		if r == '\t' || r == '\n' || r == '\r' {
			return -1
		}
		return r
	}, raw)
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

// labelHost returns the host that a link's text names, "" when the text is an ordinary label.
// cut says that the text breaks off in it ("https://www.exam…").
func labelHost(label string) (host string, cut bool) {
	label = cleanLabel(label)
	m := ""
	if strings.Contains(label, ":/") || strings.Contains(label, ".") && labelWWWRe.MatchString(label) {
		m = labelURLRe.FindString(label)
	}
	if m != "" {
		if schemeRe.FindString(m) == "" {
			m = "https://" + m
		}
		user, _, _, ok := splitWebURL(m)
		if !ok {
			return "", false
		}
		// "https://bank.example@…": the reader sees the first part.
		if h := domainOf(lenientUnescape(user)); h != "" {
			return h, false
		}
		auth := m[len(schemeRe.FindString(m)):]
		if user != "" {
			_, auth, _ = strings.Cut(auth, user+"@")
		}
		end := strings.IndexFunc(auth, func(r rune) bool {
			return !unicode.IsLetter(r) && !unicode.IsDigit(r) && !unicode.Is(unicode.M, r) && r != '-' && r != '.'
		})
		if end < 0 {
			end = len(auth)
		}
		return asciiHost(strings.TrimRight(auth[:end], ".-")), strings.HasSuffix(auth[:end], "...")
	}
	if strings.Contains(strings.TrimFunc(label, func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) }), " ") {
		return "", false
	}
	return domainOf(label), false
}

// rewrittenTarget returns the address behind a link that a company's mail filter has rewritten
// (Microsoft Safe Links, Proofpoint), "" for other links. These filters rewrite every link of a
// mail and lead to the address they name.
func rewrittenTarget(host, rest string) (realHost, realRest string) {
	target := ""
	switch {
	case strings.HasSuffix(host, ".safelinks.protection.outlook.com"):
		_, query := urlPath(rest)
		for _, part := range strings.Split(query, "&") {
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
		}
	}
	_, realHost, realRest, _ = splitWebURL(target)
	return realHost, realRest
}

// labelMisleads returns the host that label names when it is another site than host.
func labelMisleads(label, host, rest string) string {
	if real, realRest := rewrittenTarget(host, rest); real != "" {
		host, rest = real, realRest
	}
	shown, cut := labelHost(label)
	if shown == "" || siteOf(shown) == siteOf(host) {
		return ""
	}
	if cut && strings.HasPrefix(host, shown) && (!fullDomain(shown) || !strings.Contains(host[len(shown):], ".")) {
		return "" // the text breaks off within the link's own host
	}
	name := strings.ToLower(cleanLabel(label))
	if labelArchiveRe.MatchString(name) {
		return ""
	}
	if labelCodeRe.MatchString(name) && (fileHosts[siteOf(host)] || fileHosts[host]) {
		return ""
	}
	if labelFileRe.MatchString(name) {
		if p, _ := urlPath(rest); strings.HasSuffix("/"+strings.ToLower(lenientUnescape(p)), "/"+name) {
			return ""
		}
	}
	return shown
}

// collectMailLinks lists the web links of msg and what their texts name. It parses the whole
// mail: buildReaderBody runs it with the rest of the conversion.
func collectMailLinks(msg *backend.MessageDetail) *mailLinks {
	out := &mailLinks{honest: map[string]bool{}}
	add := func(href string, misleads func(host, rest string) string) {
		_, host, rest, ok := splitWebURL(href)
		if !ok {
			return
		}
		key := mailLinkKey(rest)
		if shown := misleads(host, rest); shown != "" {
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
				add(u, func(string, string) string { return "" })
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
					add(attrVal(n, "href"), func(host, rest string) string { return linkMisleads(n, host, rest) })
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
			add(m[1], func(host, rest string) string { return labelMisleads(label, host, rest) })
		}
	}
	return out
}

// linkMisleads tries every text a reader may take for the link's: all of it, only what is not
// hidden (the views differ in what they hide), each piece alone, the text from and up to each of
// the first pieces, and what stands for its pictures.
func linkMisleads(n *xhtml.Node, host, rest string) string {
	const maxStarts, maxStartLen = 12, 1000
	var all, visible strings.Builder
	var starts []int // where the first pieces begin in all
	shown := ""
	try := func(s string) {
		if shown == "" {
			shown = labelMisleads(s, host, rest)
		}
	}
	var walk func(*xhtml.Node, bool)
	walk = func(n *xhtml.Node, hidden bool) {
		switch n.Type {
		case xhtml.TextNode:
			if len(starts) < maxStarts && strings.TrimSpace(n.Data) != "" {
				starts = append(starts, all.Len())
			}
			all.WriteString(n.Data)
			if !hidden {
				visible.WriteString(n.Data)
			}
			try(n.Data)
		case xhtml.ElementNode:
			if skipTags[n.DataAtom] && n.DataAtom != atom.Img {
				return
			}
			hidden = hidden || hiddenNode(n)
			if alt := attrVal(n, "alt"); alt != "" {
				try(alt)
			}
		}
		for c := n.FirstChild; c != nil && shown == ""; c = c.NextSibling {
			walk(c, hidden)
		}
	}
	walk(n, false)
	try(visible.String())
	text := all.String()
	try(text)
	if len(text) <= maxStartLen && len(starts) > 1 {
		for _, i := range starts[1:] {
			try(text[i:])
			try(text[:i])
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
// names another site (UI thread).
func (a *App) checkedMailLink(target string, open func()) {
	shown := a.openMailMisleads(target)
	if shown == "" {
		open()
		return
	}
	_, host, _, _ := splitWebURL(target)
	a.linkWarn = linkWarnState{open: true, shown: shown, host: host, next: passedOnSite(target), run: open}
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
