package nativeui

import (
	"bytes"
	"image"
	"image/png"
	"testing"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"
)

// An inline image that finishes loading after the body was shown replaces its placeholder on
// the next revision: markdown.View asks Options.Block only as a block changes, so this relies
// on the reader body being rebuilt inside a rev subtree (guards the uimigrate marker in
// copy_media.go renderMailMarkdownBlock, judged a false positive).
func TestMygo10MailImageReplacesPlaceholderOnRev(t *testing.T) {
	app := NewApp(Options{})
	app.SetHooks(func(fn func()) {}, nil, nil, nil, nil)
	app.readerImgPending = map[string]bool{"cid:pic": true}
	opts := &markdown.Options{Block: app.renderMailMarkdownBlock}
	tt := ui.NewTester(func() {
		ui.DynamicOn(func() uint64 { return app.revSignal().Get() }, func(uint64) {
			ui.Column().Style(style.Width(style.Fill)).Children(func() {
				markdown.View("Hi\n\n![Pic](cid:pic)\n", opts)
			})
		})
	}, 700, 2000)
	tt.Frame()
	if r, ok := tt.Find("Pic"); !ok || r.W >= 300 {
		t.Fatalf("placeholder missing: %v %v", r, tt.Texts())
	}
	var buf bytes.Buffer
	_ = png.Encode(&buf, image.NewRGBA(image.Rect(0, 0, 400, 100)))
	src, err := ui.DecodeImage(buf.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	app.readerImgMu.Lock()
	app.readerImgCache = map[string]ui.ImageSource{"cid:pic": src}
	delete(app.readerImgPending, "cid:pic")
	app.readerImgMu.Unlock()
	app.notifyUI()
	tt.Frame()
	if r, ok := tt.Find("Pic"); !ok || r.W < 399 {
		t.Fatalf("placeholder still shown after load: %v", r)
	}
}
