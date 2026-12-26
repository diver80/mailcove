package nativeui

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"html"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/diver80/mailcove/internal/mailengine"
)

// ComposeThemePalette passes the active app colors into the desktop WYSIWYG HTML compose surface,
// and whether its format bar shows (Aa).
type ComposeThemePalette struct {
	Bg          string
	Surface     string
	Text        string
	Muted       string
	Border      string
	Accent      string
	Dark        bool
	ToolbarOpen bool
	Snippets    []composeSnippetKey // aliases for ;alias + Tab
	AI          bool                // the AI buttons over selected text, and "/" requests
}

// ComposeEditorHost abstracts the embedded HTML WYSIWYG editor (mygo.WebView on desktop).
type ComposeEditorHost interface {
	Widget() ui.NativeWebView
	Ensure() error
	LoadContent(initialHTML string, pal ComposeThemePalette, lang string) error
	UpdateSignature(sigHTML string)
	UpdateTheme(pal ComposeThemePalette)
	InsertHTML(fragHTML string)
	SetUserHTML(fragHTML string)
	ReadContent(ctx context.Context) (htmlBody string, plainText string, ok bool)
	// AIPassage returns the passage the page marked for the AI (see NotifyComposeInlineAI), and
	// PlaceAI puts HTML in its place, unless the text there has changed.
	AIPassage(ctx context.Context) (p editorPassage, ok bool)
	PlaceAI(ctx context.Context, id int, fragHTML string) bool
	Focus()
	Destroy()
}

// editorPassage is a selected passage of the HTML editor, or a line with a "/" request.
type editorPassage struct {
	ID         int
	HTML, Text string
}

// SetComposeEditorHost wires the desktop HTML WYSIWYG editor into App (nil in headless tests/mobile).
func (a *App) SetComposeEditorHost(h ComposeEditorHost) {
	a.composeEditor = h
}

// composeUsingWYSIWYG reports whether the HTML editor holds the compose text (not Markdown mode).
func (a *App) composeUsingWYSIWYG() bool {
	return a.composeWYSIWYGAvailable() && !a.composeMD
}

func hexOfColor(c s.Color) string {
	return fmt.Sprintf("#%02x%02x%02x", c.R, c.G, c.B)
}

func (a *App) composeThemePalette() ComposeThemePalette {
	// Light/dark heuristic uses current theme colors when initialized.
	pal := ComposeThemePalette{
		Snippets: a.composeSnippetKeys(),
		AI:       a.cfg.Features.Assistant,
		Bg:       "#151821",
		Surface:  "#1e222d",
		Text:     "#e6edf3",
		Muted:    "#9ca3af",
		Border:   "#2f3545",
		Accent:   "#f59e0b",
		Dark:     true,
	}
	if a.uiTheme != nil && a.uiTheme.theme != nil {
		th := a.uiTheme.theme
		pal.Bg = hexOfColor(th.Background)
		pal.Surface = hexOfColor(th.Surface)
		pal.Text = hexOfColor(th.Text)
		pal.Muted = hexOfColor(th.TextMuted)
		pal.Border = hexOfColor(th.Border)
		pal.Accent = hexOfColor(th.Accent)
		lum := int(th.Background.R)*299 + int(th.Background.G)*587 + int(th.Background.B)*114
		pal.Dark = lum < 128000
	}
	pal.ToolbarOpen = a.composeFmtBar
	return pal
}

// composeSignatureBlockHTML converts a plain-text signature into an email-safe Option-D HTML block.
func composeSignatureBlockHTML(sigPlain string) string {
	sigPlain = strings.TrimSpace(strings.ReplaceAll(sigPlain, "\r\n", "\n"))
	if sigPlain == "" {
		return ""
	}
	styled := mailengine.BuildStyledEmailHTML("\n\n-- \n" + sigPlain)
	if styled == "" {
		return `<div data-mdv-sig="1" style="margin-top:20px;padding-left:12px;border-left:3px solid #9d1140;font-size:12.5px;color:#57606a;" class="signature">` +
			strings.ReplaceAll(html.EscapeString(sigPlain), "\n", "<br>") + `</div>`
	}
	// Extract inner signature div produced by BuildStyledEmailHTML so the editor owns one clean block.
	if idx := strings.Index(styled, `<div data-mdv-sig="1" style="margin-top:20px;`); idx >= 0 {
		return strings.TrimSuffix(styled[idx:], `</body></html>`)
	}
	return `<div data-mdv-sig="1" style="margin-top:20px;padding-left:12px;border-left:3px solid #9d1140;font-size:12.5px;color:#57606a;" class="signature">` +
		strings.ReplaceAll(html.EscapeString(sigPlain), "\n", "<br>") + `</div>`
}

func plainBlockToEditableHTML(plain string) string {
	norm := strings.ReplaceAll(strings.TrimSpace(strings.ReplaceAll(plain, "\r\n", "\n")), "\r", "\n")
	if norm == "" {
		return "<p><br></p>"
	}
	paras := strings.Split(norm, "\n\n")
	var b strings.Builder
	for _, p := range paras {
		esc := html.EscapeString(p)
		esc = strings.ReplaceAll(esc, "\n", "<br>")
		b.WriteString(`<p style="margin:0 0 10px 0;">` + esc + `</p>`)
	}
	return b.String()
}

// buildComposeEditorInitialHTML builds editable HTML for new mails, drafts, replies, and forwards,
// blocking remote images by default to prevent tracking pixels from loading.
func buildComposeEditorInitialHTML(topPlain, sigPlain, fwdHeader, fwdHTML string, inlineImgs map[string]mailengine.InlineImage, replyQuotePlain string) string {
	return buildComposeEditorInitialHTMLWithSigOpts(topPlain, composeSignatureBlockHTML(sigPlain), false, fwdHeader, fwdHTML, inlineImgs, replyQuotePlain, true)
}

// buildComposeEditorInitialHTMLWithSig builds editable HTML using an already formatted [data-mdv-sig="1"] block
// and supports placing the signature above or below quoted replies (blocking remote images by default).
func buildComposeEditorInitialHTMLWithSig(topPlain, sigBlockHTML string, sigBelow bool, fwdHeader, fwdHTML string, inlineImgs map[string]mailengine.InlineImage, replyQuotePlain string) string {
	return buildComposeEditorInitialHTMLWithSigOpts(topPlain, sigBlockHTML, sigBelow, fwdHeader, fwdHTML, inlineImgs, replyQuotePlain, true)
}

// buildComposeEditorInitialHTMLWithSigOpts builds editable HTML with explicit remote-image blocking control.
func buildComposeEditorInitialHTMLWithSigOpts(topPlain, sigBlockHTML string, sigBelow bool, fwdHeader, fwdHTML string, inlineImgs map[string]mailengine.InlineImage, replyQuotePlain string, blockRemoteImages bool) string {
	var b strings.Builder
	b.WriteString(`<div data-mdv-user="1">`)
	b.WriteString(plainBlockToEditableHTML(topPlain))
	b.WriteString(`</div>`)

	if !sigBelow && sigBlockHTML != "" {
		b.WriteString(sigBlockHTML)
	}

	if strings.TrimSpace(fwdHTML) != "" {
		if len(fwdHTML) > maxForwardOrigHTML {
			fwdHTML = fwdHTML[:maxForwardOrigHTML]
		}
		b.WriteString(`<div data-mdv-fwd="1" style="margin-top:18px;">`)
		if strings.TrimSpace(fwdHeader) != "" {
			b.WriteString(`<div style="border-top:1px solid #d0d7de;padding-top:10px;margin-bottom:10px;color:#57606a;font-size:12px;">`)
			b.WriteString(strings.ReplaceAll(html.EscapeString(strings.TrimSpace(fwdHeader)), "\n", "<br>"))
			b.WriteString(`</div>`)
		}
		b.WriteString(SanitizeEmailHTML(fwdHTML, inlineImgs, blockRemoteImages))
		b.WriteString(`</div>`)
	} else if strings.TrimSpace(replyQuotePlain) != "" {
		norm := strings.TrimSpace(strings.ReplaceAll(replyQuotePlain, "\r\n", "\n"))
		b.WriteString(`<blockquote data-mdv-quote="1" style="margin:18px 0 0 0;padding:0 0 0 12px;border-left:2px solid #d0d7de;color:#57606a;font-size:13px;">`)
		b.WriteString(strings.ReplaceAll(html.EscapeString(norm), "\n", "<br>"))
		b.WriteString(`</blockquote>`)
	}

	if sigBelow && sigBlockHTML != "" {
		b.WriteString(sigBlockHTML)
	}
	return b.String()
}

// NotifyComposeDirty schedules a debounced read of the HTML editor so composeSnapshot & Draft guards stay fresh.
func (a *App) NotifyComposeDirty() {
	if !a.composeOpen {
		return // e.g. the prewarmed editor page of the hidden spare compose window
	}
	a.composeEditorDirty = true
	a.composeDirtyAt = clockNow()
	a.composeSyncSeq++
	seq := a.composeSyncSeq
	ed := a.composeEditor
	if ed == nil || ed.Widget() == nil {
		return
	}
	go func() {
		time.Sleep(220 * time.Millisecond)
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		htmlOut, textOut, ok := ed.ReadContent(ctx)
		if !ok {
			return
		}
		// The WYSIWYG body is not rendered natively; avoid a full rebuild that would
		// steal focus/caret from the webview or a header input while the user types.
		a.postUI(func() {
			if a.composeSyncSeq != seq {
				return
			}
			a.composeBodyHTML = htmlOut
			a.composeBody = textOut
		})
	}()
}

// NotifyComposeSend triggers sending (with existing 2-step confirmation) when Cmd/Ctrl+Enter is pressed in the HTML editor.
func (a *App) NotifyComposeSend() {
	a.composeSendKey(true)
}

// NotifyComposePasteFiles attaches copied files from Finder/Explorer when pasted inside the compose editor.
func (a *App) NotifyComposePasteFiles() {
	a.pasteClipboardIntoCompose(false)
}

// NotifyComposePastePlain pastes the clipboard as unformatted text (⌘⇧V / ⌥⇧⌘V or the
// toolbar button). The clipboard is read off the UI thread.
func (a *App) NotifyComposePastePlain() {
	ed := a.composeEditor
	if ed == nil || ed.Widget() == nil {
		return
	}
	go func() {
		txt := mygo.Clipboard.ReadText()
		if strings.TrimSpace(txt) == "" {
			a.emitUpdate(func() {
				a.toast(a.tr("Kein Text in der Zwischenablage", "No text in clipboard"), "info")
			})
			return
		}
		frag := plainTextToPasteHTML(txt)
		a.postUI(func() {
			if a.composeEditor != ed {
				return
			}
			ed.InsertHTML(frag)
			a.NotifyComposeDirty()
		})
	}()
}

// plainTextToPasteHTML escapes clipboard text for insertion without any source formatting,
// keeping line breaks.
func plainTextToPasteHTML(txt string) string {
	txt = strings.ReplaceAll(txt, "\r\n", "\n")
	txt = strings.ReplaceAll(txt, "\r", "\n")
	txt = strings.TrimRight(txt, "\n")
	return strings.ReplaceAll(html.EscapeString(txt), "\n", "<br>")
}

// pasteClipboardIntoCompose reads files or images from the system clipboard and attaches them (or inserts image inline).
func (a *App) pasteClipboardIntoCompose(inlineImage bool) {
	if a.readOnly {
		return
	}
	// Snapshot UI-owned state before going off-thread; results are dropped if the compose
	// session changed meanwhile (closed or replaced by another draft).
	sess := a.composeSessionSeq
	ed := a.composeEditor
	inlineOK := inlineImage && a.composeUsingWYSIWYG() && ed != nil && ed.Widget() != nil
	current := func() bool { return a.composeOpen && a.composeSessionSeq == sess }
	go func() {
		files, err := mygo.Clipboard.ReadFiles()
		if err == nil && len(files) > 0 {
			a.emitUpdate(func() {
				if !current() {
					return
				}
				added := 0
				for _, p := range files {
					before := len(a.composeAttachments)
					a.addComposeAttachment(p)
					if len(a.composeAttachments) > before {
						added++
					}
				}
				if added > 0 {
					a.toast(a.trf("%d Datei(en) aus Zwischenablage angehängt", "%d file(s) attached from clipboard", added), "success")
				}
			})
			return
		}
		imgBytes := mygo.Clipboard.ReadImage()
		if len(imgBytes) == 0 {
			a.emitUpdate(func() {
				a.toast(a.tr("Keine Dateien oder Bilder in der Zwischenablage", "No files or images found in clipboard"), "info")
			})
			return
		}
		if inlineOK {
			b64 := base64.StdEncoding.EncodeToString(imgBytes)
			frag := `<img src="data:image/png;base64,` + b64 + `" style="max-width:100%;height:auto;border-radius:6px;margin:4px 0;">`
			a.emitUpdate(func() {
				if !current() || a.composeEditor != ed {
					return
				}
				ed.InsertHTML(frag)
				a.NotifyComposeDirty()
				a.toast(a.tr("Bild aus Zwischenablage eingefügt", "Pasted image from clipboard"), "success")
			})
			return
		}
		tmpFile := filepath.Join(os.TempDir(), fmt.Sprintf("mailcove-clipboard-%d.png", clockNow().UnixNano()))
		if werr := os.WriteFile(tmpFile, imgBytes, 0o600); werr != nil {
			a.emitUpdate(func() {
				a.toast(a.tr("Zwischenablage-Bild nicht speicherbar: ", "Could not save clipboard image: ")+werr.Error(), "error")
			})
			return
		}
		a.emitUpdate(func() {
			if !current() {
				_ = os.Remove(tmpFile)
				return
			}
			a.addComposeAttachment(tmpFile)
			a.toast(a.tr("Bild aus Zwischenablage angehängt", "Image attached from clipboard"), "success")
		})
	}()
}

func newComposeCSPNonce() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return fmt.Sprintf("mdv%d", clockNow().UnixNano())
	}
	return base64.RawURLEncoding.EncodeToString(b[:])
}

// composeEditorDocumentHTML renders the self-contained dark/light-aware WYSIWYG HTML compose UI.
func composeEditorDocumentHTML(initialBodyHTML string, pal ComposeThemePalette, lang string) string {
	de := lang != "en"
	lbl := func(d, e string) string {
		if de {
			return formatShortcuts(d)
		}
		return formatShortcuts(e)
	}
	initJSON, _ := json.Marshal(initialBodyHTML)
	snippetJSON, _ := json.Marshal(append([]composeSnippetKey{}, pal.Snippets...))
	cspNonce := newComposeCSPNonce()

	editorFg := "#1f2328"
	editorBg := pal.Surface
	if pal.Dark {
		editorFg = pal.Text
	} else {
		editorBg = "#ffffff"
	}
	bodyClass := "tb-hidden"
	if pal.ToolbarOpen {
		bodyClass = ""
	}

	return fmt.Sprintf(`<!doctype html>
<html>
<head>
<meta charset="utf-8">
<meta http-equiv="Content-Security-Policy" content="default-src 'none'; img-src data: blob:; style-src 'unsafe-inline'; script-src 'nonce-%s'; connect-src 'none'; font-src 'none'; frame-src 'none'; object-src 'none'; base-uri 'none'; form-action 'none'">
<style>
  :root {
    --bg: %s;
    --surface: %s;
    --text: %s;
    --muted: %s;
    --border: %s;
    --accent: %s;
    --ed-bg: %s;
    --ed-fg: %s;
  }
  * { box-sizing: border-box; }
  html, body {
    margin: 0; padding: 0; height: 100%%; width: 100%%;
    background: var(--bg); color: var(--text);
    font-family: -apple-system, BlinkMacSystemFont, "Segoe UI", Roboto, sans-serif;
    display: flex; flex-direction: column; overflow: hidden;
  }
  .tb {
    display: flex; flex-wrap: wrap; align-items: center; gap: 4px;
    padding: 7px 10px; background: var(--surface);
    border-bottom: 2px solid var(--border);
    box-shadow: 0 2px 6px rgba(0, 0, 0, 0.16);
    user-select: none; position: relative; z-index: 5;
  }
  .tb-sub {
    display: none; flex-wrap: wrap; align-items: center; gap: 5px;
    padding: 6px 10px; background: var(--surface);
    border-bottom: 1px solid var(--border); font-size: 12px;
  }
  .tb-sub.open { display: flex; }
  .sep { width: 1px; height: 18px; background: var(--border); margin: 0 3px; }
  button.btn, select.sel {
    height: 26px; border: 1px solid var(--border); border-radius: 5px;
    background: rgba(127, 127, 127, 0.13); color: var(--text); font-size: 12px;
    padding: 0 8px; cursor: pointer; line-height: 24px;
    transition: border-color 0.12s, background 0.12s, color 0.12s;
  }
  button.btn:hover, select.sel:hover {
    border-color: var(--accent);
    background: rgba(127, 127, 127, 0.24);
  }
  button.btn.active {
    background: var(--bg);
    border-color: var(--accent);
    color: var(--accent);
    box-shadow: 0 0 0 1px var(--accent);
    font-weight: 600;
  }
  button.btn-danger {
    color: #f87171;
    border-color: rgba(248, 113, 113, 0.45);
  }
  button.btn-danger:hover {
    border-color: #f87171;
    background: rgba(248, 113, 113, 0.14);
  }
  input.clr {
    width: 26px; height: 26px; padding: 2px; border: 1px solid var(--border);
    border-radius: 5px; background: rgba(127, 127, 127, 0.13); cursor: pointer;
  }
  input.url-in {
    flex: 1; min-width: 180px; height: 26px; padding: 0 8px;
    border: 1px solid var(--border); border-radius: 5px;
    background: var(--bg); color: var(--text); font-size: 12px;
  }
  #ed-wrap {
    position: relative; flex: 1; display: flex; flex-direction: column;
    min-height: 0; overflow: hidden;
  }
  #editor {
    flex: 1; overflow-y: auto; padding: 12px 14px;
    background: var(--ed-bg); color: var(--ed-fg);
    font-size: 14px; line-height: 1.55; outline: none;
  }
  /* The caret in the accent color: WebKit's default follows the text and goes nearly unseen on
     dark themes, also where pasted or quoted HTML carries its own text color. */
  #editor, #editor * { caret-color: var(--accent) !important; }
  #editor [data-mdv-user="1"] { min-height: 1.6em; }
  #editor p { margin: 0 0 0.75em 0; }
  /* The size menu writes <font size>: show the sizes the sent mail gets (see fontPx below). */
  #editor font[size="1"] { font-size: 11px; } #editor font[size="2"] { font-size: 12px; }
  #editor font[size="3"] { font-size: 14px; } #editor font[size="4"] { font-size: 17px; }
  #editor font[size="5"] { font-size: 20px; } #editor font[size="6"] { font-size: 24px; }
  #editor font[size="7"] { font-size: 30px; }
  #editor p:last-child, #editor [data-mdv-user="1"] > p:last-child { margin-bottom: 0; }
  #editor div:not([data-mdv-user]):not([data-mdv-sig]):not([data-mdv-fwd]) { margin: 0; }
  #editor:focus { box-shadow: inset 0 0 0 1px var(--accent); }
  #editor table { border-collapse: collapse; margin: 8px 0; min-width: 240px; }
  #editor th, #editor td {
    border: 1px solid var(--border); padding: 6px 10px; min-width: 64px;
    vertical-align: top;
  }
  #editor th { background: rgba(127,127,127,0.14); font-weight: 600; text-align: left; }
  #editor blockquote {
    margin: 10px 0; padding: 0 0 0 12px; border-left: 3px solid var(--border);
  }
  #editor hr { border: none; border-top: 1px solid var(--border); margin: 12px 0; }
  #editor a { color: var(--accent); }
  #editor img { max-width: 100%%; height: auto; border-radius: 6px; margin: 4px 0; cursor: pointer; }
  #editor img.mdv-img-sel { outline: 2px solid var(--accent); outline-offset: 2px; }
  #editor [data-mdv-sig="1"], #editor [data-mdv-sig="1"] * { color: var(--muted) !important; }
  #editor [data-mdv-sig="1"] a { color: var(--accent) !important; }
  #editor [data-mdv-sig="1"] { opacity: 0.9; margin-top: 12px; }
  #img-handle {
    display: none; position: absolute; width: 12px; height: 12px;
    background: var(--accent); border: 2px solid var(--bg); border-radius: 3px;
    cursor: nwse-resize; z-index: 20; box-shadow: 0 1px 4px rgba(0, 0, 0, 0.35);
  }
  #img-handle.open { display: block; }
  /* Aa hides the format bar; selecting text shows the floating bar instead. */
  body.tb-hidden #toolbar { display: none; }
  #editor code {
    background: rgba(127, 127, 127, 0.15); padding: 1px 4px; border-radius: 4px;
    font-family: ui-monospace, Menlo, monospace; font-size: 12.5px;
  }
  #float-tb {
    display: none; position: fixed; z-index: 30; gap: 2px; padding: 3px;
    background: var(--surface); border: 1px solid var(--border); border-radius: 8px;
    box-shadow: 0 6px 18px rgba(0, 0, 0, 0.28); user-select: none;
  }
  #float-tb.open { display: flex; }
  #float-tb button {
    min-width: 28px; height: 26px; padding: 0 7px; border: none; border-radius: 5px;
    background: transparent; color: var(--text); font-size: 12.5px; cursor: pointer;
  }
  #float-ai { display: none; margin-left: 2px; padding-left: 4px; border-left: 1px solid var(--border); }
  #float-tb.ai #float-ai { display: flex; }
  #float-tb button:hover { background: rgba(127, 127, 127, 0.2); color: var(--accent); }
</style>
</head>
<body class="%s">
  <div class="tb" id="toolbar">
    <button class="btn" id="btn-undo" data-cmd="undo" title="%s">↶</button>
    <button class="btn" id="btn-redo" data-cmd="redo" title="%s">↷</button>
    <span class="sep"></span>
    <select class="sel" id="blk" title="%s">
      <option value="P">%s</option>
      <option value="H1">%s 1</option>
      <option value="H2">%s 2</option>
      <option value="H3">%s 3</option>
      <option value="BLOCKQUOTE">%s</option>
      <option value="PRE">Code</option>
    </select>
    <select class="sel" id="fsize" title="%s">
      <option value="2">%s</option>
      <option value="3" selected>%s</option>
      <option value="4">%s</option>
      <option value="5">%s</option>
    </select>
    <span class="sep"></span>
    <button class="btn" data-cmd="bold" title="%s"><b>B</b></button>
    <button class="btn" data-cmd="italic" title="%s"><i>I</i></button>
    <button class="btn" data-cmd="underline" title="%s"><u>U</u></button>
    <button class="btn" data-cmd="strikeThrough" title="%s"><s>S</s></button>
    <input class="clr" type="color" id="fg" value="%s" title="%s">
    <input class="clr" type="color" id="bg" value="%s" title="%s">
    <button class="btn" data-cmd="removeFormat" title="%s">T<sub>x</sub></button>
    <button class="btn" id="btn-paste-plain" title="%s">📋 T</button>
    <span class="sep"></span>
    <button class="btn" data-cmd="insertUnorderedList" title="%s">• %s</button>
    <button class="btn" data-cmd="insertOrderedList" title="%s">1. %s</button>
    <button class="btn" data-cmd="outdent" title="%s">⇤</button>
    <button class="btn" data-cmd="indent" title="%s">⇥</button>
    <button class="btn" data-cmd="justifyLeft" title="%s">≡L</button>
    <button class="btn" data-cmd="justifyCenter" title="%s">≡M</button>
    <button class="btn" data-cmd="justifyRight" title="%s">≡R</button>
    <span class="sep"></span>
    <button class="btn" id="btn-link" title="%s">🔗 Link</button>
    <button class="btn" id="btn-img" title="%s">🖼 %s</button>
    <button class="btn" id="btn-tbl" title="%s">▦ %s</button>
    <button class="btn" id="btn-hr" data-cmd="insertHorizontalRule" title="%s">―</button>
    <input type="file" id="img-pick" accept="image/*" style="display:none">
  </div>

  <div class="tb-sub" id="link-bar">
    <span>URL:</span>
    <input class="url-in" id="link-url" placeholder="https://…">
    <button class="btn" id="link-ok">%s</button>
    <button class="btn" id="link-unlink">%s</button>
    <button class="btn" id="link-cancel">✕</button>
  </div>

  <div class="tb-sub" id="tbl-bar">
    <span>%s:</span>
    <button class="btn" id="tbl-r-add">+ %s</button>
    <button class="btn" id="tbl-r-del">- %s</button>
    <button class="btn" id="tbl-c-add">+ %s</button>
    <button class="btn" id="tbl-c-del">- %s</button>
    <button class="btn btn-danger" id="tbl-del">%s</button>
  </div>

  <div class="tb-sub" id="img-bar">
    <span>%s:</span>
    <button class="btn" data-img-pct="25">25%%</button>
    <button class="btn" data-img-pct="50">50%%</button>
    <button class="btn" data-img-pct="75">75%%</button>
    <button class="btn" data-img-pct="100">100%%</button>
    <button class="btn" id="img-smaller" title="%s">−</button>
    <button class="btn" id="img-larger" title="%s">+</button>
    <span id="img-dim" style="color:var(--muted);font-variant-numeric:tabular-nums;"></span>
    <button class="btn btn-danger" id="img-del">🗑 %s</button>
  </div>

  <div id="float-tb" role="toolbar">
    <button data-fcmd="bold" title="%s"><b>B</b></button>
    <button data-fcmd="italic" title="%s"><i>I</i></button>
    <button data-fcmd="code" title="%s">&lt;/&gt;</button>
    <button data-fcmd="link" title="%s">🔗</button>
    <span id="float-ai">%s</span>
  </div>

  <div id="ed-wrap">
    <div id="editor" contenteditable="true" spellcheck="true"></div>
    <div id="img-handle" aria-hidden="true"></div>
  </div>

<script nonce="%s">
(function() {
  const edWrap = document.getElementById('ed-wrap');
  const ed = document.getElementById('editor');
  const linkBar = document.getElementById('link-bar');
  const linkURL = document.getElementById('link-url');
  const tblBar = document.getElementById('tbl-bar');
  const imgBar = document.getElementById('img-bar');
  const imgDim = document.getElementById('img-dim');
  const imgHandle = document.getElementById('img-handle');
  const imgPick = document.getElementById('img-pick');
  const floatTb = document.getElementById('float-tb');
  const statefulCmds = new Set([
    'bold', 'italic', 'underline', 'strikeThrough',
    'insertUnorderedList', 'insertOrderedList',
    'justifyLeft', 'justifyCenter', 'justifyRight'
  ]);
  let savedRange = null;
  let selImg = null;
  let seq = 0;

  let snippets = %s;
  let aiOn = %t;
  let aiSeq = 0;
  const aiPassages = new Map(); // passages the AI is working on, by id
  ed.innerHTML = %s;
  try { document.execCommand('defaultParagraphSeparator', false, 'p'); } catch (_) {}

  function ensureParagraphInUserBox() {
    normalizeUserDivsPreservingSelection();
  }

  function normalizeUserDivsPreservingSelection() {
    const host = ed.querySelector('[data-mdv-user="1"]') || ed;
    const divs = Array.from(host.childNodes).filter((node) =>
      node.nodeType === 1 && node.tagName === 'DIV' &&
      !node.hasAttribute('data-mdv-user') && !node.hasAttribute('data-mdv-sig') && !node.hasAttribute('data-mdv-fwd')
    );
    if (divs.length === 0) return;
    const sel = window.getSelection();
    let aNode = sel && sel.rangeCount > 0 ? sel.anchorNode : null;
    let aOff = sel && sel.rangeCount > 0 ? sel.anchorOffset : 0;
    let fNode = sel && sel.rangeCount > 0 ? sel.focusNode : null;
    let fOff = sel && sel.rangeCount > 0 ? sel.focusOffset : 0;
    const mapped = new Map();
    divs.forEach((div) => {
      const p = document.createElement('p');
      while (div.firstChild) p.appendChild(div.firstChild);
      if (!p.firstChild) p.innerHTML = '<br>';
      div.replaceWith(p);
      mapped.set(div, p);
    });
    if (sel && aNode) {
      if (mapped.has(aNode)) aNode = mapped.get(aNode);
      if (mapped.has(fNode)) fNode = mapped.get(fNode);
      try {
        if (sel.setBaseAndExtent && fNode) {
          sel.setBaseAndExtent(aNode, Math.min(aOff, aNode.nodeType === 3 ? aNode.length : aNode.childNodes.length), fNode, Math.min(fOff, fNode.nodeType === 3 ? fNode.length : fNode.childNodes.length));
        } else {
          const nr = document.createRange();
          nr.setStart(aNode, Math.min(aOff, aNode.nodeType === 3 ? aNode.length : aNode.childNodes.length));
          nr.collapse(true);
          sel.removeAllRanges();
          sel.addRange(nr);
        }
      } catch (_) {}
    }
  }

  function clampSelectionBeforeSig() {
    const sig = ed.querySelector('[data-mdv-sig="1"]');
    const sel = window.getSelection();
    if (!sig || !sel || sel.rangeCount === 0) return false;
    const r = sel.getRangeAt(0);
    if (!r.intersectsNode || !r.intersectsNode(sig)) return false;
    const userBox = ed.querySelector('[data-mdv-user="1"]');
    const endLimit = document.createRange();
    if (userBox && (userBox.compareDocumentPosition(sig) & Node.DOCUMENT_POSITION_FOLLOWING)) {
      endLimit.selectNodeContents(userBox);
      endLimit.collapse(false);
    } else {
      endLimit.setStartBefore(sig);
      endLimit.collapse(true);
    }
    const clamped = r.cloneRange();
    // If start is already at or after the signature, collapse caret safely before signature.
    if (clamped.compareBoundaryPoints(Range.START_TO_START, endLimit) >= 0) {
      sel.removeAllRanges();
      sel.addRange(endLimit);
      return true;
    }
    if (clamped.compareBoundaryPoints(Range.END_TO_START, endLimit) > 0) {
      clamped.setEnd(endLimit.startContainer, endLimit.startOffset);
    }
    sel.removeAllRanges();
    sel.addRange(clamped);
    return clamped.collapsed;
  }

  function ensureTrailingBRSentinel() {
    const sel = window.getSelection();
    if (!sel || sel.rangeCount === 0 || !sel.isCollapsed) return;
    const r = sel.getRangeAt(0);
    let container = r.startContainer;
    let off = r.startOffset;
    if (container.nodeType !== 1) return;
    const prev = off > 0 ? container.childNodes[off - 1] : null;
    const next = off < container.childNodes.length ? container.childNodes[off] : null;
    if (prev && prev.nodeType === 1 && prev.tagName === 'BR' && !next && /^(P|DIV|LI|BLOCKQUOTE|TD|TH)$/i.test(container.tagName)) {
      const sentinel = document.createElement('br');
      prev.after(sentinel);
      const nr = document.createRange();
      nr.setStartAfter(prev);
      nr.collapse(true);
      sel.removeAllRanges();
      sel.addRange(nr);
    }
  }

  function insertSoftLineBreak() {
    clampSelectionBeforeSig();
    const sel = window.getSelection();
    if (!sel || sel.rangeCount === 0) return;
    if (document.execCommand && document.execCommand('insertLineBreak', false, null)) {
      ensureTrailingBRSentinel();
      notify('mdv:dirty');
      return;
    }
    const range = sel.getRangeAt(0);
    range.deleteContents();
    const br = document.createElement('br');
    range.insertNode(br);
    const next = br.nextSibling;
    const block = br.parentElement;
    // In WebKit/Blink, a single trailing <br> at the end of a <p> doesn't create a visible new line
    // until a sentinel <br> follows it.
    if (!next && block && /^(P|DIV|LI|BLOCKQUOTE|TD|TH)$/i.test(block.tagName)) {
      const sentinel = document.createElement('br');
      br.after(sentinel);
    }
    const nr = document.createRange();
    nr.setStartAfter(br);
    nr.collapse(true);
    sel.removeAllRanges();
    sel.addRange(nr);
    notify('mdv:dirty');
  }

  function protectSignatures() {
    ed.querySelectorAll('[data-mdv-sig="1"]').forEach((sig) => {
      sig.setAttribute('contenteditable', 'false');
      if (!sig.previousElementSibling && sig === ed.firstElementChild) {
        const p = document.createElement('p');
        p.innerHTML = '<br>';
        sig.before(p);
      }
    });
  }
  protectSignatures();
  ensureParagraphInUserBox();

  function notify(prefix) {
    seq++;
    document.title = prefix + ':' + seq;
  }

  function isInsideSig(node) {
    if (!node) return false;
    const el = node.nodeType === 1 ? node : node.parentElement;
    return !!(el && el.closest('[data-mdv-sig="1"]'));
  }

  function hasValidEditableSel() {
    const sel = window.getSelection();
    if (!sel || sel.rangeCount === 0) return false;
    const r = sel.getRangeAt(0);
    return ed.contains(r.startContainer) && !isInsideSig(r.startContainer);
  }

  function ensureUserBox() {
    let userBox = ed.querySelector('[data-mdv-user="1"]');
    if (!userBox) {
      userBox = document.createElement('div');
      userBox.setAttribute('data-mdv-user', '1');
      userBox.innerHTML = '<p><br></p>';
      ed.insertBefore(userBox, ed.firstChild);
    } else if (!userBox.firstChild) {
      userBox.innerHTML = '<p><br></p>';
    }
    return userBox;
  }

  function placeCaretInUserBox(toEnd) {
    const userBox = ensureUserBox();
    const sel = window.getSelection();
    if (!sel) return;
    const target = toEnd ? (userBox.lastElementChild || userBox) : (userBox.firstElementChild || userBox);
    const rng = document.createRange();
    rng.selectNodeContents(target);
    rng.collapse(!toEnd);
    sel.removeAllRanges();
    sel.addRange(rng);
    savedRange = rng.cloneRange();
  }

  function saveSel() {
    if (hasValidEditableSel()) {
      savedRange = window.getSelection().getRangeAt(0).cloneRange();
    }
  }
  function restoreSel() {
    if (!savedRange || !savedRange.startContainer || !savedRange.startContainer.isConnected ||
        !ed.contains(savedRange.startContainer) || isInsideSig(savedRange.startContainer)) {
      ed.focus();
      placeCaretInUserBox(true);
      return;
    }
    ed.focus();
    const sel = window.getSelection();
    sel.removeAllRanges();
    sel.addRange(savedRange);
  }

  function activeAnchor() {
    const sel = window.getSelection();
    if (!sel || !sel.anchorNode) return null;
    let n = sel.anchorNode.nodeType === 1 ? sel.anchorNode : sel.anchorNode.parentElement;
    while (n && n !== ed) {
      if (n.tagName === 'A') return n;
      n = n.parentElement;
    }
    return null;
  }

  function updateFormatStates() {
    document.querySelectorAll('#toolbar [data-cmd]').forEach((btn) => {
      const cmd = btn.dataset.cmd;
      if (!statefulCmds.has(cmd)) return;
      let on = false;
      try { on = document.queryCommandState(cmd); } catch (_) {}
      btn.classList.toggle('active', !!on);
    });
    const a = activeAnchor();
    document.getElementById('btn-link').classList.toggle('active', !!a);
    let blkVal = '';
    try { blkVal = String(document.queryCommandValue('formatBlock') || '').replace(/[<>]/g, '').toUpperCase(); } catch (_) {}
    const blkSel = document.getElementById('blk');
    if (blkSel) {
      const opts = Array.from(blkSel.options).map((o) => o.value);
      blkSel.value = opts.includes(blkVal) ? blkVal : 'P';
    }
  }

  function clearImageSelection() {
    if (selImg) {
      selImg.classList.remove('mdv-img-sel');
      selImg = null;
    }
    imgBar.classList.remove('open');
    imgHandle.classList.remove('open');
    imgDim.textContent = '';
  }

  function positionImgHandle() {
    if (!selImg || !ed.contains(selImg)) {
      clearImageSelection();
      return;
    }
    const r = selImg.getBoundingClientRect();
    const wr = edWrap.getBoundingClientRect();
    imgDim.textContent = Math.round(r.width) + ' × ' + Math.round(r.height) + ' px';
    if (r.width <= 0 || r.bottom < wr.top || r.top > wr.bottom) {
      imgHandle.classList.remove('open');
      return;
    }
    imgHandle.style.left = Math.round(r.right - wr.left - 6) + 'px';
    imgHandle.style.top = Math.round(r.bottom - wr.top - 6) + 'px';
    imgHandle.classList.add('open');
  }

  function selectImage(img) {
    if (!img || img.closest('[data-mdv-sig="1"]')) return;
    if (selImg && selImg !== img) selImg.classList.remove('mdv-img-sel');
    selImg = img;
    selImg.classList.add('mdv-img-sel');
    imgBar.classList.add('open');
    positionImgHandle();
  }

  function deleteSelectedImage() {
    if (!selImg) return;
    const img = selImg;
    clearImageSelection();
    img.remove();
    ed.focus();
    notify('mdv:dirty');
  }

  function hideFloatTb() {
    floatTb.classList.remove('open');
  }
  // The floating bar over selected text: bold, italic, code and link without the format bar.
  function updateFloatTb() {
    const sel = window.getSelection();
    if (selImg || !sel || sel.rangeCount === 0 || sel.isCollapsed || !hasValidEditableSel() || document.activeElement !== ed) {
      hideFloatTb();
      return;
    }
    const r = sel.getRangeAt(0).getBoundingClientRect();
    if (!r || (r.width === 0 && r.height === 0)) {
      hideFloatTb();
      return;
    }
    floatTb.classList.toggle('ai', aiOn && inUserText(sel.getRangeAt(0)) && !splitsTable(sel.getRangeAt(0)));
    floatTb.classList.add('open');
    const w = floatTb.offsetWidth, h = floatTb.offsetHeight;
    const left = Math.max(6, Math.min(window.innerWidth - w - 6, r.left + r.width / 2 - w / 2));
    let top = r.top - h - 8;
    if (top < 4) top = r.bottom + 8;
    floatTb.style.left = Math.round(left) + 'px';
    floatTb.style.top = Math.round(top) + 'px';
  }
  function wrapSelectionCode() {
    const sel = window.getSelection();
    if (!sel || sel.rangeCount === 0 || sel.isCollapsed) return;
    const esc = sel.toString().replace(/&/g, '&amp;').replace(/</g, '&lt;').replace(/>/g, '&gt;');
    document.execCommand('insertHTML', false, '<code style="background:rgba(127,127,127,0.15);padding:1px 4px;border-radius:4px;font-family:ui-monospace,Menlo,monospace;font-size:12.5px;">' + esc + '</code>');
  }
  // Passages for the AI: only the user's own text, never the signature, a quote or a forwarded mail.
  function inUserText(r) {
    const box = ed.querySelector('[data-mdv-user="1"]') || ed;
    const other = '[data-mdv-sig="1"],[data-mdv-quote="1"],[data-mdv-fwd="1"]';
    if (!box.contains(r.startContainer) || !box.contains(r.endContainer)) return false;
    return !Array.from(box.querySelectorAll(other)).some((el) => r.intersectsNode(el));
  }
  const elementOf = (n) => n.nodeType === 1 ? n : n.parentElement;
  // Text across the cells of a table cannot be put back as one passage.
  function splitsTable(r) {
    const a = elementOf(r.startContainer), b = elementOf(r.endContainer);
    return (a && a.closest('td,th')) !== (b && b.closest('td,th'));
  }
  // A selection of all of a link's or a bold word's text means the element, too.
  function takeWhole(r) {
    let el = elementOf(r.commonAncestorContainer);
    while (el && el !== ed && /^(A|B|STRONG|I|EM|U|S|SPAN|CODE|FONT|SUB|SUP|MARK)$/.test(el.tagName) && r.toString() === el.textContent) {
      const up = el.parentElement;
      r.setStartBefore(el);
      r.setEndAfter(el);
      el = up;
    }
  }
  function askAI(op, r) {
    r = r.cloneRange();
    takeWhole(r);
    const tmp = document.createElement('div');
    tmp.appendChild(r.cloneContents());
    aiPassages.set(++aiSeq, { id: aiSeq, range: r, text: r.toString(), html: tmp.innerHTML });
    if (aiPassages.size > 20) aiPassages.delete(aiPassages.keys().next().value);
    // Nothing inserted meanwhile may replace the passage by accident.
    const sel = window.getSelection();
    if (sel.rangeCount) sel.collapseToEnd();
    notify('mdv:ai:' + op);
  }
  document.querySelectorAll('#float-ai [data-ai]').forEach((btn) => {
    btn.addEventListener('click', () => {
      const sel = window.getSelection();
      if (!sel || sel.rangeCount === 0 || sel.isCollapsed || !inUserText(sel.getRangeAt(0)) || splitsTable(sel.getRangeAt(0))) return;
      hideFloatTb();
      askAI(btn.dataset.ai, sel.getRangeAt(0));
    });
  });
  // "/" and what to write, alone in its line, then Tab.
  function slashRequest() {
    const sel = window.getSelection();
    if (!aiOn || !sel || !sel.isCollapsed || !sel.anchorNode || !inUserText(sel.getRangeAt(0))) return false;
    const el = sel.anchorNode.nodeType === 1 ? sel.anchorNode : sel.anchorNode.parentElement;
    const block = el && el.closest('p,li,div,blockquote,h1,h2,h3');
    if (!block || block.closest('td,th') || block === ed || !ed.contains(block) || block.hasAttribute('data-mdv-user') || block.querySelector('img,table,br,ul,ol,li,p,div,blockquote')) return false;
    if (!/^\s*\/\s*[^\s\/]\s*\S/.test(block.textContent)) return false;
    const r = document.createRange();
    r.selectNodeContents(block);
    askAI('prompt', r);
    return true;
  }
  window.__mdvAIPassage = () => {
    const p = aiPassages.get(aiSeq);
    return p ? { id: p.id, html: p.html, text: p.text } : null;
  };
  window.__mdvPlaceAI = function(id, frag) {
    const p = aiPassages.get(id);
    aiPassages.delete(id);
    if (!p || !p.range.startContainer.isConnected || !p.range.endContainer.isConnected || p.range.toString() !== p.text || !inUserText(p.range)) return false;
    ed.focus();
    const sel = window.getSelection();
    // Who writes on elsewhere keeps the caret there.
    const now = sel.rangeCount ? sel.getRangeAt(0) : null;
    const elsewhere = now && ed.contains(now.startContainer) && ed.contains(now.endContainer) &&
      (now.compareBoundaryPoints(Range.START_TO_END, p.range) < 0 || now.compareBoundaryPoints(Range.END_TO_START, p.range) > 0) ? now.cloneRange() : null;
    sel.removeAllRanges();
    sel.addRange(p.range);
    let done = false;
    try { done = document.execCommand('insertHTML', false, frag); } catch (_) {}
    if (elsewhere && elsewhere.startContainer.isConnected && elsewhere.endContainer.isConnected) {
      sel.removeAllRanges();
      sel.addRange(elsewhere);
    }
    if (!done) return false;
    saveSel();
    notify('mdv:dirty');
    return true;
  };

  floatTb.addEventListener('mousedown', (e) => e.preventDefault());
  floatTb.querySelectorAll('[data-fcmd]').forEach((btn) => {
    btn.addEventListener('click', () => {
      const cmd = btn.dataset.fcmd;
      if (cmd === 'link') {
        hideFloatTb();
        document.getElementById('btn-link').click();
        return;
      }
      ed.focus();
      if (cmd === 'code') {
        wrapSelectionCode();
      } else {
        document.execCommand(cmd, false, null);
      }
      updateFormatStates();
      notify('mdv:dirty');
      updateFloatTb();
    });
  });

  document.getElementById('toolbar').addEventListener('mousedown', (e) => {
    if (e.target.tagName !== 'SELECT' && e.target.tagName !== 'INPUT') {
      e.preventDefault();
    }
  });
  tblBar.addEventListener('mousedown', (e) => e.preventDefault());
  imgBar.addEventListener('mousedown', (e) => e.preventDefault());

  document.querySelectorAll('[data-cmd]').forEach((btn) => {
    btn.addEventListener('click', () => {
      ed.focus();
      document.execCommand(btn.dataset.cmd, false, null);
      updateFormatStates();
      notify('mdv:dirty');
    });
  });

  document.getElementById('blk').addEventListener('change', (e) => {
    ed.focus();
    document.execCommand('formatBlock', false, '<' + e.target.value + '>');
    updateFormatStates();
    notify('mdv:dirty');
  });
  document.getElementById('fsize').addEventListener('change', (e) => {
    ed.focus();
    document.execCommand('fontSize', false, e.target.value);
    notify('mdv:dirty');
  });
  document.getElementById('fg').addEventListener('input', (e) => {
    ed.focus();
    document.execCommand('foreColor', false, e.target.value);
    notify('mdv:dirty');
  });
  document.getElementById('bg').addEventListener('input', (e) => {
    ed.focus();
    document.execCommand('hiliteColor', false, e.target.value);
    notify('mdv:dirty');
  });

  document.getElementById('btn-link').addEventListener('click', () => {
    saveSel();
    const curA = activeAnchor();
    linkBar.classList.toggle('open');
    if (linkBar.classList.contains('open')) {
      linkURL.value = (curA && curA.getAttribute('href')) || 'https://';
      linkURL.focus();
      linkURL.select();
    }
  });
  document.getElementById('link-ok').addEventListener('click', () => {
    let u = linkURL.value.trim();
    if (u && !/^https?:\/\//i.test(u) && !/^mailto:/i.test(u)) u = 'https://' + u;
    linkBar.classList.remove('open');
    restoreSel();
    if (u) document.execCommand('createLink', false, u);
    updateFormatStates();
    notify('mdv:dirty');
  });
  document.getElementById('link-unlink').addEventListener('click', () => {
    linkBar.classList.remove('open');
    restoreSel();
    document.execCommand('unlink', false, null);
    updateFormatStates();
    notify('mdv:dirty');
  });
  document.getElementById('link-cancel').addEventListener('click', () => {
    linkBar.classList.remove('open');
    ed.focus();
  });

  function insertImageBlob(file) {
    const reader = new FileReader();
    reader.onload = () => {
      restoreSel();
      const img = document.createElement('img');
      img.src = String(reader.result || '');
      img.style.maxWidth = '100%%';
      img.style.height = 'auto';
      img.style.borderRadius = '6px';
      img.style.margin = '4px 0';
      document.execCommand('insertHTML', false, img.outerHTML);
      notify('mdv:dirty');
    };
    reader.readAsDataURL(file);
  }
  document.getElementById('btn-img').addEventListener('click', () => {
    saveSel();
    imgPick.value = '';
    imgPick.click();
  });
  imgPick.addEventListener('change', () => {
    if (imgPick.files && imgPick.files[0]) insertImageBlob(imgPick.files[0]);
  });

  ed.addEventListener('click', (e) => {
    if (e.target && e.target.tagName === 'IMG' && !e.target.closest('[data-mdv-sig="1"]')) {
      e.preventDefault();
      ed.focus();
      selectImage(e.target);
      return;
    }
    clearImageSelection();
    if (isInsideSig(e.target) || !hasValidEditableSel()) {
      placeCaretInUserBox(true);
    }
    saveSel();
  });
  ed.addEventListener('keyup', saveSel);
  ed.addEventListener('mouseup', saveSel);
  ed.addEventListener('blur', saveSel);
  ed.addEventListener('scroll', () => { positionImgHandle(); updateFloatTb(); });
  window.addEventListener('resize', () => { positionImgHandle(); updateFloatTb(); });

  imgBar.querySelectorAll('[data-img-pct]').forEach((btn) => {
    btn.addEventListener('click', () => {
      if (!selImg) return;
      selImg.style.width = btn.dataset.imgPct + '%%';
      selImg.style.height = 'auto';
      selImg.removeAttribute('width');
      positionImgHandle();
      notify('mdv:dirty');
    });
  });
  function nudgeImageWidth(delta) {
    if (!selImg) return;
    const curW = Math.round(selImg.getBoundingClientRect().width || selImg.naturalWidth || 200);
    const maxW = Math.max(80, ed.clientWidth - 28);
    const nextW = Math.max(40, Math.min(maxW, curW + delta));
    selImg.style.width = nextW + 'px';
    selImg.style.height = 'auto';
    selImg.setAttribute('width', String(nextW));
    positionImgHandle();
    notify('mdv:dirty');
  }
  document.getElementById('img-smaller').addEventListener('click', () => nudgeImageWidth(-50));
  document.getElementById('img-larger').addEventListener('click', () => nudgeImageWidth(50));
  document.getElementById('img-del').addEventListener('click', deleteSelectedImage);

  imgHandle.addEventListener('mousedown', (e) => {
    if (!selImg) return;
    e.preventDefault();
    e.stopPropagation();
    const startX = e.clientX;
    const startW = selImg.getBoundingClientRect().width || selImg.naturalWidth || 200;
    const maxW = Math.max(80, ed.clientWidth - 28);
    const onMove = (ev) => {
      if (!selImg) return;
      const nextW = Math.max(40, Math.min(maxW, Math.round(startW + (ev.clientX - startX))));
      selImg.style.width = nextW + 'px';
      selImg.style.height = 'auto';
      selImg.setAttribute('width', String(nextW));
      positionImgHandle();
    };
    const onUp = () => {
      document.removeEventListener('mousemove', onMove);
      document.removeEventListener('mouseup', onUp);
      notify('mdv:dirty');
    };
    document.addEventListener('mousemove', onMove);
    document.addEventListener('mouseup', onUp);
  });

  function sanitizePastedHTML(raw) {
    const parsed = new DOMParser().parseFromString(String(raw || ''), 'text/html');
    const tmp = parsed && parsed.body ? parsed.body : document.createElement('div');
    tmp.querySelectorAll('script,style,meta,link,title,xml,iframe,object,embed,svg,math,form,input,button,textarea,select,base,template,noscript').forEach((n) => n.remove());
    const safeUrl = (val, isImg) => {
      const s = String(val || '').replace(/[\u0000-\u001F\s]+/g, '').toLowerCase();
      if (!s) return false;
      if (s.startsWith('http://') || s.startsWith('https://') || s.startsWith('mailto:') || s.startsWith('#')) return true;
      if (isImg && s.startsWith('data:image/') && !s.startsWith('data:image/svg')) return true;
      return false;
    };
    tmp.querySelectorAll('*').forEach((el) => {
      for (const attr of Array.from(el.attributes)) {
        const name = attr.name.toLowerCase();
        if (name.startsWith('on') || name.startsWith('data-mdv-') || name === 'class' || name === 'color' || name === 'face' || name === 'srcdoc' || name === 'formaction' || name === 'contenteditable') {
          el.removeAttribute(attr.name);
          continue;
        }
        if (name === 'href' || name === 'src' || name === 'xlink:href' || name === 'action') {
          if (!safeUrl(attr.value, el.tagName === 'IMG' && name === 'src')) {
            el.removeAttribute(attr.name);
          }
        }
      }
      if (el.tagName === 'FONT') {
        el.removeAttribute('size');
      }
      if (el.style) {
        // Keep structure and emphasis (bold, lists, tables, links), but drop the source's
        // typography so pasted text matches the rest of the mail.
        el.style.background = '';
        el.style.backgroundColor = '';
        el.style.color = '';
        el.style.fontFamily = '';
        el.style.fontSize = '';
        el.style.lineHeight = '';
        el.style.letterSpacing = '';
        el.style.wordSpacing = '';
        el.style.textIndent = '';
        el.style.margin = '';
        el.style.whiteSpace = '';
      }
      if (!el.getAttribute('style')) el.removeAttribute('style');
    });
    return tmp.innerHTML;
  }

  function makeTableHTML(rows, cols) {
    let h = '<table><thead><tr>';
    for (let c = 0; c < cols; c++) h += '<th>%s ' + (c + 1) + '</th>';
    h += '</tr></thead><tbody>';
    for (let r = 0; r < rows - 1; r++) {
      h += '<tr>';
      for (let c = 0; c < cols; c++) h += '<td><br></td>';
      h += '</tr>';
    }
    return h + '</tbody></table><p><br></p>';
  }
  document.getElementById('btn-tbl').addEventListener('click', () => {
    ed.focus();
    document.execCommand('insertHTML', false, makeTableHTML(3, 3));
    updateTblBar();
    notify('mdv:dirty');
  });

  function activeCell() {
    const sel = window.getSelection();
    if (!sel || !sel.anchorNode) return null;
    let n = sel.anchorNode.nodeType === 1 ? sel.anchorNode : sel.anchorNode.parentElement;
    while (n && n !== ed) {
      if (n.tagName === 'TD' || n.tagName === 'TH') return n;
      n = n.parentElement;
    }
    return null;
  }
  function updateTblBar() {
    tblBar.classList.toggle('open', !!activeCell());
  }
  document.addEventListener('selectionchange', () => {
    if (ed.contains(document.activeElement) || document.activeElement === ed) {
      saveSel();
      const sel = window.getSelection();
      if (selImg && sel && sel.rangeCount > 0) {
        const r = sel.getRangeAt(0);
        if (!r.intersectsNode || !r.intersectsNode(selImg)) {
          clearImageSelection();
        }
      }
      updateTblBar();
      updateFormatStates();
      updateFloatTb();
    } else {
      hideFloatTb();
    }
  });
  document.getElementById('tbl-r-add').addEventListener('click', () => {
    const cell = activeCell(); if (!cell) return;
    const tr = cell.parentElement;
    const tbl = tr.closest('table');
    const nr = document.createElement('tr');
    for (let i = 0; i < tr.cells.length; i++) {
      const td = document.createElement('td'); td.innerHTML = '<br>'; nr.appendChild(td);
    }
    tr.after(nr);
    notify('mdv:dirty');
  });
  document.getElementById('tbl-r-del').addEventListener('click', () => {
    const cell = activeCell(); if (!cell) return;
    const tr = cell.parentElement;
    const tbl = tr.closest('table');
    if (tbl.rows.length <= 1) tbl.remove(); else tr.remove();
    updateTblBar();
    notify('mdv:dirty');
  });
  document.getElementById('tbl-c-add').addEventListener('click', () => {
    const cell = activeCell(); if (!cell) return;
    const idx = cell.cellIndex;
    const tbl = cell.closest('table');
    Array.from(tbl.rows).forEach((r) => {
      const tag = (r.cells[idx] && r.cells[idx].tagName === 'TH') ? 'th' : 'td';
      const nc = document.createElement(tag);
      nc.innerHTML = tag === 'th' ? '%s' : '<br>';
      if (r.cells[idx]) r.cells[idx].after(nc); else r.appendChild(nc);
    });
    notify('mdv:dirty');
  });
  document.getElementById('tbl-c-del').addEventListener('click', () => {
    const cell = activeCell(); if (!cell) return;
    const idx = cell.cellIndex;
    const tbl = cell.closest('table');
    Array.from(tbl.rows).forEach((r) => { if (r.cells[idx]) r.cells[idx].remove(); });
    if (!tbl.rows.length || !tbl.rows[0].cells.length) tbl.remove();
    updateTblBar();
    notify('mdv:dirty');
  });
  document.getElementById('tbl-del').addEventListener('click', () => {
    const cell = activeCell(); if (!cell) return;
    cell.closest('table').remove();
    updateTblBar();
    notify('mdv:dirty');
  });

  // ;alias and Tab: the same rules as matchComposeSnippet and snippetBeforeCaret.
  function snippetFor(typed) {
    typed = typed.toLowerCase();
    const exact = snippets.find((x) => x.alias === typed);
    if (exact) return exact;
    const some = snippets.filter((x) => x.alias.startsWith(typed));
    return some.length === 1 ? some[0] : null;
  }
  function expandSnippet() {
    const sel = window.getSelection();
    if (!sel || !sel.isCollapsed || !sel.anchorNode || sel.anchorNode.nodeType !== 3 || isInsideSig(sel.anchorNode)) return false;
    const node = sel.anchorNode, end = sel.anchorOffset;
    const m = /(^|\s);([\p{L}\p{Nd}-]+)$/u.exec(node.data.slice(0, end));
    const hit = m && snippetFor(m[2]);
    if (!hit) return false;
    const r = document.createRange();
    r.setStart(node, end - m[2].length - 1);
    r.setEnd(node, end);
    sel.removeAllRanges();
    sel.addRange(r);
    document.execCommand('delete', false, null);
    saveSel();
    notify('mdv:snippet:' + hit.id);
    return true;
  }

  function pastePlain() {
    ed.focus();
    clampSelectionBeforeSig();
    saveSel();
    notify('mdv:paste-plain');
  }
  document.getElementById('btn-paste-plain').addEventListener('click', pastePlain);

  ed.addEventListener('keydown', (e) => {
    // ⌘⇧V / Ctrl+Shift+V and macOS "Paste and Match Style" (⌥⇧⌘V): paste without formatting.
    if ((e.metaKey || e.ctrlKey) && e.shiftKey && (e.code === 'KeyV' || String(e.key).toLowerCase() === 'v')) {
      e.preventDefault();
      pastePlain();
      return;
    }
    if ((e.metaKey || e.ctrlKey) && e.key === 'Enter') {
      e.preventDefault();
      notify(e.shiftKey ? 'mdv:archive-send' : 'mdv:send');
      return;
    }
    if (e.key === 'Enter' && !e.metaKey && !e.ctrlKey && !e.altKey) {
      clampSelectionBeforeSig();
      if (e.shiftKey) {
        e.preventDefault();
        insertSoftLineBreak();
        return;
      }
      // Plain Return: ensure paragraph separator is <p> (distinct from Shift+Return <br>).
      try { document.execCommand('defaultParagraphSeparator', false, 'p'); } catch (_) {}
      const sel = window.getSelection();
      const anchorEl = sel && sel.anchorNode ? (sel.anchorNode.nodeType === 1 ? sel.anchorNode : sel.anchorNode.parentElement) : null;
      const inSpecialBlock = anchorEl && anchorEl.closest('li,pre,td,th');
      if (!inSpecialBlock) {
        setTimeout(normalizeUserDivsPreservingSelection, 0);
      }
    }
    if (selImg) {
      if (e.key === 'Backspace' || e.key === 'Delete') {
        e.preventDefault();
        deleteSelectedImage();
        return;
      }
      if (e.key === 'Escape' || e.key === 'Enter' || e.key.startsWith('Arrow') || (e.key.length === 1 && !e.metaKey && !e.ctrlKey && !e.altKey)) {
        clearImageSelection();
      }
    }
    if (e.key === 'Backspace' || e.key === 'Delete') {
      const sel = window.getSelection();
      const sig = ed.querySelector('[data-mdv-sig="1"]');
      if (sig && sel && sel.rangeCount > 0 && !sel.isCollapsed) {
        const r = sel.getRangeAt(0);
        if (r.intersectsNode && r.intersectsNode(sig)) {
          e.preventDefault();
          const collapsed = clampSelectionBeforeSig();
          if (!collapsed) {
            document.execCommand('delete', false, null);
          }
          const userBox = ed.querySelector('[data-mdv-user="1"]');
          if (userBox && !userBox.firstElementChild && !String(userBox.textContent || '').trim()) {
            userBox.innerHTML = '<p><br></p>';
            const nr = document.createRange();
            nr.setStart(userBox.firstChild, 0);
            nr.collapse(true);
            sel.removeAllRanges();
            sel.addRange(nr);
          }
          notify('mdv:dirty');
          return;
        }
      }
    }
    if (e.key.length === 1 && !e.metaKey && !e.ctrlKey && !e.altKey) {
      clampSelectionBeforeSig();
    }
    if (e.key === 'Tab' && !e.shiftKey && !e.metaKey && !e.ctrlKey && !e.altKey && (expandSnippet() || slashRequest())) {
      e.preventDefault();
      return;
    }
    if (e.key === 'Tab') {
      const cell = activeCell();
      if (!cell) return;
      e.preventDefault();
      const tbl = cell.closest('table');
      const cells = Array.from(tbl.querySelectorAll('th,td'));
      const i = cells.indexOf(cell);
      const next = e.shiftKey ? cells[i - 1] : cells[i + 1];
      if (next) {
        const rng = document.createRange();
        rng.selectNodeContents(next);
        rng.collapse(true);
        const sel = window.getSelection();
        sel.removeAllRanges();
        sel.addRange(rng);
      } else if (!e.shiftKey && i === cells.length - 1) {
        const lastRow = tbl.rows[tbl.rows.length - 1];
        const nr = document.createElement('tr');
        for (let c = 0; c < lastRow.cells.length; c++) {
          const td = document.createElement('td'); td.innerHTML = '<br>'; nr.appendChild(td);
        }
        lastRow.after(nr);
        const rng = document.createRange();
        rng.selectNodeContents(nr.cells[0]);
        rng.collapse(true);
        const sel = window.getSelection();
        sel.removeAllRanges();
        sel.addRange(rng);
        notify('mdv:dirty');
      }
    }
  });

  ed.addEventListener('cut', () => {
    clampSelectionBeforeSig();
  });

  ed.addEventListener('paste', (e) => {
    clampSelectionBeforeSig();
    const cd = e.clipboardData;
    if (!cd) return;
    const types = cd.types ? Array.from(cd.types) : [];
    const hasHTML = types.includes('text/html');
    const htmlRaw = hasHTML ? cd.getData('text/html') : '';
    const hasStructuredHTML = hasHTML && /<(table|tr|td|th|ul|ol|li|p|div|h[1-6]|blockquote|pre|a)\b/i.test(htmlRaw);

    // Prefer structured HTML (Excel/Confluence tables, formatted text) over companion preview PNGs.
    if (hasStructuredHTML) {
      const cleaned = sanitizePastedHTML(htmlRaw);
      if (cleaned) {
        e.preventDefault();
        document.execCommand('insertHTML', false, cleaned);
        notify('mdv:dirty');
        return;
      }
    }

    // Finder/Explorer file paste (often populates text/plain with the filename too).
    if (cd.files && cd.files.length > 0 && !hasHTML) {
      let allImages = true;
      for (const f of cd.files) {
        if (!f.type || !f.type.startsWith('image/')) {
          allImages = false;
          break;
        }
      }
      if (!allImages) {
        e.preventDefault();
        notify('mdv:paste-files');
        return;
      }
    }

    if (cd.items) {
      for (const it of cd.items) {
        if (it.type && it.type.startsWith('image/')) {
          const blob = it.getAsFile();
          if (blob) {
            e.preventDefault();
            saveSel();
            insertImageBlob(blob);
            return;
          }
        }
      }
    }

    if (hasHTML) {
      const cleaned = sanitizePastedHTML(htmlRaw);
      if (cleaned) {
        e.preventDefault();
        document.execCommand('insertHTML', false, cleaned);
        notify('mdv:dirty');
      }
    }
  });

  ed.addEventListener('input', () => {
    if (selImg && !ed.contains(selImg)) clearImageSelection();
    normalizeUserDivsPreservingSelection();
    updateFormatStates();
    notify('mdv:dirty');
  });

  window.__mdvSetSig = function(sigHTML, sigBelow) {
    const cur = ed.querySelector('[data-mdv-sig="1"]');
    if (!sigHTML) {
      if (cur) {
        cur.remove();
        notify('mdv:dirty');
      }
      return;
    }
    const tmp = document.createElement('div');
    tmp.innerHTML = sigHTML;
    const next = tmp.firstElementChild;
    if (!next) return;
    if (cur) {
      cur.remove();
    }
    const below = !!sigBelow || next.getAttribute('data-mdv-sig-below') === '1';
    if (below) {
      ed.appendChild(next);
    } else {
      const fwd = ed.querySelector('[data-mdv-fwd="1"]');
      const q = ed.querySelector('[data-mdv-quote="1"]');
      if (fwd) fwd.before(next);
      else if (q) q.before(next);
      else ed.appendChild(next);
    }
    protectSignatures();
    ensureParagraphInUserBox();
    notify('mdv:dirty');
  };

  window.__mdvSetTheme = function(pal) {
    if (!pal) return;
    const rs = document.documentElement.style;
    if (pal.snippets) snippets = pal.snippets;
    if (typeof pal.ai === 'boolean') aiOn = pal.ai;
    if (pal.bg) rs.setProperty('--bg', pal.bg);
    if (pal.surface) rs.setProperty('--surface', pal.surface);
    if (pal.text) rs.setProperty('--text', pal.text);
    if (pal.muted) rs.setProperty('--muted', pal.muted);
    if (pal.border) rs.setProperty('--border', pal.border);
    if (pal.accent) rs.setProperty('--accent', pal.accent);
    if (pal.edBg) rs.setProperty('--ed-bg', pal.edBg);
    if (pal.edFg) rs.setProperty('--ed-fg', pal.edFg);
    const fgEl = document.getElementById('fg');
    if (fgEl && pal.edFg) fgEl.value = pal.edFg;
    const bgEl = document.getElementById('bg');
    if (bgEl && pal.accent) bgEl.value = pal.accent;
    if (typeof pal.toolbar === 'boolean') document.body.classList.toggle('tb-hidden', !pal.toolbar);
  };

  window.__mdvFocusEditor = function(toEnd) {
    ed.focus();
    if (!hasValidEditableSel()) {
      placeCaretInUserBox(!!toEnd);
    }
    saveSel();
  };

  window.__mdvInsertHTML = function(frag) {
    const userBox = ensureUserBox();
    ed.focus();
    if (!hasValidEditableSel()) {
      restoreSel();
    }
    if (!hasValidEditableSel()) {
      placeCaretInUserBox(true);
    }
    clampSelectionBeforeSig();
    const isBlankUserBox = String(userBox.textContent || '').trim() === '' && !userBox.querySelector('img,table');
    if (isBlankUserBox) {
      userBox.innerHTML = frag || '<p><br></p>';
      placeCaretInUserBox(true);
      notify('mdv:dirty');
      return;
    }
    const before = ed.innerHTML;
    let ok = false;
    try {
      ok = document.execCommand('insertHTML', false, frag);
    } catch (_) {}
    if (!ok || ed.innerHTML === before) {
      const sel = window.getSelection();
      if (!sel || sel.rangeCount === 0) {
        placeCaretInUserBox(true);
      }
      const rng = window.getSelection().getRangeAt(0);
      rng.deleteContents();
      const df = rng.createContextualFragment(frag);
      const last = df.lastChild;
      rng.insertNode(df);
      if (last) {
        const after = document.createRange();
        after.setStartAfter(last);
        after.collapse(true);
        const s2 = window.getSelection();
        s2.removeAllRanges();
        s2.addRange(after);
      }
    }
    saveSel();
    notify('mdv:dirty');
  };

  window.__mdvSetUserHTML = function(frag) {
    const userBox = ensureUserBox();
    userBox.innerHTML = frag || '<p><br></p>';
    ed.focus();
    placeCaretInUserBox(true);
    notify('mdv:dirty');
  };

  window.__mdvRead = function() {
    const clone = ed.cloneNode(true);
    clone.querySelectorAll('img.mdv-img-sel').forEach((img) => {
      img.classList.remove('mdv-img-sel');
      if (!img.getAttribute('class')) img.removeAttribute('class');
    });
    clone.querySelectorAll('[contenteditable]').forEach((el) => {
      el.removeAttribute('contenteditable');
    });
    // Strip dark-mode default foreground colors generated by execCommand so outgoing HTML stays
    // legible on white recipient backgrounds.
    const isNearWhite = (c) => {
      const s = String(c || '').trim().toLowerCase();
      if (!s) return false;
      const m = s.match(/^rgb\(\s*(\d+)\s*,\s*(\d+)\s*,\s*(\d+)\s*\)$/);
      if (m) {
        const lum = Number(m[1]) * 299 + Number(m[2]) * 587 + Number(m[3]) * 114;
        return lum > 205000;
      }
      if (s.startsWith('#') && (s.length === 7 || s.length === 4)) {
        const hex = s.length === 4 ? s[1]+s[1]+s[2]+s[2]+s[3]+s[3] : s.slice(1);
        const r = parseInt(hex.slice(0, 2), 16), g = parseInt(hex.slice(2, 4), 16), b = parseInt(hex.slice(4, 6), 16);
        return (r * 299 + g * 587 + b * 114) > 205000;
      }
      return s === 'white';
    };
    clone.querySelectorAll('*').forEach((el) => {
      if (el.closest('[data-mdv-sig="1"]') || el.closest('[data-mdv-fwd="1"]')) return;
      if (el.style && el.style.color && isNearWhite(el.style.color) && !el.style.backgroundColor) {
        el.style.color = '';
        if (!el.getAttribute('style')) el.removeAttribute('style');
      }
      if (el.tagName === 'FONT' && el.hasAttribute('color') && isNearWhite(el.getAttribute('color'))) {
        el.removeAttribute('color');
      }
    });
    // Font sizes in px: <font size> and CSS size keywords come out differently per client
    // (Outlook turns size 4 into 13.5pt next to 10.5pt body text). Normal (3) is the body size.
    const fontPx = { '1': '11px', '2': '12px', '3': '', '4': '17px', '5': '20px', '6': '24px', '7': '30px' };
    const kwPx = { 'x-small': '11px', 'small': '12px', 'medium': '', 'large': '17px', 'x-large': '20px', 'xx-large': '24px', 'xxx-large': '30px' };
    clone.querySelectorAll('font[size]').forEach((f) => {
      const px = fontPx[String(f.getAttribute('size')).trim()];
      f.removeAttribute('size');
      if (px) f.style.fontSize = px;
    });
    clone.querySelectorAll('[style]').forEach((el) => {
      const fs = String(el.style.fontSize || '').trim().toLowerCase();
      if (Object.prototype.hasOwnProperty.call(kwPx, fs)) {
        el.style.fontSize = kwPx[fs];
        if (!el.getAttribute('style')) el.removeAttribute('style');
      }
    });
    clone.querySelectorAll('font').forEach((f) => {
      if (!f.attributes.length) f.replaceWith(...Array.from(f.childNodes));
    });
    clone.querySelectorAll('table').forEach((t) => {
      if (t.closest('[data-mdv-sig="1"]') || t.closest('[data-mdv-fwd="1"]') || t.getAttribute('style')) return;
      t.setAttribute('style', 'border-collapse:collapse;border:1px solid #d0d7de;margin:8px 0;font-size:13.5px;');
      t.querySelectorAll('th').forEach((th) => {
        if (!th.getAttribute('style')) {
          th.setAttribute('style', 'border:1px solid #d0d7de;padding:6px 10px;background:rgba(127,127,127,0.12);text-align:left;font-weight:600;');
        }
      });
      t.querySelectorAll('td').forEach((td) => {
        if (!td.getAttribute('style')) {
          td.setAttribute('style', 'border:1px solid #d0d7de;padding:6px 10px;vertical-align:top;');
        }
      });
    });
    clone.querySelectorAll('blockquote').forEach((bq) => {
      if (!bq.getAttribute('style')) {
        bq.setAttribute('style', 'margin:10px 0;padding:0 0 0 12px;border-left:2px solid #d0d7de;color:#57606a;');
      }
    });
    // Normalize any remaining direct user-box <div>s to <p> and preserve clear paragraph spacing
    // (Return = <p> with gap, Shift+Return = tight <br>) in outgoing HTML across mail clients.
    const userHost = clone.querySelector('[data-mdv-user="1"]') || clone;
    Array.from(userHost.childNodes).forEach((node) => {
      if (node.nodeType === 1 && node.tagName === 'DIV' && !node.hasAttribute('data-mdv-user') && !node.hasAttribute('data-mdv-sig') && !node.hasAttribute('data-mdv-fwd')) {
        const p = document.createElement('p');
        while (node.firstChild) p.appendChild(node.firstChild);
        node.replaceWith(p);
      }
    });
    const userParas = Array.from(clone.querySelectorAll('p')).filter((p) =>
      !p.closest('[data-mdv-sig="1"]') && !p.closest('[data-mdv-fwd="1"]') && !p.closest('[data-mdv-quote="1"]') && !p.closest('td,th')
    );
    userParas.forEach((p, idx) => {
      if (!p.getAttribute('style')) {
        // Size on every paragraph too: Outlook's Word engine does not reliably inherit the body's.
        p.setAttribute('style', (idx === userParas.length - 1 ? 'margin:0;' : 'margin:0 0 10px 0;') + 'font-size:14px;line-height:1.55;');
      }
    });
    // No fixed text color: the recipient's client picks a legible one for light and dark mode.
    const fullHTML = '<!doctype html><html><head><meta charset="utf-8">' +
      '<meta name="color-scheme" content="light dark"><meta name="supported-color-schemes" content="light dark"></head>' +
      '<body style="margin:0;padding:0;font-family:-apple-system,BlinkMacSystemFont,\'Segoe UI\',Roboto,Helvetica,Arial,sans-serif;font-size:14px;line-height:1.55;">' +
      clone.innerHTML + '</body></html>';
    return { html: fullHTML, text: (ed.innerText || '').trim() };
  };
})();
</script>
</body>
</html>`,
		cspNonce,
		pal.Bg, pal.Surface, pal.Text, pal.Muted, pal.Border, pal.Accent, editorBg, editorFg,
		bodyClass,
		lbl("Rückgängig (⌘Z)", "Undo (⌘Z)"),
		lbl("Wiederholen (⌘⇧Z)", "Redo (⌘⇧Z)"),
		lbl("Absatzformat", "Block format"),
		lbl("Absatz", "Paragraph"),
		lbl("Überschrift", "Heading"),
		lbl("Überschrift", "Heading"),
		lbl("Überschrift", "Heading"),
		lbl("Zitat", "Quote"),
		lbl("Schriftgröße", "Font size"),
		lbl("Klein", "Small"),
		lbl("Normal", "Normal"),
		lbl("Groß", "Large"),
		lbl("Sehr groß", "Huge"),
		lbl("Fett (⌘B)", "Bold (⌘B)"),
		lbl("Kursiv (⌘I)", "Italic (⌘I)"),
		lbl("Unterstrichen (⌘U)", "Underline (⌘U)"),
		lbl("Durchgestrichen", "Strikethrough"),
		editorFg,
		lbl("Textfarbe", "Text color"),
		pal.Accent,
		lbl("Hervorheben", "Highlight"),
		lbl("Formatierung entfernen", "Clear formatting"),
		lbl("Als reinen Text einfügen (⌘⇧V)", "Paste as plain text (⌘⇧V)"),
		lbl("Aufzählung", "Bullet list"),
		lbl("Liste", "List"),
		lbl("Nummerierte Liste", "Numbered list"),
		lbl("Liste", "List"),
		lbl("Einzug verkleinern", "Outdent"),
		lbl("Einzug vergrößern", "Indent"),
		lbl("Linksbündig", "Align left"),
		lbl("Zentriert", "Align center"),
		lbl("Rechtsbündig", "Align right"),
		lbl("Link einfügen", "Insert link"),
		lbl("Bild einfügen", "Insert image"),
		lbl("Bild", "Image"),
		lbl("Tabelle einfügen", "Insert table"),
		lbl("Tabelle", "Table"),
		lbl("Trennlinie einfügen", "Insert horizontal line"),
		lbl("Übernehmen", "Apply"),
		lbl("Link entfernen", "Unlink"),
		lbl("Tabelle", "Table"),
		lbl("Zeile", "Row"),
		lbl("Zeile", "Row"),
		lbl("Spalte", "Column"),
		lbl("Spalte", "Column"),
		lbl("Tabelle löschen", "Delete table"),
		lbl("Bild", "Image"),
		lbl("Bild verkleinern (-50 px)", "Smaller image (-50 px)"),
		lbl("Bild vergrößern (+50 px)", "Larger image (+50 px)"),
		lbl("Bild löschen", "Delete image"),
		lbl("Fett (⌘B)", "Bold (⌘B)"),
		lbl("Kursiv (⌘I)", "Italic (⌘I)"),
		lbl("Code", "Code"),
		lbl("Link einfügen", "Insert link"),
		inlineAIButtonsHTML(lang),
		cspNonce,
		string(snippetJSON),
		pal.AI,
		string(initJSON),
		lbl("Spalte", "Column"),
		lbl("Spalte", "Column"),
	)
}
