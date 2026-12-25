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
	req := app.newMessageLoad()
	if !app.applyMessageLoad(req, []backend.MessageHeader{{ID: "a", Unread: true}}, 101) {
		t.Fatal("load dropped")
	}
	if app.unreadCount() != 3 {
		t.Errorf("unread %d, want 3", app.unreadCount())
	}
	if app.focusCount() != 7 || app.focusTotal != 7 || app.focusUnread != 3 {
		t.Errorf("focus shows %d (total %d, unread %d), want 7", app.focusCount(), app.focusTotal, app.focusUnread)
	}
}

// Focus holds nothing of the trash, so reading a hit there does not change its counts.
func TestReadingTrashHitLeavesFocusCounts(t *testing.T) {
	app, _, _ := keymapApp(t)
	app.navID, app.focusTotal, app.focusUnread, app.listSearched = "focus", 7, 3, true
	app.messages = []backend.MessageHeader{{ID: "t1", AccountID: "acc1", Folder: "Trash", Unread: true}}
	app.setLocalRead("t1", true)
	if app.focusTotal != 7 || app.focusUnread != 3 {
		t.Errorf("total %d, unread %d, want 7 and 3", app.focusTotal, app.focusUnread)
	}
}
