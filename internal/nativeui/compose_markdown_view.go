package nativeui

import (
	"strings"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"
	"github.com/egoist/mygo/ui/markdown/parser"
	xhtml "golang.org/x/net/html"
)

// composeCcShown reports whether the CC and BCC fields show: asked for (Cc/Bcc) or filled.
func (a *App) composeCcShown() bool {
	return a.composeCcOpen || strings.TrimSpace(a.composeCC) != "" || strings.TrimSpace(a.composeBCC) != ""
}

// toggleComposeFormatBar shows or hides the format bar (Aa), in the HTML editor too.
func (a *App) toggleComposeFormatBar() {
	a.composeFmtBar = !a.composeFmtBar
	a.persistComposePrefs()
	if a.composeUsingWYSIWYG() && a.composeEditor.Widget() != nil {
		a.composeEditor.UpdateTheme(a.composeThemePalette())
	}
}

// renderComposeModeControls draws the compose window's editor toggles: the format bar (Aa),
// HTML or Markdown where the HTML editor exists, and the preview of the text area.
func (a *App) renderComposeModeControls() {
	ui.Row().Key("cmp-mode").Style(style.Gap(4), style.Align(style.Center)).Children(func() {
		if !a.composeMDPreview {
			togglePillBtn("cmp-aa", nil, "Aa", a.composeFmtBar, a.tr("Formatierungsleiste ein-/ausblenden", "Show or hide the format bar")).OnClick(func() {
				a.toggleComposeFormatBar()
				a.notifyUI()
			})
		}
		if a.composeWYSIWYGAvailable() {
			togglePillBtn("cmp-mode-html", nil, "HTML", !a.composeMD, a.tr(
				"Formatiert schreiben (HTML-Editor)", "Write formatted (HTML editor)")).OnClick(func() {
				a.setComposeMarkdown(false)
				a.notifyUI()
			})
			togglePillBtn("cmp-mode-md", nil, "Markdown", a.composeMD, a.tr(
				"In Markdown schreiben: **fett**, *kursiv*, # Überschrift, - Liste, | Tabelle |. Signatur und Zitat bleiben erhalten.",
				"Write Markdown: **bold**, *italic*, # heading, - list, | table |. Signature and quote are kept.")).OnClick(func() {
				a.setComposeMarkdown(true)
				a.notifyUI()
			})
		}
		if !a.composeUsingWYSIWYG() {
			togglePillBtn("cmp-preview", iconEye, a.tr("Vorschau", "Preview"), a.composeMDPreview, a.tr(
				"So sieht die Mail beim Empfänger aus", "How the recipient sees the mail")).OnClick(func() {
				a.composeMDPreview = !a.composeMDPreview
				a.notifyUI()
			})
		}
	})
}

// renderComposeMarkdownFormatBar draws the text area's format bar: buttons that insert Markdown
// at the caret.
func (a *App) renderComposeMarkdownFormatBar() {
	btn := func(key, label, tip, snippet string) {
		ui.Button(label).Key(key).Style(style.Padding(1, 7)).Tooltip(tip).OnClick(func() {
			a.insertComposeText(snippet)
			a.notifyUI()
		})
	}
	ui.Row().Key("cmp-fmt-bar").Style(style.Width(style.Fill), style.Padding(4, 8), style.Radius(7), style.Background(style.Palette.Background), style.BorderWidth(1), style.BorderColor(style.Palette.Border), style.Gap(4), style.Wrap(true), style.Align(style.Center)).Children(func() {
		ui.Text(a.tr("Format:", "Format:")).Style(style.FontSize(11), style.TextColor(style.Palette.TextMuted), style.Padding(0, 4, 0, 2))
		btn("cmp-fmt-b", "B", a.tr("Fett (**Text**)", "Bold (**text**)"), a.tr("**fett**", "**bold**"))
		btn("cmp-fmt-i", "I", a.tr("Kursiv (*Text*)", "Italic (*text*)"), a.tr("*kursiv*", "*italic*"))
		btn("cmp-fmt-code", "</>", a.tr("Code (`code`)", "Code (`code`)"), "`code`")
		btn("cmp-fmt-h", "H", a.tr("Überschrift (## Titel)", "Heading (## title)"), a.tr("\n## Überschrift\n", "\n## Heading\n"))
		btn("cmp-fmt-ul", a.tr("• Liste", "• List"), a.tr("Aufzählung (- Punkt)", "Bullet list (- item)"), a.tr("\n- Punkt 1\n- Punkt 2", "\n- Item 1\n- Item 2"))
		btn("cmp-fmt-ol", a.tr("1. Liste", "1. List"), a.tr("Nummerierte Liste (1. Punkt)", "Numbered list (1. item)"), a.tr("\n1. Punkt 1\n2. Punkt 2", "\n1. Item 1\n2. Item 2"))
		btn("cmp-fmt-link", "Link", a.tr("Link ([Text](https://…))", "Link ([text](https://…))"), a.tr("[Text](https://)", "[text](https://)"))
		ui.Button(a.tr("▦ Tabelle", "▦ Table")).Key("cmp-fmt-table").Style(style.Padding(1, 7)).Tooltip(a.tr(
			"Tabelle einfügen: übernimmt eine kopierte Tabelle (Confluence, Excel, Webseite) mit Links, sonst eine leere Vorlage. Wird als echte Tabelle gesendet.",
			"Insert table: takes a copied table (Confluence, Excel, web page) with its links, or an empty template. Sent as a real table.")).OnClick(func() {
			a.insertComposeTable()
			a.notifyUI()
		})
	})
}

// composePreviewOpts is the preview's Markdown look: the reading view's, with tables.
func (a *App) composePreviewOpts() *markdown.Options {
	o := &a.widgets.mdCompose
	if o.Theme == nil {
		o.Theme = &markdown.Theme{FontSize: 13.5, BlockSpacing: 0.7}
		o.WrapCode = true
		o.Extensions = parser.ExtStrikethrough | parser.ExtTables
	}
	return o
}

// renderComposePreview draws the text area's text as the recipient sees it, in its place; in
// Markdown mode with the signature and quote that follow it, muted.
func (a *App) renderComposePreview(inWindow bool) {
	sc := ui.ScrollView().Key("cmp-preview").TrackScroll(a.scrollState("cmp-preview")).Style(style.Width(style.Fill), style.Padding(10, 12), style.Radius(8), style.Background(style.Palette.Background), style.BorderWidth(1), style.BorderColor(style.Palette.Border))
	switch {
	case inWindow:
		sc.Style(style.Grow(1), style.MinHeight(180))
	case a.isPhone():
		sc.Style(style.MinHeight(max(240, a.winH-380)))
	default:
		sc.Style(style.Height(190))
	}
	sc.Children(func() {
		ui.Column().Style(style.Width(style.Fill), style.Gap(10)).Children(func() {
			if strings.TrimSpace(a.composeBody) == "" {
				ui.Text(a.tr("Noch kein Text.", "No text yet.")).Style(style.FontSize(12.5), style.TextColor(style.Palette.TextMuted))
			} else {
				markdown.View(composePreviewMarkdown(composeMarkdownPreviewImages(a.composeBody, a.composeBodyHTML)), a.composePreviewOpts()).Key("cmp-preview-md").Style(style.Width(style.Fill))
			}
			if a.composeMD {
				if tail := composeMarkdownTailText(a.composeBodyHTML); tail != "" {
					ui.Box().Style(style.Width(style.Fill), style.Height(1), style.Background(style.Palette.Border))
					markdown.View(composePreviewMarkdown(tail), a.historyMarkdownOpts()).Key("cmp-preview-tail").Style(style.Width(style.Fill))
				}
			}
		})
	})
}

// defaultComposeMDSplit is the Markdown text's share above the kept quote: two thirds, the
// quote enough lines to read along.
func defaultComposeMDSplit(v float32) float32 {
	if v <= 0 {
		return 66
	}
	return min(max(v, 25), 90)
}

// composeMDTail is what Markdown mode keeps after the text, read from the editor HTML: the quote
// or forwarded mail as Markdown, and the signature's first line.
type composeMDTail struct {
	src     string
	quote   string
	sigLine string
}

// composeMarkdownTail returns the tail of composeBodyHTML, converted once per change.
func (a *App) composeMarkdownTail() composeMDTail {
	if c := a.composeMDTailCache; c != nil && c.src == a.composeBodyHTML {
		return *c
	}
	t := composeMDTail{src: a.composeBodyHTML}
	_, tail := parseComposeEditorHTML(a.composeBodyHTML)
	var quote []string
	for _, n := range tail {
		md := composeTailMarkdown(renderNodes([]*xhtml.Node{n}))
		if md == "" {
			continue
		}
		if composeSigNode(n) {
			for _, ln := range strings.Split(strings.ReplaceAll(md, "**", ""), "\n") {
				if ln = strings.TrimSpace(ln); ln != "" && t.sigLine == "" {
					t.sigLine = ln
				}
			}
			continue
		}
		quote = append(quote, md)
	}
	t.quote = strings.Join(quote, "\n\n")
	a.composeMDTailCache = &t
	return t
}

// renderComposeBody draws the text area. In Markdown mode a reply or forward splits the room:
// the text on top, the kept quote below (read-only, muted), the divider draggable and its
// place remembered; a signature alone gets one line under the text.
func (a *App) renderComposeBody(inWindow bool, bodyArea func(inPane bool)) {
	if !a.composeMD {
		bodyArea(false)
		return
	}
	tail := a.composeMarkdownTail()
	sigLine := func() {
		if tail.sigLine == "" {
			return
		}
		ui.Text(a.tr("Signatur: ", "Signature: ")+tail.sigLine).Key("cmp-md-sig").Style(style.FontSize(11.5), style.TextColor(style.Palette.TextMuted), style.SingleLine(true), style.NoShrink(true))
	}
	if strings.TrimSpace(tail.quote) == "" {
		bodyArea(false)
		sigLine()
		return
	}
	sp := ui.SplitVerticalPercent(a.splitSig(&a.composeMDSplit), func() {
		ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill), style.Gap(4), style.Padding(0, 0, 6, 0)).Children(func() {
			bodyArea(true)
			sigLine()
		})
	}, func() {
		ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill), style.Gap(4), style.Padding(6, 0, 0, 0)).Children(func() {
			ui.Text(a.tr("Wird unverändert mitgesendet", "Sent along unchanged")).Style(style.FontSize(11), style.TextColor(style.Palette.TextMuted), style.SingleLine(true), style.NoShrink(true))
			ui.ScrollView().Key("cmp-md-quote").TrackScroll(a.scrollState("cmp-md-quote")).Style(style.Width(style.Fill), style.Grow(1), style.MinHeight(0), style.Padding(8, 10), style.Radius(8), style.Background(style.Palette.Background)).Children(func() {
				markdown.View(composePreviewMarkdown(tail.quote), a.historyMarkdownOpts()).Key("cmp-md-quote-md").Style(style.Width(style.Fill))
			})
		})
	}).Reset(66).Limits(ui.SplitLimits{FirstMin: 110, SecondMin: 70})
	sp.Key("cmp-md-split")
	if inWindow {
		sp.Style(style.Width(style.Fill), style.Grow(1), style.MinHeight(260))
	} else {
		sp.Style(style.Width(style.Fill), style.Height(360))
	}
}
