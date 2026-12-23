package mailengine

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/diver80/mailcove/internal/backend"
)

// TestMessagesListMarksInboxWithoutUnreadAggregation pins the InInbox flag of
// messages.list after the per-page folder lookup switched from ListFolders
// (with its unread-count aggregation) to the metadata-only folder listing
// (03-engine M3). The inbox here has a localized path, so only the folder
// type can mark it.
func TestMessagesListMarksInboxWithoutUnreadAggregation(t *testing.T) {
	eng := newActivityTestEngine(t, "")
	ctx := context.Background()
	if err := eng.store.UpsertFolder(ctx, StoredFolder{ID: FolderID("acc", "Posteingang"), AccountID: "acc", Name: "Posteingang", Path: "Posteingang", Type: "inbox"}); err != nil {
		t.Fatal(err)
	}
	// newActivityTestEngine also created an "INBOX" folder of type inbox; keep only the localized one as inbox.
	if _, err := eng.store.db.ExecContext(ctx, `DELETE FROM folders WHERE id=?`, FolderID("acc", "INBOX")); err != nil {
		t.Fatal(err)
	}
	in := addActivityTestMail(t, eng, 1, "Posteingang", "<in@x>", "in inbox")
	tr := addActivityTestMail(t, eng, 2, "Trash", "<tr@x>", "in trash")

	list := func(params map[string]any) map[string]bool {
		t.Helper()
		raw, err := eng.Call(ctx, "messages.list", params)
		if err != nil {
			t.Fatalf("messages.list(%v): %v", params, err)
		}
		var page backend.MessagesPage
		if err := json.Unmarshal(raw, &page); err != nil {
			t.Fatal(err)
		}
		got := map[string]bool{}
		for _, m := range page.Messages {
			got[m.ID] = m.InInbox
		}
		return got
	}
	for _, acc := range []string{"acc", ""} {
		if got := list(map[string]any{"accountId": acc}); !got[in.ID] {
			t.Fatalf("messages.list(account %q): inbox mail not marked InInbox: %v", acc, got)
		}
	}
	if got := list(map[string]any{"accountId": "acc", "folderId": FolderID("acc", "Posteingang")}); len(got) != 1 || !got[in.ID] {
		t.Fatalf("inbox folder listing: got %v, want only %s with InInbox=true", got, in.ID)
	}
	if got := list(map[string]any{"accountId": "acc", "folderId": FolderID("acc", "Trash")}); len(got) != 1 || got[tr.ID] {
		t.Fatalf("trash folder listing: got %v, want only %s with InInbox=false", got, tr.ID)
	}
}
