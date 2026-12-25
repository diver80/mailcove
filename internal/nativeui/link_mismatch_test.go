package nativeui

import (
	"sync"
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/diver80/mailcove/internal/backend"
)

func TestLabelHost(t *testing.T) {
	for label, want := range map[string]string{
		"https://www.bank.example/login": "www.bank.example",
		"  bank.de  ":                    "bank.de",
		"www.bank.de/konto":              "www.bank.de",
		"Zur Bank: https://bank.de/x":    "bank.de",
		"ba\u200bnk.de":                  "bank.de",
		"MÜNCHEN.de":                     "xn--mnchen-3ya.de",
		"Click here":                     "",
		"Rechnung 12.2026":               "",
		"v1.2":                           "",
		"Node.js":                        "",
		"README.md":                      "",
		"install.sh":                     "",
		"me@bank.de":                     "",
		"":                               "",
	} {
		if got := labelHost(label); got != want {
			t.Errorf("%q: %q, want %q", label, got, want)
		}
	}
}

func TestMisleadingLabel(t *testing.T) {
	for _, tc := range []struct{ href, label, want string }{
		{"https://evil.com/x", "https://bank.de", "bank.de"},
		{"https://evil.com", "bank.de", "bank.de"},
		{"https://evil.com/", `<span style="display:none">evil.com </span>bank.de`, "bank.de"},
		{"https://bank.de.evil.com/", "bank.de", "bank.de"},
		{"https://xn--pypal-4ve.com/", "paypal.com", "paypal.com"},
		{"https://b.github.io/", "a.github.io", "a.github.io"}, // neighbours on a shared suffix
		{"https://shop.co.uk/", "bank.co.uk", "bank.co.uk"},
		{"http://203.0.113.7/", "bank.de", "bank.de"},
		{"https://click.tracker.com/?u=https%3A%2F%2Fbank.de%2Fx", "bank.de", "bank.de"},
		{"https://login.bank.de/x?a=1&amp;b=2", "www.bank.de", ""},
		{"https://münchen.de/", "xn--mnchen-3ya.de", ""},
		{"https://evil.com/", "Click here", ""},
		{"https://evil.com/", "Rechnung.pdf", ""},
	} {
		msg := &backend.MessageDetail{BodyHtml: `<p><a href="` + tc.href + `">` + tc.label + `</a> <a href="https://other.com">x</a></p>`}
		target := ExtractMessageLinks(msg)[0].URL
		if got := misleadingLabel(msg, target); got != tc.want {
			t.Errorf("%s as %q: %q, want %q", tc.href, tc.label, got, tc.want)
		}
	}
	text := &backend.MessageDetail{BodyText: "> bank.de\r\n> [https://evil.com/x]\r\n"}
	if got := misleadingLabel(text, "https://evil.com/x"); got != "bank.de" {
		t.Errorf("text mail: %q", got)
	}
	if got := passedOnSite("https://click.tracker.com/c?id=1&u=https%253A%252F%252Fbank.de%252Fx"); got != "bank.de" {
		t.Errorf("tracker target: %q", got)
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
