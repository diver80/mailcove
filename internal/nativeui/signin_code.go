package nativeui

import (
	"context"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/transfer"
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

// readerSignIn is what the open mail offers.
type readerSignIn struct {
	signInFind
	msgID string
}

// signInOffer is the banner above the mail list.
type signInOffer struct {
	signInFind
	MsgID string
	From  string
	Sent  time.Time // of the mail: a resent code replaces the older one, whichever loads first
	Until time.Time
}

var (
	// codePhraseRe names a one-time code.
	codePhraseRe = regexp.MustCompile(`(?i)(?:verification|verify|security|sign[- ]?in|log[- ]?in|access|authentication|authorization|confirmation|one[- ]?time|single[- ]use|2fa|two[- ]factor)[- ]?(?:pass)?(?:code|pin)s?\b` +
		`|\bone[- ]?time[- ]pass(?:word|code)\b|\bpasscode\b|\botp\b` +
		`|(?:bestätigungs|sicherheits|verifizierungs|verifikations|anmelde|einmal|zugangs|zugriffs|login|prüf|authentifizierungs|aktivierungs|freigabe)-?(?:code|pin)\b` +
		`|\beinmal-?(?:passwort|kennwort)\b|\b(?:sms-?|mobile?)tan\b`)
	// weakPhraseRe may name any code: it only counts in a mail about signing in that sells nothing.
	weakPhraseRe  = regexp.MustCompile(`(?i)\b(?:your|this|the|following|dein|deinen|ihr|ihren|diesen|den|der|folgenden|folgende) (?:code|pin|tan)\b|\b(?:ihre|deine|die) (?:pin|tan)\b|\b(?:code|pin|tan)\b`)
	signInTopicRe = regexp.MustCompile(`(?i)\bsign(?:ing)?[- ]?in\b|\blog(?:ging)?[- ]?in\b|\bverif|authenticat|identit|\b2fa\b|two[- ]factor|anmeld|einlogg|bestätig|zugang|\bfreigabe`)
	promoRe       = regexp.MustCompile(`(?i)promo|discount|coupon|voucher|gift ?card|referral|checkout|% off|\bsale\b|rabatt|gutschein|warenkorb|geschenk|\d ?%`)
	// notSignInCodeRe names codes that are no sign-in codes.
	notSignInCodeRe = regexp.MustCompile(`(?i)(?:promo|discount|coupon|voucher|gift|referral|rabatt|gutschein|aktions|geschenk|empfehlungs|vorteils|qr|bar|zip|postal|area|dress|source|error|tracking|booking|buchungs|abhol|pickup)[- ]?code`)

	// codeTokenRe finds what a code looks like: digits, also grouped or spaced, and capitals with
	// digits ("G-123456" is how Google writes its codes).
	codeTokenRe = regexp.MustCompile(`(?:\bG-)?(?:\d{3}[ -]\d{3}|\d{4}[ -]\d{4}|(?:\d ){3,7}\d|\d{4,8})|\b(?:[A-Z0-9]{3,4}-[A-Z0-9]{3,4}|[A-Z0-9]{5,8})\b`)
	codeYearRe  = regexp.MustCompile(`^(?:19|20)\d\d$`)
	// codeUnitRe after a number says it is an amount, a date or part of something longer.
	codeUnitRe = regexp.MustCompile(`(?i)^(?:[ \t]?(?:€|\$|£|%|(?:euro?|usd|chf|gbp|min(?:ute[ns]?|s)?|se[ck](?:ond[s]?|unden?|s)?|stunden?|hours?|tagen?|tage|days?|punkte?|points?|km|kg|mb|gb)\b)|[.,/:-]\d|[ -]\d|[@=_/]|\w)`)
	// codeOtherNumberRe between phrase and number says the number is something else.
	codeOtherNumberRe = regexp.MustCompile(`(?i)\b(?:order|invoice|ticket|case|reference|customer|tracking|booking|phone|tel|call|fax|ending in|amount|total|bestell\w*|auftrag\w*|rechnung\w*|kunden\w*|vorgang\w*|buchung\w*|sendung\w*|telefon\w*|hotline|endet auf|betrag\w*|gültig bis|valid until|expires|läuft)\b`)

	// The ways a mail states its code: after the phrase ("… code for your account: 482913"),
	// before it ("482913 is your … code"), after a verb ("enter code 482913 to …"), or on a line
	// of its own below it.
	codeAfterRe  = regexp.MustCompile(`(?i)^(?:[^.\n!?]{0,60}?(?:\bis|\bist|\blautet|:))?\s*$`)
	codeBeforeRe = regexp.MustCompile(`(?i)^[ \t]*(?:(?:is|ist)\b[^.\n!?]{0,40}|[-–:|][ \t]*(?:your|dein|ihr)?[^.\n!?\d]{0,20})$`)
	codeVerbRe   = regexp.MustCompile(`(?i)\b(?:enter|use|type|gib|geben sie|nutze|nutzen sie|verwende|verwenden sie)[ \t]+(?:(?:the|this|den|diesen)[ \t]+)?(?:(?:code|pin|tan|otp)[ \t]*:?[ \t]*)?$`)
	codeNeverRe  = regexp.MustCompile(`(?i)\b(?:never|not|don't|nie|niemals|nicht|keine?n?)\b[^.\n!?]*$`)

	// signInSubjectRe is the gate for reading a new mail's body right away, and for links.
	signInSubjectRe  = regexp.MustCompile(`(?i)code\b|\b(?:pin|tan|otp|2fa|passcode)\b|\bsign(?:ing)?[- ]?in\b|\blog(?:ging)?[- ]?in\b|magic link|one[- ]time|verif|confirm your|authenticat|anmeld|einlogg|einmal|bestätig|zugang|passwort|password|identit`)
	signInNoticeRe   = regexp.MustCompile(`(?i)\bnew (?:sign|log)[- ]?in\b|new device|neue[rs]? (?:anmeldung|login|gerät)`)
	signInLabelRe    = regexp.MustCompile(`(?i)^\W*(?:(?:click (?:here )?to |jetzt |now |hier )?(?:sign in|log in|login|sign-in|log-in|anmelden|einloggen)(?: (?:to|with|bei|now|jetzt|zu)\b.*)?|(?:open |use )?(?:magic|sign[- ]?in|log[- ]?in|anmelde)[- ]?link(?: öffnen| verwenden)?|(?:confirm|verify|complete|approve) (?:your |the )?(?:sign[- ]?in|log[- ]?in|email|e-mail)(?: address)?|(?:anmeldung|login|e-mail(?:-adresse)?) bestätigen)\W*$`)
	signInLinkTextRe = regexp.MustCompile(`(?i)magic link|(?:sign|log)[- ]?in link|link (?:below )?to (?:sign|log) in|anmelde-?link|login-?link|(?:sign|log) in (?:by|using|with) (?:clicking|the|this)|(?:link|button|schaltfläche)[^.\n]{0,60}(?:anmeld|einlogg|sign in|log in|verify|confirm|bestätig)|(?:confirm|verify) (?:your |the )?(?:sign[- ]?in|log[- ]?in|email)|(?:anmeldung|login|e-mail(?:-adresse)?)[^.\n]{0,40}bestätig`)
)

// signInCode finds the one-time code in a mail's subject and text, "" when none is certain. A
// number merely near the word "code" is not enough: footers carry postal codes and amounts.
func signInCode(subject, text string) string {
	if len(text) > signInScanBytes {
		text = strings.ToValidUTF8(text[:signInScanBytes], "")
	}
	hay := subject + "\n" + strings.ReplaceAll(text, "\r", "")
	phrases := codePhraseRe.FindAllStringIndex(hay, 50)
	if signInTopicRe.MatchString(hay) && !promoRe.MatchString(hay) {
		phrases = append(phrases, weakPhraseRe.FindAllStringIndex(hay, 50)...)
	}
	other := notSignInCodeRe.FindAllStringIndex(hay, 50)
	phrases = slices.DeleteFunc(phrases, func(p []int) bool { // the "code:" of "voucher code:"
		return slices.ContainsFunc(other, func(o []int) bool { return p[0] < o[1] && o[0] < p[1] })
	})
	if len(phrases) == 0 {
		return ""
	}
	best, bestRank := "", 4
	for _, tok := range codeTokenRe.FindAllStringIndex(hay, 400) {
		if rank := codeRank(hay, phrases, tok); rank < bestRank {
			best, bestRank = cleanCode(hay[tok[0]:tok[1]]), rank
		}
	}
	return best
}

// cleanCode is the code as it is typed: digits without grouping, mixed ones as written.
func cleanCode(raw string) string {
	digits := strings.NewReplacer(" ", "", "-", "").Replace(strings.TrimPrefix(raw, "G-"))
	if strings.Trim(digits, "0123456789") == "" {
		return digits
	}
	return raw
}

// codeRank says how clearly the mail states that tok is its code: 1 best, 4 not at all.
func codeRank(hay string, phrases [][]int, tok []int) int {
	raw := hay[tok[0]:tok[1]]
	code := cleanCode(raw)
	if !strings.ContainsAny(code, "0123456789") {
		return 4 // a word in capitals
	}
	if tok[0] > 0 && !strings.ContainsRune(" \t\n:*\"'([>", rune(hay[tok[0]-1])) && !strings.HasSuffix(hay[:tok[0]], "\u00a0") && !strings.HasSuffix(hay[:tok[0]], "„") && !strings.HasSuffix(hay[:tok[0]], "“") {
		return 4 // part of a longer number, a URL, an amount, …
	}
	if codeUnitRe.MatchString(hay[tok[1]:min(len(hay), tok[1]+16)]) {
		return 4
	}
	lineStart := strings.LastIndexByte(hay[:tok[0]], '\n') + 1
	line, _, _ := strings.Cut(hay[lineStart:], "\n")
	alone := strings.Trim(line, " \t*") == raw && !codeYearRe.MatchString(code)
	best := 4
	for _, p := range phrases {
		switch {
		case p[1] <= tok[0] && tok[0]-p[1] <= 120:
			gap := hay[p[1]:tok[0]]
			sentence := hay[strings.LastIndexAny(hay[:p[0]], ".!?\n")+1 : p[0]]
			switch {
			case codeOtherNumberRe.MatchString(gap):
			case codeAfterRe.MatchString(gap):
				best = min(best, 1)
			case alone && !codeNeverRe.MatchString(sentence):
				best = min(best, 3)
			}
		case tok[1] <= p[0] && p[0]-tok[1] <= 50 && codeBeforeRe.MatchString(hay[tok[1]:p[0]]):
			best = min(best, 1)
		}
	}
	if best > 2 && codeVerbRe.MatchString(hay[max(lineStart, tok[0]-40):tok[0]]) {
		best = 2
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
	f := signInFind{Code: signInCode(msg.Subject, text)}
	if f.Code == "" && strings.TrimSpace(msg.BodyHtml) != "" {
		// The text part may be missing or say "please view this as HTML".
		text = signInHTMLText(msg.BodyHtml)
		f.Code = signInCode(msg.Subject, text)
	}
	if f.Code == "" {
		f.LinkURL, f.LinkHost = signInLink(msg, text)
	}
	return f
}

// signInLink finds the mail's sign-in link. One click may open it only if the sender is
// authenticated and the link leads to the sender's own domain.
func signInLink(msg *backend.MessageDetail, text string) (link, host string) {
	if !signInSubjectRe.MatchString(msg.Subject) || signInNoticeRe.MatchString(msg.Subject) || !previewSenderAuthenticated(msg) {
		return "", ""
	}
	if len(text) > signInScanBytes {
		text = strings.ToValidUTF8(text[:signInScanBytes], "")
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
				a.offerSignIn(m, find)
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
func (a *App) offerSignIn(m backend.MessageHeader, find signInFind) {
	sent, _ := parseEventTime(m.Date)
	if a.signIn != nil && a.signIn.Sent.After(sent) {
		return
	}
	offer := &signInOffer{signInFind: find, MsgID: m.ID, From: signInSender(m.From), Sent: sent, Until: clockNow().Add(signInOfferFor)}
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

// signInSender is the address: the display name is whatever the sender likes.
func signInSender(from string) string {
	if addr, _ := extractPreviewSenderAddress(from); addr != "" {
		return addr
	}
	return shortSender(from)
}

// clipboardWriteSecretFn keeps the code out of clipboard histories where the system can.
var clipboardWriteSecretFn = func(text string) error {
	return mygo.Clipboard.Write(transfer.TextData(text), mygo.ClipboardOptions{Concealed: true})
}

func (a *App) copySignInCode(msgID, code string) {
	if err := clipboardWriteSecretFn(code); err != nil {
		a.toast(a.tr("Code konnte nicht kopiert werden", "Could not copy the code"), "error")
		a.notifyUI()
		return
	}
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
			if find.Code == "" {
				a.toast(a.tr("Code nicht mehr verfügbar – bitte in der Mail nachsehen", "Code no longer available – please check the mail"), "error")
				return
			}
			a.copySignInCode(msgID, find.Code)
		})
	}()
}

// signInAlertText is the notification's text. The code itself stays out, and so does the subject,
// which often holds it: they would show on a locked screen.
func (a *App) signInAlertText() string {
	return a.tr("Zum Kopieren antippen oder klicken", "Tap or click to copy it")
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
	if a.readerSignIn.msgID != msg.ID || a.readerSignIn.empty() {
		return
	}
	ui.Row().Key("signin-card").Style(style.Width(style.Fill), style.Padding(10, 12), style.Radius(8), style.Gap(8), style.Align(style.Center),
		style.Background(withAlpha(style.Palette.Accent, 0.12))).Children(func() {
		a.renderSignInOffer("signin-card", msg.ID, signInSender(msg.From), a.readerSignIn.signInFind, a.isPhone())
	})
}

func (a *App) renderSignInOffer(key, msgID, from string, f signInFind, phone bool) {
	fs := float32(12.5)
	if phone {
		fs = 14
	}
	title, sub := a.tr("Anmeldecode ", "Sign-in code ")+f.Code, from
	if f.Code == "" {
		// Where it leads is what the user has to check: never cut off.
		title, sub = a.tr("Anmeldelink zu ", "Sign-in link to ")+f.LinkHost, from
	}
	ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(1)).Children(func() {
		ui.Text(title).Style(style.FontSize(fs), style.FontWeight(style.Bold), style.FontFeatures("tnum"), style.MaxLines(3))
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
