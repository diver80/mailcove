package nativeui

import (
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/diver80/mailcove/internal/backend"
	"github.com/diver80/mailcove/internal/config"
)

// A folder's name takes all the room up to its unread count, instead of being cut at half of it.
func TestFolderNameUsesTheRowsWidth(t *testing.T) {
	cfg := config.Default()
	app := NewApp(Options{ConfigLoader: func() (config.Config, error) { return cfg, nil }})
	sel := ui.NewSignal("")
	tt := ui.NewTester(func() {
		ui.Sidebar(sel, func() {
			app.renderFolderRow(folderRow{Folder: backend.Folder{ID: "f1", AccountID: "a1", Name: "Posteingang", Path: "INBOX", Type: "inbox", UnreadCount: 3}})
		})
	}, 200, 200)
	tt.Frame()
	name, ok := tt.Find("Posteingang")
	badge, ok2 := tt.Find("3")
	if !ok || !ok2 {
		t.Fatalf("texts: %v", tt.Texts())
	}
	if gap := badge.X - (name.X + name.W); gap > 20 {
		t.Fatalf("%.0f px between the name and the count are unused: name %+v, count %+v", gap, name, badge)
	}
}
