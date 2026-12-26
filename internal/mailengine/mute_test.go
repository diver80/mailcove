package mailengine

import (
	"context"
	"encoding/json"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/diver80/mailcove/internal/backend"
	"github.com/diver80/mailcove/internal/config"
	"github.com/diver80/mailcove/internal/events"
	"github.com/diver80/mailcove/internal/secretstore"
	"github.com/diver80/mailcove/internal/triage"
)

func muteEngine(t *testing.T) (*Engine, *backend.Client, *events.Hub) {
	t.Helper()
	cfg := config.Default()
	cfg.Mailbox.ReadOnly = false
	cfg.Direct.Accounts = []config.DirectAccount{{ID: "acc", Name: "Work", Email: "me@example.org", IMAPHost: "imap.example.org", Enabled: true}}
	load := func() (config.Config, error) { return cfg, nil }
	bus := events.NewHub()
	eng, err := New(Options{DBPath: filepath.Join(t.TempDir(), "mailcove.db"), Secrets: secretstore.NewMemoryStore(), ConfigLoader: load, Events: bus})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = eng.Close() })
	ctx := context.Background()
	for _, f := range []StoredFolder{
		{AccountID: "acc", Name: "INBOX", Path: "INBOX", Type: "inbox", UIDValidity: 1},
		{AccountID: "acc", Name: "Müll", Path: "Müll", Type: "trash", UIDValidity: 1},
	} {
		if err := eng.store.UpsertFolder(ctx, f); err != nil {
			t.Fatal(err)
		}
	}
	return eng, backend.New(backend.Options{LoadConfig: load, Engine: eng}), bus
}

func addMail(t *testing.T, e *Engine, id string, uid uint32, inReplyTo string, flagged bool) StoredMessage {
	t.Helper()
	m := StoredMessage{
		ID: id, AccountID: "acc", FolderPath: "INBOX", UID: uid, MessageID: id + "@x", InReplyTo: inReplyTo, Subject: "Subject " + id,
		From: "Anna <Anna@Example.com>", Flagged: flagged, DateISO: time.Now().UTC().Format(time.RFC3339), DateUnix: time.Now().Unix(),
	}
	if err := e.store.UpsertMessage(context.Background(), m); err != nil {
		t.Fatal(err)
	}
	return m
}

func TestMutedConversationStaysOutOfFocusAndNotifications(t *testing.T) {
	ctx := context.Background()
	eng, bc, bus := muteEngine(t)
	addMail(t, eng, "root", 1, "", false)
	addMail(t, eng, "other", 2, "", false)
	if err := eng.MarkInboxSeen(ctx); err != nil {
		t.Fatal(err)
	}
	focus := func() []string {
		t.Helper()
		page, err := bc.Messages(ctx, backend.MessagesFilter{UnreadOrFlagged: true, ExcludeMuted: true, Limit: 50})
		if err != nil {
			t.Fatal(err)
		}
		var ids []string
		for _, m := range page.Messages {
			ids = append(ids, m.ID)
		}
		slices.Sort(ids)
		if page.Total != len(ids) {
			t.Fatalf("total %d of %v", page.Total, ids)
		}
		return ids
	}
	changed, err := bc.MuteConversations(ctx, []string{"root", "gone"}, true)
	if err != nil || !slices.Equal(changed, []string{"root"}) {
		t.Fatalf("mute: %v %v", changed, err)
	}
	if again, _ := bc.MuteConversations(ctx, []string{"root"}, true); len(again) != 0 {
		t.Fatalf("muted twice: %v", again)
	}

	reply := addMail(t, eng, "reply", 3, "root@x", false)
	addMail(t, eng, "starred", 4, "root@x", true)
	fresh := addMail(t, eng, "fresh", 5, "", false)
	if got := focus(); !slices.Equal(got, []string{"fresh", "other", "starred"}) {
		t.Fatalf("Focus: %v", got)
	}
	got, err := eng.TakeNewInboxMail(ctx)
	if err != nil || len(got) != 1 || got[0].ID != "fresh" {
		t.Fatalf("background notifications: %+v %v", got, err)
	}
	id, ch := bus.Subscribe()
	defer bus.Unsubscribe(id)
	eng.publishNewMailEvent("acc", []StoredMessage{reply, fresh})
	raw := (<-ch).Data
	var ev struct{ Messages []backend.MessageHeader }
	if err := json.Unmarshal(raw, &ev); err != nil || len(ev.Messages) != 2 || !ev.Messages[0].Muted || ev.Messages[1].Muted {
		t.Fatalf("mail.new: %s %v", raw, err)
	}
	page, err := bc.Messages(ctx, backend.MessagesFilter{Limit: 50})
	if err != nil || len(page.Messages) != 5 {
		t.Fatalf("other lists keep the mails: %+v %v", page, err)
	}
	for _, m := range page.Messages {
		if want := m.ID == "root" || m.ID == "reply" || m.ID == "starred"; m.Muted != want {
			t.Errorf("%s muted = %v", m.ID, m.Muted)
		}
	}
	if d, err := bc.MessageWithOptions(ctx, "reply", backend.MessageOptions{}); err != nil || !d.Muted {
		t.Fatalf("open mail: %+v %v", d.Muted, err)
	}

	if changed, err := bc.MuteConversations(ctx, []string{"reply"}, false); err != nil || !slices.Equal(changed, []string{"reply"}) {
		t.Fatalf("unmute: %v %v", changed, err)
	}
	if got := focus(); len(got) != 5 {
		t.Fatalf("Focus after unmuting: %v", got)
	}
}

// A late mail that joins two conversations keeps the muted one muted.
func TestMuteSurvivesJoinedConversations(t *testing.T) {
	ctx := context.Background()
	for _, muted := range []string{"a", "b"} {
		s := openTestStore(t)
		for _, m := range []StoredMessage{
			testMail("a", "INBOX", "a@x", "", "", "A", 100),
			testMail("b", "INBOX", "b@x", "", "", "B", 200),
		} {
			if err := s.UpsertMessage(ctx, m); err != nil {
				t.Fatal(err)
			}
		}
		if _, err := s.SetThreadsMuted(ctx, []string{muted}, true); err != nil {
			t.Fatal(err)
		}
		if err := s.UpsertMessage(ctx, testMail("c", "INBOX", "c@x", "b@x", "a@x b@x", "C", 300)); err != nil {
			t.Fatal(err)
		}
		got, err := s.MutedMessages(ctx, []string{"a", "b", "c"})
		if err != nil || len(got) != 3 {
			t.Fatalf("muted %s: %v %v", muted, got, err)
		}
		if _, err := s.SetThreadsMuted(ctx, []string{"c"}, false); err != nil {
			t.Fatal(err)
		}
		if got, _ := s.MutedMessages(ctx, []string{"a", "b", "c"}); len(got) != 0 {
			t.Fatalf("still muted: %v", got)
		}
	}
}

func TestBlockSender(t *testing.T) {
	ctx := context.Background()
	eng, bc, _ := muteEngine(t)
	mail := addMail(t, eng, "m", 1, "", false)
	if _, err := bc.FilterUpsert(ctx, backend.FilterUpsertRequest{AccountID: "acc", Name: "Older", Enabled: true}); err != nil {
		t.Fatal(err)
	}
	block := func(sender string, on, want bool) {
		t.Helper()
		if changed, err := bc.BlockSender(ctx, "acc", sender, "Blocked senders", on); err != nil || changed != want {
			t.Fatalf("block %s %v: changed %v, %v", sender, on, changed, err)
		}
	}
	filters := func() []StoredFilter {
		t.Helper()
		fs, err := eng.store.ListFilters(ctx, "acc")
		if err != nil {
			t.Fatal(err)
		}
		return fs
	}
	block("Anna <anna@example.com>", true, true)
	block("ANNA@example.com", true, false)
	fs := filters()
	if len(fs) != 2 || fs[0].Name != "Blocked senders" || len(fs[0].Conditions) != 1 || fs[0].Actions[0].TargetFolderPath != "Müll" {
		t.Fatalf("rule: %+v", fs)
	}
	if !matchFilterAgainstMessage(fs[0], mail) {
		t.Fatal("the rule does not match the sender")
	}
	other := mail
	other.From = "Joanna <joanna@example.com>"
	if matchFilterAgainstMessage(fs[0], other) {
		t.Fatal("the rule matches another sender")
	}
	if d, err := bc.MessageWithOptions(ctx, "m", backend.MessageOptions{}); err != nil || !d.SenderBlocked {
		t.Fatalf("open mail: %v %v", d.SenderBlocked, err)
	}

	// Found again under a new name; a second sender joins it.
	if _, err := bc.FilterUpsert(ctx, backend.FilterUpsertRequest{Mode: "replace", ExistingName: fs[0].Name, Name: "Nope", AccountID: "acc",
		Enabled: true, Conditions: fs[0].Conditions, Actions: fs[0].Actions}); err != nil {
		t.Fatal(err)
	}
	block("spam@example.com", true, true)
	if fs = filters(); len(fs) != 2 || fs[0].Name != "Nope" || len(fs[0].Conditions) != 2 {
		t.Fatalf("second sender: %+v", fs)
	}
	block("anna@example.com", false, true)
	block("anna@example.com", false, false)
	block("spam@example.com", false, true)
	if fs = filters(); len(fs) != 1 || fs[0].Name != "Older" {
		t.Fatalf("after unblocking: %+v", fs)
	}

	// A rule switched off or changed to "all conditions" is left alone.
	block("a@example.com", true, true)
	if _, err := bc.FilterUpsert(ctx, backend.FilterUpsertRequest{Mode: "toggle", AccountID: "acc", Name: "Blocked senders"}); err != nil {
		t.Fatal(err)
	}
	block("a@example.com", true, true)
	if fs = filters(); len(fs) != 3 {
		t.Fatalf("with a rule switched off: %+v", fs)
	}
	// Nor does taking a sender out of a rule the user narrowed widen it to everybody.
	for _, f := range filters() {
		if f.Name != "Older" {
			if err := eng.store.DeleteFilter(ctx, "acc", f.Name); err != nil {
				t.Fatal(err)
			}
		}
	}
	block("spam@example.com", true, true)
	narrowed := []triage.NativeCondition{{Field: "from", Op: "is", Value: "spam@example.com"}, {Field: "subject", Op: "contains", Value: "Angebot", BooleanAnd: true}}
	if _, err := bc.FilterUpsert(ctx, backend.FilterUpsertRequest{Mode: "replace", ExistingName: "Blocked senders", Name: "Blocked senders", AccountID: "acc",
		Enabled: true, Conditions: narrowed, Actions: filters()[0].Actions}); err != nil {
		t.Fatal(err)
	}
	block("spam@example.com", false, false)
	if fs = filters(); len(fs) != 2 || len(fs[0].Conditions) != 2 {
		t.Fatalf("a narrowed rule must stay as it is: %+v", fs)
	}
	block("spam@example.com", true, true)
	if fs = filters(); len(fs) != 3 {
		t.Fatalf("blocking needs a rule of its own: %+v", fs)
	}
	for _, from := range []string{"Müller, Anna <mueller@example.com>", "info@foo.de <two@example.com>", "Shop [DE] <shop@example.com>"} {
		block(from, true, true)
		block(from, false, true)
	}
	for _, bad := range []string{"", "Anna", "me@example.org", "x@", "Chef, Me <me@example.org>", "A <a@x.de>, B <b@x.de>"} {
		if _, err := bc.BlockSender(ctx, "acc", bad, "x", true); err == nil {
			t.Errorf("blocked %q", bad)
		}
	}
}
