package mailengine

import (
	"context"
	"fmt"
	"net"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/emersion/go-imap/v2"

	"github.com/diver80/mailcove/internal/backend"
	"github.com/diver80/mailcove/internal/config"
	"github.com/diver80/mailcove/internal/secretstore"
)

func TestArchiveCopiedCodes(t *testing.T) {
	ctx := context.Background()
	addr, memUser, stop := startTestIMAPServer(t, "me@example.org", "pw")
	defer stop()
	for i := 1; i <= 6; i++ {
		appendMemMsg(t, memUser, "INBOX", fmt.Sprintf("From: a@b.de\nTo: me@example.org\nSubject: Code %d\nMessage-ID: <c%d@x>\n\nYour code is 12345%d\n", i, i, i))
	}
	var mu sync.Mutex
	cfg := config.Default()
	cfg.Mailbox.ReadOnly = false
	set := func(f func(*config.Config)) { mu.Lock(); defer mu.Unlock(); f(&cfg) }
	opts := Options{
		DBPath: filepath.Join(t.TempDir(), "mailcove.db"), Secrets: secretstore.NewMemoryStore(),
		ConfigLoader: func() (config.Config, error) { mu.Lock(); defer mu.Unlock(); return cfg, nil },
		ConfigSaver:  func(c config.Config) error { mu.Lock(); defer mu.Unlock(); cfg = c; return nil },
	}
	eng, err := New(opts)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = eng.Close() }()
	host, port, _ := net.SplitHostPort(addr)
	var p int
	_, _ = fmt.Sscanf(port, "%d", &p)
	acc, err := eng.SaveAccount(ctx, config.DirectAccount{Name: "Test", Email: "me@example.org", IMAPHost: host, IMAPPort: p, IMAPTLS: "plain"}, "pw")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := eng.SyncAccount(ctx, acc.ID, false); err != nil {
		t.Fatal(err)
	}
	inbox := func() int { return countFolder(t, eng, acc.ID, "INBOX") }
	id := func(n int) string {
		t.Helper()
		var id string
		if err := eng.store.db.QueryRow(`SELECT id FROM messages WHERE folder_path='INBOX' AND subject=?`, fmt.Sprintf("Code %d", n)).Scan(&id); err != nil {
			t.Fatal(err)
		}
		return id
	}
	start := time.Now()
	later := start.Add(CodeArchiveDelay + time.Second)
	note := func(n int) {
		t.Helper()
		if err := eng.NoteCodeCopied(ctx, id(n), start); err != nil {
			t.Fatal(err)
		}
	}
	run := func(what string, now time.Time, open string, want int) {
		t.Helper()
		if n, err := eng.ArchiveCopiedCodes(ctx, now, open); err != nil || n != want {
			t.Fatalf("%s: archived %d (%v), want %d", what, n, err, want)
		}
	}
	waiting := func() int { items, _ := eng.codeArchiveItems(ctx); return len(items) }

	note(1)
	if waiting() != 0 {
		t.Fatal("off by default")
	}
	set(func(c *config.Config) { c.App.ArchiveCopiedCodes = true })

	note(1)
	run("an account without an archive folder", later, "", 0)
	if inbox() != 6 || waiting() != 0 {
		t.Fatal("no folder is created, and the mail stays")
	}
	if err := memUser.Create("Archive", nil); err != nil {
		t.Fatal(err)
	}
	if _, err := eng.SyncAccount(ctx, acc.ID, false); err != nil {
		t.Fatal(err)
	}

	note(1)
	run("too early", start.Add(time.Minute), "", 0)
	run("open on screen", later, id(1), 0)
	// After a restart the list is still there.
	other, err := New(opts)
	if err != nil {
		t.Fatal(err)
	}
	if items, err := other.codeArchiveItems(ctx); err != nil || len(items) != 1 {
		t.Fatalf("after a restart: %v %v", items, err)
	}
	_ = other.Close()
	run("due", later, "", 1)
	run("once", later, "", 0)
	if inbox() != 5 {
		t.Fatalf("inbox: %d", inbox())
	}
	acts, err := eng.ListActivity(ctx, ActivityQuery{})
	if err != nil || len(acts) == 0 || acts[0].Kind != ActivityArchive || acts[0].Source != ActivityByAuto || acts[0].Target != "Archive" {
		t.Fatalf("activity: %+v %v", acts, err)
	}

	// Undo brings it back, and it stays.
	if _, err := eng.rpcMessagesUndoMove(ctx, backend.UndoMoveRequest{Items: []backend.UndoMoveItem{{
		AccountID: acc.ID, MessageID: acts[0].MessageID, FromFolderPath: "INBOX", ToFolderPath: "Archive"}}}); err != nil {
		t.Fatal(err)
	}
	if _, err := eng.SyncAccount(ctx, acc.ID, false); err != nil {
		t.Fatal(err)
	}
	run("undone", later, "", 0)
	if inbox() != 6 {
		t.Fatalf("after undo: %d", inbox())
	}

	// Flagged, replied to, read-only, switched off.
	note(2)
	yes := true
	if err := eng.store.UpdateMessageLocal(ctx, id(2), nil, &yes); err != nil {
		t.Fatal(err)
	}
	note(3)
	if err := eng.store.UpsertMessage(ctx, StoredMessage{AccountID: acc.ID, FolderPath: "Sent", UID: 1, MessageID: "r@x", InReplyTo: "c3@x"}); err != nil {
		t.Fatal(err)
	}
	run("flagged and replied to", later, "", 0)
	note(4)
	set(func(c *config.Config) { c.Mailbox.ReadOnly = true })
	run("read-only", later, "", 0)
	set(func(c *config.Config) { c.Mailbox.ReadOnly = false })
	note(5)
	set(func(c *config.Config) { c.App.ArchiveCopiedCodes = false })
	run("switched off", later, "", 0)
	set(func(c *config.Config) { c.App.ArchiveCopiedCodes = true })
	run("nothing is made up for later", later, "", 0)
	if inbox() != 6 || waiting() != 0 {
		t.Fatalf("inbox %d, waiting %d", inbox(), waiting())
	}

	// Snoozed; starred or answered elsewhere, which the local copy does not know yet.
	note(4)
	if err := eng.store.SetMessageSnooze(ctx, id(4), later.Add(time.Hour).Unix()); err != nil {
		t.Fatal(err)
	}
	run("snoozed", later, "", 0)
	appendMemMsg(t, memUser, "INBOX", "From: a@b.de\nTo: me@example.org\nSubject: Code 7\nMessage-ID: <c7@x>\n\nYour code is 1\n", imap.FlagAnswered)
	appendMemMsg(t, memUser, "INBOX", "From: a@b.de\nTo: me@example.org\nSubject: Code 8\nMessage-ID: <c8@x>\n\nYour code is 1\n", imap.FlagFlagged)
	if _, err := eng.SyncAccount(ctx, acc.ID, false); err != nil {
		t.Fatal(err)
	}
	no := false
	if err := eng.store.UpdateMessageLocal(ctx, id(8), nil, &no); err != nil {
		t.Fatal(err)
	}
	note(7)
	note(8)
	run("starred or answered elsewhere", later, "", 0)
	if inbox() != 8 || waiting() != 0 {
		t.Fatalf("inbox %d, waiting %d", inbox(), waiting())
	}

	// The server cannot be reached: tried again, for a day.
	note(6)
	stop()
	if _, err := eng.ArchiveCopiedCodes(ctx, later, ""); err == nil || waiting() != 1 {
		t.Fatalf("offline: %v, waiting %d", err, waiting())
	}
	run("not again at once", later.Add(time.Minute), "", 0)
	if _, _ = eng.ArchiveCopiedCodes(ctx, later.Add(25*time.Hour), ""); waiting() != 0 {
		t.Fatal("given up after a day")
	}
}
