package nativeui

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/diver80/mailcove/internal/backend"
)

// Regression: in Focus, the open mail was auto-marked read; clicking the next row selected it
// while the list was still being drawn, which pruned the read mail from a.messages and made the
// remaining rows of that frame index past the end (index out of range → app crash).
func TestFocusClickAfterAutoReadDoesNotCrash(t *testing.T) {
	for _, phone := range []bool{false, true} {
		app, _, _ := keymapApp(t)
		app.SetHooks(func(fn func()) {}, nil, nil, nil, nil)
		app.storeLang("de")
		app.readOnly = false
		app.engineReady = true
		app.accountsLoaded = true
		app.navID = "focus"
		now := time.Now().Format(time.RFC3339)
		app.messages = []backend.MessageHeader{
			{ID: "m1", Subject: "Erste Mail", From: "a@x.de", Date: now, Unread: true},
			{ID: "m2", Subject: "Zweite Mail", From: "b@x.de", Date: now, Unread: true},
			{ID: "m3", Subject: "Dritte Mail", From: "c@x.de", Date: now, Unread: true},
		}
		app.selectedID = "m1"
		// m1 was opened and auto-marked read in this Focus session.
		app.setLocalRead("m1", true)

		var tt *ui.Tester
		if phone {
			app.phoneRouter().Push(phoneRouteList)
			tt = ui.NewTester(func(c *ui.Context) {
				app.winW, app.winH = 380, 760
				app.renderPhone(c)
			}, 380, 760)
		} else {
			tt = ui.NewTester(app.RenderMain, 1280, 820)
		}
		tt.Frame()
		if err := tt.Click("Zweite Mail"); err != nil {
			t.Fatalf("phone=%v: click: %v", phone, err)
		}
		tt.Frame()
		if app.selectedID != "m2" {
			t.Fatalf("phone=%v: want m2 selected, got %q", phone, app.selectedID)
		}
		for _, m := range app.messages {
			if m.ID == "m1" {
				t.Fatalf("phone=%v: read m1 should have left Focus after moving on", phone)
			}
		}
	}
}
