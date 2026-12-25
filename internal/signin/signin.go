// Package signin recognizes one-time codes and sign-in links in a mail's own text, locally and
// without knowing the sender.
package signin

import (
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	xhtml "golang.org/x/net/html"
	"golang.org/x/net/html/atom"
)

const (
	scanBytes    = 16 * 1024 // a code stands near the top
	maxTokens    = 60
	maxHTMLBytes = 512 * 1024
)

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
	topicRe       = regexp.MustCompile(`(?i)\bsign(?:ing)?[- ]?in\b|\blog(?:ging)?[- ]?in\b|\bverif|authenticat|identit|\b2fa\b|two[- ]factor|anmeld|einlogg|bestätig|zugang|\bfreigabe|\bone[- ]?time\b|\beinmal-?(?:code|pass|kenn)`)
	// meetingRe: the passcode of an invitation opens a meeting, not an account.
	meetingRe = regexp.MustCompile(`(?i)\b(?:meeting|webinar|besprechungs)[- ]?id\b|\bjoin (?:the |your |our )?(?:zoom )?(?:meeting|webinar)|(?:meeting|besprechung) beitreten`)
	promoRe   = regexp.MustCompile(`(?i)promo|discount|coupon|voucher|gift ?card|referral|checkout|% off|\bsale\b|rabatt|gutschein|warenkorb|geschenk|\d ?%`)
	// notSignInCodeRe names codes that are no sign-in codes.
	notSignInCodeRe = regexp.MustCompile(`(?i)(?:promo|discount|coupon|voucher|gift|referral|rabatt|gutschein|aktions|geschenk|empfehlungs|vorteils|qr|bar|zip|postal|area|dress|source|error|tracking|booking|buchungs|abhol|pickup|exit|status|swift|reservation|country|vor?wahl)[- ]?code`)

	// codeTokenRe finds what a code looks like: digits, also grouped or spaced, and capitals with
	// digits ("G-123456" is how Google writes its codes).
	codeTokenRe = regexp.MustCompile(`(?:\bG-)?(?:\d{3}[ -]\d{3}|\d{4}[ -]\d{4}|(?:\d ){3,7}\d|\d{4,8})|\b(?:[A-Z0-9]{3,4}-[A-Z0-9]{3,4}|[A-Z0-9]{5,8})\b`)
	// codeDateRe is a year or a date without dots.
	codeDateRe = regexp.MustCompile(`^(?:(?:19|20)\d\d(?:[01]\d[0-3]\d)?|[0-3]\d[01]\d(?:19|20)\d\d)$`)
	// codeUnitRe after a number says it is an amount, a date or part of something longer.
	codeUnitRe = regexp.MustCompile(`(?i)^(?:[ \t]?(?:€|\$|£|%|(?:euro?|usd|chf|gbp|min(?:ute[ns]?|s)?|se[ck](?:ond[s]?|unden?|s)?|stunden?|hours?|tagen?|tage|days?|punkte?|points?|km|kg|mb|gb|lines?|zeilen|files?|dateien)\b)|[.,/:-]\d|[ -]\d|[@=_/]|\w)`)
	// codeOtherNumberRe right before a number says the number is something else.
	codeOtherNumberRe = regexp.MustCompile(`(?i)\b(?:order|invoice|ticket|case|reference|customer|tracking|booking|phone|tel|call|fax|ending in|amount|total|expires?|valid until|bestellung|auftrag|rechnung|vorgang|buchung|sendung|telefon|hotline|endet auf|betrag|gültig bis|läuft ab|(?:bestell|auftrags|rechnungs|kunden|vorgangs|buchungs|sendungs|telefon)-?(?:nummer|nr))\.?(?:[ -](?:number|no|nr|id|at|in|on|um|am)\.?)?\s*(?:is|ist|lautet)?\s*:?\s*$`)

	// The ways a mail states its code: after the phrase ("… code for your account: 482913"),
	// before it ("482913 is your … code"), after a verb ("enter code 482913 to …"), or on a line
	// of its own below it.
	codeAfterRe  = regexp.MustCompile(`(?i)^(?:[^.\n!?]{0,90}?(?:\bis|\bist|\blautet|:))?\s*$`)
	codeBeforeRe = regexp.MustCompile(`(?i)^\]?[ \t]*(?:(?:is|ist)\b[^.\n!?]{0,40}|(?:[-–:|][ \t]*)?(?:your|dein|ihr)?[^.\n!?\d\pL]{0,3})$`)
	codeVerbRe   = regexp.MustCompile(`(?i)\b(?:enter|use|type|gib|geben sie|nutze|nutzen sie|verwende|verwenden sie)[ \t]+(?:(?:the|this|den|diesen)[ \t]+)?(code|pin|tan|otp)?[ \t]*:?[ \t]*$`)
	codeVerbToRe = regexp.MustCompile(`(?i)^[ \t]*(?:to (?:verify|sign|log|confirm|continue|complete)|as your [^.\n]{0,20}(?:code|pin)|als [^.\n]{0,20}(?:code|pin)|zum (?:anmelden|einloggen)|,? um )`)
	// notAccountRe near a code: it opens a door or a phone conference.
	notAccountRe = regexp.MustCompile(`(?i)\bto join by phone|telefonisch teilnehmen|(?:code|pin) (?:für|zu)[^.\n]{0,20}(?:tür|tor\b|schloss)|\b(?:code|pin) (?:for|to) the (?:\pL+ )?(?:door|gate|lock)`)
	codeNeverRe  = regexp.MustCompile(`(?i)\b(?:never|not|don't|nie|niemals|nicht|keine?n?)\b[^.\n!?]*$`)

	// SubjectRe is the gate for reading a new mail's body right away, and for links.
	SubjectRe = regexp.MustCompile(`(?i)code\b|\b(?:pin|tan|otp|2fa|passcode)\b|\bsign(?:ing)?[- ]?in\b|\blog(?:ging)?[- ]?in\b|magic link|one[- ]time|verif|confirm your|authenticat|anmeld|einlogg|einmal|bestätig|zugang|passwort|password|identit`)
	// LinkTextRe says a mail's text offers a link to sign in.
	LinkTextRe = regexp.MustCompile(`(?i)magic link|(?:sign|log)[- ]?in link|link (?:below )?to (?:sign|log) in|anmelde-?link|login-?link|(?:sign|log) in (?:by|using|with) (?:clicking|the|this)|(?:link|button|schaltfläche)[^.\n]{0,60}(?:anmeld|einlogg|sign in|log in|verify|confirm|bestätig)|(?:confirm|verify) (?:your |the )?(?:sign[- ]?in|log[- ]?in|email)|(?:anmeldung|login|e-mail(?:-adresse)?)[^.\n]{0,40}bestätig`)
)

var spaces = strings.NewReplacer("\u00a0", " ", "\u202f", " ", "\r", "",
	"\u200b", "", "\u200c", "", "\u200d", "", "\u2060", "", "\ufeff", "", "\u00ad", "")

// Code finds the one-time code in a mail's subject and text, "" when none is certain. A
// number merely near the word "code" is not enough: footers carry postal codes and amounts.
// It runs for every opened mail, so only the surroundings of possible codes are searched.
func Code(subject, text string) string {
	hay := spaces.Replace(head(subject, 1024) + "\n" + head(text, scanBytes))
	if !mayHoldCode(hay) {
		return ""
	}
	var toks [][]int
	for _, tok := range codeTokenRe.FindAllStringIndex(hay, 400) {
		if strings.ContainsAny(hay[tok[0]:tok[1]], "0123456789") && nearCodeWord(window(hay, tok)) && codeStandsAlone(hay, tok) {
			if toks = append(toks, tok); len(toks) == maxTokens {
				break
			}
		}
	}
	if len(toks) == 0 {
		return ""
	}
	selling := promoRe.MatchString(hay)
	meeting := meetingRe.MatchString(hay)
	topic := !selling && topicRe.MatchString(hay) && !meeting
	booking := bookingRe.MatchString(hay)
	best, bestRank := "", 4
	for _, tok := range toks {
		near := window(hay, tok)
		if notAccountRe.MatchString(near) {
			continue
		}
		from := max(0, tok[0]-160)
		at := []int{tok[0] - from, tok[1] - from}
		phrases := codePhraseRe.FindAllStringIndex(near, -1)
		if booking || meeting {
			phrases = slices.DeleteFunc(phrases, func(p []int) bool {
				w := strings.ToLower(near[p[0]:p[1]])
				return booking && (strings.HasPrefix(w, "confirmation") || strings.HasPrefix(w, "bestätigung")) ||
					meeting && (strings.HasPrefix(w, "access") || strings.HasPrefix(w, "zugangs"))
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

// window is the text around a possible code: its phrase stands within 120 bytes before the code or
// 50 after it.
func window(hay string, tok []int) string {
	return hay[max(0, tok[0]-160):min(len(hay), tok[1]+90)]
}

var (
	codeWords  = []string{"code", "otp", "passw", "kennw"}
	shortWords = []string{"pin", "pins", "tan"} // these end a word: not "shopping", not "instance"
	resetWords = []string{"passw", "kennw", "account", "konto", "zugang"}
	verbWords  = []string{"enter", "use", "type", "gib", "geben", "nutz", "verwend"}
	topicWords = []string{"sign", "log", "verif", "authenticat", "identit", "2fa", "factor", "anmeld", "bestätig", "zugang", "freigabe", "one", "einmal"}
)

func containsAny(s string, words []string) bool {
	return slices.ContainsFunc(words, func(w string) bool { return strings.Contains(s, w) })
}

func startsWithLetter(s string) bool {
	r, _ := utf8.DecodeRuneInString(s)
	return s != "" && unicode.IsLetter(r)
}

func hasCodeWord(lower string) bool {
	return containsAny(lower, codeWords) || slices.ContainsFunc(shortWords, func(w string) bool {
		for rest := lower; ; {
			i := strings.Index(rest, w)
			if i < 0 {
				return false
			}
			if rest = rest[i+len(w):]; !startsWithLetter(rest) {
				return true
			}
		}
	})
}

func nearCodeWord(near string) bool {
	near = strings.ToLower(near)
	return hasCodeWord(near) || containsAny(near, verbWords)
}

// mayHoldCode is a cheap test that spares nearly all mail the expressions: every way to state a
// code uses one of these words.
func mayHoldCode(hay string) bool {
	lower := strings.ToLower(hay)
	return hasCodeWord(lower) || containsAny(lower, verbWords) && containsAny(lower, topicWords)
}

func head(s string, n int) string {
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
	alone := strings.Trim(line, " \t*>") == raw && !codeDateRe.MatchString(cleanCode(raw))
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

// HasLink reports whether the mail offers a sign-in link.
func HasLink(subject, text string) bool {
	return SubjectRe.MatchString(subject) && LinkTextRe.MatchString(subject+"\n"+head(text, scanBytes))
}

var (
	replyRe = regexp.MustCompile(`(?i)^\s*(?:re|aw|antw)\s*:`)
	eventRe = regexp.MustCompile(`(?i)termin|webinar|seminar|\bkurs|workshop|bestell|auftrag|buchung|appointment|meeting|\bevents?\b|\border\b|booking`)
	// resetRe asks to set a password or to get back into an account.
	resetRe = regexp.MustCompile(`(?i)\b(?:reset|set|choose|create|change|recover)(?: up)? (?:your|my|a new|the)(?: [\pL\d.&-]+)? password|\bpassword[- ](?:reset|recovery|assistance|change (?:request|link))|requested a (?:new password|password change)|\b(?:your|ihre|deine) (?:recovery|backup)[- ]codes?\b|\btemporary password` +
		`|\b(?:activate|recover|unlock|restore) (?:your|my|the)(?: [\pL\d]+)? account|\baccount (?:recovery|activation)` +
		`|(?:passwort|kennwort)[- ]?(?:reset|zurücks|wiederherst|rücksetz)|zurücksetz(?:en|ung) (?:de[sr]|deines|ihres|eines) (?:passwort|kennwort)|\binitial(?:passwort|kennwort)|wiederherstellungscodes?` +
		`|(?:dein|ihr|das|ein|neues|eigenes) (?:neues )?(?:passwort|kennwort)[^.\n!?]{0,25}(?:zurück|\bfest|vergeben|wählen|erstellen|änder|\bneu\b)` +
		`|(?:dein|ihr)(?:en)? (?:konto|account|zugang)[^.\n!?]{0,20}(?:aktivier|wiederherst|entsperr)|(?:konto|account|zugang)-?(?:aktivierung|wiederherstellung)|aktivier\w* (?:sie )?(?:dein|ihr)(?:en)? (?:konto|account|zugang)`)
	// resetSubjectRe says it in a subject only: as a line of its own, any shop has it in its footer.
	resetSubjectRe = regexp.MustCompile(`(?i)forgot(?:ten)? (?:your|my) password|\breset password|\b(?:recovery|backup) codes?\b|(?:passwort|kennwort) (?:vergessen|ändern)|\bpassword (?:help|change)\b`)
	// enterRe is a link that signs its reader in.
	enterRe = regexp.MustCompile(`(?i)magic link|\b(?:sign|log)[- ]?in link|link (?:below )?to (?:sign|log) in|\b(?:anmelde|login)-?link|\b(?:sign|log) in (?:by|using|with) (?:clicking|(?:the|this) (?:link|button))` +
		`|(?:link|button|schaltfläche)[^.\n]{0,60}(?:\banmelden|\banzumelden|einloggen|einzuloggen|\bsign in|\blog in)|\b(?:confirm|verify) (?:your |the |this )?(?:sign[- ]?in|log[- ]?in|e-?mail|account|identity)` +
		`|\b(?:deine?|ihre?|die)[ \t]+(?:e-?mail(?:-adresse)?|konto|account|identität)[^.\n]{0,20}(?:zu )?bestätigen|bestätig\w*[ \t]+(?:sie )?(?:bitte )?(?:deine?|ihre?)[ \t]+(?:e-?mail|konto|account|identität)`)
	enterSubjectRe = regexp.MustCompile(`(?i)\bsign(?:ing)?[- ]?in\b|\blog(?:ging)?[- ]?in\b|magic link|verif|anmeld|einlogg|identit|\bmelden? (?:dich|sie sich)\b.*\ban\b|(?:confirm|bestätig).*(?:e-?mail|account|konto|adresse)|(?:e-?mail|account|konto|adresse).*(?:confirm|bestätig)`)
	// signInToRe is a subject whose mail is there to sign in.
	signInToRe = regexp.MustCompile(`(?i)^\s*(?:(?:sign|log)[- ]?in to|(?:(?:jetzt )?anmelden|einloggen) (?:bei|in)|finish (?:signing|logging) in)\b`)
	linkRe     = regexp.MustCompile(`(?i)https?://|\blinks?\b|\bbutton\b|\bclick|\bklick|\btap\b|schaltfläche`)
)

// resetScanBytes: a reset mail says so at its top; the footer of any shop may, too.
const resetScanBytes = 1500

// Hidden replaces the subject and text of a mail that AI and agents must not see.
const Hidden = "[Sign-in mail: hidden from AI and agents]"

// Secret reports whether a mail can let its reader into an account: it holds a one-time code, a
// sign-in link or a password reset link. AI backends, the assistant and MCP agents get Hidden
// instead.
func Secret(subject, text string) bool {
	subject, text = spaces.Replace(head(subject, 1024)), spaces.Replace(head(text, scanBytes))
	reply := replyRe.MatchString(subject)
	if !reply && (resetRe.MatchString(subject) || resetSubjectRe.MatchString(subject) && !containsAny(strings.ToLower(subject), []string{"policy", "richtlinie"})) {
		return true
	}
	if top := head(text, resetScanBytes); containsAny(strings.ToLower(top), resetWords) && resetRe.MatchString(top) && linkRe.MatchString(top) {
		return true
	}
	if !reply {
		if signInToRe.MatchString(subject) && linkRe.MatchString(text) || !eventRe.MatchString(subject) && enterSubjectRe.MatchString(subject) && enterRe.MatchString(subject+"\n"+text) {
			return true
		}
	}
	return Code(subject, text) != ""
}

// HTMLText is the visible text of an HTML-only mail, a line per block.
func HTMLText(src string) string {
	if len(src) > maxHTMLBytes {
		src = src[:maxHTMLBytes]
	}
	doc, err := xhtml.Parse(strings.NewReader(src))
	if err != nil {
		return ""
	}
	var b strings.Builder
	var walk func(*xhtml.Node)
	walk = func(n *xhtml.Node) {
		if b.Len() > 4*scanBytes {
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
