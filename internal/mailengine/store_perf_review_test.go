package mailengine

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// openPerfStore opens a fresh on-disk store for the review tests.
func openPerfStore(t testing.TB) *Store {
	t.Helper()
	st, err := OpenStore(filepath.Join(t.TempDir(), "perf.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	return st
}

// seedSyntheticMailbox fills accounts × folders × perFolder messages with bare header rows
// (bulk SQL: UpsertMessage would also fill FTS and take far longer).
func seedSyntheticMailbox(t testing.TB, st *Store, accounts, folders, perFolder int) {
	t.Helper()
	ctx := context.Background()
	for a := 0; a < accounts; a++ {
		acc := fmt.Sprintf("acc%d", a)
		for f := 0; f < folders; f++ {
			path := fmt.Sprintf("Folder%d", f)
			typ := ""
			if f == 0 {
				path, typ = "INBOX", "inbox"
			}
			if err := st.UpsertFolder(ctx, StoredFolder{AccountID: acc, Name: path, Path: path, Type: typ}); err != nil {
				t.Fatal(err)
			}
		}
	}
	tx, err := st.db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	stmt, err := tx.Prepare(`INSERT INTO messages(id, account_id, folder_id, folder_path, uid, subject, date_unix, read) VALUES(?,?,?,?,?,?,?,?)`)
	if err != nil {
		t.Fatal(err)
	}
	base := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC).Unix()
	for a := 0; a < accounts; a++ {
		acc := fmt.Sprintf("acc%d", a)
		for f := 0; f < folders; f++ {
			path := fmt.Sprintf("Folder%d", f)
			if f == 0 {
				path = "INBOX"
			}
			fid := FolderID(acc, path)
			for i := 1; i <= perFolder; i++ {
				if _, err := stmt.Exec(MessageStoreID(acc, path, uint32(i)), acc, fid, path, i,
					fmt.Sprintf("m%d", i), base+int64(i*60), boolInt(i%3 != 0)); err != nil {
					t.Fatal(err)
				}
			}
		}
	}
	_ = stmt.Close()
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
}

func explainPlan(t testing.TB, st *Store, query string, args []any) string {
	t.Helper()
	rows, err := st.db.Query("EXPLAIN QUERY PLAN "+query, args...)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var b strings.Builder
	for rows.Next() {
		var id, parent, notused int
		var detail string
		if err := rows.Scan(&id, &parent, &notused, &detail); err != nil {
			t.Fatal(err)
		}
		b.WriteString(detail + "\n")
	}
	return b.String()
}

// M3: a folder page must be served by a folder index in date order, not by scanning the whole
// account and sorting it in a temp B-tree, for a folder given by ID or by path.
func TestListMessagesFolderPageUsesFolderIndex(t *testing.T) {
	st := openPerfStore(t)
	seedSyntheticMailbox(t, st, 2, 5, 400)
	ctx := context.Background()

	var lastSQL string
	var lastArgs []any
	traceListMessagesSQL = func(q string, a []any) { lastSQL, lastArgs = q, a }
	defer func() { traceListMessagesSQL = nil }()

	for _, folder := range []string{FolderID("acc0", "Folder2"), "Folder2", "/folder2", "INBOX", "inbox"} {
		list, total, err := st.ListMessages(ctx, MessageQuery{AccountID: "acc0", FolderID: folder, Limit: 50, HeadersOnly: true})
		if err != nil {
			t.Fatal(err)
		}
		if total != 400 || len(list) != 50 {
			t.Fatalf("%s: total=%d len=%d", folder, total, len(list))
		}
		for _, m := range list {
			if m.AccountID != "acc0" {
				t.Fatalf("%s: mail of another account: %s", folder, m.ID)
			}
		}
		if list[0].DateUnix < list[1].DateUnix || list[0].UID != 400 {
			t.Fatalf("%s: not newest first: %d", folder, list[0].UID)
		}
		plan := explainPlan(t, st, lastSQL, lastArgs)
		if strings.Contains(plan, "TEMP B-TREE") || strings.Contains(plan, "idx_messages_unread") || strings.Contains(plan, "SCAN m") {
			t.Errorf("%s: folder page does not use a folder index:\n%s", folder, plan)
		}
	}

	// Without an account the path matches that folder in every account (as before).
	if _, total, err := st.ListMessages(ctx, MessageQuery{FolderID: "INBOX", Limit: 10}); err != nil || total != 800 {
		t.Fatalf("all-account INBOX total=%d err=%v", total, err)
	}
	// Mails whose folder row is missing are still found by path.
	if _, err := st.db.Exec(`DELETE FROM folders WHERE id=?`, FolderID("acc1", "Folder4")); err != nil {
		t.Fatal(err)
	}
	if _, total, err := st.ListMessages(ctx, MessageQuery{AccountID: "acc1", FolderID: "Folder4", Limit: 10}); err != nil || total != 400 {
		t.Fatalf("orphan folder total=%d err=%v", total, err)
	}
	// ListFolders' unread counts are unchanged by the cheaper aggregation.
	folders, err := st.ListFolders(ctx, "acc0")
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range folders {
		if f.UnreadCount != 133 {
			t.Fatalf("unread of %s = %d, want 133", f.Path, f.UnreadCount)
		}
	}
}

// BenchmarkListMessagesFolderPage measures one folder page (count + rows) on a synthetic
// 2 × 10 × 5000 mailbox: go test -run x -bench ListMessagesFolderPage ./internal/mailengine/
func BenchmarkListMessagesFolderPage(b *testing.B) {
	st := openPerfStore(b)
	seedSyntheticMailbox(b, st, 2, 10, 5000)
	ctx := context.Background()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, _, err := st.ListMessages(ctx, MessageQuery{AccountID: "acc0", FolderID: "Folder3", Limit: 80, HeadersOnly: true}); err != nil {
			b.Fatal(err)
		}
	}
}

// M4: calendar views and reminder wake-ups load only what the window needs (single events
// around it, every series master and override) without raw ICS, and expand to the same result
// as loading every event.
func TestListEventsForWindowMatchesFullExpansion(t *testing.T) {
	st := openPerfStore(t)
	ctx := context.Background()
	loc := time.UTC
	at := func(y int, m time.Month, d, h int) time.Time { return time.Date(y, m, d, h, 0, 0, 0, loc) }
	add := func(ev StoredEvent) {
		t.Helper()
		ev.CalendarID = LocalCalendarID
		if ev.ID == "" {
			ev.ID = LocalCalendarID + "::" + ev.UID
		}
		ev.RawICS = "BEGIN:VCALENDAR\r\n" + strings.Repeat("X", 4096) + "\r\nEND:VCALENDAR\r\n"
		if err := st.UpsertEvent(ctx, ev); err != nil {
			t.Fatal(err)
		}
	}
	timed := func(uid string, s, e time.Time) StoredEvent {
		return StoredEvent{UID: uid, Title: uid, StartISO: s.Format(time.RFC3339), EndISO: e.Format(time.RFC3339), StartUnix: s.Unix(), EndUnix: e.Unix()}
	}
	// Years of history that no window of 2026 needs.
	for i := 0; i < 300; i++ {
		s := at(2019, 1, 1, 9).AddDate(0, 0, i*3)
		add(timed(fmt.Sprintf("old-%d", i), s, s.Add(time.Hour)))
	}
	add(timed("in-window", at(2026, 3, 10, 9), at(2026, 3, 10, 10)))
	add(timed("spans-window", at(2026, 2, 20, 9), at(2026, 3, 12, 10)))
	add(timed("after-window", at(2026, 6, 1, 9), at(2026, 6, 1, 10)))
	// All-day event right at the window's start (date-only ISO).
	add(StoredEvent{UID: "allday-edge", Title: "allday", AllDay: true, StartISO: "2026-03-09", EndISO: "2026-03-10",
		StartUnix: at(2026, 3, 9, 0).Unix(), EndUnix: at(2026, 3, 10, 0).Unix()})
	// Missing end (stored as 0): the expansion assumes an hour.
	noEnd := timed("no-end", at(2026, 3, 11, 9), time.Time{})
	noEnd.EndISO, noEnd.EndUnix = "", 0
	add(noEnd)
	// A weekly series started years ago, with one moved occurrence inside the window.
	master := timed("weekly", at(2020, 1, 6, 8), at(2020, 1, 6, 9))
	master.RRule = "FREQ=WEEKLY"
	add(master)
	moved := timed("weekly", at(2026, 3, 10, 15), at(2026, 3, 10, 16))
	moved.ID = LocalCalendarID + "::weekly::override"
	moved.RecurrenceID = at(2026, 3, 9, 8).Format(time.RFC3339)
	add(moved)

	all, err := st.ListRawEvents(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, w := range [][2]time.Time{
		{at(2026, 3, 9, 0), at(2026, 3, 16, 0)},
		{at(2026, 3, 1, 0), at(2026, 4, 1, 0)},
		{at(2026, 3, 9, 0), time.Time{}},
		{time.Time{}, at(2019, 2, 1, 0)},
	} {
		win, err := st.ListEventsForWindow(ctx, nil, w[0], w[1])
		if err != nil {
			t.Fatal(err)
		}
		if !w[0].IsZero() && len(win) >= len(all)/2 {
			t.Errorf("window %v: loaded %d of %d events", w, len(win), len(all))
		}
		for _, ev := range win {
			if ev.RawICS != "" {
				t.Fatalf("window list carries raw ICS of %s", ev.UID)
			}
		}
		want := ExpandEventsInWindow(all, w[0], w[1], 0)
		got := ExpandEventsInWindow(win, w[0], w[1], 0)
		if fmt.Sprint(got) != fmt.Sprint(want) {
			t.Fatalf("window %v: expansion differs\n got %d: %v\nwant %d: %v", w, len(got), got, len(want), want)
		}
		if len(want) == 0 {
			t.Fatalf("window %v: test expects events", w)
		}
	}
}

// M5: flag writes touch only read/flagged (nil keeps a value), report a missing mail, and a
// batch is written in one go.
func TestUpdateMessageLocalTargeted(t *testing.T) {
	st := openPerfStore(t)
	seedSyntheticMailbox(t, st, 1, 1, 20)
	ctx := context.Background()
	id := MessageStoreID("acc0", "INBOX", 3) // seeded unread, unflagged
	tr, fa := true, false
	if err := st.UpdateMessageLocal(ctx, id, nil, &tr); err != nil {
		t.Fatal(err)
	}
	if m, _ := st.GetMessageHeader(ctx, id); m.Read || !m.Flagged {
		t.Fatalf("after flag: read=%v flagged=%v", m.Read, m.Flagged)
	}
	if err := st.UpdateMessageLocal(ctx, id, &tr, nil); err != nil {
		t.Fatal(err)
	}
	if m, _ := st.GetMessageHeader(ctx, id); !m.Read || !m.Flagged {
		t.Fatalf("after read: read=%v flagged=%v", m.Read, m.Flagged)
	}
	if err := st.UpdateMessageLocal(ctx, "acc0::INBOX::999", &tr, nil); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("missing mail: %v", err)
	}

	var ids []string
	for i := 1; i <= 20; i++ {
		ids = append(ids, MessageStoreID("acc0", "INBOX", uint32(i)))
	}
	ids = append(ids, "acc0::INBOX::gone")
	if err := st.UpdateMessagesLocal(ctx, ids, &fa, nil); err != nil {
		t.Fatal(err)
	}
	var unread, flagged int
	_ = st.db.QueryRow(`SELECT SUM(read=0), SUM(flagged=1) FROM messages`).Scan(&unread, &flagged)
	if unread != 20 || flagged != 1 {
		t.Fatalf("batch: unread=%d flagged=%d", unread, flagged)
	}
}

// M6: after a UIDVALIDITY reset the server's UIDs start small again; background new-mail
// notifications must keep working instead of waiting for the old watermark.
func TestTakeNewInboxMailSurvivesUIDValidityReset(t *testing.T) {
	st := openPerfStore(t)
	ctx := context.Background()
	inbox := StoredFolder{AccountID: "acc", Name: "INBOX", Path: "INBOX", Type: "inbox", UIDValidity: 100}
	if err := st.UpsertFolder(ctx, inbox); err != nil {
		t.Fatal(err)
	}
	fid := FolderID("acc", "INBOX")
	put := func(uid uint32) {
		t.Helper()
		if err := st.UpsertMessage(ctx, StoredMessage{AccountID: "acc", FolderID: fid, FolderPath: "INBOX", UID: uid,
			MessageID: fmt.Sprintf("<m%d@x>", uid), Subject: fmt.Sprintf("m%d", uid), DateUnix: int64(uid)}); err != nil {
			t.Fatal(err)
		}
	}
	for uid := uint32(1); uid <= 50; uid++ {
		put(uid)
	}
	if got, err := st.takeNewInboxMail(ctx, true); err != nil || len(got) != 0 {
		t.Fatalf("first run: %d %v", len(got), err)
	}
	put(51)
	if got, _ := st.takeNewInboxMail(ctx, true); len(got) != 1 || got[0].UID != 51 {
		t.Fatalf("new mail: %+v", got)
	}

	// The server renumbers the mailbox: the sync clears the folder and refills it.
	if err := st.ClearFolderMessages(ctx, fid); err != nil {
		t.Fatal(err)
	}
	if err := st.UpdateFolderSyncState(ctx, fid, 200, 4); err != nil {
		t.Fatal(err)
	}
	for uid := uint32(1); uid <= 3; uid++ {
		put(uid)
	}
	if got, _ := st.takeNewInboxMail(ctx, true); len(got) != 0 {
		t.Fatalf("refilled mailbox reported as new: %d", len(got))
	}
	put(4)
	if got, _ := st.takeNewInboxMail(ctx, true); len(got) != 1 || got[0].UID != 4 {
		t.Fatalf("new mail after UIDVALIDITY reset not reported: %+v", got)
	}

	// A bare watermark of an older build above every stored UID is reset, too.
	if _, err := st.db.Exec(`UPDATE kv_meta SET v='5000' WHERE k=?`, "notified_uid:"+fid); err != nil {
		t.Fatal(err)
	}
	if got, _ := st.takeNewInboxMail(ctx, true); len(got) != 0 {
		t.Fatalf("legacy reset reported %d", len(got))
	}
	put(5)
	if got, _ := st.takeNewInboxMail(ctx, true); len(got) != 1 || got[0].UID != 5 {
		t.Fatalf("new mail after legacy watermark not reported: %+v", got)
	}
	var mark string
	_ = st.db.QueryRow(`SELECT v FROM kv_meta WHERE k=?`, "notified_uid:"+fid).Scan(&mark)
	if mark != "200:5" {
		t.Fatalf("watermark = %q", mark)
	}
}

// L6: the one-time FTS rowid migration works in batches (bounded memory) and still indexes
// every message under its own rowid, also when the count is a multiple of the batch.
func TestMigrateFTSRowIDInBatches(t *testing.T) {
	st := openPerfStore(t)
	ctx := context.Background()
	fid := FolderID("acc", "INBOX")
	for uid := uint32(1); uid <= 21; uid++ {
		if err := st.UpsertMessage(ctx, StoredMessage{AccountID: "acc", FolderID: fid, FolderPath: "INBOX", UID: uid,
			Subject: fmt.Sprintf("subject%d", uid), To: []string{fmt.Sprintf("rcpt%d@example.org", uid)},
			BodyText: fmt.Sprintf("body word%d", uid), BodyFetched: true}); err != nil {
			t.Fatal(err)
		}
	}
	defer func(n int) { ftsMigrateBatch = n }(ftsMigrateBatch)
	for _, batch := range []int{4, 7, 50} {
		ftsMigrateBatch = batch
		if _, err := st.db.Exec(`DELETE FROM kv_meta WHERE k='fts_rowid_v1'`); err != nil {
			t.Fatal(err)
		}
		if _, err := st.db.Exec(`DELETE FROM messages_fts`); err != nil {
			t.Fatal(err)
		}
		if err := st.migrateFTSRowID(); err != nil {
			t.Fatal(err)
		}
		var bad int
		if err := st.db.QueryRow(`SELECT (SELECT COUNT(*) FROM messages) - (SELECT COUNT(*) FROM messages m JOIN messages_fts f ON f.rowid = m.rowid AND f.id = m.id)`).Scan(&bad); err != nil || bad != 0 {
			t.Fatalf("batch %d: %d messages not indexed under their rowid (err %v)", batch, bad, err)
		}
		for _, q := range []string{"word21", "rcpt7", "subject13"} {
			if _, total, err := st.ListMessages(ctx, MessageQuery{Query: q}); err != nil || total != 1 {
				t.Fatalf("batch %d: search %q total=%d err=%v", batch, q, total, err)
			}
		}
	}
}
