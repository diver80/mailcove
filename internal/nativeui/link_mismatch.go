package nativeui

import (
	"net/netip"
	"net/url"
	"regexp"
	"strings"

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
// both. The check is local and runs when a link of the open mail is clicked.

// linkWarnState is the question before a misleading link opens (UI thread only).
type linkWarnState struct {
	open  bool
	shown string // the site the link's text names
	host  string // the host it leads to
	next  string // the site the target passes on to, when its address says so (click trackers)
	run   func() // opens the link
}

var (
	labelURLRe    = regexp.MustCompile(`(?i)\bhttps?://[^\s<>"'\[\]()]+`)
	labelDomainRe = regexp.MustCompile(`^(?:[\pL\d](?:[\pL\d-]*[\pL\d])?\.)+[\pL\d-]{2,}(?::\d+)?(?:[/?#]\S*)?$`)
	// labelFileRe are file names whose ending is a top-level domain, too.
	labelFileRe = regexp.MustCompile(`(?i)^[^/.]+\.(?:md|sh|zip|mov|pl|py|rs|ps|so|cc|app|ai|java|js|ts)$`)
)

// asciiHost is h as DNS sees it: lower case, punycode, no trailing dot.
func asciiHost(h string) string {
	h = strings.TrimSuffix(strings.ToLower(strings.TrimSpace(h)), ".")
	if a, err := idna.Lookup.ToASCII(h); err == nil {
		return a
	}
	return h
}

// siteOf is the registrable domain of a host ("example.co.uk"), the host itself for addresses
// and names without one.
func siteOf(host string) string {
	host = asciiHost(host)
	if _, err := netip.ParseAddr(host); err == nil {
		return host
	}
	if site, err := publicsuffix.EffectiveTLDPlusOne(host); err == nil {
		return site
	}
	return host
}

// labelHost returns the host that a link's text names, "" when the text is an ordinary label.
func labelHost(label string) string {
	label = strings.Map(func(r rune) rune {
		if invisibleRune(r) {
			return -1
		}
		return r
	}, label)
	label = strings.Trim(strings.TrimSpace(label), ".,;:!?<>()[]\"'„“”»«›‹→")
	if m := labelURLRe.FindString(label); m != "" {
		if u, err := url.Parse(m); err == nil {
			return asciiHost(u.Hostname())
		}
		return ""
	}
	if !labelDomainRe.MatchString(label) || labelFileRe.MatchString(label) {
		return ""
	}
	u, err := url.Parse("https://" + label)
	if err != nil {
		return ""
	}
	host := asciiHost(u.Hostname())
	// A real top-level domain ("v1.2" and "Node.js" have none) or a shared one ("github.io").
	if suffix, icann := publicsuffix.PublicSuffix(host); !icann && !strings.Contains(suffix, ".") || suffix == host {
		return ""
	}
	return host
}

// mailLinkKey compares addresses that a web view or the Markdown writer may have rewritten.
func mailLinkKey(raw string) string {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return strings.TrimSpace(raw)
	}
	path := u.EscapedPath()
	if path == "" {
		path = "/"
	}
	if p, err := url.PathUnescape(path); err == nil {
		path = p
	}
	query, err := url.QueryUnescape(u.RawQuery)
	if err != nil {
		query = u.RawQuery
	}
	return asciiHost(u.Hostname()) + ":" + u.Port() + path + "?" + query
}

// visibleLinkText is the text of a link as the reader sees it: hidden parts must not disguise it.
func visibleLinkText(n *xhtml.Node) string {
	var b strings.Builder
	var walk func(*xhtml.Node)
	walk = func(n *xhtml.Node) {
		if n.Type == xhtml.TextNode {
			b.WriteString(n.Data)
		}
		if n.Type == xhtml.ElementNode && (skipTags[n.DataAtom] || hiddenNode(n)) {
			return
		}
		for c := n.FirstChild; c != nil && b.Len() < 2000; c = c.NextSibling {
			walk(c)
		}
	}
	walk(n)
	return b.String()
}

// misleadingLabel returns the site that the text of target's link names in msg when target leads
// to another one, else "".
func misleadingLabel(msg *backend.MessageDetail, target string) string {
	u, err := url.Parse(strings.TrimSpace(target))
	if msg == nil || err != nil || u.Hostname() == "" {
		return ""
	}
	key, site, shown := mailLinkKey(target), siteOf(u.Hostname()), ""
	check := func(href, label string) {
		if shown == "" && mailLinkKey(href) == key {
			if h := labelHost(label); h != "" && siteOf(h) != site {
				shown = h
			}
		}
	}
	if h := msg.BodyHtml; strings.TrimSpace(h) != "" && len(h) <= maxBodyHTMLBytes {
		if doc, err := xhtml.Parse(strings.NewReader(h)); err == nil {
			for n := range doc.Descendants() {
				if n.Type == xhtml.ElementNode && (n.DataAtom == atom.A || n.DataAtom == atom.Area) {
					check(attrVal(n, "href"), visibleLinkText(n))
				}
			}
		}
	}
	// Text mails: "bank.example" with "[https://evil.example]" on the next line becomes a link.
	lines := strings.Split(strings.ReplaceAll(msg.BodyText, "\r\n", "\n"), "\n")
	for i := 1; i < len(lines) && shown == ""; i++ {
		_, next := quoteDepth(lines[i])
		if m := bracketURLRe.FindStringSubmatch(next); m != nil {
			_, label := quoteDepth(lines[i-1])
			check(m[1], label)
		}
	}
	return shown
}

// passedOnSite returns the site that a click tracker's address names as its real target.
func passedOnSite(target string) string {
	u, err := url.Parse(target)
	if err != nil {
		return ""
	}
	own := siteOf(u.Hostname())
	for _, part := range strings.FieldsFunc(u.RawQuery, func(r rune) bool { return r == '&' || r == ';' }) {
		_, v, _ := strings.Cut(part, "=")
		for range 2 { // some encode twice
			if d, err := url.QueryUnescape(v); err == nil {
				v = d
			}
		}
		if t, err := url.Parse(v); err == nil && (t.Scheme == "https" || t.Scheme == "http") && t.Hostname() != "" && siteOf(t.Hostname()) != own {
			return asciiHost(t.Hostname())
		}
	}
	return ""
}

// checkedMailLink runs open for a link of the open mail, after a question when the link's text
// names another site (UI thread).
func (a *App) checkedMailLink(target string, open func()) {
	shown := misleadingLabel(a.selectedMsg, target)
	if shown == "" {
		open()
		return
	}
	u, _ := url.Parse(strings.TrimSpace(target))
	a.linkWarn = linkWarnState{open: true, shown: shown, host: asciiHost(u.Hostname()), next: passedOnSite(target), run: open}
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
