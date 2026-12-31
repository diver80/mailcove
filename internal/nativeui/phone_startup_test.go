package nativeui

import (
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/diver80/mailcove/internal/backend"
	"github.com/diver80/mailcove/internal/config"
)

// The phone's start goes from one steady loading screen to the mails of Focus, and the drawer
// holds the place for the folders until they arrive: no retry button while nothing failed, no text replacing
// another, and nothing below the folders jumping down. MAILCOVE_RENDER takes the pictures.
func TestPhoneStartupIsSteady(t *testing.T) {
	app := newParityApp(t, &eventDirect{}, func(c *config.Config) { c.Direct.Mode = config.EngineDirect })
	tt := app.phoneTester()
	shot := func(name string) {
		t.Helper()
		app.notifyUI()
		tt.Frame()
		assertNoClipping(t, tt, 380, name)
		dir := os.Getenv("MAILCOVE_RENDER")
		if dir == "" {
			return
		}
		f, err := os.Create(filepath.Join(dir, "phone-start-"+name+".png"))
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		if err := png.Encode(f, tt.Image()); err != nil {
			t.Fatal(err)
		}
	}
	const loading, retry, wait = "MailCove lädt deine Konten…", "Erneut versuchen", "Ordner werden geladen…"

	app.refreshing, app.loading = true, true
	shot("1-engine")
	before, ok := tt.Find(loading)
	if !ok || tt.HasText(retry) {
		t.Fatalf("starting: want only the loading text: %v", tt.Texts())
	}
	app.engineReady = true
	shot("2-accounts")
	if after, ok := tt.Find(loading); !ok || after != before || tt.HasText(retry) {
		t.Fatalf("the loading screen moved from %v to %v: %v", before, after, tt.Texts())
	}

	app.applyLoadedAccounts([]backend.Account{{ID: "acc1", Name: "Arbeit"}})
	shot("3-mails")
	if after, ok := tt.Find("Lade Nachrichten…"); !ok || after.Y != before.Y || tt.HasText(retry) {
		t.Fatalf("the loading screen moved from %v to %v: %v", before, after, tt.Texts())
	}
	mustClick(t, tt, "Menü")
	swipeSettle(tt, 300*time.Millisecond)
	shot("3-folders")
	if _, ok := tt.Find(wait); !ok {
		t.Fatalf("no placeholders for the folders: %v", tt.Texts())
	}

	app.folders = []backend.Folder{{ID: "f1", AccountID: "acc1", AccountName: "Arbeit", Name: "Posteingang", Path: "INBOX", Type: "inbox"}}
	app.foldersLoaded = true
	shot("4-ready")
	if _, ok := tt.Find(wait); ok || !tt.HasText("Posteingang") {
		t.Fatalf("placeholders must give way to the folders: %v", tt.Texts())
	}

	tt.Wheel(pt(150, 500), 0, 600, false, 0)
	swipeSettle(tt, 300*time.Millisecond)
	shot("4b-tools")
	x := float32(-1)
	for _, label := range []string{"KI-Triage: Vorschläge…", "Archiv & Aufräumen…", "Filterregeln verwalten…"} {
		r, ok := tt.Find(label)
		if !ok || (x >= 0 && r.X != x) {
			t.Errorf("%q at %v, want it left-aligned at x=%v", label, r, x)
		}
		x = r.X
	}

	app.phone.drawer = false
	app.engineReady, app.refreshing, app.lastError = false, false, "Verbindung fehlgeschlagen"
	shot("5-failed")
	if !tt.HasText(retry) || !tt.HasText("Verbindung fehlgeschlagen") {
		t.Fatalf("a failed start offers a retry: %v", tt.Texts())
	}
}
