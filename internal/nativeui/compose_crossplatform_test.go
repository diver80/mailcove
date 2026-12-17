package nativeui

import (
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/diver80/mailcove/internal/backend"
)

// unavailableComposeHost is an editor host whose WebView cannot be made (Linux without
// WebKitGTK 6.0).
type unavailableComposeHost struct{ fakeComposeEditorHost }

func (*unavailableComposeHost) Available() bool { return false }

const testPNG = "data:image/png;base64,iVBORw0KGgo="

// Without a WebView the host reports itself unavailable, probing only once.
func TestMygoComposeHostProbesWebViewOnce(t *testing.T) {
	calls := 0
	old := webViewAvailable
	webViewAvailable = func() bool { calls++; return false }
	t.Cleanup(func() { webViewAvailable = old })
	h := &mygoComposeHost{}
	for range 3 {
		if h.Available() {
			t.Fatal("host without WebView reports available")
		}
	}
	if calls != 1 {
		t.Fatalf("WebView probed %d times, want 1", calls)
	}
	var nilHost *mygoComposeHost
	if nilHost.Available() {
		t.Fatal("nil host available")
	}
}

// An editor host that cannot show the editor offers no HTML/Markdown switch, and switching
// anyway keeps what was typed.
func TestComposeWithoutWebViewHidesModeSwitch(t *testing.T) {
	app, _, _, _ := markdownTestApp(t, false)
	app.SetComposeEditorHost(&unavailableComposeHost{})
	app.OpenComposeNew()
	if app.composeWYSIWYGAvailable() || app.composeMD {
		t.Fatalf("available=%v md=%v without a WebView", app.composeWYSIWYGAvailable(), app.composeMD)
	}
	app.composeBody = "Getippter Text"
	tt := ui.NewTester(app.RenderComposeWindow, 900, 680)
	tt.Frame()
	if _, ok := tt.Find("Markdown"); ok {
		t.Fatalf("Markdown switch shown without a WebView: %v", tt.Texts())
	}
	app.setComposeMarkdown(true)
	if app.composeMD || app.composeBody != "Getippter Text" {
		t.Fatalf("switch without editor: md=%v body=%q", app.composeMD, app.composeBody)
	}
}

func htmlDraft() *backend.MessageDetail {
	return &backend.MessageDetail{
		ID: "d1", AccountID: "acc1", From: "Frank <frank@example.org>", To: []string{"bob@example.org"}, Subject: "Entwurf",
		BodyText: "Hallo Bob plain",
		BodyHtml: `<html><body><div data-mdv-user="1"><p>Hallo <b>Bob</b></p><p><img src="` + testPNG + `" alt="Plan"></p><p>Gruß</p></div>` +
			composeSignatureBlockHTML("Alex Muster") +
			`<blockquote data-mdv-quote="1">Am 1.12. schrieb Bob:<br>Passt Freitag?</blockquote></body></html>`,
	}
}

// Without the HTML editor an HTML draft opens in Markdown mode: formatting, the image (at its
// place), the signature and the quote go out again as HTML instead of the draft's plain text.
func TestHTMLDraftWithoutEditorKeepsHTML(t *testing.T) {
	for name, setup := range map[string]func(*App){
		"phone":           func(a *App) { a.winW, a.winH = 380, 760 },
		"linux-no-webkit": func(a *App) { a.SetComposeEditorHost(&unavailableComposeHost{}) },
	} {
		t.Run(name, func(t *testing.T) {
			app, _, _, _ := markdownTestApp(t, false)
			setup(app)
			app.OpenComposeFromDraft(htmlDraft())
			if !app.composeMD {
				t.Fatal("HTML draft should open in Markdown mode without the editor")
			}
			// The sanitized draft carries no editor markers: all of it is the user's text.
			if want := "Hallo **Bob**\n\n![Plan](inline:1)\n\nGruß\n\n**Alex Muster**\n\n> Am 1.12. schrieb Bob:"; !strings.HasPrefix(app.composeBody, want) {
				t.Fatalf("text area = %q, want prefix %q", app.composeBody, want)
			}
			app.composeBody = strings.Replace(app.composeBody, "Gruß", "Viele *Grüße*", 1)
			req := app.buildComposeReq(false)
			if !req.IsHTML {
				t.Fatal("draft must stay HTML")
			}
			for _, want := range []string{"<strong>Bob</strong>", `src="` + testPNG + `"`, "<em>Grüße</em>", "<strong>Alex Muster</strong>", "<blockquote", "Passt Freitag?"} {
				if !strings.Contains(req.BodyHTML, want) {
					t.Errorf("HTML misses %q:\n%s", want, req.BodyHTML)
				}
			}
			if strings.Contains(req.BodyHTML, "inline:1") || strings.Contains(req.BodyHTML, "![") {
				t.Errorf("image reference left as text:\n%s", req.BodyHTML)
			}
			if i, j := strings.Index(req.BodyHTML, "<strong>Bob</strong>"), strings.Index(req.BodyHTML, testPNG); j < i {
				t.Error("the image moved before the text above it")
			}
			if strings.Contains(req.Body, "base64") || !strings.Contains(req.Body, "[Plan]") || !strings.Contains(req.Body, "Alex Muster") {
				t.Errorf("text alternative = %q", req.Body)
			}
		})
	}
}

// A desktop with the editor keeps opening drafts in the editor.
func TestHTMLDraftWithEditorStaysHTMLEditor(t *testing.T) {
	app, _, _, _ := markdownTestApp(t, false)
	app.OpenComposeFromDraft(htmlDraft())
	if app.composeMD {
		t.Fatal("draft opened in Markdown although the HTML editor is there")
	}
}

// Markdown mode references the images of the HTML; switching back to the editor puts them back.
func TestComposeMarkdownImagesRoundTrip(t *testing.T) {
	editor := markdownTestEditorHTML(`<p>Vorher</p><p><img src="` + testPNG + `" alt="Logo" width="40"></p><p>Nachher <img src="cid:pic@x" alt=""></p>`)
	user, tail := splitComposeEditorHTML(editor)
	md := editorHTMLToComposeMarkdown(user)
	if want := "Vorher\n\n![Logo](inline:1)\n\nNachher ![](inline:2)"; md != want {
		t.Fatalf("markdown = %q, want %q", md, want)
	}
	back := composeMarkdownEditorHTML(md+"\n\n![weg](inline:9)", tail, editor)
	if !strings.Contains(back, `width="40"`) || !strings.Contains(back, `src="cid:pic@x"`) || strings.Contains(back, "inline:") {
		t.Fatalf("editor HTML = %s", back)
	}
	if !strings.Contains(back, "weg") {
		t.Fatalf("a reference to no image keeps its alt text: %s", back)
	}
	// Removing a reference removes the image.
	out, _ := composeMarkdownOutgoing("Vorher\n\nNachher ![](inline:2)", editor)
	if strings.Contains(out, testPNG) || !strings.Contains(out, "cid:pic@x") {
		t.Fatalf("outgoing = %s", out)
	}
	if prev := composeMarkdownPreviewImages(md, editor); !strings.Contains(prev, "![Logo]("+testPNG+")") || strings.Contains(prev, "cid:") {
		t.Fatalf("preview = %q", prev)
	}
}
