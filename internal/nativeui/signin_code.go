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
	signInMaxLooks   = 3         // mails of one batch whose body is read
	signInScanBytes  = 16 * 1024 // a code stands near the top
	signInMaxTokens  = 60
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
		`|\bone[- ]?time[- ]pass(?:word|code)\b|\botp\b` +
		`|(?:bestätigungs|sicherheits|verifizierungs|verifikations|anmelde|einmal|zugangs|zugriffs|login|prüf|authentifizierungs|aktivierungs|freigabe)-?(?:code|pin)\b` +
		`|\beinmal-?(?:passwort|kennwort)\b|\b(?:sms-?|m-?|mobile?)tan\b`)
	// weakPhraseRe may name any code: it only counts in a mail about signing in that sells nothing.
	weakPhraseRe = regexp.MustCompile(`(?i)\b(?:your|this|the|following|dein|deinen|ihr|ihren|diesen|den|der|folgenden|folgende) (?:code|pin|tan)\b|\b(?:ihre|deine|die) (?:pin|tan)\b|\b(?:code|passcode|pin|tan)\b`)
	// brandPhraseRe is "Your ChatGPT code is".
	brandPhraseRe = regexp.MustCompile(`(?i)\b(?:your|dein|ihr) [\pL\d]+[ -]code (?:is|ist|lautet)\b`)
	bookingRe     = regexp.MustCompile(`(?i)reservation|booking|itinerary|your stay|\bflight\b|reservierung|buchung|\bflug\b`)
	signInTopicRe = regexp.MustCompile(`(?i)\bsign(?:ing)?[- ]?in\b|\blog(?:ging)?[- ]?in\b|\bverif|authenticat|identit|\b2fa\b|two[- ]factor|anmeld|einlogg|bestätig|zugang|\bfreigabe`)
	promoRe       = regexp.MustCompile(`(?i)promo|discount|coupon|voucher|gift ?card|referral|checkout|% off|\bsale\b|rabatt|gutschein|warenkorb|geschenk|\d ?%`)
	// notSignInCodeRe names codes that are no sign-in codes.
	notSignInCodeRe = regexp.MustCompile(`(?i)(?:promo|discount|coupon|voucher|gift|referral|rabatt|gutschein|aktions|geschenk|empfehlungs|vorteils|qr|bar|zip|postal|area|dress|source|error|tracking|booking|buchungs|abhol|pickup|exit|status|swift|reservation|country|vor?wahl)[- ]?code`)

	// codeTokenRe finds what a code looks like: digits, also grouped or spaced, and capitals with
	// digits ("G-123456" is how Google writes its codes).
	codeTokenRe = regexp.MustCompile(`(?:\bG-)?(?:\d{3}[ -]\d{3}|\d{4}[ -]\d{4}|(?:\d ){3,7}\d|\d{4,8})|\b(?:[A-Z0-9]{3,4}-[A-Z0-9]{3,4}|[A-Z0-9]{5,8})\b`)
	// codeDateRe is a year or a date without dots.
	codeDateRe = regexp.MustCompile(`^(?:(?:19|20)\d\d(?:[01]\d[0-3]\d)?|[0-3]\d[01]\d(?:19|20)\d\d)$`)
	// codeUnitRe after a number says it is an amount, a date or part of something longer.
	codeUnitRe = regexp.MustCompile(`(?i)^(?:[ \t]?(?:€|\$|£|%|(?:euro?|usd|chf|gbp|min(?:ute[ns]?|s)?|se[ck](?:ond[s]?|unden?|s)?|stunden?|hours?|tagen?|tage|days?|punkte?|points?|km|kg|mb|gb)\b)|[.,/:-]\d|[ -]\d|[@=_/]|\w)`)
	// codeOtherNumberRe right before a number says the number is something else.
	codeOtherNumberRe = regexp.MustCompile(`(?i)\b(?:order|invoice|ticket|case|reference|customer|tracking|booking|phone|tel|call|fax|ending in|amount|total|expires?|valid until|bestellung|auftrag|rechnung|vorgang|buchung|sendung|telefon|hotline|endet auf|betrag|gültig bis|läuft ab|(?:bestell|auftrags|rechnungs|kunden|vorgangs|buchungs|sendungs|telefon)-?(?:nummer|nr))\.?(?:[ -](?:number|no|nr|id|at|in|on|um|am)\.?)?\s*(?:is|ist|lautet)?\s*:?\s*$`)

	// The ways a mail states its code: after the phrase ("… code for your account: 482913"),
	// before it ("482913 is your … code"), after a verb ("enter code 482913 to …"), or on a line
	// of its own below it.
	codeAfterRe  = regexp.MustCompile(`(?i)^(?:[^.\n!?]{0,90}?(?:\bis|\bist|\blautet|:))?\s*$`)
	codeBeforeRe = regexp.MustCompile(`(?i)^\]?[ \t]*(?:(?:is|ist)\b[^.\n!?]{0,40}|(?:[-–:|][ \t]*)?(?:your|dein|ihr)?[^.\n!?\d\pL]{0,3})$`)
	codeVerbRe   = regexp.MustCompile(`(?i)\b(?:enter|use|type|gib|geben sie|nutze|nutzen sie|verwende|verwenden sie)[ \t]+(?:(?:the|this|den|diesen)[ \t]+)?(code|pin|tan|otp)?[ \t]*:?[ \t]*$`)
	codeVerbToRe = regexp.MustCompile(`(?i)^[ \t]*(?:to (?:verify|sign|log|confirm|continue|complete)|as your [^.\n]{0,20}(?:code|pin)|als [^.\n]{0,20}(?:code|pin)|zum (?:anmelden|einloggen)|,? um )`)
	codeNeverRe  = regexp.MustCompile(`(?i)\b(?:never|not|don't|nie|niemals|nicht|keine?n?)\b[^.\n!?]*$`)

	// signInSubjectRe is the gate for reading a new mail's body right away, and for links.
	signInSubjectRe  = regexp.MustCompile(`(?i)code\b|\b(?:pin|tan|otp|2fa|passcode)\b|\bsign(?:ing)?[- ]?in\b|\blog(?:ging)?[- ]?in\b|magic link|one[- ]time|verif|confirm your|authenticat|anmeld|einlogg|einmal|bestätig|zugang|passwort|password|identit`)
	signInNoticeRe   = regexp.MustCompile(`(?i)\bnew (?:sign|log)[- ]?in\b|new device|neue[rs]? (?:anmeldung|login|gerät)`)
	signInLabelRe    = regexp.MustCompile(`(?i)^\W*(?:(?:click (?:here )?to |jetzt |now |hier )?(?:sign in|log in|login|sign-in|log-in|anmelden|einloggen)(?: (?:to|with|bei|now|jetzt|zu)\b.*)?|(?:open |use )?(?:magic|sign[- ]?in|log[- ]?in|anmelde)[- ]?link(?: öffnen| verwenden)?|(?:confirm|verify|complete|approve) (?:your |the )?(?:sign[- ]?in|log[- ]?in|email|e-mail)(?: address)?|(?:anmeldung|login|e-mail(?:-adresse)?) bestätigen)\W*$`)
	signInLinkTextRe = regexp.MustCompile(`(?i)magic link|(?:sign|log)[- ]?in link|link (?:below )?to (?:sign|log) in|anmelde-?link|login-?link|(?:sign|log) in (?:by|using|with) (?:clicking|the|this)|(?:link|button|schaltfläche)[^.\n]{0,60}(?:anmeld|einlogg|sign in|log in|verify|confirm|bestätig)|(?:confirm|verify) (?:your |the )?(?:sign[- ]?in|log[- ]?in|email)|(?:anmeldung|login|e-mail(?:-adresse)?)[^.\n]{0,40}bestätig`)
)

var signInSpaces = strings.NewReplacer("\u00a0", " ", "\u202f", " ", "\r", "",
	"\u200b", "", "\u200c", "", "\u200d", "", "\u2060", "", "\ufeff", "", "\u00ad", "")

// signInCode finds the one-time code in a mail's subject and text, "" when none is certain. A
// number merely near the word "code" is not enough: footers carry postal codes and amounts.
// It runs for every opened mail, so only the surroundings of possible codes are searched.
func signInCode(subject, text string) string {
	hay := signInSpaces.Replace(truncateBytes(subject, 1024) + "\n" + truncateBytes(text, signInScanBytes))
	var toks [][]int
	for _, tok := range codeTokenRe.FindAllStringIndex(hay, 400) {
		if strings.ContainsAny(hay[tok[0]:tok[1]], "0123456789") && codeStandsAlone(hay, tok) {
			if toks = append(toks, tok); len(toks) == signInMaxTokens {
				break
			}
		}
	}
	if len(toks) == 0 {
		return ""
	}
	selling := promoRe.MatchString(hay)
	topic := !selling && signInTopicRe.MatchString(hay)
	booking := bookingRe.MatchString(hay)
	best, bestRank := "", 4
	for _, tok := range toks {
		// The phrase stands within 120 bytes before the code or 50 after it.
		from, to := max(0, tok[0]-160), min(len(hay), tok[1]+90)
		near, at := hay[from:to], []int{tok[0] - from, tok[1] - from}
		phrases := codePhraseRe.FindAllStringIndex(near, -1)
		if booking {
			phrases = slices.DeleteFunc(phrases, func(p []int) bool {
				w := strings.ToLower(near[p[0]:p[1]])
				return strings.HasPrefix(w, "confirmation") || strings.HasPrefix(w, "bestätigung")
			})
		}
		if topic {
			phrases = append(phrases, weakPhraseRe.FindAllStringIndex(near, -1)...)
		}
		if !selling {
			phrases = append(phrases, brandPhraseRe.FindAllStringIndex(near, -1)...)
		}
		if len(phrases) > 0 {
			other := notSignInCodeRe.FindAllStringIndex(near, -1)
			phrases = slices.DeleteFunc(phrases, func(p []int) bool { // the "code:" of "voucher code:"
				return slices.ContainsFunc(other, func(o []int) bool { return p[0] < o[1] && o[0] < p[1] })
			})
		}
		if rank := codeRank(near, phrases, at, topic); rank < bestRank {
			if best, bestRank = cleanCode(near[at[0]:at[1]]), rank; rank == 1 {
				break
			}
		}
	}
	return best
}

func truncateBytes(s string, n int) string {
	if len(s) > n {
		s = strings.ToValidUTF8(s[:n], "")
	}
	return s
}

// cleanCode is the code as it is typed: digits without grouping, mixed ones as written.
func cleanCode(raw string) string {
	digits := strings.NewReplacer(" ", "", "-", "").Replace(strings.TrimPrefix(raw, "G-"))
	if strings.Trim(digits, "0123456789") == "" {
		return digits
	}
	return raw
}

// codeStandsAlone rejects parts of longer numbers, URLs, amounts and dates.
func codeStandsAlone(hay string, tok []int) bool {
	if before := hay[:tok[0]]; before != "" && !strings.ContainsRune(" \t\n:*\"'([>", rune(before[len(before)-1])) &&
		!strings.HasSuffix(before, "„") && !strings.HasSuffix(before, "“") {
		return false
	}
	return !codeUnitRe.MatchString(hay[tok[1]:min(len(hay), tok[1]+16)])
}

// codeRank says how clearly the text states that tok is its code: 1 best, 4 not at all.
func codeRank(text string, phrases [][]int, tok []int, topic bool) int {
	raw := text[tok[0]:tok[1]]
	lineStart := strings.LastIndexByte(text[:tok[0]], '\n') + 1
	line, _, _ := strings.Cut(text[lineStart:], "\n")
	alone := strings.Trim(line, " \t*") == raw && !codeDateRe.MatchString(cleanCode(raw))
	best := 4
	for _, p := range phrases {
		switch {
		case p[1] <= tok[0] && tok[0]-p[1] <= 120:
			gap := text[p[1]:tok[0]]
			switch {
			case codeOtherNumberRe.MatchString(gap):
			case codeAfterRe.MatchString(gap):
				return 1
			case alone && !codeNeverRe.MatchString(text[strings.LastIndexAny(text[:p[0]], ".!?\n")+1:p[0]]):
				best = 3
			}
		case tok[1] <= p[0] && p[0]-tok[1] <= 50 && codeBeforeRe.MatchString(text[tok[1]:p[0]]):
			return 1
		}
	}
	if topic {
		if m := codeVerbRe.FindStringSubmatchIndex(text[lineStart:tok[0]]); m != nil && (m[2] >= 0 || codeVerbToRe.MatchString(text[tok[1]:])) {
			return 2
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
	if !signInLinkTextRe.MatchString(msg.Subject + "\n" + truncateBytes(text, signInScanBytes)) {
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
	sent, err := parseEventTime(m.Date)
	if now := clockNow(); err != nil || sent.After(now) {
		sent = now // the sender's clock must not keep later codes away
	}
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
