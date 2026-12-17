package nativeui

import (
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/diver80/mailcove/internal/backend"
	"github.com/diver80/mailcove/internal/config"
)

func markdownTestEditorHTML(userHTML string) string {
	return `<div data-mdv-user="1">` + userHTML + `</div>` +
		composeSignatureBlockHTML("Alex Muster\nACME GmbH") +
		`<blockquote data-mdv-quote="1" style="margin:18px 0 0 0;">Am 1.12. schrieb Bob:<br>&gt; Passt Freitag?</blockquote>`
}

// The editor's own text becomes Markdown; signature and quote stay HTML and go out after it.
func TestComposeMarkdownSplitAndOutgoing(t *testing.T) {
	editor := markdownTestEditorHTML(`<p style="margin:0 0 10px 0;">Hallo <b>Erika</b>,<br>bis <i>morgen</i></p><ul><li>a</li><li>b</li></ul><p>1. Mai &amp; [x]</p>`)
	user, tail := splitComposeEditorHTML(composeOutgoingDoc(editor))
	if strings.Contains(user, "data-mdv-sig") || !strings.Contains(tail, `data-mdv-sig="1"`) || !strings.Contains(tail, `data-mdv-quote="1"`) {
		t.Fatalf("split: user=%q tail=%q", user, tail)
	}
	md := editorHTMLToComposeMarkdown(user)
	if want := "Hallo **Erika**,\nbis *morgen*\n\n- a\n- b\n\n1. Mai & [x]"; md != want {
		t.Fatalf("markdown = %q, want %q", md, want)
	}
	// Links keep what was written: a bare URL stays the URL, a named link becomes [name](url).
	links := editorHTMLToComposeMarkdown(`<p>Doku: https://wiki.example.org/display/TEAM/Release+Plan und <a href="https://acme.de/x">hier</a>, Mail an bob@acme.de</p>`)
	for _, want := range []string{"https://wiki.example.org/display/TEAM/Release+Plan", "[hier](https://acme.de/x)", "bob@acme.de"} {
		if !strings.Contains(links, want) {
			t.Fatalf("links: %q misses %q", links, want)
		}
	}
	if strings.Contains(links, "…") {
		t.Fatalf("shortened link label left in %q", links)
	}

	bodyHTML, text := composeMarkdownOutgoing("## Plan\n\nHallo *Erika*\n\n- a\n- b", editor)
	for _, want := range []string{"<h2 ", "<em>Erika</em>", "<ul ", `data-mdv-sig="1"`, "Alex Muster", `data-mdv-quote="1"`, "Passt Freitag?", `name="color-scheme"`} {
		if !strings.Contains(bodyHTML, want) {
			t.Errorf("HTML misses %q:\n%s", want, bodyHTML)
		}
	}
	if strings.Index(bodyHTML, "<h2 ") > strings.Index(bodyHTML, "data-mdv-sig") {
		t.Fatal("the Markdown text must come before the signature")
	}
	if !strings.HasPrefix(text, "## Plan\n\nHallo *Erika*") || !strings.Contains(text, "-- \nAlex Muster") || !strings.Contains(text, "Passt Freitag?") {
		t.Fatalf("text alternative = %q", text)
	}

	// Another identity's signature replaces the old one and keeps its place before the quote.
	swapped := replaceComposeTailSignature(editor, composeSignatureBlockHTML("Erika Muster"), false)
	if strings.Contains(swapped, "Alex Muster") || !strings.Contains(swapped, "Erika Muster") ||
		strings.Index(swapped, "Erika Muster") > strings.Index(swapped, "Passt Freitag?") {
		t.Fatalf("signature swap: %s", swapped)
	}
	if none := replaceComposeTailSignature(editor, "", false); strings.Contains(none, "data-mdv-sig") || !strings.Contains(none, "Passt Freitag?") {
		t.Fatalf("signature removal: %s", none)
	}
}

func TestComposePreviewKeepsLineBreaks(t *testing.T) {
	got := composePreviewMarkdown("Hallo,\nbis morgen\n\n```\na\nb\n```\nEnde")
	if want := "Hallo,  \nbis morgen\n\n```\na\nb\n```\nEnde"; got != want {
		t.Fatalf("preview = %q, want %q", got, want)
	}
}

func markdownTestApp(t *testing.T, pref bool) (*App, *uiLoop, *fakeComposeEditorHost, *cfgBox) {
	t.Helper()
	cfg := config.Default()
	cfg.Mailbox.ReadOnly = false
	if pref {
		on := true
		cfg.App.ComposeMarkdown = &on
	}
	box := newCfgBox(cfg)
	app := NewApp(Options{ConfigLoader: box.load, ConfigSaver: box.save})
	loop := attachUILoop(app, nil)
	host := &fakeComposeEditorHost{}
	_ = host.Ensure()
	app.SetComposeEditorHost(host)
	return app, loop, host, box
}

// Switching to Markdown reads the HTML editor and converts its text; switching back loads the
// rendered Markdown, with signature and quote, into the editor. The choice is remembered.
func TestComposeMarkdownSwitchRoundTrip(t *testing.T) {
	app, loop, host, box := markdownTestApp(t, false)
	app.OpenComposeNew()
	if app.composeMD {
		t.Fatal("new mails start in the HTML editor by default")
	}
	host.outHTML = composeOutgoingDoc(markdownTestEditorHTML(`<p>Hallo <b>Erika</b></p>`))

	app.setComposeMarkdown(true)
	if !loop.waitUntil(t, 2*time.Second, func() bool { return app.composeMD }) {
		t.Fatal("Markdown mode not reached")
	}
	if app.composeBody != "Hallo **Erika**" || app.composeUsingWYSIWYG() {
		t.Fatalf("composeBody = %q, wysiwyg = %v", app.composeBody, app.composeUsingWYSIWYG())
	}
	if c, _ := box.load(); c.App.ComposeMarkdown == nil || !*c.App.ComposeMarkdown {
		t.Fatal("Markdown choice not saved")
	}

	app.composeBody = "Hallo *Erika*\n\n- eins"
	req := app.buildComposeReq(false)
	if !req.IsHTML || !strings.Contains(req.BodyHTML, "<em>Erika</em>") || !strings.Contains(req.BodyHTML, "Alex Muster") ||
		!strings.Contains(req.Body, "Hallo *Erika*") || !strings.Contains(req.Body, "-- \nAlex Muster") {
		t.Fatalf("request: html=%v body=%q\n%s", req.IsHTML, req.Body, req.BodyHTML)
	}

	gen := app.composeEditorGen
	app.setComposeMarkdown(false)
	if app.composeMD || app.composeEditorGen == gen {
		t.Fatal("HTML editor not reloaded")
	}
	if !strings.Contains(app.composeBodyHTML, "<em>Erika</em>") || !strings.Contains(app.composeBodyHTML, `data-mdv-sig="1"`) ||
		!strings.Contains(app.composeBodyHTML, "Passt Freitag?") {
		t.Fatalf("editor HTML = %s", app.composeBodyHTML)
	}
}

// With Markdown remembered, a reply opens in Markdown: the text area holds only the user's
// text, the quote is sent after it, and the untouched mail does not count as changed.
func TestComposeMarkdownReplyStartsInMarkdown(t *testing.T) {
	app, _, _, _ := markdownTestApp(t, true)
	app.OpenComposeReply(&backend.MessageDetail{ID: "m1", AccountID: "acc1", From: "Bob <bob@acme.de>", Subject: "Termin", BodyText: "Passt Freitag?"}, "")
	if !app.composeMD {
		t.Fatal("reply should start in Markdown")
	}
	base := app.composeSnapshot()
	if strings.TrimSpace(app.composeBody) != "" {
		t.Fatalf("text area should hold only the user's text, got %q", app.composeBody)
	}
	if app.composeSnapshot() != base {
		t.Fatal("snapshot changed without an edit")
	}
	app.composeBody = "Ja, **Freitag** passt."
	req := app.buildComposeReq(false)
	if !strings.Contains(req.BodyHTML, "<strong>Freitag</strong>") || !strings.Contains(req.BodyHTML, "Passt Freitag?") ||
		!strings.Contains(req.Body, "Passt Freitag?") {
		t.Fatalf("reply: body=%q\n%s", req.Body, req.BodyHTML)
	}
}

// Without the HTML editor (Linux, phone) there is no HTML/Markdown switch; CC/BCC show on
// demand, the format bar behind Aa, and the preview renders the text area.
func TestComposeToggles(t *testing.T) {
	app, loop, _ := keymapApp(t)
	app.OpenComposeNew()
	app.composeEditor = nil
	app.composeBody = "## Plan\nZeile **zwei**"
	tt := ui.NewTester(app.RenderComposeWindow, 900, 680)
	tt.Frame()
	for _, absent := range []string{"CC:", "Format:", "Markdown"} {
		if _, ok := tt.Find(absent); ok {
			t.Fatalf("%q should not show yet; texts=%v", absent, tt.Texts())
		}
	}
	for _, step := range []string{"Cc/Bcc", "Aa"} {
		if err := tt.Click(step); err != nil {
			t.Fatalf("click %s: %v", step, err)
		}
		tt.Frame()
		loop.drain()
		tt.Frame()
	}
	for _, want := range []string{"CC:", "Format:"} {
		if _, ok := tt.Find(want); !ok {
			t.Fatalf("%q should show; texts=%v", want, tt.Texts())
		}
	}
	if err := tt.Click("Vorschau"); err != nil {
		t.Fatalf("click preview: %v", err)
	}
	tt.Frame()
	loop.drain()
	tt.Frame()
	if !app.composeMDPreview {
		t.Fatal("preview not on")
	}
	if _, ok := tt.Find("Plan"); !ok {
		t.Fatalf("preview should render the heading; texts=%v", tt.Texts())
	}
	if _, ok := tt.Find("## Plan"); ok {
		t.Fatal("preview shows Markdown source")
	}
}

// Markdown mode splits a reply: the text on top, the kept quote below; the split's place is
// remembered with the layout. A new mail with just a signature shows it in one line.
func TestComposeMarkdownSplitShowsQuote(t *testing.T) {
	app, _, _, box := markdownTestApp(t, true)
	app.OpenComposeReply(&backend.MessageDetail{ID: "m1", AccountID: "acc1", From: "Bob <bob@acme.de>", Subject: "Termin", BodyText: "Passt Freitag?"}, "")
	tt := ui.NewTester(app.RenderComposeWindow, 900, 760)
	tt.Frame()
	if all := strings.Join(tt.Texts(), "\n"); !strings.Contains(all, "Sent along unchanged") || !strings.Contains(all, "Passt Freitag?") {
		t.Fatalf("quote pane missing; texts=%v", tt.Texts())
	}
	if app.composeMDSplit != 66 {
		t.Fatalf("default split = %v", app.composeMDSplit)
	}
	app.composeMDSplit = 55
	app.persistLayoutPrefs()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if c, _ := box.load(); c.App.ComposeMarkdownSplit == 55 {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	if c, _ := box.load(); c.App.ComposeMarkdownSplit != 55 {
		t.Fatalf("split not saved: %v", c.App.ComposeMarkdownSplit)
	}

	app.composeOpen = false
	app.closeCompose()
	app.OpenComposeNew()
	app.composeBodyHTML = buildComposeEditorInitialHTML("", "Alex Muster\nACME GmbH", "", "", nil, "")
	app.composeEditorGen++
	app.notifyUI()
	tt.Frame()
	if _, ok := tt.Find("Signature: Alex Muster"); !ok {
		t.Fatalf("signature line missing; texts=%v", tt.Texts())
	}
	if _, ok := tt.Find("Sent along unchanged"); ok {
		t.Fatal("no split without a quote")
	}
}

// The desktop shows the prewarmed compose window as soon as an opener starts, and a frame may be
// drawn before Reply has filled the body: the Markdown text area must still get only the user's
// text, not the whole plain reply with the quote.
func TestComposeMarkdownReplyFrameBeforeFill(t *testing.T) {
	app, _, _, _ := markdownTestApp(t, true)
	tt := ui.NewTester(app.RenderComposeWindow, 920, 660)
	tt.Frame()
	app.OpenComposeNew()
	app.composeBody = "alter Text"
	app.closeCompose()
	app.SetAuxWindowHook(func() { tt.Frame() }) // the window draws while the opener runs
	app.OpenComposeReply(&backend.MessageDetail{ID: "m1", AccountID: "acc1", From: "Bob <bob@acme.de>", Subject: "Termin", BodyText: "Passt Freitag?"}, "")
	app.notifyUI()
	tt.Frame()
	if strings.TrimSpace(app.composeBody) != "" {
		t.Fatalf("text area should be empty, got %q", app.composeBody)
	}
	if all := strings.Join(tt.Texts(), "\n"); !strings.Contains(all, "Sent along unchanged") || !strings.Contains(all, "Passt Freitag?") {
		t.Fatalf("quote pane missing; texts=%v", tt.Texts())
	}
}
