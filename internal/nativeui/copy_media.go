package nativeui

import (
	"bytes"
	"context"
	"encoding/base64"
	"fmt"
	"html"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	"image/png"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/transfer"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown/parser"
	_ "golang.org/x/image/webp"
	xhtml "golang.org/x/net/html"
	"golang.org/x/net/html/atom"

	"github.com/diver80/mailcove/internal/backend"
	"github.com/diver80/mailcove/internal/mailengine"
)

const (
	maxCopyEmailInlineTotal = 12 * 1024 * 1024
)

var pngSignature = []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n'}

var (
	clipboardWriteTextFn = func(text string) {
		mygo.Clipboard.WriteText(text)
	}
	clipboardWriteImageFn = func(pngBytes []byte) error {
		return mygo.Clipboard.WriteImage(pngBytes)
	}
	clipboardWriteDataFn = func(data transfer.Data) error {
		return mygo.Clipboard.Write(data)
	}
)

// isImageAttachmentName reports whether filename has a common raster image extension.
func isImageAttachmentName(name string) bool {
	switch strings.ToLower(filepath.Ext(strings.TrimSpace(name))) {
	case ".png", ".jpg", ".jpeg", ".gif", ".webp", ".bmp":
		return true
	}
	return false
}

// encodeImageBytesAsPNG validates raw raster image bytes (rejecting SVGs and pixel bombs)
// and returns PNG bytes suitable for mygo.Clipboard.WriteImage.
func encodeImageBytesAsPNG(raw []byte) ([]byte, error) {
	if len(raw) == 0 {
		return nil, fmt.Errorf("empty image data")
	}
	if err := validateImageBytes(raw); err != nil {
		return nil, err
	}
	if bytes.HasPrefix(raw, pngSignature) {
		if _, err := png.DecodeConfig(bytes.NewReader(raw)); err == nil {
			return raw, nil
		}
	}
	img, _, err := image.Decode(bytes.NewReader(raw))
	if err != nil {
		return nil, fmt.Errorf("decode image: %w", err)
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		return nil, fmt.Errorf("encode png: %w", err)
	}
	return buf.Bytes(), nil
}

// imageFilenameForBytes produces a safe filename with an appropriate image extension.
func imageFilenameForBytes(hint string, raw []byte) string {
	ext := ".png"
	ct := strings.ToLower(http.DetectContentType(raw))
	switch {
	case strings.Contains(ct, "jpeg"):
		ext = ".jpg"
	case strings.Contains(ct, "gif"):
		ext = ".gif"
	case strings.Contains(ct, "webp"):
		ext = ".webp"
	case strings.Contains(ct, "png"):
		ext = ".png"
	}
	base := strings.TrimSpace(hint)
	if base != "" {
		if u, err := url.Parse(base); err == nil && (u.Scheme == "http" || u.Scheme == "https") {
			base = filepath.Base(u.Path)
		} else if strings.HasPrefix(strings.ToLower(base), "cid:") {
			base = strings.TrimPrefix(base[4:], "<")
			base = strings.TrimSuffix(base, ">")
			if at := strings.IndexByte(base, '@'); at > 0 {
				base = base[:at]
			}
		} else if strings.HasPrefix(strings.ToLower(base), "data:") {
			base = ""
		}
	}
	var clean strings.Builder
	for _, r := range base {
		switch {
		case (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '_' || r == '.':
			clean.WriteRune(r)
		case r == ' ':
			clean.WriteByte('_')
		}
	}
	name := strings.Trim(clean.String(), "._-")
	if name == "" {
		name = "image"
	}
	if curExt := strings.ToLower(filepath.Ext(name)); curExt != ".png" && curExt != ".jpg" && curExt != ".jpeg" && curExt != ".gif" && curExt != ".webp" {
		name += ext
	}
	return name
}

// readerImageCached returns cached decoded image and raw bytes (if present) for rawURL.
func (a *App) readerImageCached(rawURL string) (ui.ImageSource, []byte, bool) {
	rawURL = strings.TrimSpace(rawURL)
	if rawURL == "" {
		return nil, nil, false
	}
	a.readerImgMu.RLock()
	defer a.readerImgMu.RUnlock()
	src := a.readerImgCache[rawURL]
	raw := a.readerImgBytes[rawURL]
	failed := a.readerImgFailed[rawURL]
	return src, raw, failed
}

// ensureReaderImageAsync starts loading rawURL in the background if not yet cached, pending, or failed.
func (a *App) ensureReaderImageAsync(rawURL string) {
	rawURL = strings.TrimSpace(rawURL)
	if rawURL == "" {
		return
	}
	a.readerImgMu.Lock()
	msgID := a.readerImgMsgID
	if a.readerImgCache[rawURL] != nil || a.readerImgPending[rawURL] || a.readerImgFailed[rawURL] {
		a.readerImgMu.Unlock()
		return
	}
	if a.readerImgPending == nil {
		a.readerImgPending = make(map[string]bool)
	}
	a.readerImgPending[rawURL] = true
	a.readerImgMu.Unlock()

	go func() {
		_, err := a.loadMailImage(context.Background(), rawURL)
		a.readerImgMu.Lock()
		if a.readerImgMsgID == msgID {
			delete(a.readerImgPending, rawURL)
			if err != nil {
				if a.readerImgFailed == nil {
					a.readerImgFailed = make(map[string]bool)
				}
				a.readerImgFailed[rawURL] = true
			}
		}
		a.readerImgMu.Unlock()
		a.emitUpdate(func() {})
	}()
}

// mailPicture is a picture of an image-only paragraph.
type mailPicture struct {
	at    int    // its index in the paragraph's inlines
	href  string // where a click leads, "" for the larger view
	width int    // the width its mail asks for, 0 for none
}

// mailMarkdownPictures returns the pictures of a paragraph that holds nothing else but links
// around them, as mygo/ui/markdown's imagesOnly does without links; else nil.
func mailMarkdownPictures(in []parser.Inline) []mailPicture {
	var out []mailPicture
	var walk func(from, to int, href string) bool
	walk = func(from, to int, href string) bool {
		for k := from; k < to; k = in[k].Next {
			switch in[k].Kind {
			case parser.Image:
				w := 0
				if v, ok := strings.CutPrefix(in[k].Title, pictureWidthPrefix); ok {
					w, _ = strconv.Atoi(v)
				}
				out = append(out, mailPicture{at: k, href: href, width: w})
			case parser.Link:
				if href != "" || !walk(k+1, in[k].Next, in[k].Dest) {
					return false
				}
			case parser.SoftBreak, parser.LineBreak:
			case parser.Text:
				if strings.TrimSpace(in[k].Text) != "" {
					return false
				}
			default:
				return false
			}
		}
		return true
	}
	if !walk(0, len(in), "") {
		return nil
	}
	return out
}

// renderMailMarkdownBlock intercepts image-only paragraphs in the mail body so inline images
// support right-click copying (PNG clipboard), saving, and click-to-zoom preview.
func (a *App) renderMailMarkdownBlock(d *parser.Document, i int) bool {
	b := d.Block(i)
	if b.Kind != parser.Paragraph {
		return false
	}
	in := d.Inlines(i)
	pics := mailMarkdownPictures(in)
	if len(pics) == 0 {
		return false
	}

	ui.Row().Style(style.Wrap(true), style.Gap(7), style.AlignSelf(style.Stretch)).Children(func() {
		for _, pic := range pics {
			k, href := pic.at, pic.href
			n := &in[k]
			dest := n.Dest
			alt := parser.PlainText(in[k+1 : n.Next])
			src, _, failed := a.readerImageCached(dest)
			if src == nil && !n.Pending && !failed {
				a.ensureReaderImageAsync(dest)
			}
			if src == nil || n.Pending {
				label := alt
				if label == "" {
					label = a.tr("Bild", "Image")
				}
				ph := ui.Row().Key(fmt.Sprintf("mail-img-ph-%d-%d", i, k)).Style(style.Padding(6, 10), style.Radius(4), style.Background(style.Palette.Surface))
				ph.Role(ui.RoleImage).Label(alt)
				clr := style.Palette.TextMuted
				if href != "" { // the link works without its picture
					clr = style.Palette.Accent
					ph.Role(ui.RoleLink).Label(label).Tooltip(href).Style(style.Cursor(style.CursorPointer))
					ph.OnClick(func() { a.openSafeMailLink(href) })
					ph.ContextMenu(func(m *ui.Menu) { a.buildMarkdownLinkMenu(m, href) })
				}
				ph.Children(func() {
					ui.Text(label).Style(style.TextColor(clr), style.FontSize(11.5))
				})
				continue
			}
			imgKey := fmt.Sprintf("mail-img-%d-%d", i, k)
			imgSrc := src
			imgAttrs := []style.Attr{style.Radius(4), style.MaxWidth(style.Percent(100))}
			var w, h float32
			switch s := src.(type) {
			case *ui.Bitmap:
				iw, ih := s.Size()
				w, h = float32(iw), float32(ih)
			case *ui.SVG:
				w, h = s.Size()
			}
			if pic.width > 0 && w > 0 {
				imgAttrs = append(imgAttrs, style.Width(float32(pic.width)))
			}
			if w > 0 && h > 0 {
				// Narrowed to the pane, its height follows its width (CSS height: auto); without
				// Height(Auto) the box keeps the picture's natural height as an empty block.
				imgAttrs = append(imgAttrs, style.Height(style.Auto), style.AspectRatio(w/h))
			}
			img := ui.Image(func() ui.ImageSource { return imgSrc })
			img.Key(imgKey).Style(imgAttrs...).Label(alt)
			tip := a.tr("Klicken für Großansicht · Rechtsklick zum Kopieren", "Click to zoom · Right-click to copy")
			if href != "" {
				tip = href
				img.Role(ui.RoleLink).Style(style.Cursor(style.CursorPointer))
			}
			img.Tooltip(tip)
			destCopy, altCopy := dest, alt
			img.ContextMenu(func(m *ui.Menu) {
				if href != "" {
					a.linkMenuItems(m, href)
					m.Separator()
				}
				m.Item(a.tr("Bild kopieren", "Copy Image")).OnClick(func() {
					defer a.notifyUI()
					a.CopyReaderImage(context.Background(), destCopy)
				})
				m.Item(a.tr("Groß anzeigen", "View Larger")).OnClick(func() {
					a.OpenInlineImagePreview(context.Background(), destCopy, altCopy)
					a.notifyUI()
				})
				m.Item(a.tr("Bild speichern…", "Save Image…")).OnClick(func() {
					defer a.notifyUI()
					a.SaveReaderImage(context.Background(), destCopy, altCopy)
				})
				m.Separator()
				m.Item(a.tr("Mail inkl. Bildern kopieren", "Copy email with images")).OnClick(func() {
					defer a.notifyUI()
					a.CopySelectedMessageWithImages(context.Background())
				})
			})
			img.OnClick(func() {
				if href != "" {
					a.openSafeMailLink(href)
					return
				}
				a.OpenInlineImagePreview(context.Background(), destCopy, altCopy)
				a.notifyUI()
			})
		}
	})
	return true
}

// CopyImageBytes converts raw raster image bytes to PNG off the UI thread and copies them
// to the system clipboard so Cmd/Ctrl+V works directly in Confluence, Slack, Jira, etc.
func (a *App) CopyImageBytes(raw []byte) {
	if len(raw) == 0 {
		a.toast(a.tr("Bilddaten nicht verfügbar", "Image data unavailable"), "warning")
		return
	}
	cp := make([]byte, len(raw))
	copy(cp, raw)
	go func() {
		pngBytes, err := encodeImageBytesAsPNG(cp)
		if err != nil {
			a.emitUpdate(func() {
				a.toast(a.tr("Bild kopieren fehlgeschlagen: ", "Copy image failed: ")+err.Error(), "error")
			})
			return
		}
		a.emitUpdate(func() {
			if err := clipboardWriteImageFn(pngBytes); err != nil {
				a.toast(a.tr("Zwischenablage-Fehler: ", "Clipboard error: ")+err.Error(), "error")
				return
			}
			a.toast(a.tr("Bild in Zwischenablage kopiert", "Image copied to clipboard"), "success")
		})
	}()
}

// CopyReaderImage copies an inline or loaded remote image from the mail reading pane as PNG.
func (a *App) CopyReaderImage(ctx context.Context, rawURL string) {
	rawURL = strings.TrimSpace(rawURL)
	if rawURL == "" {
		return
	}
	_, cachedRaw, _ := a.readerImageCached(rawURL)
	if len(cachedRaw) > 0 {
		a.CopyImageBytes(cachedRaw)
		return
	}
	go func() {
		if _, err := a.loadMailImage(ctx, rawURL); err != nil {
			a.emitUpdate(func() {
				a.toast(a.tr("Bild konnte nicht geladen werden: ", "Could not load image: ")+a.errText(err), "error")
			})
			return
		}
		_, raw, _ := a.readerImageCached(rawURL)
		if len(raw) == 0 {
			a.emitUpdate(func() {
				a.toast(a.tr("Bilddaten nicht verfügbar", "Image data unavailable"), "warning")
			})
			return
		}
		pngBytes, err := encodeImageBytesAsPNG(raw)
		if err != nil {
			a.emitUpdate(func() {
				a.toast(a.tr("Bild kopieren fehlgeschlagen: ", "Copy image failed: ")+err.Error(), "error")
			})
			return
		}
		a.emitUpdate(func() {
			if err := clipboardWriteImageFn(pngBytes); err != nil {
				a.toast(a.tr("Zwischenablage-Fehler: ", "Clipboard error: ")+err.Error(), "error")
				return
			}
			a.toast(a.tr("Bild in Zwischenablage kopiert", "Image copied to clipboard"), "success")
		})
	}()
}

// CopyAttachmentImage loads an image attachment and copies it to the clipboard as PNG.
func (a *App) CopyAttachmentImage(ctx context.Context, msgID, partName, filename string) {
	dc := a.opts.Direct
	if dc == nil || msgID == "" {
		return
	}
	go func() {
		c, cancel := context.WithTimeout(ctx, 20*time.Second)
		defer cancel()
		data, err := dc.ReadAttachmentPreview(c, msgID, partName, filename)
		if err != nil {
			a.emitUpdate(func() {
				a.toast(a.tr("Anhang konnte nicht geladen werden: ", "Could not load attachment: ")+a.errText(err), "error")
			})
			return
		}
		pngBytes, err := encodeImageBytesAsPNG(data.Data)
		if err != nil {
			a.emitUpdate(func() {
				a.toast(a.tr("Bild kopieren fehlgeschlagen: ", "Copy image failed: ")+err.Error(), "error")
			})
			return
		}
		a.emitUpdate(func() {
			if err := clipboardWriteImageFn(pngBytes); err != nil {
				a.toast(a.tr("Zwischenablage-Fehler: ", "Clipboard error: ")+err.Error(), "error")
				return
			}
			a.toast(a.tr("Bild in Zwischenablage kopiert", "Image copied to clipboard"), "success")
		})
	}()
}

// OpenInlineImagePreview opens an inline or loaded mail image in the zoom preview modal.
func (a *App) OpenInlineImagePreview(ctx context.Context, rawURL, alt string) {
	rawURL = strings.TrimSpace(rawURL)
	if rawURL == "" {
		return
	}
	nextSeq := a.attPreview.seq + 1
	title := strings.TrimSpace(alt)
	if title == "" {
		title = a.tr("Bild", "Image")
	}
	a.attPreview = attachmentPreviewState{
		open:     true,
		loading:  true,
		seq:      nextSeq,
		filename: title,
	}
	go func(reqSeq uint64) {
		src, raw, _ := a.readerImageCached(rawURL)
		var err error
		if src == nil || len(raw) == 0 {
			src, err = a.loadMailImage(ctx, rawURL)
			if err == nil {
				var cachedSrc ui.ImageSource
				cachedSrc, raw, _ = a.readerImageCached(rawURL)
				if cachedSrc != nil {
					src = cachedSrc
				}
			}
		}
		var imgW, imgH int
		var ct string
		if err == nil && len(raw) > 0 {
			ct = http.DetectContentType(raw)
			if cfgImg, _, cerr := image.DecodeConfig(bytes.NewReader(raw)); cerr == nil {
				imgW, imgH = cfgImg.Width, cfgImg.Height
			}
		}
		suggested := imageFilenameForBytes(alt, raw)
		if strings.TrimSpace(alt) == "" {
			suggested = imageFilenameForBytes(rawURL, raw)
		}
		a.emitUpdate(func() {
			if !a.attPreview.open || a.attPreview.seq != reqSeq {
				return
			}
			a.attPreview.loading = false
			if err != nil {
				a.attPreview.errMsg = a.errText(err)
				return
			}
			a.attPreview.filename = suggested
			a.attPreview.contentType = ct
			a.attPreview.sizeBytes = len(raw)
			a.attPreview.imgSrc = src
			a.attPreview.imgRaw = raw
			a.attPreview.imgW = imgW
			a.attPreview.imgH = imgH
		})
	}(nextSeq)
}

// SaveReaderImage saves an inline/loaded mail image to disk (Save dialog on desktop, SaveCopy on mobile).
func (a *App) SaveReaderImage(ctx context.Context, rawURL, alt string) {
	rawURL = strings.TrimSpace(rawURL)
	if rawURL == "" {
		return
	}
	_, cachedRaw, _ := a.readerImageCached(rawURL)
	if len(cachedRaw) > 0 {
		hint := alt
		if strings.TrimSpace(hint) == "" {
			hint = rawURL
		}
		a.SaveImageBytes(imageFilenameForBytes(hint, cachedRaw), cachedRaw)
		return
	}
	go func() {
		if _, err := a.loadMailImage(ctx, rawURL); err != nil {
			a.emitUpdate(func() {
				a.toast(a.tr("Bild konnte nicht geladen werden: ", "Could not load image: ")+a.errText(err), "error")
			})
			return
		}
		_, raw, _ := a.readerImageCached(rawURL)
		if len(raw) == 0 {
			a.emitUpdate(func() {
				a.toast(a.tr("Bilddaten nicht verfügbar", "Image data unavailable"), "warning")
			})
			return
		}
		hint := alt
		if strings.TrimSpace(hint) == "" {
			hint = rawURL
		}
		name := imageFilenameForBytes(hint, raw)
		a.emitUpdate(func() {
			a.SaveImageBytes(name, raw)
		})
	}()
}

// SaveImageBytes saves raw image bytes via mobile SaveCopy or desktop Save dialog.
func (a *App) SaveImageBytes(filename string, raw []byte) {
	if len(raw) == 0 {
		return
	}
	name := imageFilenameForBytes(filename, raw)
	cp := make([]byte, len(raw))
	copy(cp, raw)

	if saveCopy := a.onSaveCopy; saveCopy != nil {
		go func() {
			tmpDir, err := os.MkdirTemp("", "mailcove-img-*")
			if err != nil {
				a.emitUpdate(func() { a.toast(a.errText(err), "error") })
				return
			}
			tmpPath := filepath.Join(tmpDir, name)
			if err := os.WriteFile(tmpPath, cp, 0o600); err != nil {
				_ = os.RemoveAll(tmpDir)
				a.emitUpdate(func() { a.toast(a.errText(err), "error") })
				return
			}
			saved, err := saveCopy(tmpPath, name)
			_ = os.RemoveAll(tmpDir)
			if err != nil {
				a.emitUpdate(func() {
					a.toast(a.tr("Speichern fehlgeschlagen: ", "Save failed: ")+err.Error(), "error")
				})
				return
			}
			if saved == "" {
				return // user cancelled picker
			}
			a.emitUpdate(func() {
				a.toast(a.tr("Bild gespeichert", "Image saved"), "success")
			})
		}()
		return
	}

	if a.onPickFile != nil {
		a.pickFile(FilePickRequest{
			Title:       a.tr("Bild speichern", "Save Image"),
			Mode:        "save",
			DefaultPath: name,
		}, func(paths []string) {
			if len(paths) == 0 || strings.TrimSpace(paths[0]) == "" {
				return
			}
			target := paths[0]
			go func() {
				if err := os.WriteFile(target, cp, 0o600); err != nil {
					a.emitUpdate(func() {
						a.toast(a.tr("Speichern fehlgeschlagen: ", "Save failed: ")+err.Error(), "error")
					})
					return
				}
				a.emitUpdate(func() {
					a.toast(a.tr("Bild gespeichert: ", "Image saved: ")+filepath.Base(target), "success")
				})
			}()
		})
		return
	}

	a.toast(a.tr("Dateidialog nicht verfügbar", "File dialog unavailable"), "warning")
}

// CopySelectedMessageWithImages copies the currently selected email (HTML with embedded
// inline images + plain text fallback) to the clipboard.
func (a *App) CopySelectedMessageWithImages(ctx context.Context) {
	a.CopyMessageWithImages(ctx, a.selectedMsg)
}

// CopyMessageWithImages resolves inline cid: images to base64 data URIs off the UI thread
// and writes both sanitized HTML and plain text to the system clipboard.
func (a *App) CopyMessageWithImages(ctx context.Context, msg *backend.MessageDetail) {
	if msg == nil {
		return
	}
	msgCopy := *msg
	allowRemote := a.readerRemoteImagesAllowedForMsg(msg)
	dc := a.opts.Direct
	if needsPictures(msg) {
		a.toast(a.tr("Lade die Bilder der E-Mail zum Kopieren…", "Loading the pictures of the email for copying…"), "info")
	}

	go func() {
		var inlineImgs map[string]mailengine.InlineImage
		var imgErr error
		if dc != nil && msgCopy.ID != "" && msgCopy.BodyHtml != "" && strings.Contains(strings.ToLower(msgCopy.BodyHtml), "cid:") {
			c, cancel := context.WithTimeout(ctx, inlineImageLoadTimeout)
			inlineImgs, imgErr = dc.ReadAllInlineImages(c, msgCopy.ID)
			cancel()
		}
		htmlDoc, plainText := BuildCopyEmailHTML(&msgCopy, inlineImgs, allowRemote)
		data := transfer.New(transfer.NewItem(
			transfer.Bytes(transfer.HTML, []byte(htmlDoc)),
			transfer.Bytes(transfer.Text, []byte(plainText)),
		))
		a.emitUpdate(func() {
			if err := clipboardWriteDataFn(data); err != nil {
				a.toast(a.tr("Kopieren fehlgeschlagen: ", "Copy failed: ")+err.Error(), "error")
				return
			}
			if imgErr != nil {
				a.toast(a.tr("Mail ohne Bilder kopiert, sie ließen sich nicht laden: ", "Email copied without images, they could not be loaded: ")+a.errText(imgErr), "error")
				return
			}
			a.toast(a.tr("Mail inkl. Bildern in Zwischenablage kopiert", "Email copied with images to clipboard"), "success")
		})
	}()
}

// BuildCopyEmailHTML builds a sanitized, self-contained HTML fragment (with cid: images resolved
// to data:image/...;base64 URIs) alongside a plain-text fallback for rich clipboard paste.
func BuildCopyEmailHTML(msg *backend.MessageDetail, inlineImgs map[string]mailengine.InlineImage, allowRemote bool) (string, string) {
	if msg == nil {
		return "", ""
	}
	// Plain text fallback.
	var pt strings.Builder
	if msg.Subject != "" {
		pt.WriteString("Subject: " + msg.Subject + "\n")
	}
	if msg.From != "" {
		pt.WriteString("From: " + msg.From + "\n")
	}
	if len(msg.To) > 0 {
		pt.WriteString("To: " + strings.Join(msg.To, ", ") + "\n")
	}
	if msg.Date != "" {
		pt.WriteString("Date: " + msg.Date + "\n")
	}
	if pt.Len() > 0 {
		pt.WriteByte('\n')
	}
	plainBody := strings.TrimSpace(msg.BodyText)
	if plainBody == "" && strings.TrimSpace(msg.BodyHtml) != "" {
		md, _ := htmlMailMarkdown(msg.BodyHtml)
		plainBody = strings.TrimSpace(md)
	}
	pt.WriteString(plainBody)

	// HTML version.
	var hb strings.Builder
	hb.WriteString("<div>")
	if msg.Subject != "" || msg.From != "" || msg.Date != "" || len(msg.To) > 0 {
		hb.WriteString(`<div style="margin-bottom:12px;padding-bottom:8px;border-bottom:1px solid #d0d7de;font-size:13px;">`)
		if msg.Subject != "" {
			hb.WriteString("<div><strong>" + html.EscapeString(msg.Subject) + "</strong></div>")
		}
		if msg.From != "" {
			hb.WriteString("<div><strong>From:</strong> " + html.EscapeString(msg.From) + "</div>")
		}
		if len(msg.To) > 0 {
			hb.WriteString("<div><strong>To:</strong> " + html.EscapeString(strings.Join(msg.To, ", ")) + "</div>")
		}
		if msg.Date != "" {
			hb.WriteString("<div><strong>Date:</strong> " + html.EscapeString(msg.Date) + "</div>")
		}
		hb.WriteString("</div>")
	}

	if strings.TrimSpace(msg.BodyHtml) != "" {
		hb.WriteString(sanitizeHTMLForClipboard(msg.BodyHtml, inlineImgs, allowRemote))
	} else {
		for _, para := range strings.Split(strings.ReplaceAll(plainBody, "\r\n", "\n"), "\n\n") {
			para = strings.TrimSpace(para)
			if para == "" {
				continue
			}
			hb.WriteString("<p>")
			hb.WriteString(strings.ReplaceAll(html.EscapeString(para), "\n", "<br>"))
			hb.WriteString("</p>")
		}
	}
	hb.WriteString("</div>")
	return hb.String(), pt.String()
}

func sanitizeHTMLForClipboard(rawHTML string, inlineImgs map[string]mailengine.InlineImage, allowRemote bool) string {
	doc, err := xhtml.Parse(strings.NewReader(rawHTML))
	if err != nil {
		return "<pre>" + html.EscapeString(rawHTML) + "</pre>"
	}
	// Normalize cid lookup map.
	cidMap := make(map[string]mailengine.InlineImage, len(inlineImgs))
	for k, v := range inlineImgs {
		cidMap[strings.ToLower(strings.Trim(strings.TrimSpace(k), "<>"))] = v
	}

	var bodyNode *xhtml.Node
	var findBody func(*xhtml.Node)
	findBody = func(n *xhtml.Node) {
		if bodyNode != nil {
			return
		}
		if n.Type == xhtml.ElementNode && n.DataAtom == atom.Body {
			bodyNode = n
			return
		}
		for ch := n.FirstChild; ch != nil; ch = ch.NextSibling {
			findBody(ch)
		}
	}
	findBody(doc)
	if bodyNode == nil {
		bodyNode = doc
	}

	embeddedBytes := 0
	var out strings.Builder
	var render func(*xhtml.Node)
	render = func(n *xhtml.Node) {
		switch n.Type {
		case xhtml.TextNode:
			out.WriteString(html.EscapeString(n.Data))
		case xhtml.ElementNode:
			tag := strings.ToLower(n.Data)
			switch tag {
			case "script", "style", "head", "title", "meta", "link", "base", "iframe", "frame", "frameset", "object", "embed", "applet", "form", "input", "button", "select", "textarea", "svg", "noscript":
				return
			}
			if tag == "img" {
				var src, alt, width, height string
				for _, attr := range n.Attr {
					switch strings.ToLower(attr.Key) {
					case "src":
						src = strings.TrimSpace(attr.Val)
					case "alt":
						alt = strings.TrimSpace(attr.Val)
					case "width":
						width = strings.TrimSpace(attr.Val)
					case "height":
						height = strings.TrimSpace(attr.Val)
					}
				}
				resolved := resolveClipboardImgSrc(src, cidMap, allowRemote, &embeddedBytes)
				if resolved == "" {
					if alt != "" {
						out.WriteString(html.EscapeString(alt))
					}
					return
				}
				out.WriteString(`<img src="`)
				out.WriteString(html.EscapeString(resolved))
				out.WriteByte('"')
				if alt != "" {
					out.WriteString(` alt="` + html.EscapeString(alt) + `"`)
				}
				if width != "" {
					out.WriteString(` width="` + html.EscapeString(width) + `"`)
				}
				if height != "" {
					out.WriteString(` height="` + html.EscapeString(height) + `"`)
				}
				out.WriteString(` style="max-width:100%;height:auto;">`)
				return
			}

			// Allow safe structural/formatting tags; unwrap unknown wrapper tags.
			allowed := false
			voidTag := false
			switch tag {
			case "br", "hr":
				allowed, voidTag = true, true
			case "p", "div", "span", "b", "strong", "i", "em", "u", "s", "del", "ins", "sub", "sup",
				"h1", "h2", "h3", "h4", "h5", "h6", "blockquote", "pre", "code",
				"ul", "ol", "li", "dl", "dt", "dd",
				"table", "thead", "tbody", "tfoot", "tr", "td", "th", "a":
				allowed = true
			}
			if !allowed {
				for ch := n.FirstChild; ch != nil; ch = ch.NextSibling {
					render(ch)
				}
				return
			}
			out.WriteByte('<')
			out.WriteString(tag)
			if tag == "a" {
				for _, attr := range n.Attr {
					if strings.EqualFold(attr.Key, "href") {
						href := strings.TrimSpace(attr.Val)
						if isSafeWebURL(href) || (len(href) >= 7 && strings.EqualFold(href[:7], "mailto:")) {
							out.WriteString(` href="` + html.EscapeString(href) + `"`)
						}
						break
					}
				}
			} else if tag == "td" || tag == "th" {
				for _, attr := range n.Attr {
					k := strings.ToLower(attr.Key)
					if k == "colspan" || k == "rowspan" {
						out.WriteString(" " + k + `="` + html.EscapeString(strings.TrimSpace(attr.Val)) + `"`)
					}
				}
			}
			out.WriteByte('>')
			if voidTag {
				return
			}
			for ch := n.FirstChild; ch != nil; ch = ch.NextSibling {
				render(ch)
			}
			out.WriteString("</" + tag + ">")
		default:
			for ch := n.FirstChild; ch != nil; ch = ch.NextSibling {
				render(ch)
			}
		}
	}
	for ch := bodyNode.FirstChild; ch != nil; ch = ch.NextSibling {
		render(ch)
	}
	return out.String()
}

func resolveClipboardImgSrc(src string, cidMap map[string]mailengine.InlineImage, allowRemote bool, embeddedBytes *int) string {
	src = strings.TrimSpace(src)
	if src == "" {
		return ""
	}
	low := strings.ToLower(src)
	switch {
	case strings.HasPrefix(low, "cid:"):
		cid := strings.TrimSpace(src[4:])
		if unesc, err := url.PathUnescape(cid); err == nil && unesc != "" {
			cid = unesc
		}
		cid = strings.ToLower(strings.Trim(cid, "<>"))
		img, ok := cidMap[cid]
		if !ok || len(img.Data) == 0 {
			return ""
		}
		if *embeddedBytes+len(img.Data) > maxCopyEmailInlineTotal {
			return ""
		}
		if err := validateImageBytes(img.Data); err != nil {
			return ""
		}
		ct := strings.ToLower(strings.TrimSpace(img.ContentType))
		if semi := strings.IndexByte(ct, ';'); semi >= 0 {
			ct = strings.TrimSpace(ct[:semi])
		}
		if !strings.HasPrefix(ct, "image/") || strings.Contains(ct, "svg") {
			ct = strings.ToLower(http.DetectContentType(img.Data))
		}
		if !strings.HasPrefix(ct, "image/") || strings.Contains(ct, "svg") {
			return ""
		}
		*embeddedBytes += len(img.Data)
		return "data:" + ct + ";base64," + base64.StdEncoding.EncodeToString(img.Data)

	case strings.HasPrefix(low, "data:image/"):
		if strings.Contains(low, "svg") {
			return ""
		}
		raw, err := decodeDataImageURI(src)
		if err != nil || validateImageBytes(raw) != nil {
			return ""
		}
		if *embeddedBytes+len(raw) > maxCopyEmailInlineTotal {
			return ""
		}
		*embeddedBytes += len(raw)
		return src

	case strings.HasPrefix(low, "https://") || strings.HasPrefix(low, "http://"):
		if !allowRemote || !isSafeWebURL(src) {
			return ""
		}
		return src

	default:
		return ""
	}
}
