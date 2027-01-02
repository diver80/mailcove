package nativeui

import (
	"bytes"
	"context"
	"image"
	"image/png"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"
)

// The Markdown views keep pictures by address, and "cid:image001.png" is in many mails: the next
// mail must load its own picture instead of showing the one of the mail before.
func TestNextMailLoadsItsOwnInlineImage(t *testing.T) {
	app := NewApp(Options{})
	app.SetHooks(func(fn func()) {}, nil, nil, nil, nil)
	var buf bytes.Buffer
	_ = png.Encode(&buf, image.NewRGBA(image.Rect(0, 0, 40, 10)))
	pic, err := ui.DecodeImage(buf.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	var loads atomic.Int32
	opts := app.sigMarkdownOpts()
	opts.Block = nil // the library's own pictures, as in the middle of a text
	opts.LoadImage = func(context.Context, string) (ui.ImageSource, error) {
		loads.Add(1)
		return pic, nil
	}
	show := func(want int32) {
		t.Helper()
		tt := ui.NewTester(func() {
			ui.Column().Style(style.Width(style.Fill)).Children(func() { markdown.View("![Logo](cid:image001.png)", opts) })
		}, 600, 400)
		defer tt.Close()
		tt.Frame()
		for end := time.Now().Add(5 * time.Second); loads.Load() < want && time.Now().Before(end); time.Sleep(time.Millisecond) {
			tt.Frame()
		}
		if got := loads.Load(); got != want {
			t.Fatalf("picture loaded %d times, want %d", got, want)
		}
	}
	app.resetReaderImages("mail-a")
	show(1)
	app.resetReaderImages("mail-b")
	show(2)
}
