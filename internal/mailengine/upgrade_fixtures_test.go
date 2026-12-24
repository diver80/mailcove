package mailengine

import (
	"compress/gzip"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"
)

// TestUpgradeFromFixtures opens databases written by OLD releases (testdata/dbfixtures, made by
// scripts/make-db-fixture.sh) with the current code and checks that the upgrade loses nothing,
// that a second start does not migrate again, and that the upgraded schema equals a fresh one.
func TestUpgradeFromFixtures(t *testing.T) {
	fixtures, err := filepath.Glob(filepath.Join("testdata", "dbfixtures", "*.db.gz"))
	if err != nil {
		t.Fatal(err)
	}
	if len(fixtures) == 0 {
		t.Fatal("no DB fixtures in testdata/dbfixtures (run scripts/make-db-fixture.sh <tag>)")
	}
	fresh := freshSchema(t)
	for _, gz := range fixtures {
		tag := strings.TrimSuffix(filepath.Base(gz), ".db.gz")
		t.Run(tag, func(t *testing.T) {
			var m fixtureManifest
			raw, err := os.ReadFile(strings.TrimSuffix(gz, ".db.gz") + ".json")
			if err != nil {
				t.Fatalf("manifest: %v", err)
			}
			if err := json.Unmarshal(raw, &m); err != nil {
				t.Fatalf("manifest: %v", err)
			}
			path := filepath.Join(t.TempDir(), "mailcove.db")
			gunzipTo(t, gz, path)
			checkUpgradedFixture(t, path, m, fresh)
		})
	}
}

func checkUpgradedFixture(t *testing.T, path string, m fixtureManifest, fresh map[string]string) {
	ctx := context.Background()
	st, err := OpenStore(path)
	if err != nil {
		t.Fatalf("OpenStore (upgrade): %v", err)
	}

	// Row counts and digests over everything the upgrade must not touch.
	counts := fixtureCounts(t, st.db)
	for k, want := range m.Counts {
		if k == "threads" {
			continue
		}
		if counts[k] != want {
			t.Errorf("count %s = %d after upgrade, want %d", k, counts[k], want)
		}
	}
	if got := fixtureDigest(t, st.db, fixtureContentQuery); got != m.ContentDigest {
		t.Errorf("message content changed by the upgrade (digest %s, want %s)", got, m.ContentDigest)
	}
	if got := fixtureDigest(t, st.db, fixtureFlagsQuery); got != m.FlagsDigest {
		t.Errorf("read/flagged/snooze state changed by the upgrade (digest %s, want %s)", got, m.FlagsDigest)
	}
	if got := fixtureThreadGroups(t, st.db); !fixtureSameGroups(got, m.Threads) {
		t.Errorf("thread grouping changed: %s", fixtureGroupsDiff(got, m.Threads))
	}

	// FTS: rebuilt onto message rowids and still finds the known words.
	var aligned int
	if err := st.db.QueryRow(`SELECT COUNT(*) FROM messages_fts f JOIN messages m ON m.rowid = f.rowid AND m.id = f.id`).Scan(&aligned); err != nil {
		t.Fatal(err)
	}
	if aligned != m.Counts["messages"] {
		t.Errorf("FTS rows aligned with message rowids = %d, want %d", aligned, m.Counts["messages"])
	}
	var ftsDone string
	_ = st.db.QueryRow(`SELECT v FROM kv_meta WHERE k='fts_rowid_v1'`).Scan(&ftsDone)
	if ftsDone != "1" {
		t.Errorf("kv_meta fts_rowid_v1 = %q, want 1", ftsDone)
	}
	for w, want := range m.Search {
		_, total, err := st.ListMessages(ctx, MessageQuery{Query: w, Limit: 1000})
		if err != nil {
			t.Fatalf("search %q: %v", w, err)
		}
		if total != want {
			t.Errorf("search %q found %d messages, want %d", w, total, want)
		}
	}

	// Flags and snoozes through the public API.
	yes := true
	if _, total, err := st.ListMessages(ctx, MessageQuery{Flagged: &yes, Limit: 1000}); err != nil {
		t.Fatal(err)
	} else if wantVisible := countVisibleFlagged(t, st.db); total != wantVisible {
		t.Errorf("flagged list = %d, want %d", total, wantVisible)
	}
	snoozed, _, err := st.ListMessages(ctx, MessageQuery{SnoozedOnly: true, Limit: 1000})
	if err != nil {
		t.Fatal(err)
	}
	var snoozedIDs []string
	for _, sm := range snoozed {
		snoozedIDs = append(snoozedIDs, sm.ID)
	}
	sort.Strings(snoozedIDs)
	if strings.Join(snoozedIDs, ",") != strings.Join(m.SnoozedIDs, ",") {
		t.Errorf("snoozed list = %v, want %v", snoozedIDs, m.SnoozedIDs)
	}
	if n := st.CountSnoozed(ctx, "acc-work", 0) + st.CountSnoozed(ctx, "acc-home", 0); n != len(m.SnoozedIDs) {
		t.Errorf("CountSnoozed = %d, want %d", n, len(m.SnoozedIDs))
	}
	for _, id := range m.SnoozedIDs {
		got, err := st.GetMessage(ctx, id)
		if err != nil || got.SnoozedUntil != fixtureFarFuture {
			t.Errorf("snoozed message %s: until=%d err=%v", id, got.SnoozedUntil, err)
		}
	}

	// Recurring events still expand to the same occurrences.
	occ := fixtureOccurrencesByTitle(t, st, m)
	for _, r := range m.Recurring {
		if occ[r.Title] != r.Occurrences {
			t.Errorf("series %q expands to %d occurrences, want %d", r.Title, occ[r.Title], r.Occurrences)
		}
	}

	// Outbox entries intact, raw MIME byte-identical.
	for _, want := range m.Outbox {
		it, err := st.GetOutbox(ctx, want.ID)
		if err != nil {
			t.Errorf("outbox %s: %v", want.ID, err)
			continue
		}
		if it.Status != want.Status || it.Attempts != want.Attempts || it.LastError != want.LastError ||
			it.ScheduledAt != want.ScheduledAt || it.Subject != want.Subject {
			t.Errorf("outbox %s = %+v, want %+v", want.ID, it, want)
		}
		rawEML, err := st.outboxRaw(ctx, want.ID)
		if err != nil {
			t.Errorf("outbox raw %s: %v", want.ID, err)
			continue
		}
		sum := sha256.Sum256(rawEML)
		if hex.EncodeToString(sum[:]) != want.RawSHA256 {
			t.Errorf("outbox %s raw MIME changed", want.ID)
		}
	}
	if items, err := st.ListOutbox(ctx); err != nil || len(items) != len(m.Outbox) {
		t.Errorf("ListOutbox = %d items, err %v; want %d", len(items), err, len(m.Outbox))
	}

	// Filters (in order), contacts, subscriptions, ICS RSVPs.
	for acc, names := range m.FilterNames {
		fs, err := st.ListFilters(ctx, acc)
		if err != nil {
			t.Fatal(err)
		}
		var got []string
		for _, f := range fs {
			got = append(got, f.Name)
			if len(f.Conditions) != 1 || len(f.Actions) != 1 {
				t.Errorf("filter %s/%s lost conditions/actions: %+v", acc, f.Name, f)
			}
		}
		if strings.Join(got, ",") != strings.Join(names, ",") {
			t.Errorf("filters %s = %v, want %v", acc, got, names)
		}
	}
	contacts, err := st.ListAllContacts(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var emails []string
	for _, c := range contacts {
		emails = append(emails, c.Email)
	}
	sort.Strings(emails)
	if strings.Join(emails, ",") != strings.Join(m.ContactEmails, ",") {
		t.Errorf("contacts = %v, want %v", emails, m.ContactEmails)
	}
	for acc, want := range m.Subscriptions {
		subs, err := st.ListSubscriptions(ctx, acc)
		if err != nil {
			t.Fatal(err)
		}
		if len(subs) != want {
			t.Errorf("subscriptions %s = %d, want %d", acc, len(subs), want)
		}
	}
	for key, want := range m.ICSRSVP {
		uid, msgID, _ := strings.Cut(key, "|")
		if got := st.GetICSRSVP(ctx, uid, msgID); got != want {
			t.Errorf("ICS RSVP %s = %q, want %q", key, got, want)
		}
	}

	// The upgraded schema must equal a freshly created one (missing columns/indexes).
	diffSchemas(t, schemaOf(t, st.db), fresh)

	before := dbState(t, st.db)
	if err := st.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}

	// A second start must not migrate again or change anything.
	st2, err := OpenStore(path)
	if err != nil {
		t.Fatalf("OpenStore (second start): %v", err)
	}
	after := dbState(t, st2.db)
	if before != after {
		t.Errorf("second OpenStore changed the database:\n%s", stateDiff(before, after))
	}
	if err := st2.Close(); err != nil {
		t.Fatalf("Close (second start): %v", err)
	}
}

// countVisibleFlagged mirrors the default list scope (Trash/Junk hidden when not searching).
func countVisibleFlagged(t *testing.T, db *sql.DB) int {
	t.Helper()
	var n int
	if err := db.QueryRow(`SELECT COUNT(*) FROM messages m LEFT JOIN folders f ON f.id = m.folder_id
		WHERE m.flagged = 1 AND COALESCE(f.type, '') NOT IN ('trash', 'junk')`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func gunzipTo(t *testing.T, gz, dst string) {
	t.Helper()
	f, err := os.Open(gz)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	zr, err := gzip.NewReader(f)
	if err != nil {
		t.Fatal(err)
	}
	out, err := os.Create(dst)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := io.Copy(out, zr); err != nil {
		t.Fatal(err)
	}
	if err := out.Close(); err != nil {
		t.Fatal(err)
	}
}

// freshSchema creates a new store with the current code (plus the lazily created outbox table).
func freshSchema(t *testing.T) map[string]string {
	t.Helper()
	st, err := OpenStore(filepath.Join(t.TempDir(), "fresh.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if _, err := st.CountOutbox(context.Background()); err != nil {
		t.Fatal(err)
	}
	return schemaOf(t, st.db)
}

var wsRe = regexp.MustCompile(`\s+`)

// schemaOf describes the schema in a form that does not depend on how it was reached: tables as
// the sorted set of their columns (name, type, NOT NULL, default, pk; ALTER TABLE appends columns
// in a different order and changes the CREATE text), indexes/views/triggers as normalized SQL.
func schemaOf(t testing.TB, db *sql.DB) map[string]string {
	t.Helper()
	rows, err := db.Query(`SELECT type, name, tbl_name, COALESCE(sql, '') FROM sqlite_master ORDER BY type, name`)
	if err != nil {
		t.Fatal(err)
	}
	type obj struct{ typ, name, tbl, sql string }
	var objs []obj
	for rows.Next() {
		var o obj
		if err := rows.Scan(&o.typ, &o.name, &o.tbl, &o.sql); err != nil {
			t.Fatal(err)
		}
		objs = append(objs, o)
	}
	rows.Close()
	out := map[string]string{}
	for _, o := range objs {
		key := o.typ + " " + o.name
		norm := strings.ToLower(wsRe.ReplaceAllString(strings.TrimSpace(o.sql), " "))
		if o.typ != "table" || strings.Contains(norm, "virtual table") {
			out[key] = norm
			continue
		}
		cols, err := db.Query(`SELECT name, upper(type), "notnull", COALESCE(dflt_value, ''), pk FROM pragma_table_xinfo(?)`, o.name)
		if err != nil {
			t.Fatal(err)
		}
		var defs []string
		for cols.Next() {
			var name, typ, dflt string
			var notNull, pk int
			if err := cols.Scan(&name, &typ, &notNull, &dflt, &pk); err != nil {
				t.Fatal(err)
			}
			defs = append(defs, fmt.Sprintf("%s %s notnull=%d default=%s pk=%d", name, typ, notNull, dflt, pk))
		}
		cols.Close()
		sort.Strings(defs)
		out[key] = strings.Join(defs, "; ")
	}
	return out
}

func diffSchemas(t *testing.T, got, want map[string]string) {
	t.Helper()
	var keys []string
	seen := map[string]bool{}
	for k := range got {
		keys, seen[k] = append(keys, k), true
	}
	for k := range want {
		if !seen[k] {
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)
	for _, k := range keys {
		g, inGot := got[k]
		w, inWant := want[k]
		switch {
		case !inGot:
			t.Errorf("upgraded schema is missing %s (fresh: %s)", k, w)
		case !inWant:
			t.Errorf("upgraded schema has %s that a fresh DB lacks: %s", k, g)
		case g != w:
			t.Errorf("schema of %s differs after upgrade:\n  upgraded: %s\n  fresh:    %s", k, g, w)
		}
	}
}

// dbState is the schema, PRAGMA user_version and a digest of every table's rows.
func dbState(t testing.TB, db *sql.DB) string {
	t.Helper()
	var b strings.Builder
	var uv int
	if err := db.QueryRow(`PRAGMA user_version`).Scan(&uv); err != nil {
		t.Fatal(err)
	}
	fmt.Fprintf(&b, "user_version=%d\n", uv)
	rows, err := db.Query(`SELECT name, COALESCE(sql, '') FROM sqlite_master ORDER BY type, name`)
	if err != nil {
		t.Fatal(err)
	}
	type obj struct{ name, sql string }
	var objs []obj
	for rows.Next() {
		var o obj
		if err := rows.Scan(&o.name, &o.sql); err != nil {
			t.Fatal(err)
		}
		objs = append(objs, o)
	}
	rows.Close()
	for _, o := range objs {
		fmt.Fprintf(&b, "schema %s: %s\n", o.name, wsRe.ReplaceAllString(o.sql, " "))
	}
	for _, o := range objs {
		if !strings.HasPrefix(strings.ToUpper(o.sql), "CREATE TABLE") {
			continue
		}
		fmt.Fprintf(&b, "rows %s: %s\n", o.name, tableDigest(t, db, o.name))
	}
	return b.String()
}

func tableDigest(t testing.TB, db *sql.DB, table string) string {
	t.Helper()
	rows, err := db.Query(`SELECT * FROM "` + strings.ReplaceAll(table, `"`, `""`) + `" ORDER BY 1`)
	if err != nil {
		t.Fatalf("digest %s: %v", table, err)
	}
	defer rows.Close()
	cols, _ := rows.Columns()
	vals := make([]any, len(cols))
	ptrs := make([]any, len(cols))
	for i := range vals {
		ptrs[i] = &vals[i]
	}
	h := sha256.New()
	n := 0
	for rows.Next() {
		if err := rows.Scan(ptrs...); err != nil {
			t.Fatal(err)
		}
		for _, v := range vals {
			fmt.Fprintf(h, "%T:%v\x00", v, v)
		}
		h.Write([]byte{'\n'})
		n++
	}
	return fmt.Sprintf("%d rows %s", n, hex.EncodeToString(h.Sum(nil))[:16])
}

func stateDiff(a, b string) string {
	al, bl := strings.Split(a, "\n"), strings.Split(b, "\n")
	inB := map[string]bool{}
	for _, l := range bl {
		inB[l] = true
	}
	inA := map[string]bool{}
	for _, l := range al {
		inA[l] = true
	}
	var out []string
	for _, l := range al {
		if !inB[l] {
			out = append(out, "- "+l)
		}
	}
	for _, l := range bl {
		if !inA[l] {
			out = append(out, "+ "+l)
		}
	}
	return strings.Join(out, "\n")
}
