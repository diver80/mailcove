package nativeui

import (
	"context"
	"regexp"
	"strings"
	"time"

	xhtml "golang.org/x/net/html"
	"golang.org/x/net/html/atom"

	"github.com/diver80/mailcove/internal/config"
	"github.com/diver80/mailcove/internal/mailengine"
)

// Markdown compose mode (desktop, where the HTML editor exists): the user's own text is written
// as Markdown in a plain text area, composeBody. The signature, the reply quote and a forwarded
// mail stay the editor's HTML (the "tail" of composeBodyHTML) and go out unchanged after the
// Markdown, which mailengine.MarkdownToHTML renders. Without the HTML editor (Linux, phone) the
// text area holds the whole mail as before, and the engine renders its Markdown on sending.

// composeWYSIWYGAvailable reports whether this compose window can show the HTML editor.
func (a *App) composeWYSIWYGAvailable() bool {
	return !a.isPhone() && a.composeEditor != nil
}

// composeTailNode reports the editor blocks that follow the user's text: the signature, the
// reply quote and the forwarded mail.
func composeTailNode(n *xhtml.Node) bool {
	if n.Type != xhtml.ElementNode {
		return false
	}
	for _, at := range n.Attr {
		switch at.Key {
		case "data-mdv-sig", "data-mdv-quote", "data-mdv-fwd":
			return at.Val == "1"
		}
	}
	return false
}

func composeSigNode(n *xhtml.Node) bool {
	if n.Type != xhtml.ElementNode {
		return false
	}
	for _, at := range n.Attr {
		if at.Key == "data-mdv-sig" && at.Val == "1" {
			return true
		}
	}
	return false
}

// parseComposeEditorHTML splits the editor's HTML (a whole document or its body) into the user's
// blocks and the tail, from the first signature, quote or forward block on.
func parseComposeEditorHTML(editorHTML string) (user, tail []*xhtml.Node) {
	inner := extractHTMLBodyInner(editorHTML)
	ctx := &xhtml.Node{Type: xhtml.ElementNode, Data: "body", DataAtom: atom.Body}
	nodes, err := xhtml.ParseFragment(strings.NewReader(inner), ctx)
	if err != nil {
		return nil, nil
	}
	for i, n := range nodes {
		if composeTailNode(n) {
			return nodes[:i], nodes[i:]
		}
	}
	return nodes, nil
}

func renderNodes(nodes []*xhtml.Node) string {
	var b strings.Builder
	for _, n := range nodes {
		_ = xhtml.Render(&b, n)
	}
	return b.String()
}

// splitComposeEditorHTML returns the user's part and the tail of the editor's HTML.
func splitComposeEditorHTML(editorHTML string) (userHTML, tailHTML string) {
	user, tail := parseComposeEditorHTML(editorHTML)
	if user == nil && tail == nil {
		return extractHTMLBodyInner(editorHTML), ""
	}
	return renderNodes(user), renderNodes(tail)
}

var (
	mdComposeLinkRE = regexp.MustCompile(`\[([^\]\n]+)\]\(([^)\s]+)\)`)
	mdUnescapeRE    = regexp.MustCompile(`\\([\\` + "`" + `*_{}\[\]<>#+\-.!~&$])`)
	mdBlankLinesRE  = regexp.MustCompile(`\n{3,}`)
)

// readerMarkdownToCompose turns the reading view's Markdown (htmlMailMarkdown) into Markdown as
// people write it in compose: its inline tags become Markdown and its escapes go.
func readerMarkdownToCompose(md string) string {
	md = strings.NewReplacer(
		"<br>", "\n",
		"<b>", "**", "</b>", "**",
		"<i>", "*", "</i>", "*",
		"<code>", "`", "</code>", "`",
		"<s>", "~~", "</s>", "~~",
		" ", " ",
	).Replace(md)
	lines := strings.Split(md, "\n")
	for i, ln := range lines {
		ln = mdUnescapeRE.ReplaceAllString(ln, "$1")
		// The reading view shortens a bare URL to a host/… label; the writer wrote the URL.
		ln = mdComposeLinkRE.ReplaceAllStringFunc(ln, func(m string) string {
			sub := mdComposeLinkRE.FindStringSubmatch(m)
			if sub[1] != shortURL(sub[2]) {
				return m
			}
			if after, ok := strings.CutPrefix(sub[2], "mailto:"); ok {
				return after
			}
			return sub[2]
		})
		if !strings.HasPrefix(strings.TrimSpace(ln), "|") {
			// A pipe stays escaped only where it would split a table cell.
			ln = strings.ReplaceAll(ln, `\|`, "|")
		}
		lines[i] = strings.TrimRight(ln, " ")
	}
	return strings.TrimSpace(mdBlankLinesRE.ReplaceAllString(strings.Join(lines, "\n"), "\n\n"))
}

// editorHTMLToComposeMarkdown converts the user's part of the editor HTML to Markdown.
func editorHTMLToComposeMarkdown(userHTML string) string {
	if strings.TrimSpace(userHTML) == "" {
		return ""
	}
	md, _ := htmlMailMarkdown(userHTML)
	return readerMarkdownToCompose(md)
}

// composeMarkdownEditorHTML is the editor HTML for Markdown md followed by the tail.
func composeMarkdownEditorHTML(md, tail string) string {
	body := mailengine.MarkdownToHTML(md)
	if strings.TrimSpace(body) == "" {
		body = "<p><br></p>"
	}
	return `<div data-mdv-user="1">` + body + `</div>` + tail
}

// composeOutgoingDoc wraps a mail body as the HTML editor sends it (__mdvRead): no fixed text
// color, so the recipient's client picks a legible one in light and dark mode.
func composeOutgoingDoc(body string) string {
	return `<!doctype html><html><head><meta charset="utf-8">` +
		`<meta name="color-scheme" content="light dark"><meta name="supported-color-schemes" content="light dark"></head>` +
		`<body style="margin:0;padding:0;font-family:-apple-system,BlinkMacSystemFont,'Segoe UI',Roboto,Helvetica,Arial,sans-serif;font-size:14px;line-height:1.55;">` +
		body + `</body></html>`
}

// composeMarkdownOutgoing renders the mail of Markdown mode: md, then the tail of editorHTML,
// as HTML and as its text alternative (the signature after the usual "-- " line).
func composeMarkdownOutgoing(md, editorHTML string) (bodyHTML, text string) {
	_, tail := parseComposeEditorHTML(editorHTML)
	bodyHTML = composeOutgoingDoc(`<div data-mdv-user="1" style="font-size:14px;line-height:1.55;">` +
		mailengine.MarkdownToHTML(md) + `</div>` + renderNodes(tail))
	parts := []string{strings.TrimSpace(md)}
	for _, n := range tail {
		// Text, not Markdown: the signature's styled name would read **Name**.
		t := strings.ReplaceAll(editorHTMLToComposeMarkdown(renderNodes([]*xhtml.Node{n})), "**", "")
		if t == "" {
			continue
		}
		if composeSigNode(n) {
			t = "-- \n" + t
		}
		parts = append(parts, t)
	}
	return bodyHTML, strings.TrimSpace(strings.Join(parts, "\n\n"))
}

// composeMarkdownTailText is the tail of the editor HTML as text, for the preview.
func composeMarkdownTailText(editorHTML string) string {
	_, tail := parseComposeEditorHTML(editorHTML)
	var parts []string
	for _, n := range tail {
		if t := editorHTMLToComposeMarkdown(renderNodes([]*xhtml.Node{n})); t != "" {
			parts = append(parts, t)
		}
	}
	return strings.Join(parts, "\n\n")
}

// replaceComposeTailSignature swaps the signature block in editorHTML for sigHTML (none: the
// signature goes), placed before the quote or forward unless below.
func replaceComposeTailSignature(editorHTML, sigHTML string, below bool) string {
	user, tail := parseComposeEditorHTML(editorHTML)
	var rest []*xhtml.Node
	for _, n := range tail {
		if !composeSigNode(n) {
			rest = append(rest, n)
		}
	}
	if strings.TrimSpace(sigHTML) == "" {
		return renderNodes(user) + renderNodes(rest)
	}
	if below {
		return renderNodes(user) + renderNodes(rest) + sigHTML
	}
	return renderNodes(user) + sigHTML + renderNodes(rest)
}

// syncComposeMarkdownSession turns a compose session opened in Markdown mode into it, once: the
// openers fill composeBody with the whole mail as text and composeBodyHTML for the editor.
// It runs before anything reads the compose content (composeSnapshot, buildComposeReq).
func (a *App) syncComposeMarkdownSession() {
	if !a.composeMD || (a.composeMDSession == a.composeSessionSeq && a.composeMDGen == a.composeEditorGen) {
		return
	}
	// A new editor generation in Markdown mode only comes from an opener (Reply, Forward, draft)
	// filling the body: a frame drawn between initComposeCommon and that fill must not keep the
	// text of the empty (or previous) body.
	a.markComposeMarkdownSynced()
	user, _ := splitComposeEditorHTML(a.composeBodyHTML)
	a.composeBody = editorHTMLToComposeMarkdown(user)
	a.composeCaretOK, a.composeCaretApply = false, false
}

// markComposeMarkdownSynced records that composeBody already holds the Markdown of the
// current session and editor generation.
func (a *App) markComposeMarkdownSynced() {
	a.composeMDSession, a.composeMDGen = a.composeSessionSeq, a.composeEditorGen
}

// setComposeMarkdown switches the compose window between the HTML editor and Markdown,
// carrying the text over, and remembers the choice for new mails.
func (a *App) setComposeMarkdown(on bool) {
	if on == a.composeMD || !a.composeWYSIWYGAvailable() || a.composeMDSwitching {
		return
	}
	a.composeMDPref = on
	a.persistComposePrefs()
	a.composeSyncSeq++ // a pending editor read must not overwrite the converted text
	a.composeEditorDirty = true
	a.composeDirtyAt = time.Now()
	if !on {
		_, tail := splitComposeEditorHTML(a.composeBodyHTML)
		a.composeBodyHTML = composeMarkdownEditorHTML(a.composeBody, tail)
		a.composeMD, a.composeMDPreview = false, false
		a.composeEditorGen++
		return
	}
	apply := func(editorHTML string) {
		a.composeBodyHTML = extractHTMLBodyInner(editorHTML)
		user, _ := splitComposeEditorHTML(a.composeBodyHTML)
		a.composeBody = editorHTMLToComposeMarkdown(user)
		a.composeMD = true
		a.markComposeMarkdownSynced()
		a.composeCaretOK, a.composeCaretApply = false, false
	}
	ed := a.composeEditor
	if ed.Widget() == nil {
		apply(a.composeBodyHTML)
		return
	}
	sess := a.composeSessionSeq
	a.composeMDSwitching = true
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		h, _, ok := ed.ReadContent(ctx)
		a.emitUpdate(func() {
			a.composeMDSwitching = false
			if !a.composeOpen || a.composeSessionSeq != sess || a.composeMD {
				return
			}
			if !ok || strings.TrimSpace(h) == "" {
				h = a.composeBodyHTML
			}
			apply(h)
		})
	}()
}

// persistComposePrefs saves the compose window's remembered choices (Markdown, format bar).
func (a *App) persistComposePrefs() {
	md, bar := a.composeMDPref, a.composeFmtBar
	a.cfg.App.ComposeMarkdown, a.cfg.App.ComposeFormatBar = &md, &bar
	if a.opts.ConfigSaver == nil || a.opts.ConfigLoader == nil {
		return
	}
	if cfg, err := a.updateConfig(func(c *config.Config) error {
		mdCopy, barCopy := md, bar
		c.App.ComposeMarkdown, c.App.ComposeFormatBar = &mdCopy, &barCopy
		return nil
	}); err == nil {
		a.cfg = cfg
	}
}

// composePreviewMarkdown makes the reading view's Markdown show compose Markdown as it is sent:
// there a single line break is a line break (mailengine), in CommonMark only a space.
func composePreviewMarkdown(md string) string {
	lines := strings.Split(strings.ReplaceAll(md, "\r\n", "\n"), "\n")
	fence := false
	for i, ln := range lines {
		tr := strings.TrimSpace(ln)
		if strings.HasPrefix(tr, "```") {
			fence = !fence
			continue
		}
		if fence || tr == "" || i+1 >= len(lines) || strings.TrimSpace(lines[i+1]) == "" {
			continue
		}
		lines[i] = strings.TrimRight(ln, " ") + "  "
	}
	return strings.Join(lines, "\n")
}
