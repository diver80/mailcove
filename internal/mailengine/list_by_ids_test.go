package mailengine

import (
	"context"
	"path/filepath"
	"testing"
	"time"
)

// Views made of a set of mails filter in the store, so the total counts only their mails.
func TestListMessagesByIDs(t *testing.T) {
	ctx := context.Background()
	st, err := OpenStore(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	now := time.Now()
	for i, m := range []StoredMessage{
		{ID: "a", Subject: "A"},
		{ID: "b", Subject: "B"},
		{ID: "c", Subject: "C", Flagged: true},
		{ID: "d", Subject: "D"},
	} {
		m.AccountID, m.FolderID, m.FolderPath, m.UID = "acc", "f", "INBOX", uint32(i+1)
		m.DateUnix = now.Add(-time.Duration(i) * time.Hour).Unix()
		m.DateISO = time.Unix(m.DateUnix, 0).UTC().Format(time.RFC3339)
		if err := st.UpsertMessage(ctx, m); err != nil {
			t.Fatal(err)
		}
	}
	ids := func(q MessageQuery) ([]string, int) {
		t.Helper()
		list, total, err := st.ListMessages(ctx, q)
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, m := range list {
			out = append(out, m.ID)
		}
		return out, total
	}
	if got, total := ids(MessageQuery{ByIDs: true, IDs: []string{"b", "d", "zz"}}); len(got) != 2 || got[0] != "b" || got[1] != "d" || total != 2 {
		t.Fatalf("by ids = %v (%d)", got, total)
	}
	if got, total := ids(MessageQuery{ByIDs: true, IDs: []string{"a"}, OrFlagged: true}); len(got) != 2 || got[0] != "a" || got[1] != "c" || total != 2 {
		t.Fatalf("by ids or flagged = %v (%d)", got, total)
	}
	if got, total := ids(MessageQuery{ByIDs: true}); len(got) != 0 || total != 0 {
		t.Fatalf("an empty id set matches nothing, got %v (%d)", got, total)
	}
	if _, total := ids(MessageQuery{}); total != 4 {
		t.Fatalf("without ByIDs all mails, total %d", total)
	}
}
