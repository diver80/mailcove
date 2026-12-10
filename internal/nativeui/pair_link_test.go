package nativeui

import (
	"testing"

	"github.com/egoist/mygo/ui"
)

// A transfer link tapped on the phone asks first: nothing is fetched until the user confirms,
// and cancelling forgets the link.
func TestPairingLinkAsksBeforeImport(t *testing.T) {
	app, loop, _ := keymapApp(t)
	tt := ui.NewTester(app.RenderMain, 1200, 800)
	tt.Frame()

	app.OfferPairingLink("https://example.com/mailcove-pair")
	if app.pairLinkOpen {
		t.Fatal("only mailcove-pair links may open the dialog")
	}

	link := "mailcove-pair://v1?k=AAAA&t=bbbb&url=http%3A%2F%2F192.168.1.20%3A41234%2Ftransfer"
	app.OfferPairingLink(link)
	loop.drain()
	tt.Frame()
	if !app.pairLinkOpen || !tt.HasText("Konten vom Computer übernehmen?") || !tt.HasText("Computer: 192.168.1.20") {
		t.Fatalf("confirmation dialog expected, texts=%v", tt.Texts())
	}
	if app.settings.lanBusy || app.settings.lanImportURI != "" {
		t.Fatal("the link must not be fetched before the user confirms")
	}
	if err := tt.Click("Abbrechen"); err != nil {
		t.Fatal(err)
	}
	loop.drain()
	tt.Frame()
	if app.pairLinkOpen || app.pairLinkURI != "" || app.settings.lanBusy {
		t.Fatalf("cancel must close and forget the link: open=%v uri=%q", app.pairLinkOpen, app.pairLinkURI)
	}
}

func TestPairingLinkHost(t *testing.T) {
	if !isPairingLink("MAILCOVE-PAIR://v1?x") || isPairingLink("mailto:a@b.c") {
		t.Fatal("isPairingLink")
	}
	if h := pairingLinkHost("mailcove-pair://v1?url=http%3A%2F%2F10.0.0.5%3A9%2Ft"); h != "10.0.0.5" {
		t.Fatalf("host %q", h)
	}
	if h := pairingLinkHost("mailcove-pair://v1"); h != "" {
		t.Fatalf("host %q", h)
	}
}
