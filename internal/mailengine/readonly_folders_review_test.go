package mailengine

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/diver80/mailcove/internal/config"
	"github.com/diver80/mailcove/internal/secretstore"
)

// Review fix round 2026-12-23 (stream C): engine-level read-only gate and account-scoped folder
// operations. Covers 02-security F4, 03-engine H1/M2, 01-ux H2 (engine part) and 05-code F1.

// newReadOnlyReviewEngine returns an engine over an in-memory config with two disabled accounts
// whose IMAP hosts are unreachable (a dial attempt fails fast instead of hanging).
func newReadOnlyReviewEngine(t *testing.T, readOnly bool) (*Engine, *config.Config) {
	t.Helper()
	cfg := config.Default()
	cfg.Mailbox.ReadOnly = readOnly
	cfg.Direct.Mode = config.EngineDirect
	for _, id := range []string{"acc-a", "acc-b"} {
		cfg.Direct.Accounts = append(cfg.Direct.Accounts, config.DirectAccount{
			ID: id, Name: id, Email: id + "@example.org",
			IMAPHost: "127.0.0.1", IMAPPort: 1, IMAPTLS: "none",
			SMTPHost: "127.0.0.1", SMTPPort: 1, SMTPTLS: "none",
			// Disabled: no background sync worker dials while the test runs.
			Enabled: false,
		})
	}
	eng, err := New(Options{
		DBPath:       filepath.Join(t.TempDir(), "ro_review.db"),
		Secrets:      secretstore.NewMemoryStore(),
		ConfigLoader: func() (config.Config, error) { return cfg, nil },
		ConfigSaver:  func(c config.Config) error { cfg = c; return nil },
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = eng.Close() })
	return eng, &cfg
}

func seedFolderWithMail(t *testing.T, eng *Engine, accID, path, typ string) StoredFolder {
	t.Helper()
	ctx := context.Background()
	f := StoredFolder{ID: accID + "|" + path, AccountID: accID, Name: path, Path: path, Delimiter: "/", Type: typ}
	if err := eng.store.UpsertFolder(ctx, f); err != nil {
		t.Fatal(err)
	}
	if err := eng.store.UpsertMessage(ctx, StoredMessage{
		ID: f.ID + "|1", AccountID: accID, FolderID: f.ID, FolderPath: path, UID: 1,
		Subject: "keep me", From: "x@example.org",
		DateISO: time.Now().UTC().Format(time.RFC3339), DateUnix: time.Now().Unix(),
	}); err != nil {
		t.Fatal(err)
	}
	return f
}

// folderOps runs the five folder operations against accountID.
func folderOps(eng *Engine, accountID, folderID string) map[string]error {
	ctx := context.Background()
	out := map[string]error{}
	out["CreateFolder"] = eng.CreateFolder(ctx, accountID, "Neu")
	out["RenameFolder"] = eng.RenameFolder(ctx, accountID, folderID, "Umbenannt")
	out["DeleteFolder"] = eng.DeleteFolder(ctx, accountID, folderID)
	_, out["EmptyTrash"] = eng.EmptyTrash(ctx, accountID)
	_, out["EmptySpam"] = eng.EmptySpam(ctx, accountID)
	return out
}

// TestFolderOpsUnknownAccountNeverFallsBack: a stale/unknown account ID must return not_found and
// leave every other account untouched (it used to fall back to the first enabled account).
func TestFolderOpsUnknownAccountNeverFallsBack(t *testing.T) {
	eng, cfg := newReadOnlyReviewEngine(t, false)
	// Make acc-b the "first enabled account" the old fallback would have picked.
	cfg.Direct.Accounts[1].Enabled = true
	ctx := context.Background()
	trash := seedFolderWithMail(t, eng, "acc-b", "Trash", "trash")
	spam := seedFolderWithMail(t, eng, "acc-b", "Junk", "junk")
	proj := seedFolderWithMail(t, eng, "acc-b", "Projekte", "")

	for _, id := range []string{"gone-account", ""} {
		for op, err := range folderOps(eng, id, "Projekte") {
			if err == nil || !strings.HasPrefix(err.Error(), "not_found:") {
				t.Errorf("%s(%q): want not_found error, got %v", op, id, err)
			}
		}
	}
	for _, f := range []StoredFolder{trash, spam, proj} {
		if n := eng.store.CountFolderMessages(ctx, f.ID); n != 1 {
			t.Errorf("folder %s of the other account was touched: %d messages left", f.Path, n)
		}
	}
}

// TestFolderOpsBlockedInReadOnly: the engine itself refuses folder writes in read-only mode,
// for a valid account, before any IMAP dial or local cache change.
func TestFolderOpsBlockedInReadOnly(t *testing.T) {
	eng, _ := newReadOnlyReviewEngine(t, true)
	ctx := context.Background()
	trash := seedFolderWithMail(t, eng, "acc-a", "Trash", "trash")
	spam := seedFolderWithMail(t, eng, "acc-a", "Junk", "junk")
	proj := seedFolderWithMail(t, eng, "acc-a", "Projekte", "")

	for op, err := range folderOps(eng, "acc-a", proj.ID) {
		if err == nil || !strings.HasPrefix(err.Error(), "read_only:") {
			t.Errorf("%s in read-only: want read_only error, got %v", op, err)
		}
	}
	if err := eng.MarkSpam(ctx, proj.ID+"|1"); err == nil || !strings.HasPrefix(err.Error(), "read_only:") {
		t.Errorf("MarkSpam in read-only: want read_only error, got %v", err)
	}
	for _, f := range []StoredFolder{trash, spam, proj} {
		if n := eng.store.CountFolderMessages(ctx, f.ID); n != 1 {
			t.Errorf("read-only: folder %s changed locally: %d messages left", f.Path, n)
		}
	}
}

const roReviewInvite = "BEGIN:VCALENDAR\r\nVERSION:2.0\r\nMETHOD:REQUEST\r\nPRODID:-//Test//Test//EN\r\nBEGIN:VEVENT\r\nUID:ro-invite-1@acme.de\r\nDTSTART:20261125T140000Z\r\nDTEND:20261125T150000Z\r\nSUMMARY:Review\r\nORGANIZER;CN=Alice:mailto:alice@acme.de\r\nATTENDEE;CN=A:mailto:acc-a@example.org\r\nEND:VEVENT\r\nEND:VCALENDAR\r\n"

func seedInviteMail(t *testing.T, eng *Engine) {
	t.Helper()
	if err := eng.store.UpsertMessage(context.Background(), StoredMessage{
		ID: "m-ro-invite", AccountID: "acc-a", FolderID: "acc-a|INBOX", FolderPath: "INBOX", UID: 7,
		Subject: "Einladung: Review", From: "Alice <alice@acme.de>", To: []string{"acc-a@example.org"},
		DateISO: time.Now().UTC().Format(time.RFC3339), DateUnix: time.Now().Unix(),
		BodyFetched: true, HasICS: true, ICSBody: roReviewInvite,
	}); err != nil {
		t.Fatal(err)
	}
}

// TestRespondMessageICSBlockedInReadOnly: RSVP must neither send, queue a REPLY, write a
// calendar nor record anything while the mailbox is read-only.
func TestRespondMessageICSBlockedInReadOnly(t *testing.T) {
	eng, _ := newReadOnlyReviewEngine(t, true)
	ctx := context.Background()
	seedInviteMail(t, eng)
	// A local copy that a "decline" would delete.
	if _, err := eng.ImportICSBytes(ctx, LocalCalendarID, []byte(roReviewInvite)); err != nil {
		t.Fatalf("local import must stay allowed in read-only: %v", err)
	}

	for _, status := range []string{"accepted", "tentative", "declined"} {
		res, err := eng.RespondMessageICS(ctx, "m-ro-invite", LocalCalendarID, status)
		if err == nil || !strings.HasPrefix(err.Error(), "read_only:") {
			t.Fatalf("RespondMessageICS(%s) in read-only: want read_only error, got res=%+v err=%v", status, res, err)
		}
		if res.ReplySent || res.ImportedCount != 0 {
			t.Fatalf("RespondMessageICS(%s) acted in read-only: %+v", status, res)
		}
	}
	if items, _ := eng.store.ListOutbox(ctx); len(items) != 0 {
		t.Fatalf("read-only RSVP queued a reply: %+v", items)
	}
	if evs, _ := eng.store.ListRawEvents(ctx, []string{LocalCalendarID}); len(evs) != 1 {
		t.Fatalf("read-only decline changed the local calendar: %d events", len(evs))
	}
	if acts, _ := eng.ListActivity(ctx, ActivityQuery{Kinds: []string{ActivityRSVP}}); len(acts) != 0 {
		t.Fatalf("read-only RSVP was logged as done: %+v", acts)
	}
	if n, err := eng.ImportMessageICS(ctx, "m-ro-invite", LocalCalendarID); err == nil || !strings.HasPrefix(err.Error(), "read_only:") || n != 0 {
		t.Fatalf("ImportMessageICS in read-only: want read_only error, got n=%d err=%v", n, err)
	}
}

// TestImportICSBytesRemoteBlockedInReadOnly: an import into a CalDAV/Google calendar is a
// server write and is refused in read-only mode; the local calendar stays importable.
func TestImportICSBytesRemoteBlockedInReadOnly(t *testing.T) {
	eng, _ := newReadOnlyReviewEngine(t, true)
	ctx := context.Background()
	for _, c := range []StoredCalendar{
		{ID: "caldav-ro", Name: "Work DAV", Source: "caldav"},
		{ID: "gcal-ro", Name: "Work Google", Source: "google"},
	} {
		if err := eng.store.UpsertCalendar(ctx, c); err != nil {
			t.Fatal(err)
		}
		n, err := eng.ImportICSBytes(ctx, c.ID, []byte(roReviewInvite))
		if err == nil || !strings.HasPrefix(err.Error(), "read_only:") || n != 0 {
			t.Fatalf("ImportICSBytes(%s) in read-only: want read_only error, got n=%d err=%v", c.Source, n, err)
		}
	}
	if n, err := eng.ImportICSBytes(ctx, LocalCalendarID, []byte(roReviewInvite)); err != nil || n != 1 {
		t.Fatalf("local ImportICSBytes in read-only: n=%d err=%v", n, err)
	}
}

// TestSaveAccountKeepsReadOnly: editing an existing account, or adding a further one, must not
// switch read-only off; only the very first account (onboarding) may.
func TestSaveAccountKeepsReadOnly(t *testing.T) {
	ctx := context.Background()
	eng, cfg := newReadOnlyReviewEngine(t, true)

	acc := cfg.Direct.Accounts[0]
	acc.Name = "Signatur-Tippfehler korrigiert"
	if _, err := eng.SaveAccount(ctx, acc, ""); err != nil {
		t.Fatal(err)
	}
	if !cfg.Mailbox.ReadOnly {
		t.Fatal("editing an existing account switched read-only off")
	}
	if _, err := eng.SaveAccount(ctx, config.DirectAccount{Email: "third@example.org", IMAPHost: "127.0.0.1", IMAPPort: 1, SMTPHost: "127.0.0.1", SMTPPort: 1}, ""); err != nil {
		t.Fatal(err)
	}
	if !cfg.Mailbox.ReadOnly {
		t.Fatal("adding a further account switched read-only off")
	}
	if len(cfg.Direct.Accounts) != 3 || cfg.Direct.Accounts[0].Name != "Signatur-Tippfehler korrigiert" {
		t.Fatalf("accounts not saved: %+v", cfg.Direct.Accounts)
	}
}

// TestSaveFirstAccountLiftsReadOnly: onboarding (no account before) keeps today's behaviour.
func TestSaveFirstAccountLiftsReadOnly(t *testing.T) {
	ctx := context.Background()
	eng, cfg := newReadOnlyReviewEngine(t, true)
	cfg.Direct.Accounts = nil
	acc, err := eng.SaveAccount(ctx, config.DirectAccount{Email: "first@example.org", IMAPHost: "127.0.0.1", IMAPPort: 1, SMTPHost: "127.0.0.1", SMTPPort: 1}, "")
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Mailbox.ReadOnly {
		t.Fatal("first account must switch the read-only default off (onboarding)")
	}
	// Turning it back on and then editing that account keeps it on.
	cfg.Mailbox.ReadOnly = true
	acc.Name = "Privat"
	if _, err := eng.SaveAccount(ctx, acc, ""); err != nil {
		t.Fatal(err)
	}
	if !cfg.Mailbox.ReadOnly {
		t.Fatal("editing the only account switched read-only off")
	}
}
