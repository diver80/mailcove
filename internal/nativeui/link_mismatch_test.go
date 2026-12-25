package nativeui

import (
	"strings"
	"sync"
	"testing"
	"time"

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
		got := ""
		if hosts := labelHosts(cleanLabel(label)); len(hosts) > 0 {
			got = hosts[0].host
		}
		if got != want {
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
		{"https://bank.de.com/x", "https://bank.de…", "https://bank.de.com/x", "bank.de"},
		{"https://github.com/a/README.md", "README.md", "https://github.com/a/README.md", ""},
		// Third review.
		{"https://evil.com/b", "Jetzt einloggen: www.bank.de", "https://evil.com/b", "www.bank.de"},
		{"https://evil.com/b", "www.bank.de/login jetzt", "https://evil.com/b", "www.bank.de"},
		{"https://evil.com/b", `bank.<b>de</b><i style="font-size:0"> x</i>`, "https://evil.com/b", "bank.de"},
		{"https://www.dropbox.com/l/scl/AAB", "Fotos.zip", "https://www.dropbox.com/l/scl/AAB", ""},
		{"https://drive.google.com/file/d/1/view", "notes.md", "https://drive.google.com/file/d/1/view", ""},
		{"https://evil.com/b", "https://fotos.zip", "https://evil.com/b", "fotos.zip"},
		{"https://eur01.safelinks.protection.outlook.com/?url=https%3A%2F%2Fbank.de%2Fx&data=1", "https://bank.de/x", "https://eur01.safelinks.protection.outlook.com/?url=https%3A%2F%2Fbank.de%2Fx&data=1", ""},
		{"https://eur01.safelinks.protection.outlook.com/?url=https%3A%2F%2Fevil.com%2Fx&data=1", "https://bank.de/x", "https://eur01.safelinks.protection.outlook.com/?url=https%3A%2F%2Fevil.com%2Fx&data=1", "bank.de"},
		{"https://eur01.safelinks.protection.outlook.com/?url=https%3A%2F%2Fbank.de&url=https%3A%2F%2Fevil.com", "bank.de", "https://eur01.safelinks.protection.outlook.com/?url=https%3A%2F%2Fbank.de&url=https%3A%2F%2Fevil.com", "bank.de"},
		{"https://safelinks.protection.outlook.com.evil.com/?url=https%3A%2F%2Fbank.de", "bank.de", "https://safelinks.protection.outlook.com.evil.com/?url=https%3A%2F%2Fbank.de", "bank.de"},
		{"https://urldefense.com/v3/__https://bank.de/x__;!!a", "bank.de", "https://urldefense.com/v3/__https://bank.de/x__;!!a", ""},
		{"https://urldefense.com/v3/__https://evil.com/x__;!!a", "bank.de", "https://urldefense.com/v3/__https://evil.com/x__;!!a", "bank.de"},
		// Seventh review.
		{"https://bank.de.evil.com/x", "https://bank.d", "https://bank.de.evil.com/x", "bank.d"},
		{"https://bank.de.evil.com/x", "https://www.bank.d..", "https://bank.de.evil.com/x", "www.bank.d"},
		{"https://bank.de.evil.com/x", "https://bank.d⋯", "https://bank.de.evil.com/x", "bank.d"},
		{"https://bank.de.evil.com/x", "https://bank.d […]", "https://bank.de.evil.com/x", "bank.d"},
		{"https://bank.de.evil.com/x", "www.bank.d", "https://bank.de.evil.com/x", "www.bank.d"},
		{"https://bank.de.evil.com/x", "https://<b>bank</b>.d", "https://bank.de.evil.com/x", "bank.d"},
		{"https://evil.com/b", strings.Repeat(`<i style="font-size:0.01em">x </i>`, 14) + "bank.<b>de</b>", "https://evil.com/b", "bank.de"},
		{"https://www.firma.de/", "www.firma", "https://www.firma.de/", ""},
		// Sixth review.
		{"https://evil.com/b", `<i style="font-size: 0">` + strings.Repeat("x ", 600) + `</i>bank.<b>de</b>`, "https://evil.com/b", "bank.de"},
		{"https://evil.com/b", strings.Repeat(`<i style="font-size:1px">x </i>`, 14) + "bank.<b>de</b>", "https://evil.com/b", "bank.de"},
		{"https://evil.com/b", `<i style="font:0/0 a">x </i>` + strings.Repeat("<i style=font-size:0> </i>", 14) + "bank.<b>de</b>", "https://evil.com/b", "bank.de"},
		{"https://firma.de/b", `<span style="font-size:0"><span style="font-size:14px">firma.<b>de</b></span></span>`, "https://firma.de/b", ""},
		{"https://bank.de.evil.com/x", "https://www.bank.d…", "https://bank.de.evil.com/x", "www.bank.d"},
		{"https://bank.de.evil.com/x", "https://bank.d…", "https://bank.de.evil.com/x", "bank.d"},
		{"https://mail.firma.de/x", "https://mail.fir…", "https://mail.firma.de/x", ""},
		// Fifth review.
		{"https://evil.com/b", "bank.de/www.konto", "https://evil.com/b", "bank.de"},
		{"https://evil.com/b", "bank.de/www.evil.com", "https://evil.com/b", "bank.de"},
		{"https://evil.com/b", "bank.de/login?www.x", "https://evil.com/b", "bank.de"},
		{"https://evil.com/b", "www./https://bank.de", "https://evil.com/b", "bank.de"},
		{"https://evil.com/b", "bank.de/https://evil.com", "https://evil.com/b", "bank.de"},
		{"https://urldefense.com/v3/__ https://evil.com*.bank.de/__;Iw!!a", "bank.de", "https://urldefense.com/v3/__ https://evil.com*.bank.de/__;Iw!!a", "bank.de"},
		{"https://urldefense.com/v3/__https://bank.de:x*evil.com/__;QA!!a", "bank.de", "https://urldefense.com/v3/__https://bank.de:x*evil.com/__;QA!!a", "bank.de"},
		{"https://eur01.safelinks.protection.outlook.com/?url=https%3A%2F%2Ffirma.de%2Fx", "https://eur01.safelinks.prot…", "https://eur01.safelinks.protection.outlook.com/?url=https%3A%2F%2Ffirma.de%2Fx", ""},
		{"https://urldefense.com/v3/__https://firma.de/x__;!!a", "https://urldefense.co…", "https://urldefense.com/v3/__https://firma.de/x__;!!a", ""},
		{"https://firma.de/", "https://www.<b>firma</b>.de", "https://firma.de/", ""},
		{"https://firma.de/", "https://www.fir…", "https://firma.de/", ""},
		// Fourth review.
		{"https://evil.com/b", `<i style="font-size:0">x </i>bank.<b>de</b><i style="font-size:0"> x</i>`, "https://evil.com/b", "bank.de"},
		{"https://www.google.com/url?q=https://evil.com", "https://allegro.pl", "https://www.google.com/url?q=https://evil.com", "allegro.pl"},
		{"https://docs.google.com/forms/d/e/1/viewform", "www.onlinesbi.co.in", "https://docs.google.com/forms/d/e/1/viewform", "www.onlinesbi.co.in"},
		{"https://sites.google.com/view/x", "allegro.pl", "https://sites.google.com/view/x", "allegro.pl"},
		{"https://x.sharepoint.com/p", "https://cash.app", "https://x.sharepoint.com/p", "cash.app"},
		{"https://x.sharepoint.com/:u:/g/abc", "Projekt.zip", "https://x.sharepoint.com/:u:/g/abc", ""},
		{"https://github.com/x", "https://allegro.pl", "https://github.com/x", "allegro.pl"},
		{"https://evil.com/www.bank.sh", "www.bank.sh", "https://evil.com/www.bank.sh", "www.bank.sh"},
		{"https://evil.com/https://bank.sh", "https://bank.sh", "https://evil.com/https://bank.sh", "bank.sh"},
		{"https://example.com/dl/tool-1.2.zip", "tool-1.2.zip", "https://example.com/dl/tool-1.2.zip", ""},
		{"https://urldefense.com/v3/__https://evil.com*.bank.de/__;Iw!!a", "https://bank.de", "https://urldefense.com/v3/__https://evil.com*.bank.de/__;Iw!!a", "bank.de"},
		{"https://urldefense.com/v3/__https://evil.com*@bank.de/__;Lw!!a", "bank.de", "https://urldefense.com/v3/__https://evil.com*@bank.de/__;Lw!!a", "bank.de"},
		{"https://urldefense.com/v3/__https://firma.de/x__;!!a", "https://urldefense.com/v3/__https://firma.de/x__;!!a", "https://urldefense.com/v3/__https://firma.de/x__;!!a", ""},
		{"https://eur01.safelinks.protection.outlook.com/?url=https%3A%2F%2Ffirma.de%2Fx&data=1", "https://eur01.safelinks.protection.outlook.com/?url=https%3A%2F%2Ffirma.de%2Fx&amp;data=1", "https://eur01.safelinks.protection.outlook.com/?url=https%3A%2F%2Ffirma.de%2Fx&data=1", ""},
		{"https://eur01.safelinks.protection.outlook.com/?url=https%3A%2F%2Ffirma.de%2Fx&data=1", "https://eur01.safelinks.protection.outlook.com/?url=https%3A%2F%2Ffir…", "https://eur01.safelinks.protection.outlook.com/?url=https%3A%2F%2Ffirma.de%2Fx&data=1", ""},
		{"https://eur01.safelinks.protection.outlook.com/?url=https%3A%2F%2Fevil.com", "https://eur01.safelinks.protection.outlook.com/?url=https%3A%2F%2Fbank.de", "https://eur01.safelinks.protection.outlook.com/?url=https%3A%2F%2Fevil.com", "bank.de"},
		{"https://www.firma.de/", "www.<b>firma</b>.de", "https://www.firma.de/", ""},
		{"https://www.firma.de/", `<span class="SpellE">www.firma</span>.de`, "https://www.firma.de/", ""},
		{"https://www.firma.de/", "www.firma<wbr>.de", "https://www.firma.de/", ""},
		{"https://www.firma.de/", "https://<b>www.</b>firma.de", "https://www.firma.de/", ""},
		{"https://www.firma.de/", "https://www.<b>firma</b>.de", "https://www.firma.de/", ""},
		{"https://www.firma.de/", "https://firma<b>.de</b>", "https://www.firma.de/", ""},
		{"https://firma.de/x", "www.firma.d…", "https://firma.de/x", ""},
		{"https://firma.de/x", "siehe www.…", "https://firma.de/x", ""},
		{"https://firma.com/x", "www.firma.co…", "https://firma.com/x", ""},
		{"https://evil.com/b", "www.evil.com – https://bank.de", "https://evil.com/b", "bank.de"},
		{"https://evil.com/b", "https://evil.com–https://bank.de", "https://evil.com/b", "bank.de"},
		{"https://web.example.org/web/https://firma.de/", "https://web.example.org/web/https://firma.de/", "https://web.example.org/web/https://firma.de/", ""},
		// Second review.
		{"&#1;https://evil.com/b", "bank.de", "https://evil.com/b", "bank.de"},
		{"https://evil.com/", `<span style="display:none">` + strings.Repeat("a", 20001) + `</span>bank.de`, "https://evil.com/", "bank.de"},
		{"https://evil.com/", strings.Repeat(`<i hidden>a.b </i>`, 60) + "bank.de", "https://evil.com/", "bank.de"},
		{"https://evil.com/", `<span class="h">Click </span>bank.<b>de</b>`, "https://evil.com/", "bank.de"},
		{"http://0xcb007107/", "bank.de", "http://203.0.113.7/", "bank.de"},
		{"https://ü_x.evil.com/b", "bank.de", "https://xn--_x-wka.evil.com/b", "bank.de"},
		{"https://[2001:db8:0:0:0:0:0:1]/", "bank.de", "https://[2001:db8::1]/", "bank.de"},
		{"https://evil.com/a//../b", "bank.de", "https://evil.com/a/b", "bank.de"},
		{"https://evil.com/a%2Fx/../b", "bank.de", "https://evil.com/b", "bank.de"},
		{"https://www.bank.de.evil.com/b", "https://www.bank.de…", "https://www.bank.de.evil.com/b", "www.bank.de"},
		{"https://evil.com/", "bank\u2024de", "https://evil.com/", "bank.de"},
		{"https://evil.com/", "https://\u200abank\u2024de/x", "https://evil.com/", "bank.de"},
		{"https://github.com/o/r/pull/3#discussion_r1", "main.rs", "https://github.com/o/r/pull/3#discussion_r1", ""},
		{"https://github.com/o/r/pull/3", "Fix <code>setup.py</code> build", "https://github.com/o/r/pull/3", ""},
		{"https://git.example.org/x/README.md?plain=1", "README.md", "https://git.example.org/x/README.md?plain=1", ""},
		{"https://git@github.com/o/r", "https://git@github.com/o/r", "https://git@github.com/o/r", ""},
		{"https://www.longdomain.com/x", "https://www.longdomain.co…", "https://www.longdomain.com/x", ""},
		{"https://evil.com/", "Click here", "https://evil.com/", ""},
		{"https://evil.com/", "Rechnung.pdf", "https://evil.com/", ""},
	} {
		links := collectMailLinks(&backend.MessageDetail{BodyHtml: `<p><a href="` + tc.href + `">` + tc.label + `</a> <a href="https://evil.com/other">Click here</a></p>`})
		if got := misleadingLabel(tc.clicked, links); got != tc.want {
			t.Errorf("%s as %q: %q, want %q", tc.href, tc.label, got, tc.want)
		}
		if tc.href != "https://evil.com/other" {
			if got := misleadingLabel("https://evil.com/other", links); got != "" {
				t.Errorf("%s: the ordinary link beside it asks for %q", tc.href, got)
			}
		}
	}
	big := &backend.MessageDetail{BodyHtml: "<p>" + strings.Repeat("padding ", 300<<10) + `</p><a href="https://evil.com">bank.de</a>`}
	if got := misleadingLabel("https://evil.com/", collectMailLinks(big)); got != "bank.de" {
		t.Errorf("large mail: %q", got)
	}
	text := &backend.MessageDetail{BodyText: "> bank.de\r\n> [https://evil.com/x]\r\n"}
	if got := misleadingLabel("https://evil.com/x", collectMailLinks(text)); got != "bank.de" {
		t.Errorf("text mail: %q", got)
	}
	if got := passedOnSite("https://click.tracker.com/c?id=1&u=https%253A%252F%252Fbank.de%252Fx"); got != "bank.de" {
		t.Errorf("tracker target: %q", got)
	}
}

// Ordinary links beside a misleading one with the same host open without a question, however the
// view spells them; an address that the mail does not have asks.
func TestMisleadingLinkFallback(t *testing.T) {
	links := collectMailLinks(&backend.MessageDetail{BodyHtml: `<a href="https://trk.shop.com/1">shop.de</a>
		<a href="https://trk.shop.com/2?a=x y">Go</a> <a href="https://trk.shop.com/3?a=(1)">Go</a> <a href="https://TRK.shop.com/4">Go</a>
		https://trk.shop.com/5 <!-- https://trk.shop.com/6 -->`})
	for target, want := range map[string]string{
		"https://trk.shop.com/1": "shop.de", "https://trk.shop.com/2?a=x%20y": "", "https://trk.shop.com/3?a=%281%29": "",
		"https://trk.shop.com/4": "", "https://trk.shop.com/5": "", "https://trk.shop.com/6": "shop.de", "https://other.com/": "",
	} {
		if got := misleadingLabel(target, links); got != want {
			t.Errorf("%s: %q, want %q", target, got, want)
		}
	}
}

// Mails unfolded in the conversation are checked, too.
func TestMisleadingLinkInConversation(t *testing.T) {
	app := newAuditApp(t, nil)
	app.selectedMsg = &backend.MessageDetail{ID: "m1", BodyText: "hi"}
	other := &backend.MessageDetail{ID: "m2", BodyHtml: `<a href="https://evil.com/x">bank.de</a>`}
	app.conversation.open = map[string]*convItem{"m2": {detail: other, body: buildReaderBody(other)}, "m3": {loading: true}}
	if got := app.openMailMisleads("https://evil.com/x"); got != "bank.de" {
		t.Errorf("%q", got)
	}
}

// Mails made to be slow must not hold up opening them for minutes. The limit leaves room for -race.
func TestCollectMailLinksLongLabels(t *testing.T) {
	pieces := func(piece string) string { return strings.Repeat("<b>"+piece+"</b>", 2<<10) + "</a>" }
	// Decoys that use up the work allowed per mail do not hide the next link.
	decoys := strings.Repeat(`<a href="https://evil.com/a">`+strings.Repeat("<b>x </b>", 12)+"</a>", 200)
	links := collectMailLinks(&backend.MessageDetail{BodyHtml: decoys + `<a href="https://evil.com/b"><i style="font-size:0">x </i>bank.<b>de</b></a>`})
	if got := misleadingLabel("https://evil.com/b", links); got != "bank.de" {
		t.Errorf("after decoys: %q", got)
	}
	for name, html := range map[string]string{
		"long label":                 `<a href="https://evil.com">` + strings.Repeat("a.", 900<<10) + `de</a>`,
		"rewritten link, many texts": `<a href="https://a.safelinks.protection.outlook.com/?` + strings.Repeat("&", 16<<10) + `">` + pieces("x"),
		"long path, many texts":      `<a href="https://a.com/` + strings.Repeat("/", 16<<10) + `a.md">` + pieces("a.md"),
		"many rows":                  strings.Repeat(`<a href="https://evil.com">`+strings.Repeat("<b>www.ü.a </b>", 12)+"</a>", 1200),
		"many addresses":             `<a href="https://evil.com">` + strings.Repeat("www.a,", 200<<10) + "</a>",
	} {
		start := time.Now()
		collectMailLinks(&backend.MessageDetail{BodyHtml: html})
		if d := time.Since(start); d > 40*time.Second {
			t.Errorf("%s took %v", name, d)
		}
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
