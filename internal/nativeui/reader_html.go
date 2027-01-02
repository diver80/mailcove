package nativeui

import (
	"bytes"
	"context"
	"encoding/base64"
	"mime"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	xhtml "golang.org/x/net/html"
	"golang.org/x/net/html/atom"

	"github.com/diver80/mailcove/internal/backend"
	"github.com/diver80/mailcove/internal/mailengine"
	"github.com/diver80/mailcove/internal/safe"
)

const (
	maxReaderHTMLInputBytes = 8 * 1024 * 1024 // data: images included
	maxReaderHTMLStyleBytes = 512 * 1024

	// Remote images the user allowed, fetched by MailCove for one document.
	maxReaderRemoteImages     = 150
	maxReaderRemoteImageBytes = 24 * 1024 * 1024
	readerRemoteImageTimeout  = 12 * time.Second

	// readerHTMLBaseURL is where the document is shown; .invalid never resolves (RFC 2606).
	readerHTMLBaseURL = "https://reader.mailcove.invalid/"
	// readerMailtoURL carries mailto: links: Android's web view hands every scheme but
	// http(s) to other apps without asking, so they would never reach MailCove's compose.
	readerMailtoURL = readerHTMLBaseURL + "mailto?u="

	readerHTMLMaxHeight = 60000
	// Measures the mail's box, not the page: the page is never shorter than the view.
	readerHTMLHeightScript = `Math.ceil(document.querySelector(".mc-html-root").getBoundingClientRect().bottom + window.scrollY)`
)

// ReaderHTMLHost abstracts the strictly sandboxed native WebView used for the opt-in
// "HTML (Original)" reading view mode, keeping it mockable in headless UI tests and
// gracefully disabled when a platform lacks a system WebView (e.g. Linux without WebKitGTK 6.0).
type ReaderHTMLHost interface {
	Available() bool
	Widget() ui.NativeWebView
	LoadHTML(htmlDoc string) error
	Remeasure() // the view's width changed: report the document's height again
	Clear()     // forget the document
	Destroy()
}

// SetReaderHTMLHost wires the sandboxed HTML reader WebView host into App.
func (a *App) SetReaderHTMLHost(h ReaderHTMLHost) {
	a.readerHTMLHost = h
}

func (a *App) readerHTMLAvailable() bool {
	return a.readerHTMLHost != nil && a.readerHTMLHost.Available()
}

// clearReaderHTMLContent cancels a document being built and drops the one shown, without
// changing a.readerHTML itself (used when switching view modes).
func (a *App) clearReaderHTMLContent() {
	a.readerHTMLSeq++
	a.readerHTMLMsgID = ""
	a.readerHTMLBusy = false
	a.readerHTMLHeight = 0
	if a.readerHTMLHost != nil {
		a.readerHTMLHost.Clear()
	}
}

// resetReaderHTML returns to the fast Markdown default and drops the HTML document.
func (a *App) resetReaderHTML() {
	a.readerHTML = false
	a.clearReaderHTMLContent()
}

// reconcileReaderHTML leaves the HTML view once its mail is no longer open, whichever way it was
// closed (Escape, another folder, archived, back on the phone), so that a decrypted mail does not
// stay in the hidden web view. Called by notifyUI, before the views run again (UI thread).
func (a *App) reconcileReaderHTML() {
	if !a.readerHTML {
		return
	}
	open := a.selectedMsg != nil && a.selectedMsg.ID == a.readerHTMLMsgID
	if open && a.isPhone() {
		switch a.phoneRouter().Path() {
		case phoneRouteMail, phoneRouteAssistant: // the assistant goes back to the mail
		default:
			open = false
		}
	}
	if !open {
		a.resetReaderHTML()
	}
}

// safeInlineImageMIME returns a normalized raster image MIME type (no parameters, no SVG).
func safeInlineImageMIME(raw string) (string, bool) {
	mt, _, err := mime.ParseMediaType(strings.TrimSpace(raw))
	if err != nil {
		mt, _, _ = strings.Cut(raw, ";")
	}
	switch mt = strings.ToLower(strings.TrimSpace(mt)); mt {
	case "image/jpg", "image/pjpeg":
		return "image/jpeg", true
	case "image/x-png":
		return "image/png", true
	case "image/png", "image/jpeg", "image/gif", "image/webp", "image/bmp", "image/avif", "image/apng",
		"image/tiff", "image/heic", "image/heif", "image/x-icon", "image/vnd.microsoft.icon":
		return mt, true
	}
	return "", false
}

// readerSanitize are the rules of the HTML reading view for sanitizeEmailHTML. Unlike a forward
// or a print, the document only ever shows behind the reader's CSP, so class and id stay for the
// mail's own style sheet, and remote images are only those MailCove fetched itself.
type readerSanitize struct {
	remoteImages map[string]string // <img src> → data: URI
}

// readerLinkHref is the href of a link in the HTML reading view (see readerMailtoURL).
func readerLinkHref(href string) string {
	if len(href) >= 7 && strings.EqualFold(href[:7], "mailto:") {
		return readerMailtoURL + url.QueryEscape(href)
	}
	return href
}

// readerFetchImage loads one remote image; it refuses private and local addresses as it connects.
var readerFetchImage = fetchRemoteImageSafe

// readerRemoteImageURLs lists the remote images of a mail that may load: no tracking pixels, which
// the privacy pill counts as blocked.
func readerRemoteImageURLs(rawHTML string) []string {
	doc, err := xhtml.Parse(strings.NewReader(rawHTML))
	if err != nil {
		return nil
	}
	var urls []string
	seen := map[string]bool{}
	var walk func(*xhtml.Node)
	walk = func(n *xhtml.Node) {
		if n.Type == xhtml.ElementNode && n.DataAtom == atom.Img {
			u := strings.TrimSpace(attrVal(n, "src"))
			if isSafeWebURL(u) && !seen[u] && !pixelImage(n) && len(urls) < maxReaderRemoteImages {
				seen[u] = true
				urls = append(urls, u)
			}
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(doc)
	return urls
}

// fetchReaderRemoteImages fetches the remote images of a mail as data: URIs, so the web view
// itself never touches the network: no cookies, no redirects into the local network. Images that
// fail or take too long are left out.
func fetchReaderRemoteImages(ctx context.Context, rawHTML string) map[string]string {
	urls := readerRemoteImageURLs(rawHTML)
	if len(urls) == 0 {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, readerRemoteImageTimeout)
	defer cancel()
	type image struct{ src, uri string }
	got := make(chan image, len(urls))
	slots := make(chan struct{}, 6)
	var wg sync.WaitGroup
	for _, u := range urls {
		wg.Add(1)
		go func() {
			defer safe.Recover("ui.readerHTML.image")
			defer wg.Done()
			select {
			case slots <- struct{}{}:
				defer func() { <-slots }()
			case <-ctx.Done():
				return
			}
			if ctx.Err() != nil {
				return
			}
			data, err := readerFetchImage(ctx, u)
			if err != nil {
				return
			}
			if ct, ok := sniffRasterImage(data); ok {
				got <- image{u, "data:" + ct + ";base64," + base64.StdEncoding.EncodeToString(data)}
			}
		}()
	}
	go func() {
		wg.Wait()
		close(got)
	}()
	imgs, total := map[string]string{}, 0
	for {
		select {
		case img, ok := <-got:
			if !ok {
				return imgs
			}
			if total += len(img.uri); total > maxReaderRemoteImageBytes {
				return imgs
			}
			imgs[img.src] = img.uri
		case <-ctx.Done():
			return imgs
		}
	}
}

// sniffRasterImage tells the type of an image by its bytes, whatever the server said.
func sniffRasterImage(data []byte) (string, bool) {
	if len(data) >= 12 && bytes.Equal(data[4:8], []byte("ftyp")) && bytes.HasPrefix(data[8:], []byte("avi")) {
		return "image/avif", true
	}
	return safeInlineImageMIME(http.DetectContentType(data))
}

var (
	readerCSSComment  = regexp.MustCompile(`(?s)/\*.*?\*/`)
	readerCSSImport   = regexp.MustCompile(`(?i)@(import|charset|namespace)[^;{}]*;?`)
	readerCSSFontFace = regexp.MustCompile(`(?i)@font-face\s*\{[^}]*\}`)
	readerCSSURL      = regexp.MustCompile(`(?i)(url|src|image|image-set|-webkit-image-set|cross-fade|element)\s*\([^)]*\)?`)
	readerCSSPosition = regexp.MustCompile(`(?i)position\s*:\s*(fixed|sticky)`)
	readerCSSColor    = regexp.MustCompile(`^#?[0-9A-Za-z]{3,24}$`)
)

// sanitizeReaderCSS prepares a mail's own style sheet. That it cannot load anything is up to the
// CSP (default-src 'none'); taking the references out as well keeps it so if one engine is lax.
func sanitizeReaderCSS(css string) string {
	css = strings.NewReplacer("<!--", "", "-->", "").Replace(css)
	css = readerCSSComment.ReplaceAllString(css, "")
	css = readerCSSImport.ReplaceAllString(css, "")
	css = readerCSSFontFace.ReplaceAllString(css, "")
	css = readerCSSURL.ReplaceAllString(css, "none")
	css = readerCSSPosition.ReplaceAllString(css, "position:static")
	// Checked last, as a removal can join what was around it: "<" could end the style element,
	// an escape could spell anything taken out above.
	if strings.ContainsAny(css, `<\`) || readerCSSImport.MatchString(css) || readerCSSFontFace.MatchString(css) || readerCSSURL.MatchString(css) {
		return ""
	}
	return css
}

// readerDocumentStyle collects a mail's style sheets and the style of its <body>, whose content
// the reader puts into an element of its own.
func readerDocumentStyle(rawHTML string) (css, bodyStyle string) {
	doc, err := xhtml.Parse(strings.NewReader(rawHTML))
	if err != nil {
		return "", ""
	}
	var sheets strings.Builder
	var walk func(*xhtml.Node)
	walk = func(n *xhtml.Node) {
		if n.Type == xhtml.ElementNode && n.Namespace == "" {
			switch n.DataAtom {
			case atom.Style:
				for c := n.FirstChild; c != nil; c = c.NextSibling {
					if c.Type == xhtml.TextNode && sheets.Len()+len(c.Data) <= maxReaderHTMLStyleBytes {
						sheets.WriteString(sanitizeReaderCSS(c.Data))
						sheets.WriteByte('\n')
					}
				}
				return
			case atom.Body:
				if c := strings.TrimSpace(attrVal(n, "bgcolor")); readerCSSColor.MatchString(c) {
					bodyStyle = "background-color: " + c + "; "
				}
				if c := strings.TrimSpace(attrVal(n, "text")); readerCSSColor.MatchString(c) {
					bodyStyle += "color: " + c + "; "
				}
				bodyStyle += sanitizeInlineStyle(attrVal(n, "style"))
			}
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(doc)
	return sheets.String(), bodyStyle
}

// The only sources the document has are its own inline styles and data: images.
const readerHTMLCSP = "default-src 'none'; img-src data:; style-src 'unsafe-inline'; font-src 'none'; connect-src 'none'; script-src 'none'; frame-src 'none'; object-src 'none'; media-src 'none'; worker-src 'none'; base-uri 'none'; form-action 'none'"

// BuildReaderHTML wraps a sanitized email HTML body in a self-contained, strictly CSP-hardened
// HTML document suitable for rendering inside an untrusted sandboxed WebView. It never loads
// anything: remoteImgs holds the remote images the user allowed, already fetched (nil for none).
func BuildReaderHTML(rawHTML string, inlineImgs map[string]mailengine.InlineImage, remoteImgs map[string]string) string {
	if len(rawHTML) > maxReaderHTMLInputBytes {
		rawHTML = rawHTML[:maxReaderHTMLInputBytes]
	}
	sanitized := sanitizeEmailHTML(rawHTML, inlineImgs, true, &readerSanitize{remoteImages: remoteImgs})
	css, bodyStyle := readerDocumentStyle(rawHTML)

	var b strings.Builder
	b.Grow(len(sanitized) + len(css) + 1600)
	b.WriteString(`<!DOCTYPE html><html><head><meta charset="utf-8"><meta http-equiv="Content-Security-Policy" content="` + readerHTMLCSP + `"><meta name="viewport" content="width=device-width, initial-scale=1"><meta name="referrer" content="no-referrer"><style>
:root{color-scheme:light;}
html,body{margin:0;padding:0;background:#ffffff;color:#1c1f24;font-family:-apple-system,BlinkMacSystemFont,'Segoe UI',Roboto,Helvetica,Arial,sans-serif;font-size:14px;line-height:1.5;overflow-wrap:break-word;}
.mc-html-root{padding:16px 18px;box-sizing:border-box;max-width:100%;overflow-x:auto;}
.mc-html-root img{max-width:100%;height:auto;}
.mc-html-root pre{white-space:pre-wrap;overflow-x:auto;}
</style><style>`)
	b.WriteString(css)
	b.WriteString(`</style></head><body><div class="mc-html-root"`)
	if bodyStyle != "" {
		b.WriteString(` style="` + xhtml.EscapeString(bodyStyle) + `"`)
	}
	b.WriteString(`>`)
	b.WriteString(sanitized)
	b.WriteString(`</div></body></html>`)
	return b.String()
}

// HandleReaderHTMLLink routes links clicked inside the sandboxed HTML reader WebView
// through MailCove's safe link handler (http/https in system browser, mailto: in compose;
// all other schemes dropped). Safe to call from WebView callbacks on any goroutine.
func (a *App) HandleReaderHTMLLink(rawURL string) bool {
	if strings.HasPrefix(rawURL, readerHTMLBaseURL) {
		enc, ok := strings.CutPrefix(rawURL, readerMailtoURL)
		if !ok {
			return false
		}
		mailto, err := url.QueryUnescape(enc)
		if err != nil || !strings.HasPrefix(strings.ToLower(mailto), "mailto:") {
			return false
		}
		rawURL = mailto
	}
	return a.openSafeMailLink(rawURL)
}

// readerPicturesPatience is how long the HTML view waits for embedded pictures before it shows the
// text without them (a variable for tests).
var readerPicturesPatience = 1500 * time.Millisecond

// loadReaderHTML builds the open mail's document off the UI thread and shows it (UI thread).
func (a *App) loadReaderHTML(ctx context.Context, msg *backend.MessageDetail) {
	if msg == nil || !a.readerHTML || !a.readerHTMLAvailable() {
		return
	}
	a.readerHTMLSeq++
	seq, msgID, htmlRaw := a.readerHTMLSeq, msg.ID, msg.BodyHtml
	host, dc := a.readerHTMLHost, a.opts.Direct
	allowRemote := a.readerRemoteImagesAllowedForMsg(msg)
	a.readerHTMLMsgID = msgID
	a.readerHTMLBusy = true

	var complete atomic.Bool
	show := func(doc string, final bool) {
		a.emitUpdate(func() {
			if !a.readerHTML || a.readerHTMLSeq != seq || a.selectedMsg == nil || a.selectedMsg.ID != msgID || (!final && complete.Load()) {
				return
			}
			a.readerHTMLBusy = false
			if err := host.LoadHTML(doc); err != nil {
				a.resetReaderHTML()
				a.toast(a.tr("HTML-Ansicht konnte nicht geladen werden: ", "Could not load HTML view: ")+a.errText(err), "error")
			}
		})
	}
	go func() {
		defer safe.Recover("ui.readerHTML.load")
		var inlineImgs map[string]mailengine.InlineImage
		if dc != nil && strings.Contains(strings.ToLower(htmlRaw), "cid:") {
			// Pictures of an old mail come from the server: meanwhile the text is shown without them.
			early := time.AfterFunc(readerPicturesPatience, func() {
				defer safe.Recover("ui.readerHTML.early")
				show(BuildReaderHTML(htmlRaw, nil, nil), false)
			})
			c, cancel := context.WithTimeout(ctx, inlineImageLoadTimeout)
			var err error
			inlineImgs, err = dc.ReadAllInlineImages(c, msgID)
			cancel()
			early.Stop()
			if err != nil {
				a.emitUpdate(func() {
					if a.readerHTML && a.readerHTMLSeq == seq && a.selectedMsg != nil && a.selectedMsg.ID == msgID {
						a.toast(a.tr("Bilder der Mail nicht geladen: ", "Pictures of the mail not loaded: ")+a.errText(err), "error")
					}
				})
			}
		}
		var remoteImgs map[string]string
		if allowRemote {
			remoteImgs = fetchReaderRemoteImages(ctx, htmlRaw)
		}
		complete.Store(true)
		show(BuildReaderHTML(htmlRaw, inlineImgs, remoteImgs), true)
	}()
}

// setReaderHTMLHeight takes the measured height of the document (UI thread).
func (a *App) setReaderHTMLHeight(h float32) {
	h = min(h, readerHTMLMaxHeight)
	if !a.readerHTML || h < 1 || h == a.readerHTMLHeight {
		return
	}
	a.readerHTMLHeight = h
	a.notifyUI()
}

// renderMailHTML renders the sandboxed HTML reader viewport inside the reading pane.
func (a *App) renderMailHTML(msg *backend.MessageDetail) {
	if a.readerHTMLBusy {
		ui.Row().Key("mail-body-html-loading-"+msg.ID).Style(
			style.Width(style.Fill), style.Height(160), style.Align(style.Center), style.Justify(style.Center), style.Gap(8),
			style.Radius(8), style.Background(style.Palette.Surface), style.BorderWidth(1), style.BorderColor(style.Palette.Border),
		).Children(func() {
			ui.Spinner()
			ui.Text(a.tr("HTML-Ansicht wird geladen…", "Loading HTML view…")).Style(style.FontSize(12.5), style.TextColor(style.Palette.TextMuted))
		})
		return
	}
	var w ui.NativeWebView
	if a.readerHTMLHost != nil {
		w = a.readerHTMLHost.Widget()
	}
	if w != nil {
		height := a.readerHTMLHeight
		if height == 0 { // not measured yet
			height = 480
		}
		host := a.readerHTMLHost
		frame := ui.Column().Key("mail-body-html-frame-"+msg.ID).Style(
			style.Width(style.Fill), style.Radius(8), style.Overflow(style.Clip),
			style.Background(style.RGB(255, 255, 255)),
			style.BorderWidth(1), style.BorderColor(style.Palette.Border),
		)
		frame.Children(func() {
			ui.WebView(w).Key("mail-body-html-"+msg.ID).Style(style.Width(style.Fill), style.Height(height))
		})
		size := frame.Size()
		ui.Watch(func() float32 { return size.Get().Width }, func(cur, prev float32) {
			if prev > 0 && cur > 0 && cur != prev {
				host.Remeasure()
			}
		})
		return
	}
	// Headless / mock-host fallback when Widget() is nil (e.g. unit tests without a native window).
	ui.Column().Key("mail-body-html-fallback-"+msg.ID).Style(
		style.Width(style.Fill), style.Padding(16), style.Gap(6), style.Radius(8),
		style.Background(style.Palette.Surface), style.BorderWidth(1), style.BorderColor(style.Palette.Border),
	).Children(func() {
		ui.Text(a.tr("HTML-Ansicht (Sandboxed)", "HTML view (Sandboxed)")).Style(style.FontSize(13), style.FontWeight(style.Bold))
		ui.Text(a.tr("Original-HTML wird isoliert ohne JavaScript dargestellt.", "Original HTML is rendered isolated without JavaScript.")).
			Style(style.FontSize(12), style.TextColor(style.Palette.TextMuted))
	})
}
