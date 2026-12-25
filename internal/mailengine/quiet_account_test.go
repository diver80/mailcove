package mailengine

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/diver80/mailcove/internal/backend"
	"github.com/diver80/mailcove/internal/config"
	"github.com/diver80/mailcove/internal/secretstore"
)

func TestTakeNewInboxMailSkipsQuietAccountAndAdvancesWatermark(t *testing.T) {
	ctx := context.Background()
	var mu sync.Mutex
	cfg := config.Default()
	cfg.Direct.Accounts = []config.DirectAccount{
		{ID: "acc-news", Name: "Newsletters", Email: "news@example.org", IMAPHost: "imap.example.org", Enabled: true, Quiet: true},
		{ID: "acc-work", Name: "Work", Email: "work@example.org", IMAPHost: "imap.example.org", Enabled: true, Quiet: false},
	}
	eng, err := New(Options{
		DBPath:  filepath.Join(t.TempDir(), "mailcove.db"),
		Secrets: secretstore.NewMemoryStore(),
		ConfigLoader: func() (config.Config, error) {
			mu.Lock()
			defer mu.Unlock()
			return cfg, nil
		},
		ConfigSaver: func(next config.Config) error {
			mu.Lock()
			defer mu.Unlock()
			cfg = next
			return nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = eng.Close() }()

	// Seed INBOX folders and initial mails, then establish baseline watermarks.
	for _, accID := range []string{"acc-news", "acc-work"} {
		if err := eng.store.UpsertFolder(ctx, StoredFolder{
			AccountID:   accID,
			Name:        "INBOX",
			Path:        "INBOX",
			Type:        "inbox",
			UIDValidity: 100,
			UIDNext:     2,
		}); err != nil {
			t.Fatal(err)
		}
		if err := eng.store.UpsertMessage(ctx, StoredMessage{
			AccountID:  accID,
			FolderPath: "INBOX",
			UID:        1,
			Subject:    "Initial " + accID,
			From:       "init@example.org",
			DateISO:    time.Now().UTC().Format(time.RFC3339),
			DateUnix:   time.Now().Unix(),
			Read:       false,
		}); err != nil {
			t.Fatal(err)
		}
	}
	if err := eng.MarkInboxSeen(ctx); err != nil {
		t.Fatalf("MarkInboxSeen: %v", err)
	}

	// Simulate a burst of 60 unread mails in the Quiet account (more than MaxNewInboxMail)
	// plus 1 unread mail in the normal account.
	for uid := uint32(2); uid <= 61; uid++ {
		if err := eng.store.UpsertMessage(ctx, StoredMessage{
			AccountID:  "acc-news",
			FolderPath: "INBOX",
			UID:        uid,
			Subject:    fmt.Sprintf("Newsletter #%d", uid),
			From:       "news@example.org",
			DateISO:    time.Now().UTC().Format(time.RFC3339),
			DateUnix:   time.Now().Unix(),
			Read:       false,
		}); err != nil {
			t.Fatal(err)
		}
	}
	if err := eng.store.UpsertMessage(ctx, StoredMessage{
		AccountID:  "acc-work",
		FolderPath: "INBOX",
		UID:        2,
		Subject:    "Urgent Work Mail",
		From:       "boss@example.org",
		DateISO:    time.Now().UTC().Format(time.RFC3339),
		DateUnix:   time.Now().Unix(),
		Read:       false,
	}); err != nil {
		t.Fatal(err)
	}

	got, err := eng.TakeNewInboxMail(ctx)
	if err != nil {
		t.Fatalf("TakeNewInboxMail: %v", err)
	}
	if len(got) != 1 || got[0].AccountID != "acc-work" || got[0].Subject != "Urgent Work Mail" {
		t.Fatalf("expected only normal account's new mail, got %+v", got)
	}

	// Un-quiet acc-news: previously arrived mails must NOT flood notifications because the
	// watermark advanced while it was quiet.
	mu.Lock()
	cfg.Direct.Accounts[0].Quiet = false
	mu.Unlock()

	gotAfterUnquiet, err := eng.TakeNewInboxMail(ctx)
	if err != nil {
		t.Fatalf("TakeNewInboxMail after un-quiet: %v", err)
	}
	if len(gotAfterUnquiet) != 0 {
		t.Fatalf("un-quieting must not flood old mails, got %d", len(gotAfterUnquiet))
	}

	// A brand-new mail arriving AFTER un-quieting should now be reported normally.
	if err := eng.store.UpsertMessage(ctx, StoredMessage{
		AccountID:  "acc-news",
		FolderPath: "INBOX",
		UID:        62,
		Subject:    "Fresh After Unquiet",
		From:       "news@example.org",
		DateISO:    time.Now().UTC().Format(time.RFC3339),
		DateUnix:   time.Now().Unix(),
		Read:       false,
	}); err != nil {
		t.Fatal(err)
	}
	gotFresh, err := eng.TakeNewInboxMail(ctx)
	if err != nil {
		t.Fatalf("TakeNewInboxMail fresh: %v", err)
	}
	if len(gotFresh) != 1 || gotFresh[0].AccountID != "acc-news" || gotFresh[0].Subject != "Fresh After Unquiet" {
		t.Fatalf("expected fresh mail after un-quiet, got %+v", gotFresh)
	}
}

func TestAccountsListAndStatusExposeColorAndQuietAndEditKeepsReadOnly(t *testing.T) {
	ctx := context.Background()
	var mu sync.Mutex
	cfg := config.Default()
	cfg.Mailbox.ReadOnly = true
	cfg.Direct.Accounts = []config.DirectAccount{
		{
			ID:       "acc-1",
			Name:     "Work",
			Email:    "work@example.org",
			IMAPHost: "imap.example.org",
			SMTPHost: "smtp.example.org",
			Color:    "#7AA2F7",
			Quiet:    true,
			Enabled:  true,
		},
	}
	eng, err := New(Options{
		DBPath:  filepath.Join(t.TempDir(), "mailcove.db"),
		Secrets: secretstore.NewMemoryStore(),
		ConfigLoader: func() (config.Config, error) {
			mu.Lock()
			defer mu.Unlock()
			return cfg, nil
		},
		ConfigSaver: func(next config.Config) error {
			mu.Lock()
			defer mu.Unlock()
			cfg = next
			return nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = eng.Close() }()

	// Edit existing account while ReadOnly is true: ReadOnly must remain true.
	edited := cfg.Direct.Accounts[0]
	edited.Color = "#E0AF68"
	edited.Quiet = true
	saved, err := eng.SaveAccount(ctx, edited, "")
	if err != nil {
		t.Fatalf("SaveAccount: %v", err)
	}
	if saved.Color != "#e0af68" || !saved.Quiet {
		t.Fatalf("saved account mismatch: %+v", saved)
	}
	mu.Lock()
	ro := cfg.Mailbox.ReadOnly
	mu.Unlock()
	if !ro {
		t.Fatal("editing an existing account must never turn mailbox.readOnly off")
	}

	// Verify accounts.list RPC exposes Color and Quiet.
	raw, err := eng.Call(ctx, "accounts.list", nil)
	if err != nil {
		t.Fatalf("accounts.list: %v", err)
	}
	var listRes struct {
		Accounts []backend.Account `json:"accounts"`
	}
	if err := json.Unmarshal(raw, &listRes); err != nil {
		t.Fatal(err)
	}
	if len(listRes.Accounts) != 1 || listRes.Accounts[0].Color != "#e0af68" || !listRes.Accounts[0].Quiet {
		t.Fatalf("accounts.list mismatch: %+v", listRes.Accounts)
	}

	// Verify AccountsStatus exposes Color and Quiet.
	statuses := eng.AccountsStatus(ctx)
	if len(statuses) != 1 || statuses[0].Color != "#e0af68" || !statuses[0].Quiet {
		t.Fatalf("AccountsStatus mismatch: %+v", statuses)
	}
}
