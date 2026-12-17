package mailengine

import (
	"context"
	"encoding/json"
	"path/filepath"
	"testing"
	"time"

	"github.com/diver80/mailcove/internal/config"
	"github.com/diver80/mailcove/internal/triage"
)

func newTriageJobEngine(t *testing.T, readOnly bool) (*Engine, *config.Config) {
	t.Helper()
	cfg := config.Default()
	cfg.Mailbox.ReadOnly = readOnly
	cfg.Mailbox.TriageAccountIDs = []string{"acc"}
	cfg.Direct.Accounts = []config.DirectAccount{{ID: "other", Email: "me@example.com", Enabled: true, Aliases: nil}}
	eng, err := New(Options{
		DBPath:       filepath.Join(t.TempDir(), "test.db"),
		ConfigLoader: func() (config.Config, error) { return cfg, nil },
		ConfigSaver:  func(c config.Config) error { cfg = c; return nil },
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = eng.Close() })
	ctx := context.Background()
	for _, f := range []StoredFolder{
		{ID: FolderID("acc", "INBOX"), AccountID: "acc", Name: "INBOX", Path: "INBOX", Type: "inbox"},
		{ID: FolderID("acc", "Trash"), AccountID: "acc", Name: "Trash", Path: "Trash", Type: "trash"},
		{ID: FolderID("acc", "Sent"), AccountID: "acc", Name: "Sent", Path: "Sent", Type: "sent"},
	} {
		if err := eng.store.UpsertFolder(ctx, f); err != nil {
			t.Fatal(err)
		}
	}
	return eng, &cfg
}

type applyResp struct {
	Results []TriageApplyResult `json:"results"`
}

func triageApply(t *testing.T, eng *Engine, items ...TriageApplyItem) (applyResp, error) {
	t.Helper()
	raw, err := eng.CallHost(context.Background(), "host.triage.apply", map[string]any{"runId": "run-7", "jobName": "Weihnachten", "items": items})
	var r applyResp
	if err == nil {
		_ = json.Unmarshal(raw, &r)
	}
	return r, err
}

func TestTriageApplyOnlyTouchesInboxMailsAndNeverDeletesForGood(t *testing.T) {
	ctx := context.Background()
	eng, _ := newTriageJobEngine(t, false)
	read := addActivityTestMail(t, eng, 1, "INBOX", "<r@example.com>", "Lesen")
	trash := addActivityTestMail(t, eng, 2, "INBOX", "<t@example.com>", "Weg")
	star := addActivityTestMail(t, eng, 3, "INBOX", "<s@example.com>", "Wichtig")
	snooze := addActivityTestMail(t, eng, 4, "INBOX", "<z@example.com>", "Später")
	inTrash := addActivityTestMail(t, eng, 5, "Trash", "<x@example.com>", "Schon im Papierkorb")

	res, err := triageApply(t, eng,
		TriageApplyItem{ID: read.ID, Action: config.TriageActRead},
		TriageApplyItem{ID: trash.ID, ExpectedMessageID: "t@example.com", Action: config.TriageActTrash},
		TriageApplyItem{ID: star.ID, Action: config.TriageActStar},
		TriageApplyItem{ID: snooze.ID, Action: config.TriageActSnooze, SnoozeUntil: time.Now().Add(24 * time.Hour).Unix()},
		TriageApplyItem{ID: inTrash.ID, Action: config.TriageActTrash},
		TriageApplyItem{ID: star.ID + "x", Action: config.TriageActRead},
	)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]TriageApplyResult{}
	for _, r := range res.Results {
		got[r.ID] = r
	}
	for _, id := range []string{read.ID, trash.ID, star.ID, snooze.ID} {
		if !got[id].OK {
			t.Fatalf("%s not applied: %+v", id, got[id])
		}
	}
	// A mail outside the inbox is refused: trashing it there would delete it for good.
	if got[inTrash.ID].OK || got[inTrash.ID].Error != "not_in_inbox" {
		t.Fatalf("trash item = %+v", got[inTrash.ID])
	}
	if _, err := eng.store.GetMessageHeader(ctx, inTrash.ID); err != nil {
		t.Fatal("mail in the trash was deleted")
	}
	if got[star.ID+"x"].Error != "not_found" {
		t.Fatalf("unknown id = %+v", got[star.ID+"x"])
	}
	if got[trash.ID].ToFolder != "Trash" || got[trash.ID].FromFolder != "INBOX" || !got[trash.ID].WasUnread {
		t.Fatalf("trash result = %+v", got[trash.ID])
	}
	if m, _ := eng.store.GetMessageHeader(ctx, read.ID); !m.Read {
		t.Fatal("not marked read")
	}
	if m, _ := eng.store.GetMessageHeader(ctx, star.ID); !m.Flagged {
		t.Fatal("not starred")
	}

	// The activity names the job and groups the run.
	list, _ := eng.ListActivity(ctx, ActivityQuery{Source: ActivityByTriage})
	if len(list) != 3 {
		t.Fatalf("triage activity = %s", kindsOf(list))
	}
	for _, a := range list {
		if a.SourceName != "Weihnachten" || (a.Kind != ActivityRead && a.Batch != "run-7") {
			t.Fatalf("entry = %+v", a)
		}
	}
	if l, _ := eng.ListActivity(ctx, ActivityQuery{Source: ActivityByUser}); len(l) != 0 {
		t.Fatalf("user activity = %s", kindsOf(l))
	}

	// Presence: the trashed mail left the inbox, the snoozed one is snoozed.
	raw, err := eng.CallHost(ctx, "host.triage.present", map[string]any{"ids": []string{read.ID, trash.ID, snooze.ID, inTrash.ID}})
	if err != nil {
		t.Fatal(err)
	}
	var pr struct {
		Present map[string]triagePresence `json:"present"`
	}
	_ = json.Unmarshal(raw, &pr)
	if len(pr.Present) != 2 || !pr.Present[snooze.ID].Snoozed || pr.Present[read.ID].Unread {
		t.Fatalf("present = %+v", pr.Present)
	}

	// Undo: read and star are taken back, the snooze is cleared.
	raw, err = eng.CallHost(ctx, "host.triage.undo", map[string]any{"items": []TriageUndoItem{
		{LocalID: read.ID, MessageID: "r@example.com", AccountID: "acc", Action: config.TriageActRead, WasUnread: true},
		{LocalID: star.ID, MessageID: "s@example.com", AccountID: "acc", Action: config.TriageActStar},
		{LocalID: snooze.ID, AccountID: "acc", Action: config.TriageActSnooze},
	}})
	if err != nil {
		t.Fatal(err)
	}
	var ur struct {
		Undone []bool `json:"undone"`
	}
	_ = json.Unmarshal(raw, &ur)
	if len(ur.Undone) != 3 || !ur.Undone[0] || !ur.Undone[1] || !ur.Undone[2] {
		t.Fatalf("undone = %v", ur.Undone)
	}
	if m, _ := eng.store.GetMessageHeader(ctx, read.ID); m.Read {
		t.Fatal("still read after undo")
	}
	if m, _ := eng.store.GetMessageHeader(ctx, star.ID); m.Flagged {
		t.Fatal("still starred after undo")
	}
	if m, _ := eng.store.GetMessage(ctx, snooze.ID); m.SnoozedUntil != 0 {
		t.Fatal("still snoozed after undo")
	}
}

func TestTriageApplyRefusesReadOnlyAndForeignAccounts(t *testing.T) {
	eng, cfg := newTriageJobEngine(t, true)
	m := addActivityTestMail(t, eng, 1, "INBOX", "<r@example.com>", "Lesen")
	if _, err := triageApply(t, eng, TriageApplyItem{ID: m.ID, Action: config.TriageActRead}); err == nil {
		t.Fatal("applied in read-only mode")
	}
	if _, err := eng.CallHost(context.Background(), "host.triage.undo", map[string]any{"items": []TriageUndoItem{{LocalID: m.ID, Action: config.TriageActRead, WasUnread: true}}}); err == nil {
		t.Fatal("undid in read-only mode")
	}
	cfg.Mailbox.ReadOnly = false
	cfg.Mailbox.TriageExcludedAccountIDs = []string{"acc"}
	res, err := triageApply(t, eng, TriageApplyItem{ID: m.ID, Action: config.TriageActRead})
	if err != nil || len(res.Results) != 1 || res.Results[0].Error != "account_not_enabled" {
		t.Fatalf("excluded account: %+v, %v", res, err)
	}
}

func TestTriageCollectMarksProtections(t *testing.T) {
	ctx := context.Background()
	eng, cfg := newTriageJobEngine(t, false)
	cfg.Direct.Accounts = []config.DirectAccount{{ID: "acc", Email: "me@example.com", Enabled: true}}
	add := func(m StoredMessage) {
		m.AccountID = "acc"
		m.FolderID = FolderID("acc", m.FolderPath)
		m.DateISO, m.DateUnix = time.Now().Format(time.RFC3339), time.Now().Unix()
		if err := eng.store.UpsertMessage(ctx, m); err != nil {
			t.Fatal(err)
		}
	}
	// The owner wrote to Bob, and replied in Carol's thread.
	add(StoredMessage{ID: "s1", FolderPath: "Sent", UID: 1, From: "me@example.com", To: []string{"Bob <bob@example.com>"}, ThreadID: "t-x"})
	add(StoredMessage{ID: "s2", FolderPath: "Sent", UID: 2, From: "Me <me@example.com>", To: []string{"zed@example.com"}, ThreadID: "t-carol"})
	add(StoredMessage{ID: "i1", FolderPath: "INBOX", UID: 1, From: "Bob <bob@example.com>", Subject: "Hi", ThreadID: "t-bob"})
	add(StoredMessage{ID: "i2", FolderPath: "INBOX", UID: 2, From: "carol@example.com", Subject: "Re: Plan", ThreadID: "t-carol"})
	add(StoredMessage{ID: "i3", FolderPath: "INBOX", UID: 3, From: "promo@shop.example", Subject: "Sale", ThreadID: "t-promo"})
	add(StoredMessage{ID: "i4", FolderPath: "INBOX", UID: 4, From: "cal@example.com", Subject: "Einladung", ThreadID: "t-inv", HasICS: true, Flagged: true})

	raw, err := eng.CallHost(ctx, "host.triage.collect", map[string]any{"protections": true, "max": 50})
	if err != nil {
		t.Fatal(err)
	}
	var col struct {
		Messages []triage.MessageInput `json:"messages"`
	}
	_ = json.Unmarshal(raw, &col)
	got := map[string]triage.MessageInput{}
	for _, m := range col.Messages {
		got[m.ID] = m
	}
	if !got["i1"].KnownSender || got["i1"].OwnThread {
		t.Fatalf("bob = %+v", got["i1"])
	}
	if !got["i2"].OwnThread || got["i2"].KnownSender {
		t.Fatalf("carol = %+v", got["i2"])
	}
	if got["i3"].KnownSender || got["i3"].OwnThread || got["i3"].Invite {
		t.Fatalf("promo = %+v", got["i3"])
	}
	if !got["i4"].Invite || !got["i4"].Flagged {
		t.Fatalf("invite = %+v", got["i4"])
	}

	// Without the flag the scan stays as cheap as before.
	raw, _ = eng.CallHost(ctx, "host.triage.collect", map[string]any{"max": 50})
	col.Messages = nil
	_ = json.Unmarshal(raw, &col)
	for _, m := range col.Messages {
		if m.KnownSender || m.OwnThread {
			t.Fatalf("protections without asking: %+v", m)
		}
	}
}
