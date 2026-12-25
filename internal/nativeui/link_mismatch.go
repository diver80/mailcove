package nativeui

import (
	"html"
	"net/netip"
	"net/url"
	"path"
	"regexp"
	"strconv"
	"strings"
	"unicode"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	xhtml "golang.org/x/net/html"
	"golang.org/x/net/html/atom"
	"golang.org/x/net/idna"
	"golang.org/x/net/publicsuffix"

	"github.com/diver80/mailcove/internal/backend"
)

// A link whose text names one site and that leads to another ("https://bank.example" going to
// evil.example) is the oldest phishing trick. Such a link opens only after a question that shows
// both. The check is local: the mail's misleading links are listed when it is opened, and looked up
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

var (
	schemeRe      = regexp.MustCompile(`(?i)^https?:[/\\]+`)
	labelURLRe    = regexp.MustCompile(`(?i)https?://[^\s<>"'()\[\]]+`)
	labelDomainRe = regexp.MustCompile(`^(?:[\pL\d](?:[\pL\d-]*[\pL\d])?\.)+[\pL\d-]{2,}$`)
	// labelFileRe are the usual files whose ending is a top-level domain, too.
	labelFileRe = regexp.MustCompile(`(?i)\.(?:md|sh|zip|mov)$`)
)

// asciiHost is h as DNS sees it: lower case, punycode, no trailing dot, plain dots.
func asciiHost(h string) string {
	h = strings.NewReplacer("。", ".", "．", ".", "｡", ".").Replace(strings.ToLower(strings.TrimSpace(h)))
	h = strings.TrimSuffix(h, ".")
	if ip := numericIPv4(h); ip != "" {
		return ip
	}
	if a, err := idna.Lookup.ToASCII(h); err == nil {
		return a
	}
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
		if err != nil || strings.ContainsAny(p, "_ob") {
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
	raw = strings.Map(func(r rune) rune {
		if r == '\t' || r == '\n' || r == '\r' {
			return -1
		}
		return r
	}, strings.TrimSpace(raw))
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

// mailLinkKey compares addresses that the Markdown writer or a web view has rewritten: only letters
// and digits count, with escapes and dot segments resolved.
func mailLinkKey(rest string) string {
	for range 3 {
		next := html.UnescapeString(lenientUnescape(rest))
		if next == rest {
			break
		}
		rest = next
	}
	rest, _, _ = strings.Cut(rest, "#")
	p, query, _ := strings.Cut(rest, "?")
	p = path.Clean("/" + strings.ReplaceAll(p, `\`, "/"))
	return strings.Map(func(r rune) rune {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			return unicode.ToLower(r)
		}
		return -1
	}, p+query)
}

// labelHost returns the host that a link's text names, "" when the text is an ordinary label.
// cut says that the text breaks off in it ("https://www.exam…").
func labelHost(label string) (host string, cut bool) {
	label = strings.Map(func(r rune) rune {
		switch {
		case unicode.Is(unicode.Cf, r) || invisibleRune(r):
			return -1
		case r == '。' || r == '．' || r == '｡':
			return '.'
		}
		return r
	}, label)
	if m := labelURLRe.FindString(label); m != "" {
		user, _, _, ok := splitWebURL(m)
		if !ok {
			return "", false
		}
		auth := m[len(schemeRe.FindString(m)):]
		if user != "" { // "https://bank.example@…": the reader sees the first part
			auth = user
		}
		end := strings.IndexFunc(auth, func(r rune) bool {
			return !unicode.IsLetter(r) && !unicode.IsDigit(r) && !unicode.Is(unicode.M, r) && r != '-' && r != '.'
		})
		if end < 0 {
			end = len(auth)
		}
		cut = strings.HasPrefix(auth[end:], "…") || strings.HasSuffix(auth[:end], "...")
		return asciiHost(strings.TrimRight(auth[:end], ".-")), cut
	}
	label = strings.TrimFunc(label, func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) })
	if strings.ContainsFunc(label, unicode.IsSpace) {
		return "", false
	}
	if i := strings.IndexAny(label, `/\?#:`); i >= 0 {
		label = label[:i]
	}
	if !labelDomainRe.MatchString(label) {
		return "", false
	}
	host = asciiHost(label)
	// A real top-level domain ("v1.2" and "Node.js" have none) or a shared one ("github.io").
	if suffix, icann := publicsuffix.PublicSuffix(host); !icann && !strings.Contains(suffix, ".") || suffix == host {
		return "", false
	}
	return host, false
}

// misleadingLinks lists the links of msg whose text names another site than their target. It
// parses the whole mail: buildReaderBody runs it with the rest of the conversion.
func misleadingLinks(msg *backend.MessageDetail) []readerLink {
	var out []readerLink
	check := func(href string, labels ...string) {
		_, host, rest, ok := splitWebURL(href)
		if !ok {
			return
		}
		for _, l := range labels {
			shown, cut := labelHost(l)
			if shown == "" || siteOf(shown) == siteOf(host) || cut && strings.HasPrefix(host, shown) {
				continue
			}
			if name := strings.ToLower(strings.TrimSpace(l)); labelFileRe.MatchString(name) && strings.HasSuffix(strings.ToLower(lenientUnescape(rest)), "/"+name) {
				continue
			}
			out = append(out, readerLink{host: host, key: mailLinkKey(rest), shown: shown})
			return
		}
	}
	if h := msg.BodyHtml; strings.TrimSpace(h) != "" {
		if len(h) > maxReaderHTMLInputBytes {
			h = h[:maxReaderHTMLInputBytes] // as the HTML view does
		}
		if doc, err := xhtml.Parse(strings.NewReader(h)); err == nil {
			for n := range doc.Descendants() {
				if n.Type == xhtml.ElementNode && (n.DataAtom == atom.A || n.DataAtom == atom.Area) {
					check(attrVal(n, "href"), linkTexts(n)...)
				}
			}
		}
	}
	// Text mails: "bank.example" with "[https://evil.example]" on the next line becomes a link.
	lines := strings.Split(strings.ReplaceAll(msg.BodyText, "\r\n", "\n"), "\n")
	for i := 1; i < len(lines); i++ {
		if !strings.Contains(lines[i], "://") {
			continue
		}
		_, next := quoteDepth(lines[i])
		if m := bracketURLRe.FindStringSubmatch(next); m != nil {
			_, label := quoteDepth(lines[i-1])
			check(m[1], label)
		}
	}
	return out
}

// linkTexts returns every text a reader may take for the link's: all of it, only what is not
// hidden (the views differ in what they hide), each piece alone, and what stands for its pictures.
func linkTexts(n *xhtml.Node) []string {
	var all, visible strings.Builder
	var parts []string
	var walk func(*xhtml.Node, bool)
	walk = func(n *xhtml.Node, hidden bool) {
		switch n.Type {
		case xhtml.TextNode:
			all.WriteString(n.Data)
			if !hidden {
				visible.WriteString(n.Data)
			}
			if strings.Contains(n.Data, ".") || strings.Contains(n.Data, "。") || strings.Contains(n.Data, "．") {
				parts = append(parts, n.Data)
			}
		case xhtml.ElementNode:
			if skipTags[n.DataAtom] && n.DataAtom != atom.Img {
				return
			}
			hidden = hidden || hiddenNode(n)
			if alt := attrVal(n, "alt"); alt != "" {
				parts = append(parts, alt)
			}
		}
		for c := n.FirstChild; c != nil && len(parts) < 50 && all.Len() < 20000; c = c.NextSibling {
			walk(c, hidden)
		}
	}
	walk(n, false)
	return append([]string{visible.String(), all.String()}, parts...)
}

// misleadingLabel returns the host that the text of target's link names when it leads to another
// site, else "". An address that no misleading link has is compared by its host when the mail does
// not have it at all: a view may have rewritten it in a way mailLinkKey does not know.
func misleadingLabel(msg *backend.MessageDetail, links []readerLink, target string) string {
	_, host, rest, ok := splitWebURL(target)
	if !ok {
		return ""
	}
	key, sameHost := mailLinkKey(rest), ""
	for _, l := range links {
		if l.host == host {
			if l.key == key {
				return l.shown
			}
			sameHost = l.shown
		}
	}
	if sameHost == "" || msg == nil {
		return ""
	}
	if strings.Contains(msg.BodyHtml, target) || strings.Contains(msg.BodyHtml, html.EscapeString(target)) ||
		strings.Contains(msg.BodyText, target) {
		return ""
	}
	return sameHost
}

// openMailMisleads is misleadingLabel for a link of the open mail (UI thread).
func (a *App) openMailMisleads(target string) string {
	msg := a.selectedMsg
	if msg == nil {
		return ""
	}
	if a.readerBody.MsgID == msg.ID && a.readerBody.Links != nil {
		return misleadingLabel(msg, *a.readerBody.Links, target)
	}
	return misleadingLabel(msg, misleadingLinks(msg), target)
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
