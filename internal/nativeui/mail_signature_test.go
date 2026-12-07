package nativeui

import (
	"strings"
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/diver80/mailcove/internal/backend"
	"github.com/diver80/mailcove/internal/mailengine"
)

const testSigPlain = "Hallo Emre,\n\nanbei die Infos.\n\nViele Grüße\nFrank\n\n-- \nFrank Hess\navono AG\nTheodor-Heuss-Straße 25 · 70174 Stuttgart · Germany\nT +49 711 28 07 57 194\nM +49 179 11 14 50 9\nE frank.hess@example.com\nW avono.de\n\nSitz: Stuttgart · HRB 264862\nVorstand: A. B."

// MailCove's own styled mails mark the signature, so the reading view shows it apart (smaller,
// muted) instead of as one paragraph per line under the message.
func TestReaderSplitsOwnStyledSignature(t *testing.T) {
	h := mailengine.BuildStyledEmailHTML(testSigPlain)
	rb := buildReaderBody(&backend.MessageDetail{ID: "x", BodyText: testSigPlain, BodyHtml: h})
	sp := rb.MarkdownSig
	if !sp.ok() {
		t.Fatalf("signature not recognized:\n%s", rb.Markdown)
	}
	if !strings.Contains(sp.Before, "Viele Grüße") || strings.Contains(sp.Before, "Frank Hess") {
		t.Fatalf("text before the signature is wrong:\n%s", sp.Before)
	}
	for _, want := range []string{"Frank Hess", "avono AG", "frank.hess@example.com", "HRB 264862"} {
		if !strings.Contains(sp.Sig, want) {
			t.Fatalf("signature misses %q:\n%s", want, sp.Sig)
		}
	}
	// The whole Markdown (copy, AI, conversation) is unchanged and complete.
	if !strings.Contains(rb.Markdown, "Viele Grüße") || !strings.Contains(rb.Markdown, "Frank Hess") {
		t.Fatalf("full Markdown lost text:\n%s", rb.Markdown)
	}
	// The text version cuts at the "-- " delimiter.
	if ps := rb.PlainSig; !ps.ok() || !strings.Contains(ps.Sig, "Frank Hess") || strings.Contains(ps.Before, "Frank Hess") {
		t.Fatalf("plain signature split wrong: %+v", ps)
	}
}

func TestReaderSplitsThunderbirdAndGmailSignatures(t *testing.T) {
	cases := map[string]string{
		"thunderbird": `<p>Hallo</p><p>Gruß<br>Max</p><div class="moz-signature">-- <br>Max Mustermann<br>Acme GmbH</div>`,
		"gmail":       `<div dir="ltr">Hallo<br>Gruß Max<br><span class="gmail_signature_prefix">-- </span><br><div dir="ltr" class="gmail_signature">Max Mustermann<br>Acme GmbH</div></div>`,
	}
	for name, h := range cases {
		_, sp, _, _, _ := htmlMailMarkdownSig(h, false)
		if !sp.ok() || !strings.Contains(sp.Sig, "Max Mustermann") {
			t.Fatalf("%s: signature not recognized: %+v", name, sp)
		}
		if strings.HasPrefix(sp.Sig, "-") || strings.HasPrefix(sp.Sig, `\-`) {
			t.Fatalf("%s: delimiter left at the signature's start: %q", name, sp.Sig)
		}
		if strings.HasSuffix(sp.Before, "-") || strings.Contains(sp.Before, "Mustermann") {
			t.Fatalf("%s: text before the signature is wrong: %q", name, sp.Before)
		}
	}
}

// A signature inside quoted history belongs to the quote, not to this mail's sender.
func TestReaderIgnoresSignatureInsideQuote(t *testing.T) {
	h := `<p>Danke!</p><blockquote><p>Alt</p><div class="moz-signature">Anderer Absender</div></blockquote>`
	if _, sp, _, _, _ := htmlMailMarkdownSig(h, false); sp.ok() {
		t.Fatalf("quoted signature must not be split out: %+v", sp)
	}
}

func TestPlainSignatureStopsAtQuotedHistory(t *testing.T) {
	src := "Kurz und gut.\n\n-- \nMax\nAcme\n\nAm 01.12.2026 schrieb Erika:\n> Frage?"
	before, sig, after, ok := splitPlainSignature(src)
	if !ok || strings.TrimSpace(before) != "Kurz und gut." || sig != "Max\nAcme" || !strings.Contains(after, "schrieb Erika") {
		t.Fatalf("split = %q | %q | %q (%v)", before, sig, after, ok)
	}
	if _, _, _, ok := splitPlainSignature("a\n-- \n" + strings.Repeat("line\n", plainSigMaxLines+1)); ok {
		t.Fatal("a delimiter followed by a long text is not a signature")
	}
	if _, _, _, ok := splitPlainSignature("no delimiter here\n--- not one"); ok {
		t.Fatal("no delimiter, no signature")
	}
}

func TestReaderRendersSignatureBlock(t *testing.T) {
	app, _, _ := keymapApp(t)
	app.SetHooks(func(func()) {}, nil, nil, nil, nil)
	h := mailengine.BuildStyledEmailHTML(testSigPlain)
	rb := buildReaderBody(&backend.MessageDetail{ID: "x", BodyText: testSigPlain, BodyHtml: h})
	tt := ui.NewTester(func() {
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() { app.renderBodyMarkdown("mail-body-x", rb.Markdown, rb.MarkdownSig) })
	}, 900, 700)
	tt.Frame()
	for _, want := range []string{"Viele Grüße", "Frank Hess", "avono AG"} {
		if !tt.HasText(want) {
			t.Fatalf("reading view misses %q", want)
		}
	}
}
