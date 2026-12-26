package nativeui

import (
	"regexp"
	"strings"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"
	xhtml "golang.org/x/net/html"
	"golang.org/x/net/html/atom"
)

// Quoted reply history
// --------------------
// Replies carry the mails they answer below the new text. Only Apple Mail and Thunderbird mark
// that part as a <blockquote>; Outlook writes a header block ("Von: … Gesendet: … Betreff: …")
// under a rule, Gmail a gmail_quote <div>. The reading view shows such history muted and folded
// away, so the new text stands out instead of drowning in the thread below it.

var (
	// histFromRE / histSentRE / histSubjectRE match the header labels of a quoted mail as mail
	// clients write them in German, English, French, Spanish, Italian, Dutch and Nordic languages.
	histFromRE    = regexp.MustCompile(`(?i)^\s*(von|from|de|da|van|fra|från|od|desde)\s*:`)
	histSentRE    = regexp.MustCompile(`(?i)(^|\s)(gesendet|sent|date|datum|envoyé|enviado|fecha|inviato|data|verzonden|skickat|sendt|wysłano)\s*:`)
	histSubjectRE = regexp.MustCompile(`(?i)(^|\s)(betreff|subject|objet|asunto|oggetto|onderwerp|ämne|emne|temat)\s*:`)
	histBorderRE  = regexp.MustCompile(`(^|;)border-top:[^;]*solid`)

	// Plain-text history starts: an Outlook "-----Original Message-----" separator, or an
	// attribution line ("Am … schrieb …:", "On … wrote:").
	plainHistSepRE  = regexp.MustCompile(`(?i)^-{2,}\s*(original message|ursprüngliche nachricht|original-nachricht|message d'origine|mensaje original|messaggio originale|oorspronkelijk bericht)\s*-{2,}\s*$`)
	plainHistAttrRE = regexp.MustCompile(`(?i)^(am|on|le|el|il|op|den)\s.{4,200}(schrieb|wrote|a écrit|escribió|ha scritto|schreef|skrev)\b.{0,200}:\s*$`)
)

// histHeaderMaxText bounds the text read to recognize a quoted mail's header block.
const histHeaderMaxText = 600

// textPrefix returns up to limit bytes of n's text, whitespace collapsed; hidden and skipped
// elements do not count.
func textPrefix(n *xhtml.Node, limit int) string {
	var b strings.Builder
	var walk func(*xhtml.Node) bool
	walk = func(n *xhtml.Node) bool {
		switch n.Type {
		case xhtml.TextNode:
			b.WriteString(n.Data)
			b.WriteByte(' ')
			return b.Len() < limit
		case xhtml.ElementNode:
			if skipTags[n.DataAtom] || hiddenNode(n) {
				return true
			}
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			if !walk(c) {
				return false
			}
		}
		return true
	}
	walk(n)
	return strings.Join(strings.Fields(b.String()), " ")
}

// quotedHeaderText reports text that starts like the header block of a quoted mail: a From
// label, then a Sent/Date label (strict also wants a Subject label).
func quotedHeaderText(s string, strict bool) bool {
	if !histFromRE.MatchString(s) || !histSentRE.MatchString(s) {
		return false
	}
	return !strict || histSubjectRE.MatchString(s)
}

// isReplyHistoryNode reports an element where a mail's quoted reply history starts.
func isReplyHistoryNode(n *xhtml.Node) bool {
	if n == nil || n.Type != xhtml.ElementNode {
		return false
	}
	switch strings.ToLower(strings.TrimSpace(attrVal(n, "id"))) {
	case "divrplyfwdmsg", "appendonsend", "mail-editor-reference-message-container":
		return true
	}
	for _, cls := range strings.Fields(strings.ToLower(attrVal(n, "class"))) {
		switch cls {
		case "gmail_quote", "gmail_quote_container", "yahoo_quoted", "outlookmessageheader", "protonmail_quote", "zmail_extra":
			return true
		case "moz-cite-prefix":
			// Thunderbird's "Am … schrieb …:" above the quote; bottom-posted replies follow it.
			next := n.NextSibling
			for next != nil && next.Type != xhtml.ElementNode {
				next = next.NextSibling
			}
			return next != nil && next.DataAtom == atom.Blockquote && !followedByText(next)
		}
	}
	switch n.DataAtom {
	case atom.Blockquote:
		// A cited mail at the end is history; one with text after it is part of an inline or
		// bottom-posted answer and stays as it is.
		_, mine := attrOf(n, "data-mdv-quote")
		return (mine || strings.EqualFold(attrVal(n, "type"), "cite")) && !followedByText(n)
	case atom.Div, atom.P:
		st := normStyle(n)
		strict := !histBorderRE.MatchString(st)
		// Outlook's header block sits under a top border; without one all three labels are needed.
		return quotedHeaderText(textPrefix(n, histHeaderMaxText), strict)
	}
	return false
}

// followedByText reports visible text anywhere after n in the document.
func followedByText(n *xhtml.Node) bool {
	for cur := n; cur != nil; cur = cur.Parent {
		for s := cur.NextSibling; s != nil; s = s.NextSibling {
			if textPrefix(s, 8) != "" {
				return true
			}
		}
	}
	return false
}

// histRuleTailRE / histRuleHeadRE drop the rule mail clients put between a reply and its history.
var (
	histRuleTailRE = regexp.MustCompile(`(?:\n\s*)*(?:>\s*)*---\s*$`)
	histRuleHeadRE = regexp.MustCompile(`^\s*---\s*\n+`)
)

// splitReplyHistory cuts converted Markdown at the start of its quoted history. A mail that is
// all history (a forward without a comment) keeps showing as it is: history = "".
func splitReplyHistory(before, after string) (main, history string) {
	main = strings.TrimSpace(histRuleTailRE.ReplaceAllString(strings.TrimRight(before, " \n"), ""))
	history = strings.TrimSpace(histRuleHeadRE.ReplaceAllString(after, ""))
	if main == "" || history == "" {
		return before + after, ""
	}
	return main, history
}

// splitPlainHistory cuts a plain-text mail where its quoted history starts: at an Outlook
// separator, an Outlook header block (From + Sent/Date within a few lines), an attribution line,
// or a run of "> " lines that closes the mail.
func splitPlainHistory(src string) (main, history string, ok bool) {
	src = strings.ReplaceAll(strings.ReplaceAll(src, "\r\n", "\n"), "\r", "\n")
	lines := strings.Split(src, "\n")
	trailingQuote := func(from int) bool {
		quoted := false
		for _, ln := range lines[from:] {
			t := strings.TrimSpace(ln)
			switch {
			case t == "":
			case strings.HasPrefix(t, ">"):
				quoted = true
			default:
				return false
			}
		}
		return quoted
	}
	at := -1
	for i, ln := range lines {
		t := strings.TrimSpace(ln)
		if t == "" || strings.HasPrefix(t, ">") && !trailingQuote(i) {
			continue
		}
		switch {
		case plainHistSepRE.MatchString(t):
			at = i
		case histFromRE.MatchString(t):
			block := strings.Join(lines[i:min(i+6, len(lines))], "\n")
			if histSentRE.MatchString(block) {
				at = i
			}
		case plainHistAttrRE.MatchString(t):
			at = i
		case i+1 < len(lines) && plainHistAttrRE.MatchString(t+" "+strings.TrimSpace(lines[i+1])):
			at = i // an attribution wrapped over two lines
		case strings.HasPrefix(t, ">"):
			at = i
		}
		if at >= 0 {
			break
		}
	}
	if at <= 0 {
		return "", "", false
	}
	main = strings.TrimSpace(strings.Join(lines[:at], "\n"))
	history = strings.TrimSpace(strings.Join(lines[at:], "\n"))
	if main == "" || history == "" {
		return "", "", false
	}
	return main, history, true
}

// histTagRE strips the inline tags the converter writes, for the one-line history summary.
var (
	histTagRE    = regexp.MustCompile(`</?(b|i|s|code)>`)
	histLinkRE   = regexp.MustCompile(`\[([^\]]*)\]\([^)]*\)`)
	histEscapeRE = regexp.MustCompile(`\\([\\` + "`" + `*_{}\[\]<>#+\-.!|~&$])`)
)

// historySummary is the first line of quoted history as plain text ("Von: Alex Muster <…>"),
// shown next to the folded history.
func historySummary(history string) string {
	for _, ln := range strings.Split(history, "\n") {
		ln = strings.TrimSpace(strings.TrimLeft(strings.TrimSpace(ln), "> "))
		if ln == "" || ln == "---" {
			continue
		}
		if i := strings.Index(ln, "<br>"); i >= 0 {
			ln = ln[:i]
		}
		ln = histLinkRE.ReplaceAllString(ln, "$1")
		ln = histTagRE.ReplaceAllString(ln, "")
		ln = strings.Join(strings.Fields(histEscapeRE.ReplaceAllString(ln, "$1")), " ")
		if ln != "" {
			return truncateRunes(ln, 90)
		}
	}
	return ""
}

// historyMarkdownOpts is the reading view's Markdown look for quoted history: a little smaller
// and muted, bold text too, so the new text above stands out.
func (a *App) historyMarkdownOpts() *markdown.Options {
	base := a.bodyMarkdownOpts()
	o := &a.widgets.mdHist
	o.Extensions = base.Extensions
	o.LoadImage = base.LoadImage
	o.Block = base.Block
	o.LinkMenu = base.LinkMenu
	o.OnLink = base.OnLink
	o.WrapCode = true
	o.ShareSelection = base.ShareSelection
	if o.Theme == nil {
		o.Theme = &markdown.Theme{}
	}
	*o.Theme = markdown.Theme{FontSize: 13, BlockSpacing: 0.6, Text: style.Palette.TextMuted, Strong: style.Palette.TextMuted}
	return o
}

// renderReplyHistory draws quoted history folded behind a toggle, or open with a muted bar.
func (a *App) renderReplyHistory(key, history string) {
	open := a.readerHistOpen[key] || a.find.open // finding looks in it too
	label := a.tr("Verlauf anzeigen", "Show history")
	icon := iconChevronRt
	if open {
		label, icon = a.tr("Verlauf ausblenden", "Hide history"), iconChevronDn
	}
	minH := float32(28)
	if a.isPhone() {
		minH = 44
	}
	b := ui.Button("").Key(key+"-hist-toggle").Label(label).
		Style(style.Width(style.Fill), style.Padding(4, 8), style.Radius(6), style.MinHeight(minH), style.Gap(6), style.Align(style.Center)).
		Tooltip(a.tr("Zitierte frühere Mails ein- oder ausblenden", "Show or hide the quoted earlier mails"))
	b.Disabled(a.find.open)
	b.OnClick(func() {
		if a.readerHistOpen == nil || len(a.readerHistOpen) > 200 {
			a.readerHistOpen = map[string]bool{}
		}
		a.readerHistOpen[key] = !open
		a.notifyUI()
	})
	b.Children(func() {
		ui.Icon(icon).Style(style.Width(13), style.Height(13), style.TextColor(style.Palette.TextMuted), style.NoShrink(true))
		ui.Text(label).Style(style.FontSize(12), style.FontWeight(style.Bold), style.TextColor(style.Palette.TextMuted), style.NoShrink(true))
		if sum := historySummary(history); sum != "" && !open {
			ui.Text("· "+sum).Style(style.FontSize(12), style.TextColor(style.Palette.TextMuted), style.SingleLine(true), style.Grow(1), style.MinWidth(0))
		} else {
			ui.Spacer() // keep the label at the start, as when folded
		}
	})
	if !open {
		return
	}
	ui.Row().Key(key+"-hist").Style(style.Width(style.Fill), style.Gap(10), style.Align(style.Stretch)).Children(func() {
		ui.Box().Style(style.Width(2), style.Height(style.Fill), style.Background(style.Palette.Border), style.NoShrink(true))
		v := markdown.View(history, a.historyMarkdownOpts())
		v.Key(key + "-hist-md").Style(style.Grow(1))
		a.markFound(v.Element, key+"-hist", history)
	})
}
