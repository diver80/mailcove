package nativeui

import (
	"context"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	xhtml "golang.org/x/net/html"
	"golang.org/x/net/html/atom"
	"golang.org/x/net/publicsuffix"

	"github.com/diver80/mailcove/internal/backend"
)

// Sign-in codes and links: found locally in the mail's own text, never in encrypted mail and
// never by asking a server or an AI.

const (
	alertCodePrefix  = "mailcove-code-" // + mail ID: a click copies the code
	signInOfferFor   = 10 * time.Minute // how long the banner stays
	signInMaxAge     = 24 * time.Hour   // older mails offer nothing: their codes have expired
	signInLookWithin = 8 * time.Second
	signInMaxLooks   = 3 // mails of one batch whose body is read
	signInScanBytes  = 64 * 1024
)

// signInFind is what a sign-in mail offers. LinkURL is only set for an authenticated sender.
type signInFind struct {
	Code     string
	LinkURL  string
	LinkHost string
}

func (f signInFind) empty() bool { return f.Code == "" && f.LinkURL == "" }

// signInOffer is the banner above the mail list.
type signInOffer struct {
	signInFind
	MsgID string
	From  string
	Until time.Time
}

var (
	// codePhraseRe names a one-time code. "code" alone only counts with a pronoun or a colon.
	codePhraseRe = regexp.MustCompile(`(?i)(?:verification|verify|security|sign[- ]?in|log[- ]?in|login|access|authentication|authorization|confirmation|one[- ]?time|single[- ]use|2fa|two[- ]factor)[- ]?(?:pass)?(?:code|pin)s?\b` +
		`|\bone[- ]?time[- ]pass(?:word|code)\b|\bpasscode\b|\botp\b|\b(?:your|this|the following|enter the) code\b` +
		`|(?:bestätigungs|sicherheits|verifizierungs|verifikations|anmelde|einmal|zugangs|zugriffs|login|prüf|authentifizierungs|aktivierungs|freigabe)-?(?:code|pin)\b` +
		`|\beinmal-?(?:passwort|kennwort)\b|\b(?:dein|deinen|ihr|ihren|diesen|folgenden|der folgende) code\b|\bcode\s*(?::|lautet\b)`)
	// notSignInCodeRe names codes that are no sign-in codes.
	notSignInCodeRe = regexp.MustCompile(`(?i)(?:promo|discount|coupon|voucher|gift|referral|rabatt|gutschein|aktions|geschenk|empfehlungs|vorteils|qr|bar|zip|postal|area|dress|source|error|tracking|booking|buchungs|abhol|pickup)[- ]?code`)
	codeTokenRe     = regexp.MustCompile(`\d{3}[ -]\d{3}|\d{4}[ -]\d{4}|\d{4,8}`)
	// codeMixedRe finds codes of capitals and digits (X7K2QP, XK4-P9Q). They need both, and to
	// follow their phrase directly or stand on a line of their own: SKUs and names look alike.
	codeMixedRe     = regexp.MustCompile(`\b(?:[A-Z0-9]{3,4}-[A-Z0-9]{3,4}|[A-Z0-9]{5,8})\b`)
	codeMixedLeadRe = regexp.MustCompile(`(?i)^\s*(?:is|ist|lautet)?\s*:?\s*$`)
	// numberLabelRe before a number says it counts or names something else.
	numberLabelRe = regexp.MustCompile(`(?i)(?:order|invoice|ticket|case|reference|ref|account|customer|tracking|booking|phone|tel|call|fax|ending in|bestellung|bestell|auftrag|rechnung|kunden|konto|vorgang|buchung|sendung|telefon|hotline|endet auf|nummer|number|nr|no|id)s?(?:nummer|number|-?nr)?[.:#]?\s*(?:is|ist|lautet)?\s*[:#]?\s*$|[#€$£+/@=._]\s?$|\b(?:eur|usd|chf|gbp)\s?$`)
	numberUnitRe  = regexp.MustCompile(`(?i)^(?:\s?(?:€|\$|£|%|eur\b|usd\b|chf\b|gbp\b|min|sec|sek|stunde|hour|tag|day|punkt|point|km\b|kg\b|mb\b|gb\b)|[.,/:-]\d|[@=_/]|\w)`)
	codeYearRe    = regexp.MustCompile(`^(?:19|20)\d\d$`)

	// signInSubjectRe is the gate for reading a new mail's body right away, and for links.
	signInSubjectRe  = regexp.MustCompile(`(?i)\b(?:code|pin|otp|2fa|passcode)\b|code\b|sign[- ]?in\b|sign(?:ing)?[- ]in\b|log[- ]?in\b|logging in|magic link|one[- ]time|verif|confirm your|authenticat|anmeld|einlogg|einmal|bestätig|zugang|passwort|password|identit`)
	signInLabelRe    = regexp.MustCompile(`(?i)^\W*(?:(?:click (?:here )?to |jetzt |now |hier )?(?:sign in|log in|login|sign-in|log-in|anmelden|einloggen)(?: (?:to|with|bei|now|jetzt|zu)\b.*)?|(?:open |use )?(?:magic|sign[- ]?in|log[- ]?in|anmelde)[- ]?link(?: öffnen| verwenden)?|(?:confirm|verify|complete|approve) (?:your |the )?(?:sign[- ]?in|log[- ]?in|email|e-mail)(?: address)?|(?:anmeldung|login|e-mail(?:-adresse)?) bestätigen)\W*$`)
	signInLinkTextRe = regexp.MustCompile(`(?i)magic link|(?:sign|log)[- ]?in link|link (?:below )?to (?:sign|log) in|anmelde-?link|login-?link|(?:sign|log) in (?:by|using|with) (?:clicking|the|this)|(?:link|button|schaltfläche)[^.\n]{0,60}(?:anmeld|einlogg|sign in|log in|verify|confirm|bestätig)|(?:confirm|verify) (?:your |the )?(?:sign[- ]?in|log[- ]?in|email)|(?:anmeldung|login|e-mail(?:-adresse)?)[^.\n]{0,40}bestätig`)
)

// signInCode finds the one-time code in a mail's subject and text, "" when none is certain.
func signInCode(subject, text string) string {
	if len(text) > signInScanBytes {
		text = strings.ToValidUTF8(text[:signInScanBytes], "")
	}
	hay := subject + "\n" + text
	phrases := codePhraseRe.FindAllStringIndex(hay, 50)
	if phrases == nil {
		return ""
	}
	other := notSignInCodeRe.FindAllStringIndex(hay, 50)
	phrases = slices.DeleteFunc(phrases, func(p []int) bool { // the "code:" of "voucher code:"
		return slices.ContainsFunc(other, func(o []int) bool { return p[0] < o[1] && o[0] < p[1] })
	})
	best, bestDist := "", 1<<30
	for _, tok := range codeTokenRe.FindAllStringIndex(hay, 400) {
		raw := hay[tok[0]:tok[1]]
		if !codeTokenStandsAlone(hay, tok[0], tok[1]) || codeYearRe.MatchString(raw) {
			continue
		}
		if d := phraseDistance(hay, phrases, tok); d >= 0 && d < bestDist {
			// A nearer "voucher code" owns the number.
			if o := phraseDistance(hay, other, tok); o >= 0 && o <= d {
				continue
			}
			best, bestDist = strings.NewReplacer(" ", "", "-", "").Replace(raw), d
		}
	}
	if best != "" {
		return best
	}
	return mixedSignInCode(hay, phrases)
}

// mixedSignInCode finds a code of capitals and digits, as the mail writes it.
func mixedSignInCode(hay string, phrases [][]int) string {
	for _, tok := range codeMixedRe.FindAllStringIndex(hay, 400) {
		code := hay[tok[0]:tok[1]]
		if !strings.ContainsAny(code, "0123456789") || !strings.ContainsAny(code, "ABCDEFGHIJKLMNOPQRSTUVWXYZ") {
			continue
		}
		lineStart := strings.LastIndexByte(hay[:tok[0]], '\n') + 1
		line, _, _ := strings.Cut(hay[lineStart:], "\n")
		alone := strings.TrimSpace(line) == code
		for _, p := range phrases {
			if gap := tok[0] - p[1]; gap >= 0 && gap <= 120 && (alone || codeMixedLeadRe.MatchString(hay[p[1]:tok[0]])) {
				return code
			}
		}
	}
	return ""
}

// codeTokenStandsAlone rejects parts of longer numbers, amounts, dates, URLs and labelled numbers.
func codeTokenStandsAlone(hay string, start, end int) bool {
	before := hay[max(0, start-40):start]
	if i := strings.LastIndexByte(before, '\n'); i >= 0 {
		before = before[i+1:]
	}
	if before != "" {
		c := before[len(before)-1]
		// "G-123456" is how Google writes its codes.
		google := strings.HasSuffix(before, "G-") && !strings.HasSuffix(strings.TrimSuffix(before, "G-"), "-")
		if !google && (c == '-' || c == ',' || c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z') {
			return false
		}
		if len(before) > 1 && c == ' ' {
			// "+49 170 123456", "12 345 678"
			if p := before[len(before)-2]; p >= '0' && p <= '9' {
				return false
			}
		}
		if numberLabelRe.MatchString(before) {
			return false
		}
	}
	after := hay[end:min(len(hay), end+12)]
	if len(after) > 1 && (after[0] == ' ' || after[0] == '-') && after[1] >= '0' && after[1] <= '9' {
		return false
	}
	return !numberUnitRe.MatchString(after)
}

// phraseDistance is how far tok is from the nearest phrase it can belong to: up to 120 bytes
// after one, or 40 before it ("123456 is your code"), -1 when none is that near.
func phraseDistance(hay string, phrases [][]int, tok []int) int {
	best := -1
	for _, p := range phrases {
		d := -1
		switch {
		case p[1] <= tok[0] && tok[0]-p[1] <= 120:
			d = tok[0] - p[1]
		case tok[1] <= p[0] && p[0]-tok[1] <= 40 && !strings.Contains(hay[tok[1]:p[0]], "\n"):
			d = p[0] - tok[1]
		}
		if d >= 0 && (best < 0 || d < best) {
			best = d
		}
	}
	return best
}

// findSignIn looks for a sign-in code or link in msg. Encrypted mail offers nothing, also when it
// was decrypted for reading.
func findSignIn(msg *backend.MessageDetail) signInFind {
	if msg == nil || detailIsEncrypted(*msg) {
		return signInFind{}
	}
	if t, err := parseEventTime(msg.Date); err != nil || clockNow().Sub(t) > signInMaxAge {
		return signInFind{}
	}
	text := msg.BodyText
	if strings.TrimSpace(text) == "" {
		text = signInHTMLText(msg.BodyHtml)
	}
	f := signInFind{Code: signInCode(msg.Subject, text)}
	if f.Code == "" {
		f.LinkURL, f.LinkHost = signInLink(msg, text)
	}
	return f
}

// signInLink finds the mail's sign-in link. One click may open it only if the sender is
// authenticated and the link leads to the sender's own domain.
func signInLink(msg *backend.MessageDetail, text string) (link, host string) {
	if !signInSubjectRe.MatchString(msg.Subject) || !previewSenderAuthenticated(msg) {
		return "", ""
	}
	if len(text) > signInScanBytes {
		text = text[:signInScanBytes]
	}
	if !signInLinkTextRe.MatchString(msg.Subject + "\n" + text) {
		return "", ""
	}
	_, domain := extractPreviewSenderAddress(msg.From)
	site, err := publicsuffix.EffectiveTLDPlusOne(domain)
	if err != nil {
		return "", ""
	}
	for _, l := range ExtractMessageLinks(msg) {
		u, err := url.Parse(l.URL)
		if err != nil || !strings.EqualFold(u.Scheme, "https") || u.User != nil || !signInLabelRe.MatchString(l.Label) {
			continue
		}
		h := strings.ToLower(strings.TrimSuffix(u.Hostname(), "."))
		if s, err := publicsuffix.EffectiveTLDPlusOne(h); err != nil || s != site {
			continue
		}
		if link != "" && link != l.URL {
			return "", "" // two different ones: the user has to choose
		}
		link, host = l.URL, h
	}
	return link, host
}

// signInHTMLText is the visible text of an HTML-only mail, a line per block.
func signInHTMLText(src string) string {
	if len(src) > maxPreviewHTMLScanBytes {
		src = src[:maxPreviewHTMLScanBytes]
	}
	doc, err := xhtml.Parse(strings.NewReader(src))
	if err != nil {
		return ""
	}
	var b strings.Builder
	var walk func(*xhtml.Node)
	walk = func(n *xhtml.Node) {
		if b.Len() > signInScanBytes {
			return
		}
		if n.Type == xhtml.TextNode {
			b.WriteString(strings.Join(strings.Fields(n.Data), " "))
			if n.Data != strings.TrimRight(n.Data, " \t\r\n") {
				b.WriteByte(' ')
			}
			return
		}
		if n.Type == xhtml.ElementNode {
			switch n.DataAtom {
			case atom.Style, atom.Script, atom.Head, atom.Title, atom.Template:
				return
			case atom.Br, atom.P, atom.Div, atom.Tr, atom.Td, atom.Table, atom.Li, atom.H1, atom.H2, atom.H3, atom.H4:
				b.WriteByte('\n')
			}
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(doc)
	return b.String()
}

// lookForSignIn reads m's body off the UI thread, without decrypting or marking it read, and
// shows the banner when it offers a sign-in. then runs on the UI thread with the result either way.
func (a *App) lookForSignIn(m backend.MessageHeader, then func(signInFind)) {
	bc, err := a.client()
	if err != nil {
		if then != nil {
			then(signInFind{})
		}
		return
	}
	go func() {
		find := readSignIn(context.Background(), bc, m.ID)
		a.emitUpdate(func() {
			if !find.empty() {
				a.offerSignIn(m.ID, m.From, find)
			}
			if then != nil {
				then(find)
			}
		})
	}()
}

func readSignIn(ctx context.Context, bc *backend.Client, id string) signInFind {
	c, cancel := context.WithTimeout(ctx, signInLookWithin)
	defer cancel()
	detail, err := bc.Message(c, id, "both")
	if err != nil {
		return signInFind{}
	}
	return findSignIn(&detail)
}

// offerSignIn shows the banner for a while (UI thread).
func (a *App) offerSignIn(msgID, from string, find signInFind) {
	offer := &signInOffer{signInFind: find, MsgID: msgID, From: shortSender(from), Until: clockNow().Add(signInOfferFor)}
	a.signIn = offer
	time.AfterFunc(signInOfferFor, func() {
		a.emitUpdate(func() {
			if a.signIn == offer {
				a.signIn = nil
			}
		})
	})
	a.notifyUI()
}

func (a *App) copySignInCode(msgID, code string) {
	clipboardWriteTextFn(code)
	a.toast(a.tr("Code kopiert", "Code copied"), "success")
	if a.signIn != nil && a.signIn.MsgID == msgID {
		a.signIn = nil
	}
	a.notifyUI()
}

func (a *App) openSignInLink(msgID, link string) {
	if a.signIn != nil && a.signIn.MsgID == msgID {
		a.signIn = nil
	}
	a.notifyUI()
	go func() {
		if err := openExternalURLFn(link); err != nil {
			a.emitUpdate(func() {
				a.toast(a.tr("Link konnte nicht geöffnet werden: ", "Could not open link: ")+err.Error(), "error")
			})
		}
	}()
}

// copySignInCodeOf copies the code of a clicked notification, reading the mail again when the app
// was started by the click (UI thread).
func (a *App) copySignInCodeOf(ctx context.Context, msgID string) {
	if o := a.signIn; o != nil && o.MsgID == msgID && o.Code != "" {
		a.copySignInCode(msgID, o.Code)
		return
	}
	bc, err := a.client()
	if err != nil {
		return
	}
	go func() {
		find := readSignIn(ctx, bc, msgID)
		a.emitUpdate(func() {
			if find.Code != "" {
				a.copySignInCode(msgID, find.Code)
			}
		})
	}()
}

// signInAlertText is the notification's text. The code itself stays out: it would show on a
// locked screen.
func (a *App) signInAlertText() string {
	return a.tr("Anmeldecode – klicken zum Kopieren", "Sign-in code – click to copy")
}

// renderSignInBanner offers the newest sign-in above the mail list (desktop and phone).
func (a *App) renderSignInBanner(phone bool) {
	o := a.signIn
	if o == nil || clockNow().After(o.Until) {
		return
	}
	padV, padH := float32(6), float32(14)
	if phone {
		padV, padH = 9, 16
	}
	ui.Row().Key("signin-banner").Style(style.Width(style.Fill), style.Padding(padV, padH), style.Gap(8), style.Align(style.Center),
		style.Background(withAlpha(style.Palette.Accent, 0.12))).Children(func() {
		a.renderSignInOffer("signin-banner", o.MsgID, o.From, o.signInFind, phone)
		iconBtn("signin-banner-x", iconX, a.tr("Ausblenden", "Hide"), style.Color{}, false).OnClick(func() {
			a.signIn = nil
			a.notifyUI()
		})
	})
}

// renderSignInCard offers the open mail's sign-in above its text (desktop and phone).
func (a *App) renderSignInCard(msg *backend.MessageDetail) {
	if a.readerBody.MsgID != msg.ID || a.readerBody.SignIn.empty() {
		return
	}
	ui.Row().Key("signin-card").Style(style.Width(style.Fill), style.Padding(10, 12), style.Radius(8), style.Gap(8), style.Align(style.Center),
		style.Background(withAlpha(style.Palette.Accent, 0.12))).Children(func() {
		a.renderSignInOffer("signin-card", msg.ID, shortSender(msg.From), a.readerBody.SignIn, a.isPhone())
	})
}

func (a *App) renderSignInOffer(key, msgID, from string, f signInFind, phone bool) {
	fs := float32(12.5)
	if phone {
		fs = 14
	}
	title, sub := a.tr("Anmeldecode ", "Sign-in code ")+f.Code, from
	if f.Code == "" {
		title, sub = a.tr("Anmeldelink", "Sign-in link"), from+" · "+f.LinkHost
	}
	ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(1)).Children(func() {
		ui.Text(title).Style(style.FontSize(fs), style.FontWeight(style.Bold), style.FontFeatures("tnum"), style.SingleLine(true))
		ui.Text(sub).Style(style.FontSize(fs-1.5), style.TextColor(style.Palette.TextMuted), style.SingleLine(true))
	})
	if f.Code != "" {
		ui.PrimaryButton(a.tr("Code kopieren", "Copy code")).Key(key + "-copy").Style(style.NoShrink(true)).Style(phoneTapHeight()...).OnClick(func() {
			a.copySignInCode(msgID, f.Code)
		})
		return
	}
	ui.PrimaryButton(a.tr("Link öffnen", "Open link")).Key(key + "-open").Style(style.NoShrink(true)).Style(phoneTapHeight()...).Tooltip(f.LinkURL).OnClick(func() {
		a.openSignInLink(msgID, f.LinkURL)
	})
}
