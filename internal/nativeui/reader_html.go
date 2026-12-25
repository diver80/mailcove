package nativeui

import (
	"context"
	"fmt"
	"mime"
	"net"
	"net/url"
	"strings"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/diver80/mailcove/internal/backend"
	"github.com/diver80/mailcove/internal/mailengine"
)

const maxReaderHTMLInputBytes = 2 * 1024 * 1024

// ReaderHTMLHost abstracts the strictly sandboxed native WebView used for the opt-in
// "HTML (Original)" reading view mode, keeping it mockable in headless UI tests and
// gracefully disabled when a platform lacks a system WebView (e.g. Linux without WebKitGTK 6.0).
type ReaderHTMLHost interface {
	Available() bool
	Widget() ui.NativeWebView
	LoadHTML(htmlDoc string) error
	Clear()
	Destroy()
}

// SetReaderHTMLHost wires the sandboxed HTML reader WebView host into App.
func (a *App) SetReaderHTMLHost(h ReaderHTMLHost) {
	a.readerHTMLHost = h
}

func (a *App) readerHTMLAvailable() bool {
	return a.readerHTMLHost != nil && a.readerHTMLHost.Available()
}

// clearReaderHTMLContent cancels any in-flight inline-image fetch and blanks the sandboxed WebView
// without changing a.readerHTML itself (used when switching view modes).
func (a *App) clearReaderHTMLContent() {
	a.readerHTMLSeq++
	a.readerHTMLMsgID = ""
	a.readerHTMLAllowRem = false
	a.readerHTMLBusy = false
	a.readerHTMLErr = ""
	a.readerHTMLDoc = ""
	if a.readerHTMLHost != nil {
		a.readerHTMLHost.Clear()
	}
}

// resetReaderHTML returns to the fast Markdown default and clears any loaded HTML document
// when navigating away from a message.
func (a *App) resetReaderHTML() {
	a.readerHTML = false
	a.clearReaderHTMLContent()
}

// safeInlineImageMIME returns a normalized safe raster image MIME type (no parameters, no SVG).
func safeInlineImageMIME(raw string) (string, bool) {
	mt, _, err := mime.ParseMediaType(strings.TrimSpace(raw))
	if err != nil {
		return "", false
	}
	mt = strings.ToLower(strings.TrimSpace(mt))
	switch mt {
	case "image/png", "image/jpeg", "image/jpg", "image/gif", "image/webp",
		"image/bmp", "image/avif", "image/x-icon", "image/vnd.microsoft.icon":
		return mt, true
	default:
		return "", false
	}
}

// isSafeRemoteImageURL validates an external http(s) image URL and rejects localhost,
// link-local, loopback, and private network literals so allowing remote images in HTML
// emails cannot probe local/LAN/cloud-metadata services.
func isSafeRemoteImageURL(raw string) bool {
	if !isSafeWebURL(raw) {
		return false
	}
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return false
	}
	host := strings.ToLower(strings.TrimSuffix(strings.TrimSpace(u.Hostname()), "."))
	if host == "" || host == "localhost" ||
		strings.HasSuffix(host, ".localhost") ||
		strings.HasSuffix(host, ".local") ||
		strings.HasSuffix(host, ".internal") {
		return false
	}
	if ip := net.ParseIP(host); ip != nil && isPrivateOrLocalIP(ip) {
		return false
	}
	return true
}

// BuildReaderHTML wraps a sanitized email HTML body in a self-contained, strictly CSP-hardened
// HTML document suitable for rendering inside an untrusted sandboxed WebView.
// JavaScript, frames, forms, plugins, remote fonts, network connections, and unsafe links are
// strictly disallowed; remote images are blocked unless allowRemote is true.
func BuildReaderHTML(rawHTML string, inlineImgs map[string]mailengine.InlineImage, allowRemote bool) string {
	if len(rawHTML) > maxReaderHTMLInputBytes {
		rawHTML = rawHTML[:maxReaderHTMLInputBytes]
	}
	imgSrc := "data:"
	if allowRemote {
		imgSrc = "data: https: http:"
	}
	csp := fmt.Sprintf(
		"default-src 'none'; img-src %s; style-src 'unsafe-inline'; font-src 'none'; connect-src 'none'; script-src 'none'; frame-src 'none'; object-src 'none'; media-src 'none'; worker-src 'none'; base-uri 'none'; form-action 'none'",
		imgSrc,
	)
	sanitized := SanitizeEmailHTML(rawHTML, inlineImgs, !allowRemote)

	var b strings.Builder
	b.Grow(len(sanitized) + 900)
	b.WriteString(`<!DOCTYPE html><html><head><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1"><meta name="referrer" content="no-referrer"><meta http-equiv="Content-Security-Policy" content="`)
	b.WriteString(csp)
	b.WriteString(`"><style>
:root{color-scheme:light;}
html,body{margin:0;padding:0;background:#ffffff;color:#1c1f24;font-family:-apple-system,BlinkMacSystemFont,'Segoe UI',Roboto,Helvetica,Arial,sans-serif;font-size:14px;line-height:1.5;word-wrap:break-word;overflow-wrap:break-word;}
.mc-html-root{padding:16px 18px;box-sizing:border-box;max-width:100%;overflow-x:auto;}
.mc-html-root img{max-width:100%;height:auto;}
.mc-html-root table{max-width:100%;border-collapse:collapse;}
.mc-html-root pre{white-space:pre-wrap;overflow-x:auto;font-family:ui-monospace,Menlo,Consolas,monospace;font-size:12.5px;}
.mc-html-root code{font-family:ui-monospace,Menlo,Consolas,monospace;font-size:12.5px;}
.mc-html-root a{color:#0969da;}
.mc-html-root blockquote{border-left:3px solid #d0d7de;margin:8px 0;padding:0 12px;color:#57606a;}
</style></head><body><div class="mc-html-root">`)
	b.WriteString(sanitized)
	b.WriteString(`</div></body></html>`)
	return b.String()
}

// HandleReaderHTMLLink routes links clicked inside the sandboxed HTML reader WebView
// through MailCove's safe link handler (http/https in system browser, mailto: in compose;
// all other schemes dropped). Safe to call from WebView callbacks on any goroutine.
func (a *App) HandleReaderHTMLLink(rawURL string) bool {
	return a.openSafeMailLink(rawURL)
}

func (a *App) ensureReaderHTMLLoaded(ctx context.Context, msg *backend.MessageDetail, force bool) {
	if msg == nil || !a.readerHTML || !a.readerHTMLAvailable() {
		return
	}
	if !msg.Security.Readable() || strings.TrimSpace(msg.BodyHtml) == "" {
		a.clearReaderHTMLContent()
		return
	}
	allowRemote := a.readerRemoteImagesAllowedForMsg(msg)
	if !force && a.readerHTMLMsgID == msg.ID && a.readerHTMLAllowRem == allowRemote &&
		(a.readerHTMLBusy || a.readerHTMLDoc != "" || a.readerHTMLErr != "") {
		return
	}

	a.readerHTMLSeq++
	seq := a.readerHTMLSeq
	msgID := msg.ID
	htmlRaw := msg.BodyHtml
	host := a.readerHTMLHost
	dc := a.opts.Direct

	a.readerHTMLMsgID = msgID
	a.readerHTMLAllowRem = allowRemote
	a.readerHTMLErr = ""
	a.readerHTMLDoc = ""

	needsInline := dc != nil && strings.Contains(strings.ToLower(htmlRaw), "cid:")
	if !needsInline {
		doc := BuildReaderHTML(htmlRaw, nil, allowRemote)
		a.readerHTMLBusy = false
		if err := host.LoadHTML(doc); err != nil {
			a.readerHTMLErr = a.errText(err)
			return
		}
		a.readerHTMLDoc = doc
		return
	}

	a.readerHTMLBusy = true
	go func() {
		c, cancel := context.WithTimeout(ctx, inlineImageLoadTimeout)
		defer cancel()
		inlineImgs, _ := dc.ReadAllInlineImages(c, msgID)
		doc := BuildReaderHTML(htmlRaw, inlineImgs, allowRemote)
		a.emitUpdate(func() {
			if !a.readerHTML || a.readerHTMLSeq != seq || a.selectedMsg == nil || a.selectedMsg.ID != msgID {
				return
			}
			a.readerHTMLBusy = false
			if host == nil || !host.Available() {
				a.readerHTML = false
				return
			}
			if err := host.LoadHTML(doc); err != nil {
				a.readerHTMLErr = a.errText(err)
				return
			}
			a.readerHTMLDoc = doc
		})
	}()
}

// renderMailHTML renders the sandboxed HTML reader viewport inside the reading pane.
func (a *App) renderMailHTML(msg *backend.MessageDetail) {
	height := float32(580)
	if a.isPhone() {
		height = 460
	}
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
	if a.readerHTMLErr != "" {
		ui.Column().Key("mail-body-html-err-"+msg.ID).Style(
			style.Width(style.Fill), style.Padding(14), style.Gap(10), style.Radius(8),
			style.Background(withAlpha(style.Palette.Danger, 0.08)),
			style.BorderWidth(1), style.BorderColor(withAlpha(style.Palette.Danger, 0.35)),
		).Children(func() {
			ui.Text(a.tr("HTML-Ansicht konnte nicht geladen werden: ", "Could not load HTML view: ")+a.readerHTMLErr).
				Style(style.FontSize(12.5), style.TextColor(style.Palette.Danger))
			ui.Row().Children(func() {
				softBtn("mail-body-html-err-back", nil, a.tr("Zurück zu Formatiert", "Back to Formatted"), "").OnClick(func() {
					a.setReaderMode(context.Background(), msg, 0)
					a.notifyUI()
				})
			})
		})
		return
	}
	if a.readerHTMLHost != nil && a.readerHTMLHost.Widget() != nil {
		ui.Column().Key("mail-body-html-frame-"+msg.ID).Style(
			style.Width(style.Fill), style.Radius(8), style.Overflow(style.Clip),
			style.Background(style.RGB(255, 255, 255)),
			style.BorderWidth(1), style.BorderColor(style.Palette.Border),
		).Children(func() {
			ui.WebView(a.readerHTMLHost.Widget()).Key("mail-body-html-"+msg.ID).Style(style.Width(style.Fill), style.Height(height))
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
