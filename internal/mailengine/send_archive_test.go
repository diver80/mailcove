package mailengine

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/diver80/mailcove/internal/backend"
	"github.com/diver80/mailcove/internal/config"
)

// archiveFixture is an engine that may write, with n mails (<q1@x> …) in the inbox.
func archiveFixture(t *testing.T, n int) (eng *Engine, acc config.DirectAccount, id func(int) string, folder func(int) string) {
	t.Helper()
	ctx := context.Background()
	eng, acc, _, _, _, cleanup := setupTestEngineWithIMAPAndSMTP(t, nil)
	t.Cleanup(cleanup)
	if _, err := eng.updateConfig(func(c *config.Config) error { c.Mailbox.ReadOnly = false; return nil }); err != nil {
		t.Fatal(err)
	}
	c, err := dialIMAP(ctx, acc, "pw", nil)
	if err != nil {
		t.Fatal(err)
	}
	for i := 1; i <= n; i++ {
		raw := fmt.Sprintf("From: ann@example.org\r\nTo: me@example.org\r\nSubject: Q%d\r\nMessage-ID: <q%d@x>\r\nDate: %s\r\n\r\nHi\r\n", i, i, time.Now().Format(time.RFC1123Z))
		cmd := c.Append("INBOX", int64(len(raw)), nil)
		_, _ = cmd.Write([]byte(raw))
		_ = cmd.Close()
		if _, err := cmd.Wait(); err != nil {
			t.Fatal(err)
		}
	}
	_ = c.Close()
	if _, err := eng.SyncAccount(ctx, acc.ID, false); err != nil {
		t.Fatal(err)
	}
	one := func(col string, i int) string {
		t.Helper()
		var v string
		if err := eng.store.db.QueryRow(`SELECT `+col+` FROM messages WHERE subject = ?`, fmt.Sprintf("Q%d", i)).Scan(&v); err != nil {
			t.Fatal(err)
		}
		return v
	}
	folder = func(i int) string {
		t.Helper()
		eng.wg.Wait()                                                  // archiving runs in the background
		if _, err := eng.SyncAccount(ctx, acc.ID, false); err != nil { // a moved mail gets its new number
			t.Fatal(err)
		}
		return one("folder_path", i)
	}
	return eng, acc, func(i int) string { return one("id", i) }, folder
}

func TestSendAndArchive(t *testing.T) {
	ctx := context.Background()
	eng, acc, id, folder := archiveFixture(t, 5)
	send := func(reply, archive string, undo int) backend.ComposeResult {
		t.Helper()
		raw, err := eng.Call(ctx, "compose.send", backend.ComposeRequest{AccountID: acc.ID, To: []string{"ann@example.org"}, Subject: "Re", Body: "Ja",
			ReplyToMessageID: reply, ReplyType: "reply", ArchiveMessageID: archive, UndoSeconds: undo})
		if err != nil {
			t.Fatal(err)
		}
		return backend.ParseComposeResult(raw)
	}
	send(id(1), id(1), 0)
	if got := folder(1); got != "Archive" {
		t.Fatalf("answered mail in %s", got)
	}
	// Only the mail that was answered goes, and only when asked to.
	send(id(2), id(3), 0)
	send(id(2), "", 0)
	if folder(2) != "INBOX" || folder(3) != "INBOX" {
		t.Fatalf("moved: %s %s", folder(2), folder(3))
	}
	// With the countdown it stays until the mail is out, and for good when that is taken back.
	res := send(id(4), id(4), 30)
	if folder(4) != "INBOX" {
		t.Fatal("archived before it was sent")
	}
	if err := eng.SendOutboxNow(ctx, res.OutboxID, true); err != nil {
		t.Fatal(err)
	}
	if got := folder(4); got != "Archive" {
		t.Fatalf("after the countdown in %s", got)
	}
	res = send(id(5), id(5), 30)
	if ok, err := eng.ReclaimOutbox(ctx, res.OutboxID); !ok || err != nil {
		t.Fatal(ok, err)
	}
	eng.FlushOutboxNow(ctx)
	if folder(5) != "INBOX" {
		t.Fatal("archived though never sent")
	}
}

func TestSendAndArchiveLeavesAMovedMailAlone(t *testing.T) {
	ctx := context.Background()
	eng, acc, id, folder := archiveFixture(t, 1)
	raw, err := eng.Call(ctx, "compose.send", backend.ComposeRequest{AccountID: acc.ID, To: []string{"ann@example.org"}, Subject: "Re", Body: "Ja",
		ReplyToMessageID: id(1), ReplyType: "reply", ArchiveMessageID: id(1), UndoSeconds: 30})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := eng.Call(ctx, "messages.actions", map[string]any{"id": id(1), "trash": true}); err != nil {
		t.Fatal(err)
	}
	if err := eng.SendOutboxNow(ctx, backend.ParseComposeResult(raw).OutboxID, true); err != nil {
		t.Fatal(err)
	}
	if got := folder(1); got != "Trash" {
		t.Fatalf("in %s", got)
	}
}

func TestAlwaysBCCInDraftsNobodySaw(t *testing.T) {
	if got := missingAddresses("a@x.de, Ann <B@x.de>, a@x.de", []string{"b@x.de"}); !slices.Equal(got, []string{"a@x.de"}) {
		t.Fatalf("%q", got)
	}
	ctx := context.Background()
	eng, acc, _, _ := archiveFixture(t, 0)
	if _, err := eng.updateConfig(func(c *config.Config) error { c.Direct.Accounts[0].AlwaysBCC = "crm@example.org"; return nil }); err != nil {
		t.Fatal(err)
	}
	for _, always := range []bool{true, false} {
		raw, err := eng.Call(ctx, "compose.draft", backend.ComposeRequest{AccountID: acc.ID, To: []string{"ann@example.org"}, Subject: fmt.Sprint("D ", always), Body: "x", AlwaysBCC: always})
		if err != nil {
			t.Fatal(err)
		}
		var d struct {
			DraftID string `json:"draftId"`
		}
		_ = json.Unmarshal(raw, &d)
		bcc, err := eng.Call(ctx, "messages.get", map[string]any{"id": d.DraftID})
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(bcc), "crm@example.org") != always {
			t.Fatalf("always=%v: bcc %s", always, bcc)
		}
	}
}
