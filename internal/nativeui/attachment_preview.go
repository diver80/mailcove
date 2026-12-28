package nativeui

import (
	"context"
	"encoding/csv"
	"fmt"
	"image"
	"io"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"

	"github.com/diver80/mailcove/internal/mailengine"
)

const (
	maxTextPreviewBytes = 128 * 1024
	maxCSVPreviewRows   = 200
)

type attachmentPreviewState struct {
	open        bool
	loading     bool
	seq         uint64
	errMsg      string
	msgID       string
	partName    string
	mailPart    bool // partName is a part of the mail as sent (message inspector), which is never opened
	filename    string
	contentType string
	sizeBytes   int
	imgSrc      ui.ImageSource
	imgRaw      []byte
	imgW        int
	imgH        int
	textContent string
	csvMarkdown string
	csvRowsCut  bool
	mdOpts      markdown.Options
	truncated   bool
	parsedEML   *mailengine.ParsedMessage
	isPDF       bool
}

func truncateUTF8Bytes(b []byte, maxBytes int) ([]byte, bool) {
	if len(b) <= maxBytes {
		return b, false
	}
	cut := b[:maxBytes]
	// Walk back at most 3 bytes if we sliced in the middle of a multi-byte UTF-8 rune.
	for len(cut) > 0 && !utf8.Valid(cut) && len(b[:maxBytes])-len(cut) < 4 {
		cut = cut[:len(cut)-1]
	}
	return cut, true
}

func (p *attachmentPreviewState) resetMedia() {
	p.imgSrc = nil
	p.imgRaw = nil
	p.imgW = 0
	p.imgH = 0
	p.textContent = ""
	p.csvMarkdown = ""
	p.csvRowsCut = false
	p.parsedEML = nil
	p.isPDF = false
	p.truncated = false
}

// formatDelimitedTableMarkdown parses CSV/TSV text (auto-detecting tab, semicolon, or comma)
// into a GitHub-flavored Markdown table capped at maxRows rows.
func formatDelimitedTableMarkdown(raw string, ext string, maxRows int) (md string, truncated bool, ok bool) {
	cleaned := strings.TrimPrefix(raw, "\uFEFF")
	if strings.TrimSpace(cleaned) == "" {
		return "", false, false
	}
	delim := ','
	if ext == ".tsv" {
		delim = '\t'
	} else {
		firstLine := cleaned
		if nl := strings.IndexAny(firstLine, "\r\n"); nl >= 0 {
			firstLine = firstLine[:nl]
		}
		tabs := strings.Count(firstLine, "\t")
		semis := strings.Count(firstLine, ";")
		commas := strings.Count(firstLine, ",")
		switch {
		case tabs > semis && tabs > commas && tabs > 0:
			delim = '\t'
		case semis > commas && semis > 0:
			delim = ';'
		}
	}
	r := csv.NewReader(strings.NewReader(cleaned))
	r.Comma = delim
	r.FieldsPerRecord = -1
	r.LazyQuotes = true
	var rows [][]string
	maxCols := 0
	for {
		rec, err := r.Read()
		if err == io.EOF {
			break
		}
		if err != nil {
			return "", false, false
		}
		if len(rows) >= maxRows {
			truncated = true
			break
		}
		rows = append(rows, rec)
		if len(rec) > maxCols {
			maxCols = len(rec)
		}
	}
	if len(rows) == 0 || maxCols < 2 || maxCols > 32 {
		return "", false, false
	}
	esc := func(s string) string {
		s = strings.ReplaceAll(strings.TrimSpace(s), "\r\n", " ")
		s = strings.ReplaceAll(s, "\n", " ")
		s = strings.ReplaceAll(s, "|", "\\|")
		return s
	}
	var b strings.Builder
	writeRow := func(rec []string) {
		b.WriteByte('|')
		for i := 0; i < maxCols; i++ {
			b.WriteByte(' ')
			if i < len(rec) {
				b.WriteString(esc(rec[i]))
			}
			b.WriteString(" |")
		}
		b.WriteByte('\n')
	}
	writeRow(rows[0])
	b.WriteByte('|')
	for i := 0; i < maxCols; i++ {
		b.WriteString(" --- |")
	}
	b.WriteByte('\n')
	for _, rec := range rows[1:] {
		writeRow(rec)
	}
	return b.String(), truncated, true
}

// OpenAttachmentPreview loads attachment bytes in memory and displays images, plain/code files,
// or nested .eml messages inside an in-app modal (with Download & Open button).
func (a *App) OpenAttachmentPreview(ctx context.Context, msgID, partName, filename string) {
	dc := a.opts.Direct
	if dc == nil || msgID == "" {
		return
	}
	a.openPreview(ctx, msgID, partName, filename, false, func(c context.Context) (mailengine.AttachmentPreviewData, error) {
		return dc.ReadAttachmentPreview(c, msgID, partName, filename)
	})
}

// openPreview opens the preview with what load returns (UI thread).
func (a *App) openPreview(ctx context.Context, msgID, partName, filename string, mailPart bool, load func(context.Context) (mailengine.AttachmentPreviewData, error)) {
	nextSeq := a.attPreview.seq + 1
	a.attPreview = attachmentPreviewState{
		open:     true,
		loading:  true,
		seq:      nextSeq,
		msgID:    msgID,
		partName: partName,
		mailPart: mailPart,
		filename: filename,
	}
	go func(reqSeq uint64) {
		c, cancel := context.WithTimeout(ctx, 25*time.Second)
		defer cancel()
		data, err := load(c)
		var imgSrc ui.ImageSource
		var imgRaw []byte
		var imgW, imgH int
		var txt string
		var csvMD string
		var csvCut bool
		var truncated bool
		var isPDF bool
		var decodeErr error

		if err == nil {
			ext := strings.ToLower(filepath.Ext(data.Name))
			ct := strings.ToLower(data.ContentType)
			switch {
			case strings.HasPrefix(ct, "image/") || !mailPart && (ext == ".png" || ext == ".jpg" || ext == ".jpeg" || ext == ".gif" || ext == ".webp"):
				if src, derr := ui.DecodeImage(data.Data); derr == nil {
					imgSrc = src
					imgRaw = data.Data
				} else {
					decodeErr = derr
				}
				if cfgImg, _, cerr := image.DecodeConfig(strings.NewReader(string(data.Data))); cerr == nil {
					imgW, imgH = cfgImg.Width, cfgImg.Height
				}
			case data.ParsedEML != nil:
				// Rendered via parsedEML fields in the modal.
			case !mailPart && (ext == ".pdf" || strings.Contains(ct, "pdf")):
				isPDF = true
			default:
				raw, wasCut := truncateUTF8Bytes(data.Data, maxTextPreviewBytes)
				truncated = wasCut
				if utf8.Valid(raw) {
					txt = string(raw)
				} else {
					txt = strings.ToValidUTF8(string(raw), "")
				}
				if mailPart {
					break // as sent: also a table is its text
				}
				if ext == ".csv" || ext == ".tsv" || strings.Contains(ct, "csv") || strings.Contains(ct, "tab-separated-values") {
					if md, rowsCut, ok := formatDelimitedTableMarkdown(txt, ext, maxCSVPreviewRows); ok {
						csvMD = md
						csvCut = rowsCut
					}
				}
			}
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
			a.attPreview.filename = data.Name
			a.attPreview.contentType = data.ContentType
			a.attPreview.sizeBytes = len(data.Data)
			if decodeErr != nil && mailPart {
				a.attPreview.errMsg = a.trf("Bildformat konnte nicht dekodiert werden (%v).", "Could not decode image format (%v).", decodeErr)
				return
			}
			if decodeErr != nil {
				a.attPreview.errMsg = a.trf(
					"Bildformat konnte nicht dekodiert werden (%v) — bitte über „Speichern & Öffnen“ anzeigen.",
					"Could not decode image format (%v) — please use “Save & Open” to view it.",
					decodeErr,
				)
				return
			}
			a.attPreview.imgSrc = imgSrc
			a.attPreview.imgRaw = imgRaw
			a.attPreview.imgW = imgW
			a.attPreview.imgH = imgH
			a.attPreview.textContent = txt
			a.attPreview.csvMarkdown = csvMD
			a.attPreview.csvRowsCut = csvCut
			a.attPreview.truncated = truncated
			a.attPreview.parsedEML = data.ParsedEML
			a.attPreview.isPDF = isPDF
		})
	}(nextSeq)
}

func (a *App) renderAttachmentPreviewModal() {
	p := &a.attPreview
	a.trackDialog(&p.open)
	if !p.open {
		if p.imgSrc != nil || p.parsedEML != nil || p.textContent != "" {
			p.resetMedia()
		}
		return
	}

	a.modal(&p.open, func() {
		ui.Column().Style(style.Width(a.modalW(720)), style.MaxHeight(a.modalH(720)), style.Padding(18), style.Radius(12), style.Background(style.Palette.Surface), style.BorderWidth(1), style.BorderColor(style.Palette.Border), style.Gap(10)).Children(func() {
			title := p.filename
			if title == "" {
				title = a.tr("Anhang-Vorschau", "Attachment Preview")
			}
			a.modalHeader("attpv-x", iconPaperclip, title, "", func() {
				if p.sizeBytes > 0 {
					pillBadge(fmt.Sprintf("%d KB", max(1, p.sizeBytes/1024)), style.Palette.Background, style.Palette.TextMuted)
				}
				if p.imgSrc != nil && len(p.imgRaw) > 0 {
					iconLabelBtn("attpv-copy-img", iconCopy, a.tr("Bild kopieren", "Copy Image"), true, a.tr("Als PNG in Zwischenablage kopieren (z. B. für Wiki, Slack, Docs)", "Copy as PNG to clipboard (e.g. for Wiki, Slack, Docs)")).OnClick(func() {
						a.CopyImageBytes(p.imgRaw)
						a.notifyUI()
					})
					if p.msgID == "" {
						iconLabelBtn("attpv-save-img", iconDownload, a.tr("Speichern…", "Save…"), false, "").OnClick(func() {
							a.SaveImageBytes(p.filename, p.imgRaw)
							a.notifyUI()
						})
					}
				}
				if p.mailPart {
					iconLabelBtn("attpv-save-part", iconDownload, a.tr("Speichern", "Save"), true, "").OnClick(func() {
						a.saveMailPart(context.Background(), p.msgID, p.partName)
					})
				} else if p.msgID != "" {
					dlLabel := a.tr("Speichern & Öffnen", "Save & Open")
					if a.isPhone() {
						dlLabel = a.tr("Öffnen", "Open")
					}
					primaryDL := p.imgSrc == nil || len(p.imgRaw) == 0
					iconLabelBtn("attpv-dl", iconDownload, dlLabel, primaryDL, "").OnClick(func() {
						a.DownloadAndOpenAttachment(context.Background(), p.msgID, p.partName, p.filename)
						a.notifyUI()
					})
					if a.onSaveCopy != nil {
						iconLabelBtn("attpv-save-copy", iconDownload, a.tr("Speichern…", "Save…"), false, "").OnClick(func() {
							a.SaveAttachmentCopy(context.Background(), p.msgID, p.partName, p.filename)
							a.notifyUI()
						})
					}
				}
			}, func() {
				p.open = false
				p.resetMedia()
			})

			switch {
			case p.loading:
				ui.Column().Style(style.Width(style.Fill), style.Height(220), style.Align(style.Center), style.Justify(style.Center), style.Gap(8)).Children(func() {
					ui.Spinner()
					ui.Text(a.tr("Lade Anhang-Vorschau…", "Loading attachment preview…")).Style(style.FontSize(12.5), style.TextColor(style.Palette.TextMuted))
				})
			case p.errMsg != "":
				ui.Column().Style(style.Width(style.Fill), style.Padding(14), style.Radius(8), style.Background(withAlpha(style.Palette.Danger, 0.12)), style.BorderWidth(1), style.BorderColor(withAlpha(style.Palette.Danger, 0.4))).Children(func() {
					ui.Text(p.errMsg).Style(style.FontSize(12.5), style.TextColor(style.Palette.Danger))
				})
			case p.imgSrc != nil:
				if p.imgW > 0 && p.imgH > 0 {
					ui.Textf("%d × %d px · %s", p.imgW, p.imgH, p.contentType).Style(style.FontSize(11.5), style.TextColor(style.Palette.TextMuted))
				}
				ui.ScrollView().Key("attpv-img-sc").TrackScroll(a.scrollState("attpv-img-sc")).Style(style.Width(style.Fill), style.MaxHeight(520)).Children(func() {
					ui.Column().Style(style.Width(style.Fill), style.Align(style.Center), style.Justify(style.Center), style.Padding(8), style.Radius(8), style.Background(style.Palette.Background)).Children(func() {
						imgSrc := p.imgSrc
						ui.Image(func() ui.ImageSource { return imgSrc }).Style(style.MaxWidth(min(660, a.modalW(720)-52)), style.MaxHeight(480), style.Radius(6))
					})
				})
			case p.parsedEML != nil:
				eml := p.parsedEML
				ui.Column().Style(style.Width(style.Fill), style.Padding(10), style.Radius(8), style.Background(style.Palette.Background), style.BorderWidth(1), style.BorderColor(style.Palette.Border), style.Gap(4)).Children(func() {
					subj := strings.TrimSpace(eml.Subject)
					if subj == "" {
						subj = a.tr("(Kein Betreff)", "(No Subject)")
					}
					ui.Text(subj).Style(style.FontSize(14), style.FontWeight(style.Bold)).Selectable()
					if eml.From != "" {
						ui.Text(a.tr("Von: ", "From: ")+eml.From).Style(style.FontSize(11.5), style.TextColor(style.Palette.TextMuted)).Selectable()
					}
					if len(eml.To) > 0 {
						ui.Text(a.tr("An: ", "To: ")+strings.Join(eml.To, ", ")).Style(style.FontSize(11.5), style.TextColor(style.Palette.TextMuted)).Selectable()
					}
					if !eml.Date.IsZero() {
						ui.Text(formatDateTimeLang(eml.Date.Format(time.RFC3339), a.uiLang())).Style(style.FontSize(11.5), style.TextColor(style.Palette.TextMuted))
					}
					if len(eml.Attachments) > 0 {
						var names []string
						for _, na := range eml.Attachments {
							names = append(names, na.Name)
						}
						ui.Text(a.tr("Enthaltene Anhänge: ", "Nested attachments: ")+strings.Join(names, ", ")).Style(style.FontSize(11.5), style.TextColor(style.Palette.Accent))
					}
				})
				bodyTxt := strings.TrimSpace(eml.BodyText)
				if bodyTxt == "" && strings.TrimSpace(eml.BodyHTML) != "" {
					bodyTxt, _ = htmlMailMarkdown(eml.BodyHTML)
				}
				ui.ScrollView().Key("attpv-eml-sc").TrackScroll(a.scrollState("attpv-eml-sc")).Style(style.Width(style.Fill), style.MaxHeight(380)).Children(func() {
					ui.Column().Style(style.Width(style.Fill), style.Padding(10), style.Radius(8), style.Background(style.Palette.Background), style.BorderWidth(1), style.BorderColor(style.Palette.Border)).Children(func() {
						ui.Text(bodyTxt).Style(style.FontSize(12.5)).Selectable()
					})
				})
			case p.isPDF:
				ui.Column().Style(style.Width(style.Fill), style.Padding(18), style.Radius(8), style.Background(style.Palette.Background), style.BorderWidth(1), style.BorderColor(style.Palette.Border), style.Gap(10), style.Align(style.Center), style.Justify(style.Center)).Children(func() {
					ui.Text(a.tr("PDF-Dokument bereit", "PDF document ready")).Style(style.FontSize(14), style.FontWeight(style.Bold))
					ui.Text(a.tr(
						"Klicke auf „Speichern & Öffnen“, um das PDF im System-Viewer (z. B. macOS Vorschau) anzuzeigen.",
						"Click “Save & Open” to view this PDF in your system viewer (e.g. Preview).",
					)).Style(style.FontSize(12), style.TextColor(style.Palette.TextMuted))
					ui.PrimaryButton(a.tr("In System-Viewer öffnen", "Open in System Viewer")).Key("attpv-pdf-open").OnClick(func() {
						defer a.notifyUI()
						a.DownloadAndOpenAttachment(context.Background(), p.msgID, p.partName, p.filename)
						p.open = false
					})
				})
			case p.csvMarkdown != "":
				ui.ScrollView().Key("attpv-csv-sc").TrackScroll(a.scrollState("attpv-csv-sc")).Style(style.Width(style.Fill), style.MaxHeight(500)).Children(func() {
					ui.Column().Style(style.Width(style.Fill), style.Padding(10), style.Radius(8), style.Background(style.Palette.Background), style.BorderWidth(1), style.BorderColor(style.Palette.Border), style.Gap(6)).Children(func() {
						markdown.View(p.csvMarkdown, &p.mdOpts)
						if p.csvRowsCut || p.truncated {
							ui.Text(a.trf("… Tabellen-Vorschau auf %d Zeilen / 128 KB begrenzt — für vollständige Datei „Speichern & Öffnen“ nutzen.",
								"… table preview capped at %d rows / 128 KB — use “Save & Open” for the full file.", maxCSVPreviewRows)).Style(style.FontSize(11), style.TextColor(style.Palette.Warning))
						}
					})
				})
			default:
				ui.ScrollView().Key("attpv-txt-sc").TrackScroll(a.scrollState("attpv-txt-sc")).Style(style.Width(style.Fill), style.MaxHeight(500)).Children(func() {
					ui.Column().Style(style.Width(style.Fill), style.Padding(10), style.Radius(8), style.Background(style.Palette.Background), style.BorderWidth(1), style.BorderColor(style.Palette.Border), style.Gap(6)).Children(func() {
						ui.Text(p.textContent).Style(style.Font("monospace"), style.FontSize(12)).Selectable()
						if p.truncated && p.mailPart {
							ui.Text(a.tr("… Vorschau nach 128 KB abgeschnitten, „Speichern“ sichert alles.", "… preview truncated at 128 KB, “Save” keeps all of it.")).Style(style.FontSize(11), style.TextColor(style.Palette.Warning))
						} else if p.truncated {
							ui.Text(a.tr("… Vorschau nach 128 KB abgeschnitten — für vollständige Datei „Speichern & Öffnen“ nutzen.",
								"… preview truncated at 128 KB — use “Save & Open” for full file.")).Style(style.FontSize(11), style.TextColor(style.Palette.Warning))
						}
					})
				})
			}
		})
	})
	if !p.open && (p.imgSrc != nil || p.parsedEML != nil || p.textContent != "") {
		p.resetMedia()
	}
}
