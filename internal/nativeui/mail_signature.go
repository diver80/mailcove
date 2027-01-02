package nativeui

import (
	"regexp"
	"strings"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"
	xhtml "golang.org/x/net/html"
)

// sigSplit is a mail body in Markdown cut around the sender's signature, so the reading view
// can show the signature smaller and muted instead of as more paragraphs of the message.
// Sig is empty when no signature was recognized; Before then holds nothing either, unless the
// mail has quoted reply history: History holds that (muted and folded in the view), and Before
// (with Sig and After, if a signature was found) the new text above it.
type sigSplit struct {
	Before, Sig, After string
	History            string
}

func (s sigSplit) ok() bool { return strings.TrimSpace(s.Sig) != "" }

// parts reports a body the view shows in parts: with a signature or with reply history.
func (s sigSplit) parts() bool { return s.ok() || strings.TrimSpace(s.History) != "" }

// isSignatureNode reports an HTML element that marks the sender's signature: MailCove's own
// block, Thunderbird's, Gmail's and Outlook (web)'s.
func isSignatureNode(n *xhtml.Node) bool {
	if n == nil || n.Type != xhtml.ElementNode {
		return false
	}
	for _, at := range n.Attr {
		if at.Key == "data-mdv-sig" {
			return true
		}
	}
	if id := strings.ToLower(strings.TrimSpace(attrVal(n, "id"))); id == "signature" {
		return true
	}
	for _, cls := range strings.Fields(strings.ToLower(attrVal(n, "class"))) {
		switch cls {
		case "moz-signature", "gmail_signature", "signature":
			return true
		}
	}
	return false
}

// sigDelimTailRE / sigDelimHeadRE find the "-- " signature delimiter (as the converter writes
// it, maybe escaped and joined with <br>) at the end of the text before a signature or at the
// start of the signature itself: the muted block replaces it.
var (
	sigDelimTailRE = regexp.MustCompile(`(?:<br>|\s)*(?:\\?-){2}[ \t]*(?:<br>)?\s*$`)
	sigDelimHeadRE = regexp.MustCompile(`^\s*(?:\\?-){2}[ \t]*(?:<br>|\n)+`)
)

func newSigSplit(before, sig, after string) sigSplit {
	sig = strings.TrimSpace(sigDelimHeadRE.ReplaceAllString(strings.TrimSpace(sig), ""))
	if sig == "" {
		return sigSplit{}
	}
	return sigSplit{
		Before: strings.TrimSpace(sigDelimTailRE.ReplaceAllString(strings.TrimSpace(before), "")),
		Sig:    sig,
		After:  strings.TrimSpace(after),
	}
}

// plainSigStopRE marks where a plain-text signature ends: quoted history after it.
var plainSigStopRE = regexp.MustCompile(`(?i)^(>|-{3,}\s*(original|ursprüngliche)|(von|from|gesendet|sent|an|to|datum|date|betreff|subject):\s|(am|on)\s.+(schrieb|wrote)\b)`)

// plainSigMaxLines bounds a plain-text signature: a "-- " line followed by more is content.
const plainSigMaxLines = 30

// splitPlainSignature cuts a plain-text mail at its RFC 3676 signature delimiter ("-- ", also
// "--" from clients that trim trailing spaces) outside quotes. The signature runs to the first
// line of quoted history; text after it stays in After.
func splitPlainSignature(src string) (before, sig, after string, ok bool) {
	src = strings.ReplaceAll(strings.ReplaceAll(src, "\r\n", "\n"), "\r", "\n")
	lines := strings.Split(src, "\n")
	for i, ln := range lines {
		if strings.TrimRight(ln, " \t") != "--" {
			continue
		}
		end := len(lines)
		for j := i + 1; j < len(lines); j++ {
			if plainSigStopRE.MatchString(strings.TrimSpace(lines[j])) {
				end = j
				break
			}
		}
		body := strings.TrimSpace(strings.Join(lines[i+1:end], "\n"))
		if body == "" || strings.Count(body, "\n")+1 > plainSigMaxLines {
			return "", "", "", false
		}
		return strings.Join(lines[:i], "\n"), body, strings.Join(lines[end:], "\n"), true
	}
	return "", "", "", false
}

// plainMailSigSplit is plainMailMarkdown of the parts of a plain-text mail: the new text, its
// signature and the quoted reply history.
func plainMailSigSplit(src string) sigSplit {
	main, history, hasHistory := splitPlainHistory(src)
	if !hasHistory {
		main = src
	}
	var split sigSplit
	if before, sig, after, ok := splitPlainSignature(main); ok {
		split = newSigSplit(plainMailMarkdown(before), plainMailMarkdown(sig), plainMailMarkdown(after))
	}
	if hasHistory {
		if !split.ok() {
			split = sigSplit{Before: plainMailMarkdown(main)}
		}
		split.History = plainMailMarkdown(history)
	}
	return split
}

// sigMarkdownOpts is the reading view's Markdown look, smaller and muted, for signatures.
func (a *App) sigMarkdownOpts() *markdown.Options {
	base := a.bodyMarkdownOpts()
	o := &a.widgets.mdSig
	o.Extensions = base.Extensions
	o.LoadImage = base.LoadImage
	o.Block = base.Block // linked logos
	o.LinkMenu = base.LinkMenu
	o.OnLink = base.OnLink
	o.WrapCode = true
	if o.Theme == nil {
		o.Theme = &markdown.Theme{}
	}
	*o.Theme = markdown.Theme{FontSize: 12, BlockSpacing: 0.45, LineHeight: 1.45, Text: style.Palette.TextMuted, Strong: style.Palette.TextMuted}
	return o
}

// renderBodyMarkdown draws a mail body: as one Markdown view, or, with a recognized signature,
// the text, the signature (smaller, muted, with an accent bar) and what follows it; quoted reply
// history comes last, folded away (renderReplyHistory).
func (a *App) renderBodyMarkdown(key, md string, split sigSplit) ui.Element {
	if !split.parts() {
		v := markdown.View(md, a.bodyMarkdownOpts())
		v.Key(key).Style(style.Width(style.Fill), style.MaxWidth(900))
		a.markFound(v.Element, key, md)
		return v.Element
	}

	return ui.Column().Key(key+"-parts").Style(style.Width(style.Fill), style.MaxWidth(900), style.Gap(12)).Children(func() {
		if split.Before != "" {
			v := markdown.View(split.Before, a.bodyMarkdownOpts())
			v.Key(key).Style(style.Width(style.Fill))
			a.markFound(v.Element, key, split.Before)
		}
		if split.ok() {
			ui.Row().Key(key+"-sig").Style(style.Width(style.Fill), style.Gap(10), style.Align(style.Stretch)).Children(func() {
				ui.Box().Style(style.Width(2), style.Height(style.Fill), style.Background(style.Palette.Accent), style.NoShrink(true))
				v := markdown.View(split.Sig, a.sigMarkdownOpts())
				v.Key(key + "-sig-md").Style(style.Grow(1))
				a.markFound(v.Element, key+"-sig", split.Sig)
			})
		}
		if split.After != "" {
			v := markdown.View(split.After, a.bodyMarkdownOpts())
			v.Key(key + "-after").Style(style.Width(style.Fill))
			a.markFound(v.Element, key+"-after", split.After)
		}
		if strings.TrimSpace(split.History) != "" {
			a.renderReplyHistory(key, split.History)
		}
	})
}
