package mailengine

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/diver80/mailcove/internal/config"
	"github.com/diver80/mailcove/internal/events"
	"github.com/diver80/mailcove/internal/secretstore"
)

func TestParseRawMessageExtractsListUnsubscribePost(t *testing.T) {
	raw := "From: Newsletter <news@example.com>\r\n" +
		"To: me@example.org\r\n" +
		"Subject: Weekly Issue\r\n" +
		"Message-ID: <issue1@example.com>\r\n" +
		"List-Unsubscribe: <https://example.com/u?a=1,2>, <mailto:unsub@example.com>\r\n" +
		"List-Unsubscribe-Post: List-Unsubscribe=One-Click\r\n" +
		"Content-Type: text/plain; charset=utf-8\r\n\r\n" +
		"Hello reader\r\n"

	parsed, err := ParseRawMessage([]byte(raw))
	if err != nil {
		t.Fatalf("ParseRawMessage: %v", err)
	}
	if parsed.Headers["list-unsubscribe-post"] != "List-Unsubscribe=One-Click" {
		t.Fatalf("expected list-unsubscribe-post header, got %+v", parsed.Headers)
	}
	if parsed.Headers["list-unsubscribe"] != "<https://example.com/u?a=1,2>, <mailto:unsub@example.com>" {
		t.Fatalf("unexpected list-unsubscribe header: %q", parsed.Headers["list-unsubscribe"])
	}
}

func TestListSubscriptionsMultiAccountCommaURIAndDotArchives(t *testing.T) {
	ctx := context.Background()
	cfg := config.Default()
	cfg.Direct.Accounts = []config.DirectAccount{
		{ID: "acc-1", Name: "Work", Email: "work@example.org"},
		{ID: "acc-2", Name: "Personal", Email: "me@example.net"},
	}
	eng, err := New(Options{
		DBPath:       filepath.Join(t.TempDir(), "mailcove.db"),
		Secrets:      secretstore.NewMemoryStore(),
		Events:       events.NewHub(),
		ConfigLoader: func() (config.Config, error) { return cfg, nil },
		ConfigSaver:  func(config.Config) error { return nil },
	})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = eng.Close() }()

	_ = eng.store.UpsertFolder(ctx, StoredFolder{ID: "acc-1:INBOX", AccountID: "acc-1", Path: "INBOX", Name: "INBOX", Type: "inbox"})
	_ = eng.store.UpsertFolder(ctx, StoredFolder{ID: "acc-2:INBOX", AccountID: "acc-2", Path: "INBOX", Name: "INBOX", Type: "inbox"})
	_ = eng.store.UpsertFolder(ctx, StoredFolder{ID: "acc-1:INBOX.Archive", AccountID: "acc-1", Path: "INBOX.Archive", Name: "Archive"})
	_ = eng.store.UpsertFolder(ctx, StoredFolder{ID: "acc-1:Archive.2025", AccountID: "acc-1", Path: "Archive.2025", Name: "2025"})

	now := time.Now()
	_ = eng.store.UpsertMessage(ctx, StoredMessage{
		ID: "a1-m1", AccountID: "acc-1", FolderID: "acc-1:INBOX", FolderPath: "INBOX",
		UID: 1, MessageID: "<s1@shared.io>", Subject: "Work Digest",
		From: "Shared Digest <news@shared.io>", To: []string{"work@example.org"},
		DateISO: now.Format(time.RFC3339), DateUnix: now.Unix(), BodyFetched: true,
		Headers: map[string]string{
			"list-unsubscribe":      "<https://x.test/u?a=1,2>, <mailto:unsub1@x.test>",
			"list-unsubscribe-post": "List-Unsubscribe=One-Click",
		},
	})
	_ = eng.store.UpsertMessage(ctx, StoredMessage{
		ID: "a2-m1", AccountID: "acc-2", FolderID: "acc-2:INBOX", FolderPath: "INBOX",
		UID: 1, MessageID: "<s2@shared.io>", Subject: "Personal Digest",
		From: "Shared Digest <news@shared.io>", To: []string{"me@example.net"},
		DateISO: now.Add(-time.Minute).Format(time.RFC3339), DateUnix: now.Add(-time.Minute).Unix(), BodyFetched: true,
		Headers: map[string]string{
			"list-unsubscribe": "<https://x.test/u?b=3>",
		},
	})
	_ = eng.store.UpsertMessage(ctx, StoredMessage{
		ID: "dot-arch-1", AccountID: "acc-1", FolderID: "acc-1:INBOX.Archive", FolderPath: "INBOX.Archive",
		UID: 2, MessageID: "<arch1@old.io>", Subject: "Old INBOX.Archive",
		From: "Old Archive <old1@old.io>", To: []string{"work@example.org"},
		DateISO: now.Format(time.RFC3339), DateUnix: now.Unix(), BodyFetched: true,
		Headers: map[string]string{"list-unsubscribe": "<https://old1.io/u>"},
	})
	_ = eng.store.UpsertMessage(ctx, StoredMessage{
		ID: "dot-arch-2", AccountID: "acc-1", FolderID: "acc-1:Archive.2025", FolderPath: "Archive.2025",
		UID: 3, MessageID: "<arch2@old.io>", Subject: "Old Archive.2025",
		From: "Old Archive 2 <old2@old.io>", To: []string{"work@example.org"},
		DateISO: now.Format(time.RFC3339), DateUnix: now.Unix(), BodyFetched: true,
		Headers: map[string]string{"list-unsubscribe": "<https://old2.io/u>"},
	})

	subs, err := eng.ListSubscriptions(ctx, "")
	if err != nil {
		t.Fatalf("ListSubscriptions: %v", err)
	}
	if len(subs) != 2 {
		t.Fatalf("expected 2 per-account summaries and excluded dot-archives, got %+v", subs)
	}
	byAcc := map[string]SubscriptionSummary{}
	for _, s := range subs {
		byAcc[s.AccountID] = s
	}
	if byAcc["acc-1"].UnsubscribeHTTPS != "https://x.test/u?a=1,2" || !byAcc["acc-1"].OneClick {
		t.Fatalf("acc-1 unexpected summary (comma URI / OneClick): %+v", byAcc["acc-1"])
	}
	if byAcc["acc-2"].UnsubscribeHTTPS != "https://x.test/u?b=3" || byAcc["acc-2"].OneClick {
		t.Fatalf("acc-2 unexpected summary: %+v", byAcc["acc-2"])
	}
}

func TestListWaitingReplyExternalCCAndWakeNoDoubleWake(t *testing.T) {
	ctx := context.Background()
	cfg := config.Default()
	cfg.Direct.Accounts = []config.DirectAccount{
		{
			ID: "acc-1", Email: "me@example.org",
			Aliases: []config.AccountAlias{{Email: "alias@example.org"}},
		},
	}
	eng, err := New(Options{
		DBPath:       filepath.Join(t.TempDir(), "mailcove.db"),
		Secrets:      secretstore.NewMemoryStore(),
		Events:       events.NewHub(),
		ConfigLoader: func() (config.Config, error) { return cfg, nil },
		ConfigSaver:  func(config.Config) error { return nil },
	})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = eng.Close() }()

	_ = eng.store.UpsertFolder(ctx, StoredFolder{ID: "acc-1:INBOX", AccountID: "acc-1", Path: "INBOX", Name: "INBOX", Type: "inbox"})
	_ = eng.store.UpsertFolder(ctx, StoredFolder{ID: "acc-1:Sent", AccountID: "acc-1", Path: "Sent", Name: "Sent", Type: "sent"})

	now := time.Now()
	fourDaysAgo := now.Add(-4 * 24 * time.Hour)
	_ = eng.store.UpsertMessage(ctx, StoredMessage{
		ID: "m-cc-wait", AccountID: "acc-1", FolderID: "acc-1:Sent", FolderPath: "Sent",
		UID: 1, MessageID: "<cc-wait@example.org>", ThreadID: "th-cc",
		Subject: "Copy to partner", From: "me@example.org",
		To: []string{"alias@example.org"}, CC: []string{"Partner <partner@external.de>"},
		DateISO: fourDaysAgo.Format(time.RFC3339), DateUnix: fourDaysAgo.Unix(), Read: true,
	})
	waiting, err := eng.ListWaitingReplyMessages(ctx, "acc-1")
	if err != nil {
		t.Fatalf("ListWaitingReplyMessages: %v", err)
	}
	if len(waiting) != 1 || waiting[0].ID != "m-cc-wait" {
		t.Fatalf("expected CC external recipient to qualify for waiting-reply, got %+v", waiting)
	}

	_ = eng.store.UpsertMessage(ctx, StoredMessage{
		ID: "m-wake-guard", AccountID: "acc-1", FolderID: "acc-1:INBOX", FolderPath: "INBOX",
		UID: 2, MessageID: "<wake-guard@example.org>", ThreadID: "th-wake",
		Subject: "Snoozed", From: "partner@external.de", To: []string{"me@example.org"},
		DateISO: now.Add(-time.Hour).Format(time.RFC3339), DateUnix: now.Add(-time.Hour).Unix(), Read: true,
	})
	if err := eng.SnoozeMessage(ctx, "m-wake-guard", now.Add(-time.Minute).Unix()); err != nil {
		t.Fatal(err)
	}
	woken1, wasRead, err := eng.store.wakeExpiredSnoozed(ctx, now.Unix())
	if err != nil || len(woken1) != 1 || woken1[0].ID != "m-wake-guard" || !wasRead["m-wake-guard"] {
		t.Fatalf("first wakeExpiredSnoozed unexpected: woken=%+v wasRead=%v err=%v", woken1, wasRead, err)
	}
	woken2, _, err := eng.store.wakeExpiredSnoozed(ctx, now.Unix())
	if err != nil || len(woken2) != 0 {
		t.Fatalf("second wakeExpiredSnoozed must not double-wake: woken=%+v err=%v", woken2, err)
	}
}
