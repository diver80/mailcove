package nativeui

import (
	"math"
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/diver80/mailcove/internal/backend"
)

// The decluttered desktop layout: workspaces in the icon rail, no version, tabs or ⌘K button
// in the top bar, a single ✦ AI trigger, a single-row reading toolbar without Summarize or
// AI ▾, and a footer with the sync time and "? Shortcuts" instead of the key legend.
func TestDeclutteredLayoutAcceptance(t *testing.T) {
	app, loop, _ := keymapApp(t)
	app.appVersion = "0.7.13"
	app.selectedID = "m1"
	app.selectedMsg = &backend.MessageDetail{MessageHeader: app.messages[0], BodyText: "Hallo"}
	app.showCopilot = true
	tt := ui.NewTester(app.RenderMain, 1280, 820)
	tt.Frame()

	for _, want := range []string{"Neue E-Mail", "Mail", "Kalender", "Menü & Einstellungen", formatShortcuts("Befehlspalette öffnen (⌘K)"), "Kürzel", "Weitere Aktionen"} {
		if _, ok := tt.Find(want); !ok {
			t.Fatalf("%q missing, texts=%v", want, tt.Texts())
		}
	}
	for _, gone := range []string{"v0.7.13", "Zusammenfassen", "KI ▾", "Formatiert", "Verbunden (IMAP)", "Nächste/Vorige"} {
		if tt.HasExactText(gone) {
			t.Fatalf("%q must be gone from the main window, texts=%v", gone, tt.Texts())
		}
	}

	// Only one ✦ AI trigger: the top bar's toggle.
	triggers := 0
	for _, a := range tt.AccessAll() {
		if a.Name == "KI" {
			triggers++
		}
	}
	if triggers != 1 {
		t.Fatalf("expected exactly one AI trigger, got %d", triggers)
	}

	// The reading toolbar stays on one row while the AI panel is open.
	reply, ok1 := tt.Find("Antworten (r)")
	more, ok2 := tt.Find("Weitere Aktionen")
	if !ok1 || !ok2 || math.Abs(float64(reply.Y-more.Y)) > 2 {
		t.Fatalf("toolbar must be a single row: reply=%+v more=%+v", reply, more)
	}

	// The AI toggle closes and reopens the panel; the model drawer starts collapsed.
	if app.copilotModelOpen {
		t.Fatal("provider & model settings must start collapsed")
	}
	if err := tt.Click("KI"); err != nil {
		t.Fatal(err)
	}
	loop.drain()
	tt.Frame()
	if app.showCopilot {
		t.Fatal("the AI toggle must close the panel")
	}

	// "? Shortcuts" opens the compact shortcuts dialog.
	if err := tt.Click("Tastenkürzel"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !app.shortcutsOpen || !tt.HasText("Tastenkürzel") || !tt.HasText("Befehlspalette") {
		t.Fatalf("shortcuts dialog expected, open=%v texts=%v", app.shortcutsOpen, tt.Texts())
	}
}

// The AI panel's context chip follows the selected mail; its × switches the assistant to the
// whole mailbox (no selected mail in the request) until the mail is attached again.
func TestCopilotMailContextChip(t *testing.T) {
	app, loop, _ := keymapApp(t)
	app.showCopilot = true
	app.selectedID = "m1"
	app.selectedMsg = &backend.MessageDetail{MessageHeader: app.messages[0], BodyText: "Hallo"}
	tt := ui.NewTester(app.RenderMain, 1380, 860)
	tt.Frame()

	chipHas := func(subject string) bool {
		_, ok := tt.Find("Mail-Kontext: " + subject)
		return ok
	}
	if !chipHas("Eins") || app.copilotContextID() != "m1" {
		t.Fatalf("chip with the open mail expected, ctx=%q texts=%v", app.copilotContextID(), tt.Texts())
	}

	// Selecting another mail updates the chip.
	app.selectedID = "m2"
	app.selectedMsg = &backend.MessageDetail{MessageHeader: app.messages[1], BodyText: "Hi"}
	app.notifyUI()
	loop.drain()
	tt.Frame()
	if !chipHas("Zwei") || app.copilotContextID() != "m2" {
		t.Fatalf("chip must follow the selection, ctx=%q", app.copilotContextID())
	}

	if err := tt.Click("Mail-Kontext entfernen"); err != nil {
		t.Fatal(err)
	}
	loop.drain()
	tt.Frame()
	if !app.copilotMailDetached() || app.copilotContextID() != "" || !tt.HasText("+ Aktuelle Mail anhängen") {
		t.Fatalf("detached global mode expected, ctx=%q texts=%v", app.copilotContextID(), tt.Texts())
	}
	if tt.HasText("Zusammenfassen und nächsten Schritt vorschlagen") {
		t.Fatal(`"This email" must not be offered while the mail is detached`)
	}

	if err := tt.Click("+ Aktuelle Mail anhängen"); err != nil {
		t.Fatal(err)
	}
	loop.drain()
	tt.Frame()
	if app.copilotMailDetached() || app.copilotContextID() != "m2" || !chipHas("Zwei") {
		t.Fatalf("re-attached mail expected, ctx=%q", app.copilotContextID())
	}

	// Detaching holds for that mail only: the next mail opened is the context again.
	if err := tt.Click("Mail-Kontext entfernen"); err != nil {
		t.Fatal(err)
	}
	loop.drain()
	app.selectedID = "m3"
	app.selectedMsg = &backend.MessageDetail{MessageHeader: app.messages[2], BodyText: "Drei"}
	app.notifyUI()
	loop.drain()
	tt.Frame()
	if app.copilotContextID() != "m3" || !chipHas("Drei") {
		t.Fatalf("another mail must be attached again, ctx=%q", app.copilotContextID())
	}
}

// In a narrow window the open AI panel folds the folder sidebar away; the smart boxes move into
// the icon rail, and the sidebar toggle brings the sidebar back for the session without
// changing the saved preference.
func TestAIPanelFoldsTheSidebarInNarrowWindows(t *testing.T) {
	app, loop, _ := keymapApp(t)
	app.showCopilot = true
	tt := ui.NewTester(app.RenderMain, 1380, 860)
	tt.Frame()
	if !app.sidebarHidden() || tt.HasText("Abos aufräumen") {
		t.Fatal("the AI panel must fold the sidebar away below the threshold")
	}
	if _, ok := tt.Find("Action / Warten"); !ok {
		t.Fatalf("smart boxes expected in the rail, texts=%v", tt.Texts())
	}
	// Recent Mail (unfiltered) stays reachable, for what Focus let slip through.
	if err := tt.Click("Aktuelle Mails"); err != nil {
		t.Fatalf("Recent Mail expected in the rail: %v", err)
	}
	loop.drain()
	tt.Frame()
	if app.navID != "recent" {
		t.Fatalf("the rail entry must open Recent Mail, nav=%q", app.navID)
	}
	if err := tt.Click("Action / Warten"); err != nil {
		t.Fatal(err)
	}
	loop.drain()
	tt.Frame()
	if app.navID != "action" {
		t.Fatalf("the rail entry must open the box, nav=%q", app.navID)
	}

	if err := tt.Click("Seitenleiste ein/aus"); err != nil {
		t.Fatal(err)
	}
	loop.drain()
	tt.Frame()
	if app.sidebarHidden() || app.hideSidebar || !tt.HasText("Abos aufräumen") {
		t.Fatalf("the toggle must bring the sidebar back, hidden=%v pref=%v", app.sidebarHidden(), app.hideSidebar)
	}

	// Closing the AI panel or a wide window keeps the sidebar.
	app.sidebarPeek = false
	app.showCopilot = false
	app.notifyUI()
	loop.drain()
	tt.Frame()
	if app.sidebarHidden() {
		t.Fatal("without the AI panel the sidebar stays")
	}
	app.showCopilot = true
	tt.Resize(1800, 900)
	app.notifyUI()
	loop.drain()
	tt.Frame()
	if app.sidebarHidden() {
		t.Fatal("a wide window keeps the sidebar next to the AI panel")
	}
}
