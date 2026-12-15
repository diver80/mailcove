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

// Inline images of a mail, narrowed to the reading pane, keep their shape: a large screenshot
// must not leave its full natural height as an empty block above or below the picture.
func TestMailInlineImagesKeepAspect(t *testing.T) {
	app := NewApp(Options{})
	var buf bytes.Buffer
	if err := png.Encode(&buf, image.NewRGBA(image.Rect(0, 0, 1600, 1000))); err != nil {
		t.Fatal(err)
	}
	src, err := ui.DecodeImage(buf.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	app.readerImgCache = map[string]ui.ImageSource{"cid:a": src, "cid:b": src}
	opts := &markdown.Options{Block: app.renderMailMarkdownBlock}
	tt := ui.NewTester(func() {
		ui.Column().Style(style.Width(style.Fill)).Children(func() {
			markdown.View("Hi Wolfgang,\n\n![Shot A](cid:a) ![Shot B](cid:b)\n", opts)
		})
	}, 700, 2000)
	tt.Frame()
	for _, alt := range []string{"Shot A", "Shot B"} {
		r, ok := tt.Find(alt)
		if !ok {
			t.Fatalf("%s missing; texts=%v", alt, tt.Texts())
		}
		if r.W <= 0 || r.W > 700 {
			t.Fatalf("%s width %v", alt, r.W)
		}
		if want := r.W * 1000 / 1600; r.H > want+2 || r.H < want-2 {
			t.Fatalf("%s is %vx%v, want height %v (aspect kept)", alt, r.W, r.H, want)
		}
	}
}
