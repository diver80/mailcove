package nativeui

import (
	"context"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"
)

// Thunderbird puts an embedded picture into the same <p> as the following text
// (<p><img><br><br>Text</p>). The Markdown view shows a picture only in a paragraph of images
// alone, so the converter must give it a paragraph of its own; otherwise the reading pane only
// shows "[image]" and never loads the picture.
func TestThunderbirdInlineImageGetsOwnParagraph(t *testing.T) {
	const html = `<p>Liebe Eltern,<br><br>danke an alle:</p>
<p><img moz-do-not-send="false" src="cid:part1.orVPaCde.0fUjOVWt@example.org" alt="" width="414" height="551"><br>
<br>Wir wünschen allen Frohe Weihnachten!<br><br>Viele Grüße</p>
<p>Ein Icon <img src="cid:icon@x" alt="ok" width="16" height="16"> im Text.</p>`
	md, _, _, _, _ := htmlReaderMarkdownSig(html, false)
	const img = "![](cid:part1.orVPaCde.0fUjOVWt@example.org)"
	const sized = `![](cid:part1.orVPaCde.0fUjOVWt@example.org "width=414")`
	if !strings.Contains(md, "\n\n"+sized+"\n\n") {
		t.Fatalf("large inline image must stand in its own paragraph, got:\n%s", md)
	}
	if !strings.Contains(md, "Wir wünschen allen Frohe Weihnachten") || strings.Contains(md, img+"<br>") {
		t.Fatalf("text after the image must start a clean paragraph, got:\n%s", md)
	}
	if cmd, _ := htmlMailMarkdown(html); strings.Contains(cmd, "\n\n"+img+"\n\n") {
		t.Fatalf("compose/plain conversion must keep the picture in its line, got:\n%s", cmd)
	}
	if !strings.Contains(md, "Ein Icon ![ok](cid:icon@x) im Text") {
		t.Fatalf("icon-sized image must stay inline, got:\n%s", md)
	}

	// End to end: the reading pane's Markdown view now asks for the picture.
	var loads atomic.Int32
	opts := &markdown.Options{LoadImage: func(_ context.Context, u string) (ui.ImageSource, error) {
		if strings.HasPrefix(u, "cid:part1.") {
			loads.Add(1)
		}
		return nil, nil
	}}
	tt := ui.NewTester(func() {
		ui.Column().Style(style.Width(style.Fill)).Children(func() { markdown.View(md, opts) })
	}, 700, 1500)
	tt.Frame()
	// It loads off the UI thread: wait by the clock, a count of frames can be over before it starts.
	for end := time.Now().Add(5 * time.Second); loads.Load() == 0 && time.Now().Before(end); time.Sleep(time.Millisecond) {
		tt.Frame()
	}
	if loads.Load() == 0 {
		t.Fatalf("picture was never requested; texts=%v", tt.Texts())
	}
}
