package nativeui

import (
	"strings"
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/diver80/mailcove/internal/backend"
	"github.com/diver80/mailcove/internal/mailengine"
)

// outlookReplyHTML is how Outlook (Word engine) answers a mail: the new text, then a header
// block under a top border, then the quoted mail with its signature – no <blockquote>.
const outlookReplyHTML = `<html><body lang="DE-CH"><div class="WordSection1">
<p class="MsoNormal"><span style="font-size:10.0pt;font-family:Arial">Guten Morgen Max<br>
<br>
Braucht es dafür eine Lizenz?<br>
<br>
LG<br>
Erika<o:p></o:p></span></p>
<p class="MsoNormal"><o:p>&nbsp;</o:p></p>
<div><div style="border:none;border-top:solid #E1E1E1 1.0pt;padding:3.0pt 0cm 0cm 0cm">
<p class="MsoNormal"><b><span lang="DE">Von:</span></b><span lang="DE"> Max Muster &lt;max@example.com&gt; <br>
<b>Gesendet:</b> Dienstag, 8. Dezember 2026 18:34<br>
<b>An:</b> Erika Beispiel &lt;erika@example.org&gt;<br>
<b>Betreff:</b> Redirect-Schleife beim Login</span></p>
</div></div>
<p class="MsoNormal"><o:p>&nbsp;</o:p></p>
<div><p><span style="color:#1F2328">Hallo Erika,<br>
wir bekommen eine Redirect-Schleife.</span></p>
<p><span style="color:#1F2328">Viele Grüße<br>Max</span></p></div>
<div style="border:none;border-left:solid #9D1140 2.25pt;padding:0cm 0cm 0cm 9.0pt">
<p class="MsoNormal"><b><span style="color:#1F2328">Max Muster</span></b><span><br>
</span><b><span>Acme</span></b><b><span>
 AG</span></b><span><br>
</span><b><span>T</span></b><span>&nbsp;+49 711 1</span></p></div>
</div></body></html>`

func TestReaderFoldsOutlookReplyHistory(t *testing.T) {
	md, sp, _, _, _ := htmlMailMarkdownSig(outlookReplyHTML, false)
	if !strings.Contains(md, "Redirect\\-Schleife") {
		t.Fatalf("full Markdown lost the quoted mail:\n%s", md)
	}
	if strings.TrimSpace(sp.History) == "" {
		t.Fatalf("Outlook history not recognized:\n%s", md)
	}
	if !strings.Contains(sp.Before, "Lizenz") || strings.Contains(sp.Before, "Gesendet") || strings.Contains(sp.Before, "Max Muster") {
		t.Fatalf("new text wrong:\n%s", sp.Before)
	}
	for _, want := range []string{"Gesendet:", "Betreff:", "Hallo Erika", "Max Muster"} {
		if !strings.Contains(sp.History, want) {
			t.Fatalf("history misses %q:\n%s", want, sp.History)
		}
	}
	if got := historySummary(sp.History); got != "Von: Max Muster <max@example.com>" {
		t.Fatalf("summary = %q", got)
	}
	// Line breaks in the source before <b> leave no space at the start of the next line.
	for _, bad := range []string{"<br> <b>", "<br> "} {
		if strings.Contains(sp.History, bad) {
			t.Fatalf("space at a line start (%q):\n%s", bad, sp.History)
		}
	}
}

func TestReaderFoldsGmailAndThunderbirdHistory(t *testing.T) {
	cases := map[string]string{
		"gmail":       `<div dir="ltr">Passt, danke!</div><br><div class="gmail_quote"><div dir="ltr" class="gmail_attr">Am Mo., 7. Dez. 2026 um 10:00 Uhr schrieb Max &lt;max@example.com&gt;:<br></div><blockquote class="gmail_quote">Frage?</blockquote></div>`,
		"thunderbird": `<p>Passt, danke!</p><div class="moz-cite-prefix">Am 07.12.26 um 10:00 schrieb Max:<br></div><blockquote type="cite">Frage?</blockquote>`,
		"apple":       `<div>Passt, danke!</div><div><br><blockquote type="cite"><div>Am 07.12.2026 um 10:00 schrieb Max:</div><div>Frage?</div></blockquote></div>`,
		"owa":         `<div>Passt, danke!</div><hr style="display:inline-block;width:98%"><div id="divRplyFwdMsg"><b>From:</b> Max<br><b>Sent:</b> Monday<br><b>Subject:</b> Frage</div><div>Frage?</div>`,
	}
	for name, h := range cases {
		_, sp, _, _, _ := htmlMailMarkdownSig(h, false)
		if !strings.Contains(sp.History, "Frage?") || strings.Contains(sp.Before, "Frage?") {
			t.Fatalf("%s: history split wrong: %+v", name, sp)
		}
		if !strings.Contains(sp.Before, "Passt, danke") || strings.HasSuffix(sp.Before, "---") {
			t.Fatalf("%s: new text wrong: %q", name, sp.Before)
		}
	}
}

// Answers below or between quotes (bottom posting, inline replies) and forwards without a
// comment are shown as they are.
func TestReaderKeepsInlineRepliesAndBareForwards(t *testing.T) {
	cases := map[string]string{
		"bottom-post": `<div class="moz-cite-prefix">Am 07.12.26 schrieb Max:</div><blockquote type="cite">Frage?</blockquote><p>Antwort darunter.</p>`,
		"inline":      `<p>Hallo</p><blockquote type="cite">Punkt 1?</blockquote><p>Ja.</p><blockquote type="cite">Punkt 2?</blockquote><p>Nein.</p>`,
		"forward":     `<div id="divRplyFwdMsg"><b>Von:</b> Max<br><b>Gesendet:</b> Montag<br><b>Betreff:</b> Info</div><div>Inhalt</div>`,
	}
	for name, h := range cases {
		if _, sp, _, _, _ := htmlMailMarkdownSig(h, false); sp.History != "" {
			t.Fatalf("%s: must not fold history: %+v", name, sp)
		}
	}
}

// The reply's own signature stays apart; the quoted sender's belongs to the history.
func TestReaderOwnSignatureBeforeHistory(t *testing.T) {
	h := `<p>Danke!</p><div class="signature">Erika Beispiel<br>Beispiel GmbH</div>` +
		`<div style="border-top:solid #E1E1E1 1.0pt"><b>From:</b> Max<br><b>Sent:</b> Monday</div>` +
		`<p>Frage?</p><div class="moz-signature">Max Muster</div>`
	_, sp, _, _, _ := htmlMailMarkdownSig(h, false)
	if !sp.ok() || !strings.Contains(sp.Sig, "Erika Beispiel") || strings.Contains(sp.Sig, "Max Muster") {
		t.Fatalf("own signature wrong: %+v", sp)
	}
	if !strings.Contains(sp.History, "Max Muster") || strings.Contains(sp.After, "Frage") {
		t.Fatalf("history wrong: %+v", sp)
	}
}

func TestPlainMailFoldsHistory(t *testing.T) {
	cases := map[string]string{
		"outlook": "Passt, danke!\n\nVon: Max <max@example.com>\nGesendet: Montag, 7. Dezember 2026 10:00\nAn: Erika\nBetreff: Frage\n\nFrage?",
		"sep":     "Passt, danke!\n\n-----Original Message-----\nFrom: Max\nFrage?",
		"attr":    "Passt, danke!\n\nAm 07.12.2026 um 10:00 schrieb Max\n<max@example.com>:\n> Frage?",
		"quote":   "Passt, danke!\n\n> Frage?\n> Noch eine?",
	}
	for name, src := range cases {
		sp := plainMailSigSplit(src)
		if !strings.Contains(sp.History, "Frage?") || strings.TrimSpace(sp.Before) != "Passt, danke\\!" {
			t.Fatalf("%s: split wrong: %+v", name, sp)
		}
	}
	// Inline answers between quotes stay as they are.
	if sp := plainMailSigSplit("Hallo\n> Punkt 1?\nJa.\n> Punkt 2?\nNein."); sp.History != "" {
		t.Fatalf("inline reply must not fold: %+v", sp)
	}
	// Signature and history together.
	sp := plainMailSigSplit("Danke!\n\n-- \nErika\n\nAm 07.12.2026 schrieb Max:\n> Frage?")
	if !sp.ok() || sp.Sig != "Erika" || !strings.Contains(sp.History, "Frage?") || strings.Contains(sp.After, "Frage") {
		t.Fatalf("signature + history wrong: %+v", sp)
	}
}

func TestReaderRendersFoldedHistory(t *testing.T) {
	app, _, _ := keymapApp(t)
	app.SetHooks(func(func()) {}, nil, nil, nil, nil)
	rb := buildReaderBody(&backend.MessageDetail{ID: "x", BodyHtml: outlookReplyHTML})
	render := func() *ui.Tester {
		tt := ui.NewTester(func() {
			ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() { app.renderBodyMarkdown("mail-body-x", rb.Markdown, rb.MarkdownSig) })
		}, 900, 700)
		tt.Frame()
		return tt
	}
	tt := render()
	if !tt.HasText("Braucht es dafür eine Lizenz?") || !tt.HasText("Verlauf anzeigen") {
		t.Fatal("new text or history toggle missing")
	}
	if tt.HasText("wir bekommen eine Redirect-Schleife.") {
		t.Fatal("history must start folded")
	}
	tt.Click("Verlauf anzeigen")
	if !app.readerHistOpen["mail-body-x"] {
		t.Fatal("toggle did not open the history")
	}
	tt = render()
	if !tt.HasText("wir bekommen eine Redirect-Schleife.") || !tt.HasText("Verlauf ausblenden") {
		t.Fatal("open history not shown")
	}
}

// Sent HTML leaves the text color to the recipient's client (light and dark mode) and marks the
// signature in a way Outlook keeps.
func TestStyledEmailHTMLDarkModeFriendly(t *testing.T) {
	h := mailengine.BuildStyledEmailHTML(testSigPlain + "\n\nMit `code`.")
	for _, want := range []string{`name="color-scheme" content="light dark"`, `class="signature"`, `data-mdv-sig="1"`} {
		if !strings.Contains(h, want) {
			t.Fatalf("styled HTML misses %q:\n%s", want, h)
		}
	}
	for _, bad := range []string{"#1f2328", "#f3f4f6"} {
		if strings.Contains(strings.ToLower(h), bad) {
			t.Fatalf("styled HTML still forces %s:\n%s", bad, h)
		}
	}
	if sig := composeSignatureBlockHTML("Erika\nBeispiel GmbH"); !strings.Contains(sig, `class="signature"`) {
		t.Fatalf("editor signature block without class: %s", sig)
	}
}
