package nativeui

import (
	"context"
	"html"
	"regexp"
	"strconv"
	"strings"
	"time"

	xhtml "golang.org/x/net/html"
	"golang.org/x/net/html/atom"

	"github.com/diver80/mailcove/internal/config"
	"github.com/diver80/mailcove/internal/mailengine"
)

// Markdown compose mode: the user's own text is written as Markdown in a plain text area,
// composeBody. The signature, the reply quote and a forwarded mail stay the editor's HTML (the
// "tail" of composeBodyHTML) and go out unchanged after the Markdown, which
// mailengine.MarkdownToHTML renders; images embedded in the text (data:, cid:) show in the
// Markdown as short ![alt](inline:N) references and go out as the original images. Without the
// HTML editor (phone, Linux without WebKitGTK 6.0) new mails use the text area for the whole
// mail as before, and HTML drafts open in Markdown mode, which keeps their HTML.

// composeEditorAvailability is implemented by editor hosts that can tell whether they can show
// the editor at all: on Linux WebKitGTK 6.0 is optional.
type composeEditorAvailability interface {
	Available() bool
}

// composeWYSIWYGAvailable reports whether this compose window can show the HTML editor.
func (a *App) composeWYSIWYGAvailable() bool {
	if a.isPhone() || a.composeEditor == nil {
		return false
	}
	if probe, ok := a.composeEditor.(composeEditorAvailability); ok {
		return probe.Available()
	}
	return true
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

// editorHTMLToComposeMarkdown converts the user's part of the editor HTML to Markdown. The images
// it shows become ![alt](inline:N) references, N counting them from 1 (composeInlineImages).
func editorHTMLToComposeMarkdown(userHTML string) string {
	n := 0
	return composeEmbeddedImgRE.ReplaceAllStringFunc(composeHTMLToMarkdown(userHTML, true), func(m string) string {
		n++
		alt := composeEmbeddedImgRE.FindStringSubmatch(m)[1]
		return "![" + alt + "](inline:" + strconv.Itoa(n) + ")"
	})
}

// composeTailMarkdown converts a block of the tail (signature, quote) to Markdown for showing
// it as text: web images left out.
func composeTailMarkdown(blockHTML string) string {
	return composeHTMLToMarkdown(blockHTML, false)
}

// composeHTMLToMarkdown converts editor HTML to Markdown as people write it; remote keeps the web
// images (those the sanitizer left in).
func composeHTMLToMarkdown(h string, remote bool) string {
	if strings.TrimSpace(h) == "" {
		return ""
	}
	md, _, _ := htmlMailMarkdownWithImages(h, remote)
	return readerMarkdownToCompose(md)
}

var (
	// composeEmbeddedImgRE is a Markdown image of an image the HTML shows: one the mail carries
	// (data:, cid:) or a web image.
	composeEmbeddedImgRE = regexp.MustCompile(`!\[([^\]\n]*)\]\(((?:data:image/|cid:|https?://)[^)\s]+)\)`)
	// composeInlineRefRE is a reference to one of them (editorHTMLToComposeMarkdown).
	composeInlineRefRE = regexp.MustCompile(`!\[([^\]\n]*)\]\(inline:(\d+)\)`)
)

// composeInlineImages returns the embedded images of the user's part of editorHTML in the order
// editorHTMLToComposeMarkdown numbers them: the <img> elements as the HTML has them (size and
// all), or a plain one for a source no element has.
func composeInlineImages(editorHTML string) []string {
	userHTML, _ := splitComposeEditorHTML(editorHTML)
	matches := composeEmbeddedImgRE.FindAllStringSubmatch(composeHTMLToMarkdown(userHTML, true), -1)
	if len(matches) == 0 {
		return nil
	}
	bySrc := map[string][]string{}
	if user, _ := parseComposeEditorHTML(editorHTML); user != nil {
		var walk func(*xhtml.Node)
		walk = func(n *xhtml.Node) {
			if n.Type == xhtml.ElementNode && n.DataAtom == atom.Img {
				src := strings.TrimSpace(attrVal(n, "src"))
				var b strings.Builder
				_ = xhtml.Render(&b, n)
				bySrc[src] = append(bySrc[src], b.String())
				return
			}
			for c := n.FirstChild; c != nil; c = c.NextSibling {
				walk(c)
			}
		}
		for _, n := range user {
			walk(n)
		}
	}
	out := make([]string, 0, len(matches))
	for _, m := range matches {
		alt, src := m[1], m[2]
		if tags := bySrc[src]; len(tags) > 0 {
			out = append(out, tags[0])
			bySrc[src] = tags[1:]
			continue
		}
		out = append(out, `<img src="`+html.EscapeString(src)+`" alt="`+html.EscapeString(alt)+`" style="max-width:100%;">`)
	}
	return out
}

// composeMarkdownUserHTML renders the Markdown md, its ![alt](inline:N) references as the images
// of editorHTML they name; one that names none keeps its alt text.
func composeMarkdownUserHTML(md, editorHTML string) string {
	if !composeInlineRefRE.MatchString(md) {
		return mailengine.MarkdownToHTML(md)
	}
	imgs := composeInlineImages(editorHTML)
	var tags []string
	md = composeInlineRefRE.ReplaceAllStringFunc(md, func(m string) string {
		sub := composeInlineRefRE.FindStringSubmatch(m)
		i, err := strconv.Atoi(sub[2])
		if err != nil || i < 1 || i > len(imgs) {
			return sub[1]
		}
		tags = append(tags, imgs[i-1])
		// A token Markdown leaves alone, replaced by the image after rendering.
		return "MDVINLINEIMG" + strconv.Itoa(len(tags)-1) + "X"
	})
	out := mailengine.MarkdownToHTML(md)
	for i := len(tags) - 1; i >= 0; i-- {
		out = strings.ReplaceAll(out, "MDVINLINEIMG"+strconv.Itoa(i)+"X", tags[i])
	}
	return out
}

// composeMarkdownPreviewImages points md's ![alt](inline:N) references at the images they name
// for the preview: the mail's own (data:); others show their alt text, as web images do not load
// there.
func composeMarkdownPreviewImages(md, editorHTML string) string {
	if !composeInlineRefRE.MatchString(md) {
		return md
	}
	userHTML, _ := splitComposeEditorHTML(editorHTML)
	var srcs []string
	for _, m := range composeEmbeddedImgRE.FindAllStringSubmatch(composeHTMLToMarkdown(userHTML, true), -1) {
		srcs = append(srcs, m[2])
	}
	return composeInlineRefRE.ReplaceAllStringFunc(md, func(m string) string {
		sub := composeInlineRefRE.FindStringSubmatch(m)
		if i, err := strconv.Atoi(sub[2]); err == nil && i >= 1 && i <= len(srcs) && strings.HasPrefix(strings.ToLower(srcs[i-1]), "data:image/") {
			return "![" + sub[1] + "](" + srcs[i-1] + ")"
		}
		return sub[1]
	})
}

// composeMarkdownPlainText is md for the text alternative: an embedded image shows as its alt
// text in brackets.
func composeMarkdownPlainText(md string) string {
	repl := func(m string, sub []string) string {
		if alt := strings.TrimSpace(sub[1]); alt != "" {
			return "[" + alt + "]"
		}
		return ""
	}
	md = composeInlineRefRE.ReplaceAllStringFunc(md, func(m string) string { return repl(m, composeInlineRefRE.FindStringSubmatch(m)) })
	return composeEmbeddedImgRE.ReplaceAllStringFunc(md, func(m string) string { return repl(m, composeEmbeddedImgRE.FindStringSubmatch(m)) })
}

// composeMarkdownEditorHTML is the editor HTML for Markdown md followed by the tail; editorHTML
// is the editor HTML md was made from, whose images md references.
func composeMarkdownEditorHTML(md, tail, editorHTML string) string {
	body := composeMarkdownUserHTML(md, editorHTML)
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
		composeMarkdownUserHTML(md, editorHTML) + `</div>` + renderNodes(tail))
	parts := []string{strings.TrimSpace(composeMarkdownPlainText(md))}
	for _, n := range tail {
		// Text, not Markdown: the signature's styled name would read **Name**.
		t := strings.ReplaceAll(composeMarkdownPlainText(composeTailMarkdown(renderNodes([]*xhtml.Node{n}))), "**", "")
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
		if t := composeTailMarkdown(renderNodes([]*xhtml.Node{n})); t != "" {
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
		a.composeBodyHTML = composeMarkdownEditorHTML(a.composeBody, tail, a.composeBodyHTML)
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
