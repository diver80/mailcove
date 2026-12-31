package nativeui

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/diver80/mailcove/internal/backend"
	"github.com/diver80/mailcove/internal/config"
)

func newDrawerApp(t *testing.T) (*parityApp, *ui.Tester) {
	t.Helper()
	app := newParityApp(t, nil, nil)
	app.engineReady = true
	app.accounts = []backend.Account{{ID: "acc1", Name: "Arbeit"}}
	app.folders = []backend.Folder{{ID: "f1", AccountID: "acc1", AccountName: "Arbeit", Name: "Posteingang", Path: "INBOX", Type: "inbox"}}
	app.foldersLoaded = true
	app.messages = []backend.MessageHeader{{ID: "m1", Subject: "Mail m1", From: "Max Muster <max.muster@example.org>", Unread: true}}
	tt := app.phoneTester()
	swipeSettle(tt, 50*time.Millisecond)
	return app, tt
}

func openDrawer(t *testing.T, tt *ui.Tester) {
	t.Helper()
	mustClick(t, tt, "Menü")
	swipeSettle(tt, 300*time.Millisecond)
	if !tt.HasExactText("Posteingang") {
		t.Fatalf("the drawer did not open: %v", tt.Texts())
	}
}

// The phone starts with the mails of Focus. Everything else is in the drawer, back leads from
// another view to Focus, and only there it is left to the system.
func TestPhoneStartsInFocusWithDrawer(t *testing.T) {
	app, tt := newDrawerApp(t)
	r := app.phoneRouter()
	if !tt.HasText("Mail m1") || r.CanGoBack() {
		t.Fatalf("start: %q, %v", r.History(), tt.Texts())
	}

	// Back closes the open drawer and nothing else; so does a tap beside it.
	openDrawer(t, tt)
	assertNoClipping(t, tt, 380, "drawer")
	androidBack(tt, app)
	swipeSettle(tt, 300*time.Millisecond)
	if app.phone.drawer || app.modalOpen() || tt.HasExactText("Posteingang") {
		t.Fatal("back leaves the drawer open")
	}
	openDrawer(t, tt)
	tt.ClickAt(pt(370, 400))
	swipeSettle(tt, 300*time.Millisecond)
	if app.phone.drawer || app.selectedID != "" {
		t.Fatalf("a tap beside the drawer only closes it: open %v, selected %q", app.phone.drawer, app.selectedID)
	}

	// From view to view the history does not grow.
	openDrawer(t, tt)
	mustClick(t, tt, "Posteingang")
	swipeSettle(tt, 300*time.Millisecond)
	if app.navID != "folder:f1" || app.phone.drawer || len(r.History()) != 2 {
		t.Fatalf("folder: view %q, drawer %v, history %q", app.navID, app.phone.drawer, r.History())
	}
	openDrawer(t, tt)
	mustClick(t, tt, "Kalender & Termine")
	swipeSettle(tt, 300*time.Millisecond)
	if app.navID != "calendar" || len(r.History()) != 2 {
		t.Fatalf("calendar: view %q, history %q", app.navID, r.History())
	}
	androidBack(tt, app)
	swipeSettle(tt, 300*time.Millisecond)
	if app.navID != "focus" || r.CanGoBack() {
		t.Fatalf("back from a view: %q, history %q", app.navID, r.History())
	}
}

// Back closes the search in Focus instead of leaving the app.
func TestPhoneBackClosesSearchInFocus(t *testing.T) {
	app, tt := newDrawerApp(t)
	mustClick(t, tt, "Suchen")
	swipeSettle(tt, 100*time.Millisecond)
	if !app.phone.search || !app.phoneRouter().CanGoBack() {
		t.Fatalf("search open %v, history %q", app.phone.search, app.phoneRouter().History())
	}
	mustClick(t, tt, "Zurück")
	swipeSettle(tt, 100*time.Millisecond)
	if app.phone.search || app.phoneRouter().CanGoBack() || app.navID != "focus" {
		t.Fatalf("after back: search %v, history %q", app.phone.search, app.phoneRouter().History())
	}
}

// What the old start screen warned about shows above the mails, and an empty Focus leads
// to the recent mails. (Pulling needs a phone's overscroll, which the Tester has not.)
func TestPhoneFocusShowsStatusAndEmptyState(t *testing.T) {
	app, tt := newDrawerApp(t)
	app.messages = nil
	app.networkOffline = true
	app.notifyUI()
	tt.Frame()
	if !hasTextContaining(tt, "Offline") || !tt.HasText("Nichts Ungelesenes") {
		t.Fatalf("empty and offline: %v", tt.Texts())
	}
	app.networkOffline = false
	app.notifyUI()
	tt.Frame()
	if app.phoneRouter().Title() != app.currentViewTitle() {
		t.Fatalf("page title %q", app.phoneRouter().Title())
	}
	mustClick(t, tt, "Aktuelle Mails anzeigen")
	if app.navID != "recent" {
		t.Fatalf("view %q", app.navID)
	}
	swipeSettle(tt, 100*time.Millisecond)
	if got := app.phoneRouter().Title(); got != "Aktuelle Mails" {
		t.Fatalf("the page title does not follow the view: %q", got)
	}
}

// An engine that fails later says so above the mails already loaded, with a retry.
func TestPhoneShowsEngineFailureAboveMails(t *testing.T) {
	app, tt := newDrawerApp(t)
	app.engineReady, app.lastError = false, "Datenbank nicht erreichbar"
	app.notifyUI()
	tt.Frame()
	if !tt.HasText("Mail m1") || !tt.HasText("Datenbank nicht erreichbar") || !tt.HasText("Erneut versuchen") {
		t.Fatalf("engine failure: %v", tt.Texts())
	}
	assertNoClipping(t, tt, 380, "engine failure")
}

// Without an account the start screen is the setup, with the settings but no empty drawer.
func TestPhoneOnboardingHasNoDrawer(t *testing.T) {
	app := newParityApp(t, &eventDirect{}, func(c *config.Config) { c.Direct.Mode = config.EngineDirect })
	app.engineReady = true
	app.applyLoadedAccounts(nil)
	tt := app.phoneTester()
	tt.Frame()
	if !tt.HasText("E-Mail-Konto hinzufügen") || tt.HasText("Menü") || !tt.HasText("Einstellungen") {
		t.Fatalf("onboarding: %v", tt.Texts())
	}
}

// A window dragged wide with the drawer open must not keep the desktop's keys blocked.
func TestPhoneDrawerEndsWithThePhoneLayout(t *testing.T) {
	app := designReviewApp(t, "diver")
	app.phone.drawer = true
	tt := ui.NewTester(app.RenderMain, 390, 800)
	tt.Frame()
	if !app.phone.drawer {
		t.Fatal("drawer closed by itself")
	}
	tt.Resize(1200, 800)
	tt.Frame()
	tt.Frame()
	if app.phone.drawer || app.modalOpen() {
		t.Fatal("the drawer stays open in the desktop layout")
	}
}
