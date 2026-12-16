package mailengine

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/diver80/mailcove/internal/backend"
)

// The search field understands is:unread/read/starred, has:attachment, before:/after: (local
// dates), -negation and "quoted phrases" on top of from:/to:/subject:, and the list filters
// (unread, starred, attachments) run in the query rather than on the rows already loaded.
func TestSearchSyntaxAndListFilters(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	day := func(y int, m time.Month, d, h int) int64 { return time.Date(y, m, d, h, 0, 0, 0, time.Local).Unix() }
	mails := []StoredMessage{
		{ID: "a", Subject: "Quarterly report draft", BodyText: "the quarterly report is attached", DateUnix: day(2026, 3, 10, 9),
			Read: false, Attachments: []backend.Attachment{{Name: "report.pdf"}}},
		{ID: "b", Subject: "Report review", BodyText: "please review the report soon", DateUnix: day(2026, 3, 20, 9), Read: true, Flagged: true},
		{ID: "c", Subject: "Lunch", BodyText: "report later, lunch now", DateUnix: day(2026, 4, 1, 0), Read: true},
		{ID: "d", Subject: "Newsletter", BodyText: "weekly digest", DateUnix: day(2026, 2, 1, 23), Read: false, Flagged: true},
	}
	for i, m := range mails {
		m.AccountID, m.FolderPath, m.UID, m.MessageID, m.From, m.BodyFetched = "acc", "INBOX", uint32(i+1), m.ID+"@x", "bob@acme.de", true
		if err := s.UpsertMessage(ctx, m); err != nil {
			t.Fatal(err)
		}
	}
	ids := func(q MessageQuery) []string {
		t.Helper()
		q.AccountID, q.Limit = "acc", 50
		list, total, err := s.ListMessages(ctx, q)
		if err != nil {
			t.Fatalf("%+v: %v", q, err)
		}
		var out []string
		for _, m := range list {
			out = append(out, m.ID)
		}
		slices.Sort(out)
		if total != len(out) {
			t.Fatalf("%+v: total %d for %v", q, total, out)
		}
		return out
	}
	want := func(q MessageQuery, exp ...string) {
		t.Helper()
		if got := ids(q); !slices.Equal(got, exp) {
			t.Fatalf("%q unread=%v flagged=%v att=%v: got %v, want %v", q.Query, q.Unread, q.Flagged, q.HasAttachments, got, exp)
		}
	}
	yes := true

	want(MessageQuery{Query: "report"}, "a", "b", "c")
	want(MessageQuery{Query: "report is:unread"}, "a")
	want(MessageQuery{Query: "is:starred"}, "b", "d")
	want(MessageQuery{Query: "is:flagged -is:unread"}, "b")
	want(MessageQuery{Query: "has:attachment"}, "a")
	want(MessageQuery{Query: "report -lunch"}, "a", "b")
	want(MessageQuery{Query: `"report is attached"`}, "a")
	want(MessageQuery{Query: `"review the report"`}, "b")
	// before: is the start of that local day, after: includes it.
	want(MessageQuery{Query: "before:2026-03-20"}, "a", "d")
	want(MessageQuery{Query: "after:2026-03-20"}, "b", "c")
	want(MessageQuery{Query: "after:2026-03-01 before:2026/04/01"}, "a", "b")
	want(MessageQuery{Query: "subject:report -subject:review"}, "a")

	// List filters (the Unread / ★ / Attachments chips), also combined with a search.
	want(MessageQuery{Unread: &yes}, "a", "d")
	want(MessageQuery{Flagged: &yes}, "b", "d")
	want(MessageQuery{HasAttachments: true}, "a")
	want(MessageQuery{Query: "report", Flagged: &yes}, "b")

	// A reload of a long list is no longer cut at 1000 rows.
	if maxMessageQueryLimit < 2000 {
		t.Fatalf("maxMessageQueryLimit = %d", maxMessageQueryLimit)
	}
}

func TestParseSearchQueryTokens(t *testing.T) {
	p := parseSearchQuery(`from:"Jane Doe" -is:read "exact words" -spam before:2026-01-02 is:important`)
	if p.ftsPositive != `from_addr:"Jane Doe" "exact words" "important"*` {
		t.Fatalf("ftsPositive = %q", p.ftsPositive)
	}
	if len(p.ftsNegatives) != 1 || p.ftsNegatives[0] != `"spam"*` {
		t.Fatalf("ftsNegatives = %q", p.ftsNegatives)
	}
	if len(p.whereSQL) != 2 || p.whereSQL[0] != "m.read = 0" {
		t.Fatalf("whereSQL = %q", p.whereSQL)
	}
	start := time.Date(2026, 1, 2, 0, 0, 0, 0, time.Local).Unix()
	if len(p.whereArgs) != 1 || p.whereArgs[0] != start {
		t.Fatalf("before: must be local midnight %d, got %v", start, p.whereArgs)
	}
	// Unknown dates stay plain search words.
	if q := buildFTSQuery("before:soon"); q != `"soon"*` {
		t.Fatalf("buildFTSQuery(before:soon) = %q", q)
	}
}
