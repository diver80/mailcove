package mailengine

import (
	"context"
	"fmt"
	"path/filepath"
	"testing"
	"time"
)

func searchTotal(t *testing.T, st *Store, q string) int {
	t.Helper()
	_, n, err := st.ListMessages(context.Background(), MessageQuery{Query: q})
	if err != nil {
		t.Fatalf("%q: %v", q, err)
	}
	return n
}

// Letters with marks are found without them and the other way round, in every field, also after
// an older database was upgraded.
func TestSearchIgnoresDiacritics(t *testing.T) {
	path := filepath.Join(t.TempDir(), "m.db")
	st, err := OpenStore(path)
	if err != nil {
		t.Fatal(err)
	}
	words := map[string]string{
		"Müller": "muller", "Straße": "strasse", "STRASSE": "straße", "København": "kobenhavn", "Łódź": "lodz",
		"Đorđe": "dorde", "Dvořák": "dvorak", "Ærø": "aero", "Nguyễn": "nguyen", "Åse": "ase", "Þór": "thor", "Ǽlf": "aelf", "Mu\u0308nchen": "münchen",
	}
	i := uint32(0)
	for word := range words {
		i++
		m := StoredMessage{AccountID: "a", FolderPath: "INBOX", UID: i, MessageID: fmt.Sprintf("m%d", i), From: "x@y.de", BodyFetched: true}
		switch i % 3 {
		case 0:
			m.Subject = "Re: " + word
		case 1:
			m.BodyText = "Hallo " + word + ", bis morgen"
		case 2:
			m.From = word + " <x@y.de>"
		}
		if err := st.UpsertMessage(context.Background(), m); err != nil {
			t.Fatal(err)
		}
	}
	check := func(when string) {
		t.Helper()
		for word, query := range words {
			for _, q := range []string{query, word, `"` + query + `"`, query[:len(query)-1]} {
				if searchTotal(t, st, q) == 0 {
					t.Errorf("%s: %q does not find %q", when, q, word)
				}
			}
			if n := searchTotal(t, st, "-"+query); n >= len(words) {
				t.Errorf("%s: -%s leaves %q in", when, query, word)
			}
		}
	}
	check("new")

	// As older versions left it: another tokenizer, the text as it is.
	for _, q := range []string{
		`DROP TABLE messages_fts`,
		`CREATE VIRTUAL TABLE messages_fts USING fts5(id UNINDEXED, subject, from_addr, to_text, body_text)`,
		`INSERT INTO messages_fts(rowid, id, subject, from_addr, to_text, body_text) SELECT rowid, id, subject, from_addr, '', body_text FROM messages`,
		`DELETE FROM kv_meta WHERE k='fts_fold_v1'`,
	} {
		if _, err := st.db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	if searchTotal(t, st, "lodz") != 0 {
		t.Fatal("the old index finds it already")
	}
	_ = st.Close()
	if st, err = OpenStore(path); err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	check("upgraded")

	// An older version of the app indexes a mail in the new table: at least the exact word finds it.
	if _, err := st.db.Exec(`UPDATE messages_fts SET subject='Gruß aus Tromsø' WHERE rowid=(SELECT MIN(rowid) FROM messages)`); err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{"Tromsø", "Gruß Tromsø", `"Gruß aus Tromsø"`, "subject:Gruß", "aus Tromsø"} {
		if searchTotal(t, st, q) != 1 {
			t.Errorf("%q does not find the mail of an older version", q)
		}
	}
	// Symbols beside such a word find what they do beside any other: nothing of their own.
	for _, q := range []string{"Gruß - Tromsø", "Gruß – aus", "Gruß 😀", "Gruß €", `"Gruß" – aus`, "Gruß/- aus", "Gruß from:- aus", "- Gruß"} {
		if searchTotal(t, st, q) != 1 {
			t.Errorf("%q: %d hits, want 1", q, searchTotal(t, st, q))
		}
	}
	all := searchTotal(t, st, "is:read") + searchTotal(t, st, "is:unread")
	for _, q := range []string{"-Gruß/-", "-Gruß"} {
		if got := searchTotal(t, st, q); got != all-1 {
			t.Errorf("%q: %d hits, want %d", q, got, all-1)
		}
	}
}

// The rebuild itself waits, too, and does not repeat what the other process did meanwhile.
func TestMigrateFTSWaits(t *testing.T) {
	path := filepath.Join(t.TempDir(), "m.db")
	st, err := OpenStore(path)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	other, err := OpenStore(path)
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close()
	if _, err := st.db.Exec(`DELETE FROM kv_meta WHERE k='fts_fold_v1'`); err != nil {
		t.Fatal(err)
	}
	tx, err := st.db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(`INSERT INTO kv_meta(k, v) VALUES('fts_fold_v1', '1')`); err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(`INSERT INTO messages_fts(rowid, id, subject) VALUES(99, 'x', 'kept')`); err != nil {
		t.Fatal(err)
	}
	go func() {
		time.Sleep(500 * time.Millisecond)
		_ = tx.Commit()
	}()
	if err := other.migrateFTS(); err != nil {
		t.Fatal(err)
	}
	var n int
	if err := other.db.QueryRow(`SELECT COUNT(*) FROM messages_fts WHERE messages_fts MATCH 'kept'`).Scan(&n); err != nil || n != 1 {
		t.Fatalf("the index was rebuilt a second time (%d, %v)", n, err)
	}
}

// Opening waits for another process that is migrating.
func TestOpenStoreWaitsForMigration(t *testing.T) {
	path := filepath.Join(t.TempDir(), "m.db")
	st, err := OpenStore(path)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	tx, err := st.db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(`INSERT INTO kv_meta(k, v) VALUES('busy', '1')`); err != nil {
		t.Fatal(err)
	}
	go func() {
		time.Sleep(6 * time.Second) // longer than the usual limit of 5 s
		_ = tx.Commit()
	}()
	other, err := OpenStore(path)
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close()
	var ms int
	if err := other.db.QueryRow(`PRAGMA busy_timeout`).Scan(&ms); err != nil || ms != 5000 {
		t.Fatalf("busy_timeout is %d afterwards (%v)", ms, err)
	}
}

// Without a total, the pages are the same and the total tells whether there is another.
func TestListMessagesNoTotal(t *testing.T) {
	st := openPerfStore(t)
	seedSyntheticMailbox(t, st, 1, 2, 25)
	ctx := context.Background()
	for _, tc := range []struct{ limit, offset, total int }{{10, 0, 11}, {10, 10, 21}, {10, 20, 25}, {25, 0, 25}, {24, 0, 25}, {10, 30, 30}} {
		q := MessageQuery{AccountID: "acc0", FolderID: "INBOX", Limit: tc.limit, Offset: tc.offset}
		want, all, err := st.ListMessages(ctx, q)
		if err != nil || all != 25 {
			t.Fatal(all, err)
		}
		q.NoTotal = true
		got, total, err := st.ListMessages(ctx, q)
		if err != nil || total != tc.total || len(got) != len(want) {
			t.Fatalf("%+v: %d mails, total %d (%v), want %d mails", tc, len(got), total, err, len(want))
		}
		for i := range got {
			if got[i].ID != want[i].ID {
				t.Fatalf("%+v: mail %d differs", tc, i)
			}
		}
	}
}

// BenchmarkListMessagesNoTotal compares a page with and without counting on 50,000 mails:
// go test -run x -bench ListMessagesNoTotal ./internal/mailengine/
func BenchmarkListMessagesNoTotal(b *testing.B) {
	st := openPerfStore(b)
	seedSyntheticMailbox(b, st, 2, 10, 2500)
	if _, err := st.db.Exec(`DELETE FROM messages_fts`); err != nil {
		b.Fatal(err)
	}
	if _, err := st.db.Exec(`INSERT INTO messages_fts(rowid, id, subject, from_addr, to_text, body_text)
		SELECT rowid, id, 'Invoice report ' || uid, '', '', 'hello world invoice ' || uid FROM messages`); err != nil {
		b.Fatal(err)
	}
	for _, bc := range []struct {
		name string
		q    MessageQuery
	}{
		{"folder", MessageQuery{AccountID: "acc0", FolderID: "Folder3"}},
		{"search", MessageQuery{Query: "invoice"}},
		{"search-folder", MessageQuery{AccountID: "acc0", FolderID: "Folder3", Query: "inv"}},
	} {
		for _, noTotal := range []bool{false, true} {
			b.Run(fmt.Sprintf("%s/noTotal=%v", bc.name, noTotal), func(b *testing.B) {
				q := bc.q
				q.HeadersOnly, q.NoTotal = true, noTotal
				for range b.N {
					if _, _, err := st.ListMessages(context.Background(), q); err != nil {
						b.Fatal(err)
					}
				}
			})
		}
	}
}
