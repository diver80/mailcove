package nativeui

import (
	"image/png"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"strconv"
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/diver80/mailcove/internal/backend"
)

// demoNewsletterHTML is the mail the pictures of the HTML view show: colors, columns and a button
// of its own, a tracking pixel that stays blocked, and no remote picture that would be missing.
const demoNewsletterHTML = `<html><head><style>
.wrap{max-width:640px;margin:0 auto;background:#ffffff;border:1px solid #d9e4ea}
.hero{background:#0f4c5c;color:#ffffff;padding:26px 32px}
.hero h1{margin:0 0 6px 0;font-size:27px;line-height:1.2}
.hero p{margin:0;color:#bfe3ea;font-size:14px}
.body{padding:22px 32px 26px 32px;color:#22333b}
.card{width:33%;padding:14px;border-radius:8px;vertical-align:top;font-size:13px}
.card b{display:block;font-size:20px;margin-bottom:2px}
.btn{display:inline-block;background:#e36414;color:#ffffff;text-decoration:none;font-weight:bold;padding:11px 22px;border-radius:6px}
.foot{padding:14px 32px;background:#f1f6f8;color:#6b7f88;font-size:12px}
</style></head><body style="background:#e8f1f4;padding:20px">
<div class="wrap"><div class="hero"><h1>Willkommen an Bord, Alex!</h1><p>Deine Reise nach Lissabon · 14. bis 18. Januar</p></div>
<div class="body"><p style="margin-top:0">Alles ist gebucht. Hier das Wichtigste auf einen Blick:</p>
<table width="100%" cellspacing="8" cellpadding="0"><tr>
<td class="card" style="background:#e6f4f1"><b style="color:#0f766e">09:40</b>Abflug Hamburg<br>Gate ab 08:55</td>
<td class="card" style="background:#fdf0e3"><b style="color:#c2570c">4 Nächte</b>Hotel am Fluss<br>mit Frühstück</td>
<td class="card" style="background:#eeeafc"><b style="color:#5b3fc4">17 °C</b>Sonnig<br>leichte Jacke</td></tr></table>
<p style="margin:20px 0 22px 0"><a class="btn" href="https://travel.example/trip/4711">Reiseplan ansehen</a></p>
<p style="margin-bottom:0">Gute Reise wünscht<br><b>Reisen GmbH</b></p></div>
<div class="foot">Reisen GmbH · Beispielweg 1 · 20095 Hamburg · <a href="https://travel.example/help" style="color:#0f4c5c">Hilfe</a></div></div>
<img src="https://track.example.net/o.gif" width="1" height="1" alt=""></body></html>`

// demoNewsletter is the mail with demoNewsletterHTML, as the list shows it under id.
func demoNewsletter(h backend.MessageHeader) (backend.MessageHeader, *backend.MessageDetail) {
	h.From, h.Subject, h.HasAttachments = "Reisen GmbH <service@travel.example>", "Deine Reise nach Lissabon: alles gebucht", false
	return h, &backend.MessageDetail{MessageHeader: h, BodyText: "Willkommen an Bord, Alex!", BodyHtml: demoNewsletterHTML}
}

// picturedHTMLHost shows a picture of the document in place of a running page.
type picturedHTMLHost struct{ view ui.TestWebView }

func (h *picturedHTMLHost) Available() bool          { return true }
func (h *picturedHTMLHost) Widget() ui.NativeWebView { return &h.view }
func (h *picturedHTMLHost) LoadHTML(string) error    { return nil }
func (h *picturedHTMLHost) Remeasure()               {}
func (h *picturedHTMLHost) Clear()                   {}
func (h *picturedHTMLHost) Destroy()                 {}

// showHTMLPicture switches the open mail to the HTML view and fills it with what the system's web
// view makes of the document, in the width tt gives it.
func showHTMLPicture(t *testing.T, app *App, tt *ui.Tester, w, h int) {
	t.Helper()
	host := &picturedHTMLHost{}
	app.SetReaderHTMLHost(host)
	app.readerPlain, app.readerSource, app.readerHTML = false, false, true
	app.readerHTMLMsgID, app.readerHTMLBusy, app.readerHTMLHeight = app.selectedMsg.ID, false, 0
	app.NotifyUI()
	tt.Frame()
	width := 0
	for y := h / 4; y < h && width == 0; y += 20 {
		for x := range w {
			if tt.WebViewAt(pt(float32(x), float32(y))) != nil {
				width++
			}
		}
	}
	if width < 200 {
		t.Fatalf("the HTML view is %d points wide", width)
	}

	dir := t.TempDir()
	in, out := filepath.Join(dir, "mail.html"), filepath.Join(dir, "mail.png")
	if err := os.WriteFile(in, []byte(BuildReaderHTML(app.selectedMsg.BodyHtml, nil, nil)), 0o600); err != nil {
		t.Fatal(err)
	}
	me, err := user.Current() // the pictures run with a HOME that does not exist
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("go", "run", "../../scripts/htmlshot", in, out, strconv.Itoa(width))
	cmd.Env = append(os.Environ(), "HOME="+me.HomeDir)
	if msg, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("htmlshot: %v\n%s", err, msg)
	}
	f, err := os.Open(out)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	page, err := png.Decode(f)
	if err != nil {
		t.Fatal(err)
	}
	host.view.Page = page
	app.readerHTMLHeight = float32(page.Bounds().Dy()) * float32(width) / float32(page.Bounds().Dx())
	app.NotifyUI()
	tt.Frame()
}
