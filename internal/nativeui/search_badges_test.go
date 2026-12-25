package nativeui

import (
	"testing"

	"github.com/diver80/mailcove/internal/backend"
)

// A search keeps the view it started from, whose badge must not count the search's results.
func TestSearchLeavesBadgesAlone(t *testing.T) {
	app, _, _ := keymapApp(t)
	app.navID, app.focusTotal, app.focusUnread = "focus", 7, 3
	app.searchQuery = "invoice"
	app.lastSearchQuery = "invoice"
	if !app.searchActive() {
		t.Fatal("no search is active")
	}
	req := app.newMessageLoad()
	if !app.applyMessageLoad(req, []backend.MessageHeader{{ID: "a", Unread: true}}, 101) {
		t.Fatal("load dropped")
	}
	if app.focusCount() != 7 || app.focusTotal != 7 || app.focusUnread != 3 {
		t.Errorf("focus shows %d (total %d, unread %d), want 7", app.focusCount(), app.focusTotal, app.focusUnread)
	}
}
