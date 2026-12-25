package mailengine

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/diver80/mailcove/internal/config"
	"github.com/diver80/mailcove/internal/secretstore"
)

// In quiet hours the background task reports nothing and catches up afterwards.
func TestTakeNewInboxMailWaitsForQuietHours(t *testing.T) {
	ctx := context.Background()
	cfg := config.Default()
	cfg.Direct.Accounts = []config.DirectAccount{{ID: "home", Enabled: true}, {ID: "work", Enabled: true}}
	allDay := config.QuietHours{Enabled: true, Start: "00:00", End: "00:00", SkipAccounts: []string{"work"}}
	eng, err := New(Options{
		DBPath: filepath.Join(t.TempDir(), "mailcove.db"), Secrets: secretstore.NewMemoryStore(),
		ConfigLoader: func() (config.Config, error) { return cfg, nil },
		ConfigSaver:  func(config.Config) error { return nil },
	})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = eng.Close() }()
	add := func(acc string, uid uint32, read bool) {
		t.Helper()
		if err := eng.store.UpsertMessage(ctx, StoredMessage{AccountID: acc, FolderPath: "INBOX", UID: uid, Subject: acc, Read: read}); err != nil {
			t.Fatal(err)
		}
	}
	take := func(want int) []StoredMessage {
		t.Helper()
		got, err := eng.TakeNewInboxMail(ctx)
		if err != nil || len(got) != want {
			t.Fatalf("%d mails (%v), want %d", len(got), err, want)
		}
		return got
	}
	for _, acc := range []string{"home", "work"} {
		if err := eng.store.UpsertFolder(ctx, StoredFolder{AccountID: acc, Name: "INBOX", Path: "INBOX", Type: "inbox", UIDValidity: 7}); err != nil {
			t.Fatal(err)
		}
		add(acc, 1, false)
	}
	cfg.App.QuietHours = allDay
	take(0) // the first run sets the watermarks, quiet or not

	add("home", 2, false)
	add("home", 3, true)
	add("home", 4, false)
	add("work", 2, false)
	if got := take(1); got[0].AccountID != "work" {
		t.Errorf("%+v", got[0])
	}
	take(0)
	cfg.App.QuietHours.Enabled = false
	got := take(2)
	take(0)

	unread, err := eng.StillUnread(ctx, []string{got[0].ID, got[1].ID, "gone"})
	if err != nil || len(unread) != 2 {
		t.Errorf("%v %v", unread, err)
	}
	// Mails seen in the open app are not reported later.
	cfg.App.QuietHours = allDay
	add("home", 5, false)
	if err := eng.MarkInboxSeen(ctx); err != nil {
		t.Fatal(err)
	}
	cfg.App.QuietHours.Enabled = false
	take(0)
}
