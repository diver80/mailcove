package nativeui

import (
	"strings"
	"sync"
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/diver80/mailcove/internal/backend"
)

func TestLabelHost(t *testing.T) {
	for label, want := range map[string]string{
		"https://www.bank.example/login":  "www.bank.example",
		"  bank.de  ":                     "bank.de",
		"www.bank.de/konto":               "www.bank.de",
		"Zur Bank: https://bank.de/x":     "bank.de",
		"https://bank.de, jetzt":          "bank.de",
		"Siehe https://bank.de; weiter":   "bank.de",
		"https://bank.de…":                "bank.de",
		"https://bank.de/100%":            "bank.de",
		"https://bank.de@evil.com":        "bank.de",
		"bank.de/%":                       "bank.de",
		"bank.de ↗":                       "bank.de",
		"bank.de*":                        "bank.de",
		"ba\u200bnk.de":                   "bank.de",
		"\u202abank\u200e\u2063.de\u202c": "bank.de",
		"bank。de":                         "bank.de",
		"MÜNCHEN.de":                      "xn--mnchen-3ya.de",
		"allegro.pl":                      "allegro.pl",
		"claude.ai":                       "claude.ai",
		"a.github.io":                     "a.github.io",
		"Click here":                      "",
		"Rechnung 12.2026":                "",
		"v1.2":                            "",
		"Node.js":                         "",
		"me@bank.de":                      "",
		"":                                "",
	} {
		if got, _ := labelHost(label); got != want {
			t.Errorf("%q: %q, want %q", label, got, want)
		}
	}
}

func TestMisleadingLinks(t *testing.T) {
	// clicked is the address as the view reports it.
	for _, tc := range []struct{ href, label, clicked, want string }{
		{"https://evil.com/x", "https://bank.de", "https://evil.com/x", "bank.de"},
		{"https://evil.com", "bank.de", "https://evil.com/", "bank.de"},
		{"https://bank.de.evil.com/", "bank.de", "https://bank.de.evil.com/", "bank.de"},
		{"https://xn--pypal-4ve.com/", "paypal.com", "https://xn--pypal-4ve.com/", "paypal.com"},
		{"https://b.github.io/", "a.github.io", "https://b.github.io/", "a.github.io"},
		{"https://shop.co.uk/", "bank.co.uk", "https://shop.co.uk/", "bank.co.uk"},
		{"https://click.tracker.com/?u=https%3A%2F%2Fbank.de%2Fx", "bank.de", "https://click.tracker.com/?u=https%3A%2F%2Fbank.de%2Fx", "bank.de"},
		// Written oddly, reported plainly.
		{"https://evil.com/?a&amp;amp;b", "bank.de", "https://evil.com/?a&b", "bank.de"},
		{"https://evil.com/&amp;#98;", "bank.de", "https://evil.com/b", "bank.de"},
		{"https://evil.com/a/../b", "bank.de", "https://evil.com/b", "bank.de"},
		{"https://evil.com/a/%2e%2e/b", "bank.de", "https://evil.com/b", "bank.de"},
		{"https://evil.com:443/b", "bank.de", "https://evil.com/b", "bank.de"},
		{`https://evil.com\b`, "bank.de", "https://evil.com/b", "bank.de"},
		{"https://evil.com/?q=ü%zz", "bank.de", "https://evil.com/?q=%C3%BC%zz", "bank.de"},
		{"http://3405803783/", "bank.de", "http://203.0.113.7/", "bank.de"},
		{"https://x@EVIL.com/b", "bank.de", "https://x@evil.com/b", "bank.de"},
		{"https://ev&#9;il.com/b", "bank.de", "https://evil.com/b", "bank.de"},
		// Hidden parts, pieces and pictures.
		{"https://evil.com/", `<span style="display:none">evil.com </span>bank.de`, "https://evil.com/", "bank.de"},
		{"https://evil.com/", `<span class="preheader">bank.de</span>`, "https://evil.com/", "bank.de"},
		{"https://evil.com/", `<span class="h">Click </span>bank.de`, "https://evil.com/", "bank.de"},
		{"https://evil.com/", `<img src="cid:q" alt="bank.de">`, "https://evil.com/", "bank.de"},
		{"https://evil.com/bank.pl", "bank.pl", "https://evil.com/bank.pl", "bank.pl"},
		// Honest ones.
		{"https://login.bank.de/x?a=1&amp;b=2", "www.bank.de", "https://login.bank.de/x?a=1&b=2", ""},
		{"https://münchen.de/", "xn--mnchen-3ya.de", "https://xn--mnchen-3ya.de/", ""},
		{"https://www.longdomain.com/very/long", "https://www.longdomain.com/ve…", "https://www.longdomain.com/very/long", ""},
		{"https://bank.de.com/x", "https://bank.de…", "https://bank.de.com/x", ""},
		{"https://github.com/a/README.md", "README.md", "https://github.com/a/README.md", ""},
		{"https://evil.com/", "Click here", "https://evil.com/", ""},
		{"https://evil.com/", "Rechnung.pdf", "https://evil.com/", ""},
	} {
		msg := &backend.MessageDetail{BodyHtml: `<p><a href="` + tc.href + `">` + tc.label + `</a> <a href="https://evil.com/other">Click here</a></p>`}
		if got := misleadingLabel(msg, misleadingLinks(msg), tc.clicked); got != tc.want {
			t.Errorf("%s as %q: %q, want %q", tc.href, tc.label, got, tc.want)
		}
		if tc.href != "https://evil.com/other" {
			if got := misleadingLabel(msg, misleadingLinks(msg), "https://evil.com/other"); got != "" {
				t.Errorf("%s: the ordinary link beside it asks for %q", tc.href, got)
			}
		}
	}
	big := &backend.MessageDetail{BodyHtml: "<p>" + strings.Repeat("padding ", 300<<10) + `</p><a href="https://evil.com">bank.de</a>`}
	if got := misleadingLabel(big, misleadingLinks(big), "https://evil.com/"); got != "bank.de" {
		t.Errorf("large mail: %q", got)
	}
	text := &backend.MessageDetail{BodyText: "> bank.de\r\n> [https://evil.com/x]\r\n"}
	if got := misleadingLabel(text, misleadingLinks(text), "https://evil.com/x"); got != "bank.de" {
		t.Errorf("text mail: %q", got)
	}
	if got := passedOnSite("https://click.tracker.com/c?id=1&u=https%253A%252F%252Fbank.de%252Fx"); got != "bank.de" {
		t.Errorf("tracker target: %q", got)
	}
}

// Addresses reach the browser as the mail wrote them.
func TestMarkdownDestKeepsEntityLikeText(t *testing.T) {
	if got := markdownDest("https://a.de/?a=1&b=2&copy;=3"); got != "https://a.de/?a=1&b=2&amp;copy;=3" {
		t.Error(got)
	}
}

func TestMisleadingLinkAsksFirst(t *testing.T) {
	for _, phone := range []bool{false, true} {
		app := newParityApp(t, nil, nil)
		var mu sync.Mutex
		var opened []string
		orig := openExternalURLFn
		openExternalURLFn = func(u string) error {
			mu.Lock()
			defer mu.Unlock()
			opened = append(opened, u)
			return nil
		}
		count := func() int {
			mu.Lock()
			defer mu.Unlock()
			return len(opened)
		}
		w, h := 1280, 800
		if phone {
			w, h = 390, 800
		}
		app.selectedMsg = &backend.MessageDetail{BodyHtml: `<a href="https://evil.com">bank.de</a> <a href="https://good.com/a">Click here</a>`}
		app.engineReady = true
		tt := ui.NewTester(app.RenderMain, float32(w), float32(h))
		tt.Frame()
		if !app.HandleReaderHTMLLink("https://evil.com/") { // as a web view writes it
			t.Fatal("link not handled")
		}
		app.waitFor(t, "the question", func() bool { return app.linkWarn.open })
		tt.Frame()
		if !app.linkWarn.open || !app.modalOpen() || count() != 0 {
			t.Fatalf("phone %v: no question; opened %d", phone, count())
		}
		for _, s := range []string{"evil.com", "bank.de"} {
			if _, ok := tt.Find(s); !ok {
				t.Errorf("phone %v: %q not shown", phone, s)
			}
		}
		tt.Click(app.tr("Abbrechen", "Cancel"))
		tt.Frame()
		if app.linkWarn.open || count() != 0 {
			t.Fatalf("phone %v: cancel opened the link", phone)
		}
		app.bodyMarkdownOpts().OnLink("https://evil.com")
		app.waitFor(t, "the question", func() bool { return app.linkWarn.open })
		tt.Frame()
		tt.Click(app.tr("Trotzdem öffnen", "Open anyway"))
		app.bodyMarkdownOpts().OnLink("https://good.com/a")
		app.waitFor(t, "links opened", func() bool { return count() == 2 })
		if app.linkWarn.open {
			t.Error("an ordinary link asked")
		}
		openExternalURLFn = orig
	}
}
