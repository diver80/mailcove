package nativeui

import (
	"fmt"
	"github.com/egoist/mygo"
	"net/mail"
	"net/url"
	"os/exec"
	"regexp"
	"runtime"
	"strings"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	xhtml "golang.org/x/net/html"
	"golang.org/x/net/html/atom"

	"github.com/diver80/mailcove/internal/backend"
	"github.com/diver80/mailcove/internal/config"
)

// WebPreviewHost abstracts the embedded native browser (mygo.WebView) so the reader split-panel
// works identically in desktop builds and headless UI tests.
type WebPreviewHost interface {
	Widget() ui.NativeWebView
	LoadURL(rawURL string) error
	GoBack()
	GoForward()
	Reload()
	CanGoBack() bool
	CanGoForward() bool
	IsLoading() bool
	CurrentURL() string
}

// ExtractedLink is an http(s) link discovered in an email's HTML or plain-text body.
type ExtractedLink struct {
	URL   string
	Label string
}

type webPreviewState struct {
	open        bool
	autoOpened  bool
	layout      string  // "side" or "bottom"
	splitPct    float32 // 0.25..0.75, default 0.48
	msgID       string
	links       []ExtractedLink
	activeURL   string
	urlInput    string
	matchedRule string
	loading     bool
	loadErr     string
	host        WebPreviewHost
}

const (
	maxPreviewHTMLScanBytes = 2 * 1024 * 1024
	maxPreviewLinks         = 50
)

var (
	plainURLRe              = regexp.MustCompile(`https?://[^\s<>()"'\[\]]+`)
	urlSchemeRe             = regexp.MustCompile(`^[a-zA-Z][a-zA-Z0-9+.-]*:`)
	workItemKeyRe           = regexp.MustCompile(`\b([A-Z][A-Z0-9_]{1,15}-[0-9]+)\b`)
	jiraBrowseIssueRe       = regexp.MustCompile(`(?i)/(?:browse|issues)/([A-Z][A-Z0-9_]{1,15}-[0-9]+)(?:[/?#]|$)`)
	jiraBrowseProjectOnlyRe = regexp.MustCompile(`(?i)/browse/([A-Z][A-Z0-9_]{1,15})(?:[/?#]|$)`)
	jiraPortalIssueRe       = regexp.MustCompile(`(?i)(?:/servicedesk/customer/portal/\d+/|/requests/#!/|selectedIssue=)([A-Z][A-Z0-9_]{1,15}-[0-9]+)(?:[/?#&]|$)`)
)

func isSafeWebURL(raw string) bool {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || strings.ContainsAny(trimmed, "\r\n\t\x00 ") {
		return false
	}
	u, err := url.Parse(trimmed)
	if err != nil {
		return false
	}
	scheme := strings.ToLower(u.Scheme)
	return (scheme == "https" || scheme == "http") && u.Hostname() != ""
}

func isNoisePreviewLink(rawURL, label string) bool {
	low := strings.ToLower(rawURL + " " + label)
	for _, kw := range []string{
		"unsubscribe", "abmelden", "abbestellen", "optout", "opt-out",
		"notification-preferences", "email-preferences", "emailpreferences",
		"viewmyemailsettings", "manage-subscriptions", "manage notifications",
		"viewprofile.jspa", "/banner/opt-out",
		"/legal", "/privacy", "/terms", "datenschutz", "impressum",
		"pixel", "/open?", "track/open",
	} {
		if strings.Contains(low, kw) {
			return true
		}
	}
	return false
}

// extractWorkItemKeys extracts unique uppercase Jira/Atlassian work item keys (e.g. OPS-4103) from s.
func extractWorkItemKeys(s string) []string {
	matches := workItemKeyRe.FindAllStringSubmatch(s, -1)
	if len(matches) == 0 {
		return nil
	}
	seen := make(map[string]bool, len(matches))
	out := make([]string, 0, len(matches))
	for _, m := range matches {
		k := m[1]
		if !seen[k] {
			seen[k] = true
			out = append(out, k)
		}
	}
	return out
}

// urlWorkItemInfo inspects rawURL for a direct Jira/Atlassian work item key or a bare project link (/browse/PROJ).
func urlWorkItemInfo(rawURL string) (issueKey string, bareProjectKey string) {
	u, err := url.Parse(rawURL)
	if err != nil {
		return "", ""
	}
	if m := jiraBrowseIssueRe.FindStringSubmatch(u.Path); len(m) == 2 {
		return strings.ToUpper(m[1]), ""
	}
	if m := jiraPortalIssueRe.FindStringSubmatch(rawURL); len(m) == 2 {
		return strings.ToUpper(m[1]), ""
	}
	if m := jiraBrowseProjectOnlyRe.FindStringSubmatch(u.Path); len(m) == 2 {
		return "", strings.ToUpper(m[1])
	}
	return "", ""
}

func isGenericAtlassianContainerURL(rawURL string) bool {
	u, err := url.Parse(rawURL)
	if err != nil {
		return false
	}
	lowPath := strings.ToLower(strings.TrimRight(u.Path, "/"))
	lowRaw := strings.ToLower(rawURL)
	if strings.Contains(lowPath, "/wiki/home") || strings.Contains(lowPath, "/wiki/people/") {
		return true
	}
	if strings.Contains(lowPath, "/jira/") && strings.Contains(lowPath, "/projects/") && !strings.Contains(lowRaw, "selectedissue=") {
		return true
	}
	if strings.HasSuffix(strings.ToLower(u.Hostname()), ".atlassian.net") && lowPath == "" {
		return true
	}
	return false
}

func containsIssueKeyToken(lowURL, lowKey string) bool {
	idx := 0
	for {
		pos := strings.Index(lowURL[idx:], lowKey)
		if pos < 0 {
			return false
		}
		start := idx + pos
		end := start + len(lowKey)
		leftOK := start == 0 || !isIssueKeyChar(lowURL[start-1])
		rightOK := end == len(lowURL) || !isIssueKeyChar(lowURL[end])
		if leftOK && rightOK {
			return true
		}
		idx = start + 1
	}
}

func isIssueKeyChar(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || (b >= '0' && b <= '9') || b == '_' || b == '-'
}

// previewLinkScore prioritizes direct work-item links (especially matching a key from the email subject)
// over bare project/board/home links such as https://site.atlassian.net/browse/PROJ.
func previewLinkScore(lk ExtractedLink, subjectKeys []string) int {
	score := 0
	issueKey, bareProject := urlWorkItemInfo(lk.URL)
	if issueKey != "" {
		score += 60
		for _, sk := range subjectKeys {
			if strings.EqualFold(issueKey, sk) {
				score += 40
				break
			}
		}
		if strings.Contains(strings.ToLower(lk.URL), "focusedcommentid=") {
			score += 10
		}
		return score
	}
	if bareProject != "" || isGenericAtlassianContainerURL(lk.URL) {
		return -40
	}
	if len(subjectKeys) > 0 {
		lowURL := strings.ToLower(lk.URL)
		for _, sk := range subjectKeys {
			if containsIssueKeyToken(lowURL, strings.ToLower(sk)) {
				return 50
			}
		}
	}
	return score
}

// promoteBareProjectURL upgrades a bare /browse/PROJ link to /browse/PROJ-123 when no direct
// work-item link was present and the email subject contains a key for that exact project.
func promoteBareProjectURL(rawURL string, subjectKeys []string) string {
	issueKey, bareProject := urlWorkItemInfo(rawURL)
	if issueKey != "" || bareProject == "" || len(subjectKeys) == 0 {
		return rawURL
	}
	prefix := bareProject + "-"
	for _, sk := range subjectKeys {
		if strings.HasPrefix(strings.ToUpper(sk), prefix) {
			u, err := url.Parse(rawURL)
			if err != nil {
				return rawURL
			}
			u.Path = "/browse/" + strings.ToUpper(sk)
			return u.String()
		}
	}
	return rawURL
}

// ExtractMessageLinks collects unique, safe http(s) links from msg (HTML anchors first, then plain text).
func ExtractMessageLinks(msg *backend.MessageDetail) []ExtractedLink {
	if msg == nil {
		return nil
	}
	seen := make(map[string]bool)
	var out []ExtractedLink
	add := func(rawURL, label string, stripTrailingPunct bool) {
		if len(out) >= maxPreviewLinks {
			return
		}
		rawURL = strings.TrimSpace(rawURL)
		if stripTrailingPunct {
			rawURL = strings.TrimRight(rawURL, ".,;:!?")
		}
		if !isSafeWebURL(rawURL) || seen[rawURL] {
			return
		}
		seen[rawURL] = true
		label = strings.Join(strings.Fields(strings.TrimSpace(label)), " ")
		if label == "" {
			if u, err := url.Parse(rawURL); err == nil {
				label = u.Host + truncateText(u.Path, 28)
			} else {
				label = truncateText(rawURL, 36)
			}
		}
		out = append(out, ExtractedLink{URL: rawURL, Label: truncateText(label, 42)})
	}

	if htmlBody := strings.TrimSpace(msg.BodyHtml); htmlBody != "" {
		if len(htmlBody) > maxPreviewHTMLScanBytes {
			htmlBody = htmlBody[:maxPreviewHTMLScanBytes]
		}
		if doc, err := xhtml.Parse(strings.NewReader(htmlBody)); err == nil {
			var walk func(*xhtml.Node)
			walk = func(n *xhtml.Node) {
				if len(out) >= maxPreviewLinks {
					return
				}
				if n.Type == xhtml.ElementNode && n.DataAtom == atom.A {
					if href, ok := attrOf(n, "href"); ok {
						add(href, textContent(n), false)
					}
				}
				for ch := n.FirstChild; ch != nil; ch = ch.NextSibling {
					walk(ch)
				}
			}
			walk(doc)
		}
	}

	if len(out) < maxPreviewLinks && strings.TrimSpace(msg.BodyText) != "" {
		for _, m := range plainURLRe.FindAllString(msg.BodyText, maxPreviewLinks) {
			add(m, "", true)
		}
	}
	return out
}

// extractPreviewSenderAddress parses the real email address and domain from a From header,
// completely ignoring the display name so attackers cannot spoof rules via `"Jira atlassian" <x@evil.example>`.
func extractPreviewSenderAddress(fromHeader string) (addr, domain string) {
	raw := strings.TrimSpace(fromHeader)
	if raw == "" {
		return "", ""
	}
	if parsed, err := mail.ParseAddress(raw); err == nil && strings.TrimSpace(parsed.Address) != "" {
		addr = strings.ToLower(strings.TrimSpace(parsed.Address))
	} else if lt := strings.LastIndexByte(raw, '<'); lt >= 0 {
		if gt := strings.IndexByte(raw[lt+1:], '>'); gt > 0 {
			cand := strings.ToLower(strings.TrimSpace(raw[lt+1 : lt+1+gt]))
			if strings.Contains(cand, "@") && !strings.ContainsAny(cand, " \t\r\n") {
				addr = cand
			}
		}
	} else if strings.Contains(raw, "@") && !strings.ContainsAny(raw, " \t\r\n<>") {
		addr = strings.ToLower(raw)
	}
	if addr == "" {
		return "", ""
	}
	at := strings.LastIndexByte(addr, '@')
	if at <= 0 || at >= len(addr)-1 {
		return "", ""
	}
	domain = strings.TrimSuffix(strings.TrimSpace(addr[at+1:]), ".")
	if domain == "" {
		return "", ""
	}
	return addr, domain
}

// matchPreviewSender matches pattern strictly against the parsed sender email address/domain
// (exact email, exact or dot-suffix domain, or exact DNS label of the sender domain).
func matchPreviewSender(fromHeader, pattern string) bool {
	pat := strings.ToLower(strings.TrimSpace(pattern))
	if pat == "" {
		return true
	}
	addr, domain := extractPreviewSenderAddress(fromHeader)
	if domain == "" {
		return false
	}
	if strings.HasPrefix(pat, "@") {
		d := strings.TrimSuffix(strings.TrimPrefix(pat, "@"), ".")
		return d != "" && (domain == d || strings.HasSuffix(domain, "."+d))
	}
	if strings.Contains(pat, "@") {
		return addr == pat
	}
	if strings.Contains(pat, ".") {
		d := strings.TrimSuffix(pat, ".")
		return d != "" && (domain == d || strings.HasSuffix(domain, "."+d))
	}
	for _, label := range strings.Split(domain, ".") {
		if label == pat {
			return true
		}
	}
	return false
}

// matchPreviewURL matches pattern against the parsed URL host (exact or dot-suffix) and path,
// preventing path/query spoofing such as https://evil.example/atlassian.net/browse/X.
func matchPreviewURL(rawURL, pattern string) bool {
	pat := strings.ToLower(strings.TrimSpace(pattern))
	if pat == "" {
		return false
	}
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil {
		return false
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "http" && scheme != "https" {
		return false
	}
	host := strings.ToLower(strings.TrimSuffix(u.Hostname(), "."))
	if host == "" {
		return false
	}
	pat = strings.TrimPrefix(pat, "https://")
	pat = strings.TrimPrefix(pat, "http://")
	if strings.HasPrefix(pat, "/") {
		return strings.Contains(strings.ToLower(u.Path), pat)
	}
	patHost := pat
	patPath := ""
	if slash := strings.IndexByte(pat, '/'); slash >= 0 {
		patHost = pat[:slash]
		patPath = pat[slash:]
	}
	if colon := strings.IndexByte(patHost, ':'); colon >= 0 {
		patHost = patHost[:colon]
	}
	patHost = strings.TrimSuffix(strings.TrimSpace(patHost), ".")
	if patHost == "" {
		return false
	}
	if host != patHost && !strings.HasSuffix(host, "."+patHost) {
		return false
	}
	if patPath == "" || patPath == "/" {
		return true
	}
	lowPath := strings.ToLower(u.Path)
	return strings.HasPrefix(lowPath, patPath) || strings.Contains(lowPath, patPath)
}

// MatchPreviewLink checks msg + links against configured auto-preview rules and returns the
// best matching URL and rule name. Matching uses parsed sender email domain and parsed URL host
// (exact or dot-suffix) rather than arbitrary substrings. Noise links are skipped, and direct
// work-item links (e.g. /browse/OPS-4103) are prioritized over bare project/board links.
func MatchPreviewLink(msg *backend.MessageDetail, links []ExtractedLink, cfg config.LinkPreviewConfig) (string, string, bool) {
	if msg == nil || len(links) == 0 {
		return "", "", false
	}
	subjectKeys := extractWorkItemKeys(msg.Subject)
	fallbackURL := ""
	fallbackRule := ""
	fallbackScore := -1 << 30
	for _, rule := range cfg.Rules {
		if !rule.Enabled {
			continue
		}
		urlPat := strings.ToLower(strings.TrimSpace(rule.URLPattern))
		if urlPat == "" {
			continue
		}
		senderPat := strings.ToLower(strings.TrimSpace(rule.SenderPattern))
		// A path-only URL rule without a sender domain constraint would match arbitrary hosts.
		if strings.HasPrefix(urlPat, "/") && senderPat == "" {
			continue
		}
		if senderPat != "" && !matchPreviewSender(msg.From, senderPat) {
			continue
		}
		bestIdx := -1
		bestScore := -1 << 30
		for i, lk := range links {
			if isNoisePreviewLink(lk.URL, lk.Label) {
				continue
			}
			if !matchPreviewURL(lk.URL, urlPat) {
				continue
			}
			sc := previewLinkScore(lk, subjectKeys)
			if bestIdx < 0 || sc > bestScore {
				bestIdx = i
				bestScore = sc
			}
		}
		if bestIdx >= 0 {
			if bestScore >= 0 {
				return links[bestIdx].URL, rule.Name, true
			}
			if fallbackURL == "" || bestScore > fallbackScore {
				fallbackURL = links[bestIdx].URL
				fallbackRule = rule.Name
				fallbackScore = bestScore
			}
		}
	}
	if fallbackURL != "" {
		return promoteBareProjectURL(fallbackURL, subjectKeys), fallbackRule, true
	}
	return "", "", false
}

// PickPrimaryLink picks the best link for manual preview opening (matched rule first, else highest-scoring non-noise link).
// Never falls back to noise/tracking links when all links in the email are noise.
func PickPrimaryLink(msg *backend.MessageDetail, links []ExtractedLink, cfg config.LinkPreviewConfig) (string, string) {
	if u, ruleName, ok := MatchPreviewLink(msg, links, cfg); ok {
		return u, ruleName
	}
	var subjectKeys []string
	if msg != nil {
		subjectKeys = extractWorkItemKeys(msg.Subject)
	}
	bestIdx := -1
	bestScore := -1 << 30
	for i, lk := range links {
		if isNoisePreviewLink(lk.URL, lk.Label) {
			continue
		}
		sc := previewLinkScore(lk, subjectKeys)
		if bestIdx < 0 || sc > bestScore {
			bestIdx = i
			bestScore = sc
		}
	}
	if bestIdx >= 0 {
		return promoteBareProjectURL(links[bestIdx].URL, subjectKeys), ""
	}
	return "", ""
}

// previewSenderAuthenticated reports whether msg's From is backed by more than the header itself:
// a valid, trusted S/MIME/PGP signature by that address, or the receiving server's (topmost)
// Authentication-Results showing DMARC pass for the From domain or a DKIM pass aligned with it.
// Missing evidence means "not authenticated" (fail closed).
func previewSenderAuthenticated(msg *backend.MessageDetail) bool {
	if msg == nil {
		return false
	}
	addr, fromDomain := extractPreviewSenderAddress(msg.From)
	if addr == "" || fromDomain == "" {
		return false
	}
	sec := msg.Security
	if sec.Signed && sec.SignatureValid && sec.SignatureTrusted && !sec.SignerAddressMismatch &&
		strings.EqualFold(strings.TrimSpace(sec.SignerEmail), addr) {
		return true
	}
	return authResultsVouchForDomain(msg.Headers["authentication-results"], fromDomain)
}

// authResultsVouchForDomain parses one Authentication-Results header (RFC 8601) and reports
// whether it shows dmarc=pass for fromDomain, or dkim=pass by a signing domain (header.d, else the
// domain of header.i) that equals fromDomain or is a parent of it (relaxed alignment).
func authResultsVouchForDomain(header, fromDomain string) bool {
	fromDomain = strings.ToLower(strings.TrimSuffix(strings.TrimSpace(fromDomain), "."))
	if header == "" || fromDomain == "" {
		return false
	}
	parts := splitAuthResults(strings.ToLower(header))
	if len(parts) < 2 {
		return false
	}
	vouched := false
	for _, res := range parts[1:] { // parts[0] is the authserv-id
		fields := authFields(res)
		if len(fields) == 0 {
			continue
		}
		props := make(map[string]string, len(fields))
		for _, f := range fields[1:] {
			if k, v, ok := strings.Cut(f, "="); ok {
				props[k] = strings.TrimSuffix(strings.Trim(v, `"`), ".")
			}
		}
		switch fields[0] {
		case "dmarc=fail":
			return false
		case "dmarc=pass":
			if props["header.from"] == fromDomain {
				vouched = true
			}
		case "dkim=pass":
			d := props["header.d"]
			if d == "" {
				if _, dom, ok := strings.Cut(props["header.i"], "@"); ok {
					d = dom
				}
			}
			if strings.Contains(d, ".") && (fromDomain == d || strings.HasSuffix(fromDomain, "."+d)) {
				vouched = true
			}
		}
	}
	return vouched
}

var (
	authEqualsRe  = regexp.MustCompile(`\s*=\s*`)
	authVersionRe = regexp.MustCompile(`^(\S+?)\s*/\s*\d+\s*=`)
)

// authFields returns the fields of one result, the first being "method=result". RFC 8601 allows spaces
// around "=" and a version after the method ("dkim/1 = pass").
func authFields(result string) []string {
	result = authVersionRe.ReplaceAllString(strings.TrimSpace(result), "$1=")
	return strings.Fields(authEqualsRe.ReplaceAllString(result, "="))
}

// splitAuthResults splits an Authentication-Results value at its semicolons, without RFC 5322
// comments such as "(p=NONE)". Quoted strings may echo what the sender wrote (the local part of
// MAIL FROM), so nothing in them can start a new result: one with other than address characters
// becomes "_". It returns nil for a value two readers could split differently: an open quote or
// comment, or a quote inside a comment.
func splitAuthResults(s string) []string {
	var out []string
	var b, quoted strings.Builder
	depth, inQuote := 0, false
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c == '\\' && (inQuote || depth > 0):
			i++
			if inQuote {
				quoted.WriteByte(' ') // an escaped character: not an address character
			}
		case inQuote && c == '"':
			inQuote = false
			q := quoted.String()
			if strings.Trim(q, "abcdefghijklmnopqrstuvwxyz0123456789.@_-+") != "" {
				q = "_"
			}
			b.WriteString(q)
		case inQuote:
			quoted.WriteByte(c)
		case c == '"' && depth > 0:
			return nil
		case c == '"':
			inQuote = true
			quoted.Reset()
		case c == '(':
			depth++
		case c == ')' && depth > 0:
			depth--
		case depth > 0:
		case c == ';':
			out = append(out, b.String())
			b.Reset()
		default:
			b.WriteByte(c)
		}
	}
	if inQuote || depth > 0 {
		return nil
	}
	return append(out, b.String())
}

// SetWebPreviewHost attaches the desktop shell's embedded mygo.WebView host to App.
func (a *App) SetWebPreviewHost(host WebPreviewHost) {
	a.preview.host = host
}

// NotifyPreviewNavigated updates the URL bar & loading state from WebView navigation callbacks (UI thread).
func (a *App) NotifyPreviewNavigated(currentURL string, loading bool, errText string) {
	if currentURL != "" && currentURL != "about:blank" {
		a.preview.activeURL = currentURL
		a.preview.urlInput = currentURL
	}
	a.preview.loading = loading
	a.preview.loadErr = errText
}

func clampPreviewSplitPct(v float32) float32 {
	if v <= 0 {
		return 48
	}
	if v < 15 {
		return 15
	}
	if v > 85 {
		return 85
	}
	return v
}

// syncPreviewForMessage inspects a newly opened mail, extracts its links, and auto-opens or
// updates the embedded browser preview panel if a configured rule matches.
func (a *App) syncPreviewForMessage(msg *backend.MessageDetail) {
	p := &a.preview
	if msg == nil {
		p.msgID = ""
		p.links = nil
		p.activeURL = ""
		p.urlInput = ""
		p.matchedRule = ""
		p.loadErr = ""
		p.loading = false
		if p.autoOpened {
			p.open = false
			p.autoOpened = false
		}
		return
	}
	if p.msgID == msg.ID && len(p.links) > 0 {
		return
	}
	p.msgID = msg.ID
	p.links = ExtractMessageLinks(msg)
	p.matchedRule = ""
	p.loadErr = ""
	if p.layout == "" {
		p.layout = a.cfg.App.LinkPreview.Layout
		if p.layout != "bottom" {
			p.layout = "side"
		}
	}
	p.splitPct = clampPreviewSplitPct(p.splitPct)

	lpCfg := a.cfg.App.LinkPreview
	// A rule's sender pattern only matches the From header, which anyone can forge: a page is
	// loaded without a click only for an authenticated sender. Otherwise the toolbar keeps its
	// one-click "Open Web Preview" button.
	authed := previewSenderAuthenticated(msg)
	if lpCfg.Enabled && lpCfg.AutoLoad && authed {
		if matchedURL, ruleName, ok := MatchPreviewLink(msg, p.links, lpCfg); ok && a.openMailMisleads(matchedURL) == "" {
			p.open = true
			p.autoOpened = true
			a.LoadPreviewURL(a.mailLinkTarget(msg, matchedURL), ruleName)
			return
		}
	}

	// No auto-rule matched this mail: collapse if it was only auto-opened for the previous mail.
	if p.autoOpened {
		p.open = false
		p.autoOpened = false
		p.activeURL = ""
		p.urlInput = ""
		return
	}
	// If the user explicitly toggled the preview panel on, only auto-load if a configured rule
	// matches this mail; never auto-load arbitrary/tracking first links on navigation. Clear the
	// previous mail's URL so it never leaks across emails; the user can click a link in the bar.
	if p.open {
		if matchedURL, ruleName, ok := MatchPreviewLink(msg, p.links, lpCfg); ok && authed && a.openMailMisleads(matchedURL) == "" {
			a.LoadPreviewURL(a.mailLinkTarget(msg, matchedURL), ruleName)
		} else {
			p.activeURL = ""
			p.urlInput = ""
			p.matchedRule = ""
			p.loading = false
		}
	}
}

// ToggleWebPreview toggles the embedded browser preview split-panel for the current email.
func (a *App) ToggleWebPreview() {
	p := &a.preview
	if p.open {
		p.open = false
		p.autoOpened = false
		return
	}
	if p.layout == "" {
		p.layout = a.cfg.App.LinkPreview.Layout
		if p.layout != "bottom" {
			p.layout = "side"
		}
	}
	p.splitPct = clampPreviewSplitPct(p.splitPct)
	p.open = true
	p.autoOpened = false
	if a.selectedMsg != nil {
		if p.msgID != a.selectedMsg.ID {
			p.msgID = a.selectedMsg.ID
			p.links = ExtractMessageLinks(a.selectedMsg)
		}
		p.activeURL, p.urlInput, p.matchedRule = "", "", "" // never the previous mail's page
		if u, rule := PickPrimaryLink(a.selectedMsg, p.links, a.cfg.App.LinkPreview); u != "" {
			a.checkedMailLink(u, func(link string) { a.LoadPreviewURL(link, rule) })
		}
	}
}

// SetWebPreviewAutoEnabled is the global auto web-preview switch (toolbar + ☰ menu).
// It persists app.linkPreview.enabled to config.json. Turning it off immediately closes
// any open preview pane so the reader gets its full width back; turning it on re-evaluates
// the currently selected mail so a matching (e.g. Jira/Confluence) link opens right away.
// The per-mail "Web-Vorschau" button keeps working on demand either way.
func (a *App) SetWebPreviewAutoEnabled(enabled bool) {
	a.cfg.App.LinkPreview.Enabled = enabled
	a.settings.linkPreviewEnabled = enabled
	if a.opts.ConfigSaver != nil {
		if cfg, err := a.updateConfig(func(c *config.Config) error {
			c.App.LinkPreview.Enabled = enabled
			return nil
		}); err == nil {
			a.cfg = cfg
		}
	}

	p := &a.preview
	if !enabled {
		p.open = false
		p.autoOpened = false
		return
	}
	// Force re-evaluation of the current mail against the auto-preview rules.
	p.msgID = ""
	p.links = nil
	if a.selectedMsg != nil {
		a.syncPreviewForMessage(a.selectedMsg)
	}
}

// ToggleWebPreviewAuto flips the global auto web-preview switch.
func (a *App) ToggleWebPreviewAuto() {
	a.SetWebPreviewAutoEnabled(!a.cfg.App.LinkPreview.Enabled)
}

// TogglePreviewLayout switches between side-by-side ("side") and top/bottom ("bottom") split.
func (a *App) TogglePreviewLayout() {
	if a.preview.layout == "bottom" {
		a.preview.layout = "side"
	} else {
		a.preview.layout = "bottom"
	}
}

// LoadPreviewURL validates rawURL (http/https only) and loads it into the embedded WebView host.
func (a *App) LoadPreviewURL(rawURL, ruleName string) {
	rawURL = strings.TrimSpace(rawURL)
	if rawURL != "" && !strings.Contains(rawURL, "://") && !urlSchemeRe.MatchString(rawURL) {
		rawURL = "https://" + rawURL
	}
	if !isSafeWebURL(rawURL) {
		a.preview.loadErr = a.tr("Nur http:// und https:// URLs sind in der Web-Vorschau erlaubt.", "Only http:// and https:// URLs are allowed in Web Preview.")
		return
	}
	a.preview.activeURL = rawURL
	a.preview.urlInput = rawURL
	a.preview.matchedRule = ruleName
	a.preview.loadErr = ""
	if a.preview.host != nil {
		a.preview.loading = true
		if err := a.preview.host.LoadURL(rawURL); err != nil {
			a.preview.loading = false
			a.preview.loadErr = err.Error()
		}
	}
}

// isMobileOS reports a phone or tablet, where links and files open through the system (mygo.Shell)
// rather than open/xdg-open.
func isMobileOS() bool { return runtime.GOOS == "android" || runtime.GOOS == "ios" }

// openExternalURLFn is replaceable in tests to assert link clicks without spawning a browser.
var openExternalURLFn = openExternalURL

func openExternalURL(rawURL string) error {
	trimmed := strings.TrimSpace(rawURL)
	if !isSafeWebURL(trimmed) {
		return fmt.Errorf("invalid url")
	}
	u, err := url.Parse(trimmed)
	if err != nil {
		return fmt.Errorf("invalid url: %w", err)
	}
	safe := u.String()
	if isMobileOS() {
		return mygo.Shell.OpenExternal(safe)
	}
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "darwin":
		cmd = exec.Command("open", safe)
	case "windows":
		cmd = exec.Command("rundll32", "url.dll,FileProtocolHandler", safe)
	default:
		cmd = exec.Command("xdg-open", safe)
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	go func() { _ = cmd.Wait() }()
	return nil
}

func (a *App) renderWebPreviewPane() {
	p := &a.preview

	ui.Column().Key("web-preview-pane").Style(style.Width(style.Fill), style.Height(style.Fill), style.Background(style.Palette.Surface)).Children(func() {
		// Mini browser chrome bar
		ui.Row().Style(style.Width(style.Fill), style.Padding(6, 10), style.Gap(6), style.Align(style.Center), style.BorderColor(style.Palette.Border), style.BorderWidth(0, 0, 1, 0)).Children(func() {
			if p.host != nil {
				backBtn := iconBtn("wp-back", iconChevronLt, a.tr("Zurück", "Back"), style.Color{}, false)
				if !p.host.CanGoBack() {
					backBtn.Disabled(true)
				}
				backBtn.OnClick(func() {
					p.host.GoBack()
				})
				fwdBtn := iconBtn("wp-fwd", iconChevronRt, a.tr("Vorwärts", "Forward"), style.Color{}, false)
				if !p.host.CanGoForward() {
					fwdBtn.Disabled(true)
				}
				fwdBtn.OnClick(func() {
					p.host.GoForward()
				})
				iconBtn("wp-reload", iconRefresh, a.tr("Neu laden", "Reload"), style.Color{}, false).OnClick(func() {
					p.host.Reload()
				})
			}

			urlIn := a.textInput(&p.urlInput).Placeholder("https://…")
			urlIn.Key("wp-url").Style(style.Grow(1))
			urlIn.OnSubmit(func() {
				if strings.TrimSpace(p.urlInput) != "" {
					a.LoadPreviewURL(p.urlInput, "")
					a.notifyUI()
				}
			})

			if p.loading {
				ui.Spinner()
			}
			if p.matchedRule != "" {
				pillBadge("Auto: "+p.matchedRule, withAlpha(style.Palette.Accent, 0.16), style.Palette.Accent)
			}

			layoutLbl := a.tr("Unten", "Bottom")
			if p.layout == "bottom" {
				layoutLbl = a.tr("Rechts", "Side")
			}
			ui.Button(layoutLbl).Key("wp-layout").Style(style.Padding(3, 8)).OnClick(func() {
				defer a.notifyUI()
				a.TogglePreviewLayout()
			})
			if p.activeURL != "" {
				ui.Button(a.tr("Browser ↗", "Browser ↗")).Key("wp-ext").Style(style.Padding(3, 8)).OnClick(func() {
					_ = openExternalURL(p.activeURL)
				})
			}
			iconBtn("wp-settings", iconSettings, a.tr("Auto-Link-Regeln konfigurieren", "Configure Auto-Link rules"), style.Color{}, false).OnClick(func() {
				defer a.notifyUI()
				a.OpenSettings()
			})
			iconBtn("wp-close", iconX, a.tr("Web-Vorschau schließen", "Close web preview"), style.Palette.TextMuted, false).OnClick(func() {
				defer a.notifyUI()
				p.open = false
				p.autoOpened = false
			})
		})

		// Quick link switcher strip when the open email contains links to choose from
		if len(p.links) > 1 || (len(p.links) == 1 && p.activeURL == "") {
			ui.Row().Key("wp-links").Style(style.Width(style.Fill), style.Padding(5, 10), style.Gap(5), style.Wrap(true), style.Align(style.Center), style.Background(style.Palette.Background), style.BorderColor(style.Palette.Border), style.BorderWidth(0, 0, 1, 0)).Children(func() {
				ui.Text(a.tr("Links:", "Links:")).Style(style.FontSize(11), style.TextColor(style.Palette.TextMuted))
				limit := min(len(p.links), 6)
				for i := 0; i < limit; i++ {
					lk := p.links[i]
					active := lk.URL == p.activeURL || cleanLink(lk.URL) == p.activeURL
					bg := style.Palette.Surface
					bd := style.Palette.Border
					if active {
						bg = withAlpha(style.Palette.Accent, 0.18)
						bd = style.Palette.Accent
					}
					ui.Button(lk.Label).Key(fmt.Sprintf("wp-lk-%d", i)).Style(style.Padding(2, 7), style.Radius(5), style.Background(bg), style.BorderWidth(1), style.BorderColor(bd)).OnClick(func() {
						defer a.notifyUI()
						a.checkedMailLink(lk.URL, func(link string) { a.LoadPreviewURL(link, "") })
					})
				}
			})
		}

		if p.loadErr != "" {
			ui.Row().Style(style.Width(style.Fill), style.Padding(6, 10), style.Background(withAlpha(style.Palette.Danger, 0.12)), style.BorderColor(withAlpha(style.Palette.Danger, 0.35)), style.BorderWidth(0, 0, 1, 0)).Children(func() {
				ui.Text(p.loadErr).Style(style.FontSize(11.5), style.TextColor(style.Palette.Danger), style.Grow(1))
			})
		}

		// Embedded native WebView (or graceful fallback when no URL / headless mode)
		if p.activeURL == "" {
			ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill), style.Align(style.Center), style.Justify(style.Center), style.Padding(20), style.Gap(8)).Children(func() {
				if len(p.links) > 0 {
					ui.Text(a.tr("Link nicht automatisch geladen.", "Link not auto-loaded.")).Style(style.FontSize(13), style.FontWeight(style.Bold))
					ui.Text(a.tr("Wähle oben einen Link aus, um ihn in der Web-Vorschau zu öffnen.", "Select a link above to open it in Web Preview.")).Style(style.FontSize(12), style.TextColor(style.Palette.TextMuted))
				} else {
					ui.Text(a.tr("Keine Links in dieser E-Mail gefunden.", "No links found in this email.")).Style(style.FontSize(13), style.FontWeight(style.Bold))
					ui.Text(a.tr("Gib oben eine https://-Adresse ein oder öffne eine Mail mit Issue-Links (z. B. Jira, Confluence, GitHub).", "Enter an https:// URL above or open an email containing issue links (e.g. Jira, Confluence, GitHub).")).Style(style.FontSize(12), style.TextColor(style.Palette.TextMuted))
				}
			})
		} else if p.host != nil && p.host.Widget() != nil {
			ui.WebView(p.host.Widget()).Style(style.Grow(1), style.Width(style.Fill))
		} else {
			ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill), style.Align(style.Center), style.Justify(style.Center), style.Padding(20), style.Gap(10)).Children(func() {
				ui.Text(a.tr("Web-Vorschau", "Web Preview")).Style(style.FontSize(14), style.FontWeight(style.Bold))
				ui.Text(p.activeURL).Style(style.FontSize(12), style.TextColor(style.Palette.Accent))
				ui.Text(a.tr("Eingebettete System-WebView ist in dieser Umgebung nicht aktiv.", "Embedded system WebView is not active in this environment.")).Style(style.FontSize(11.5), style.TextColor(style.Palette.TextMuted))
				ui.PrimaryButton(a.tr("Im Systembrowser öffnen", "Open in System Browser")).Key("wp-fallback-open").OnClick(func() {
					_ = openExternalURL(p.activeURL)
				})
			})
		}
	})
}
