package nativeui

import (
	"bytes"
	"context"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"os"
	"strings"
	"testing"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/diver80/mailcove/internal/backend"
)

// linkedPicturesHTML is built like a shop's newsletter: nearly every picture is a link.
const linkedPicturesHTML = `<table><tr><td align="center"><a href="https://shop.example/home"><img src="https://cdn.example/logo.png" alt="Logo Ferienpark" width="180"></a></td></tr>
<tr><td style="font-weight:bold"><a href="https://shop.example/offer"><img src="https://cdn.example/hero.png" width="600" style="width:100%;max-width:600px"></a></td></tr>
<tr><td><h2><a href="https://shop.example/water"><img src="https://cdn.example/water.png" alt="Badeparadies" style="width:280px"><br>Das tropische Badeparadies</a></h2></td></tr>
<tr><td><a href="https://shop.example/left"><img src="https://cdn.example/left.png" width="200"></a></td><td><a href="https://shop.example/right"><img src="https://cdn.example/right.png" width="200"></a></td></tr>
<tr><td>Folge uns <a href="https://social.example/x"><img src="https://cdn.example/x.png" alt="X" width="24"></a> gern.</td></tr>
<tr><td><a href="https://shop.example/t"><img src="https://track.example/p.gif" alt="" width="1" height="1"></a></td></tr></table>`

func TestLinkedPicturesShowAsPictures(t *testing.T) {
	md, _, blocked, remote, pixels := htmlReaderMarkdownSig(linkedPicturesHTML, true)
	for _, want := range []string{
		`[![Logo Ferienpark](https://cdn.example/logo.png "width=180")](https://shop.example/home)`,
		`[![](https://cdn.example/hero.png "width=600")](https://shop.example/offer)`,
		`[![Badeparadies](https://cdn.example/water.png "width=280")](https://shop.example/water)`,
		`### [Das tropische Badeparadies](https://shop.example/water)`,
		`[![](https://cdn.example/left.png "width=200")](https://shop.example/left)`,
		`[![](https://cdn.example/right.png "width=200")](https://shop.example/right)`,
		`Folge uns [X](https://social.example/x) gern\.`,
	} {
		if !strings.Contains("\n\n"+md+"\n\n", "\n\n"+want+"\n\n") {
			t.Errorf("no paragraph %s", want)
		}
	}
	if t.Failed() {
		t.Logf("markdown:\n%s", md)
	}
	if blocked != 0 || remote != 5 || pixels != 1 {
		t.Errorf("blocked, remote, pixels = %d, %d, %d; want 0, 5, 1", blocked, remote, pixels)
	}

	// Without leave, nothing is to load, and the links keep their descriptions.
	md, _, blocked, _, _ = htmlReaderMarkdownSig(linkedPicturesHTML, false)
	if strings.Contains(md, "cdn.example") || !strings.Contains(md, "[Logo Ferienpark](https://shop.example/home)") {
		t.Errorf("blocked pictures:\n%s", md)
	}
	if blocked != 5 {
		t.Errorf("blocked = %d, want 5: the icon stays text", blocked)
	}
	// Compose keeps the line as it was written.
	if md, _, _ := htmlMailMarkdownWithImages(linkedPicturesHTML, true); strings.Contains(md, pictureWidthPrefix) || strings.Contains(md, "[![Logo") {
		t.Errorf("compose:\n%s", md)
	}
}

func TestPicturesKeepTheTextAroundThem(t *testing.T) {
	for _, c := range []struct{ name, html, want string }{
		{"line breaks in the description", `<a href="https://a.example"><img src="cid:i" width="200" alt="Ein Bild&#10;&#10;Auto"></a>`,
			"[![Ein Bild Auto](cid:i \"width=200\")](https://a.example)"},
		{"struck price", `<p><s>99 EUR <img src="cid:x" width="200"></s> 79 EUR</p>`,
			"<s>99 EUR</s>\n\n![](cid:x \"width=200\")\n\n79 EUR"},
		{"bold link", `<p><b>Neu: <a href="https://a.example"><img src="cid:x" width="200">Jetzt <i>buchen</i></a> bis Montag</b></p>`,
			"<b>Neu:</b>\n\n[![](cid:x \"width=200\")](https://a.example)\n\n<b>[Jetzt <i>buchen</i>](https://a.example)</b> <b>bis Montag</b>"},
		{"nested styles", `<p><b>eins <i>zwei <img src="cid:x" width="200"> drei</i></b></p>`,
			"<b>eins</b> <b><i>zwei</i></b>\n\n![](cid:x \"width=200\")\n\n<b><i>drei</i></b>"},
		{"list item", `<ul><li><b>fett <img src="cid:x" alt="Foto" width="200"> x</b></li></ul>`,
			"- <b>fett ![Foto](cid:x) x</b>"},
		{"wide, low logo", `<a href="https://a.example"><img src="cid:l" alt="Logo" width="180" height="40"></a>`,
			"[![Logo](cid:l \"width=180\")](https://a.example)"},
	} {
		if md, _, _, _, _ := htmlReaderMarkdownSig(c.html, false); md != c.want {
			t.Errorf("%s:\n got %q\nwant %q", c.name, md, c.want)
		}
	}
}

func testPicture(t *testing.T, w, h int, c color.Color) ui.ImageSource {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	draw.Draw(img, img.Bounds(), image.NewUniform(c), image.Point{}, draw.Src)
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	src, err := ui.DecodeImage(buf.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	return src
}

func TestLinkedPictureOpensItsLinkInItsSize(t *testing.T) {
	app := NewApp(Options{})
	app.SetHooks(func(fn func()) { fn() }, nil, nil, nil, nil)
	opened := make(chan string, 1)
	orig := openExternalURLFn
	openExternalURLFn = func(u string) error { opened <- u; return nil }
	t.Cleanup(func() { openExternalURLFn = orig })

	msg := &backend.MessageDetail{MessageHeader: backend.MessageHeader{ID: "m1", From: "shop@shop.example"}, BodyHtml: linkedPicturesHTML}
	app.selectedID, app.selectedMsg = msg.ID, msg
	app.resetReaderImages(msg.ID)
	app.setReaderRemoteImagesAllowed(msg.ID, true)
	app.readerBody = buildReaderBodyWithImages(msg, true)
	app.readerImgMu.Lock()
	app.readerImgCache = map[string]ui.ImageSource{
		"https://cdn.example/logo.png":  testPicture(t, 360, 120, color.RGBA{0, 110, 90, 255}), // twice the size shown
		"https://cdn.example/hero.png":  testPicture(t, 1200, 400, color.RGBA{30, 90, 160, 255}),
		"https://cdn.example/water.png": testPicture(t, 560, 300, color.RGBA{40, 160, 190, 255}),
		"https://cdn.example/left.png":  testPicture(t, 400, 200, color.RGBA{200, 120, 40, 255}),
	}
	app.readerImgFailed = map[string]bool{"https://cdn.example/right.png": true}
	app.readerImgMu.Unlock()

	tt := ui.NewTester(func() {
		ui.Column().Style(style.Width(style.Fill), style.Padding(16), style.Gap(12)).Children(func() { app.renderMailBody(msg) })
	}, 760, 1100)
	defer tt.Close()
	tt.Frame()
	if p := os.Getenv("MAILCOVE_LINKED_PICTURES_PNG"); p != "" {
		f, err := os.Create(p)
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		_ = png.Encode(f, tt.Image())
	}
	r, ok := tt.Find("Logo Ferienpark")
	if !ok || r.W < 179 || r.W > 181 || r.H < 59 || r.H > 61 {
		t.Fatalf("logo at %v, want 180 x 60", r)
	}
	tt.Click("Logo Ferienpark")
	tt.Frame()
	if got := <-opened; got != "https://shop.example/home" {
		t.Errorf("opened %q", got)
	}
}

func TestOriginalViewSwitch(t *testing.T) {
	app := NewApp(Options{})
	app.SetHooks(func(fn func()) {}, nil, nil, nil, nil)
	msg := &backend.MessageDetail{MessageHeader: backend.MessageHeader{ID: "m1"}, BodyText: "Hi", BodyHtml: "<p>Hi</p>"}
	app.selectedID, app.selectedMsg = msg.ID, msg
	app.toggleOriginalView(context.Background())
	if app.canShowOriginal(msg) || app.readerMode() != 0 {
		t.Fatal("no web view, no original layout")
	}
	app.SetReaderHTMLHost(&picturedHTMLHost{})
	app.readerPlain = true
	for i, want := range []int{3, 0} {
		app.toggleOriginalView(context.Background())
		if got := app.readerMode(); got != want {
			t.Fatalf("switch %d: mode %d, want %d", i+1, got, want)
		}
	}
	msg.BodyHtml = ""
	if app.canShowOriginal(msg) {
		t.Error("a text mail has no original layout")
	}
}
