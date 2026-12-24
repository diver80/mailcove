package mailengine

// Shared by TestUpgradeFromFixtures and the fixture generator: scripts/make-db-fixture.sh copies
// this file next to testdata/fixturegen/fixturegen_test.go into an OLD release's
// internal/mailengine, so digests and counts are computed identically on both sides.
// It must therefore compile against every fixture tag (oldest v0.8.0): use only the database
// handle, ListRawEvents and ExpandEventsInWindow here.

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"fmt"
	"sort"
	"strings"
	"testing"
	"time"
)

// fixtureFarFuture is used for snoozes and scheduled sends so they stay pending forever.
const fixtureFarFuture = int64(4102444800) // 2100-01-01T00:00:00Z

type fixtureManifest struct {
	Tag              string                       `json:"tag"`
	Description      string                       `json:"description"`
	Counts           map[string]int               `json:"counts"`
	Search           map[string]int               `json:"search"`
	FlagsDigest      string                       `json:"flagsDigest"`
	ContentDigest    string                       `json:"contentDigest"`
	Threads          [][]string                   `json:"threads"`
	Recurring        map[string]fixtureRecurrence `json:"recurring"`
	Outbox           []fixtureOutbox              `json:"outbox"`
	Subscriptions    map[string]int               `json:"subscriptions"`
	ICSRSVP          map[string]string            `json:"icsRsvp"`
	FilterNames      map[string][]string          `json:"filterNames"`
	ContactEmails    []string                     `json:"contactEmails"`
	SnoozedIDs       []string                     `json:"snoozedIds"`
	WindowStartUnix  int64                        `json:"windowStartUnix"`
	WindowEndUnix    int64                        `json:"windowEndUnix"`
	GeneratorVersion int                          `json:"generatorVersion"`
}

// fixtureRecurrence: occurrences of one series inside [WindowStartUnix, WindowEndUnix]. Series
// are keyed by title (v0.8.0's expanded events carry no UID); an override's title is the
// series title plus " (moved)".
type fixtureRecurrence struct {
	Title       string `json:"title"`
	Occurrences int    `json:"occurrences"`
}

type fixtureOutbox struct {
	ID          string `json:"id"`
	Status      string `json:"status"`
	Attempts    int    `json:"attempts"`
	LastError   string `json:"lastError"`
	ScheduledAt int64  `json:"scheduledAt"`
	Subject     string `json:"subject"`
	RawSHA256   string `json:"rawSha256"`
}

const fixtureFlagsQuery = `SELECT id || ':' || read || ':' || flagged || ':' || snoozed_until FROM messages ORDER BY id`

const fixtureContentQuery = `SELECT id || '|' || account_id || '|' || folder_id || '|' || uid || '|' || message_id || '|' ||
	in_reply_to || '|' || references_hdr || '|' || subject || '|' || from_addr || '|' || to_json || '|' || cc_json || '|' ||
	date_unix || '|' || size || '|' || body_text || '|' || body_html || '|' || body_fetched || '|' || attachments_json || '|' ||
	headers_json FROM messages ORDER BY id`

func fixtureDigest(t testing.TB, db *sql.DB, query string) string {
	t.Helper()
	rows, err := db.Query(query)
	if err != nil {
		t.Fatalf("digest query: %v", err)
	}
	defer rows.Close()
	h := sha256.New()
	for rows.Next() {
		var line string
		if err := rows.Scan(&line); err != nil {
			t.Fatalf("digest scan: %v", err)
		}
		h.Write([]byte(line))
		h.Write([]byte{'\n'})
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("digest rows: %v", err)
	}
	return hex.EncodeToString(h.Sum(nil))
}

func fixtureCounts(t testing.TB, db *sql.DB) map[string]int {
	t.Helper()
	out := map[string]int{}
	for k, q := range map[string]string{
		"folders":   `SELECT COUNT(*) FROM folders`,
		"messages":  `SELECT COUNT(*) FROM messages`,
		"fts":       `SELECT COUNT(*) FROM messages_fts`,
		"unread":    `SELECT COUNT(*) FROM messages WHERE read = 0`,
		"flagged":   `SELECT COUNT(*) FROM messages WHERE flagged = 1`,
		"snoozed":   `SELECT COUNT(*) FROM messages WHERE snoozed_until > 0`,
		"calendars": `SELECT COUNT(*) FROM calendars`,
		"events":    `SELECT COUNT(*) FROM calendar_events`,
		"recurring": `SELECT COUNT(*) FROM calendar_events WHERE rrule != ''`,
		"allDay":    `SELECT COUNT(*) FROM calendar_events WHERE all_day = 1`,
		"contacts":  `SELECT COUNT(*) FROM contacts`,
		"filters":   `SELECT COUNT(*) FROM filters`,
		"outbox":    `SELECT COUNT(*) FROM outbox`,
	} {
		var n int
		if err := db.QueryRow(q).Scan(&n); err != nil {
			t.Fatalf("count %s: %v", k, err)
		}
		out[k] = n
	}
	return out
}

func fixtureThreadGroups(t testing.TB, db *sql.DB) [][]string {
	t.Helper()
	rows, err := db.Query(`SELECT thread_id, id FROM messages ORDER BY id`)
	if err != nil {
		t.Fatalf("threads: %v", err)
	}
	defer rows.Close()
	by := map[string][]string{}
	for rows.Next() {
		var tid, id string
		if err := rows.Scan(&tid, &id); err != nil {
			t.Fatalf("threads scan: %v", err)
		}
		by[tid] = append(by[tid], id)
	}
	var out [][]string
	for _, g := range by {
		sort.Strings(g)
		out = append(out, g)
	}
	sort.Slice(out, func(i, j int) bool { return out[i][0] < out[j][0] })
	return out
}

func fixtureSameGroups(a, b [][]string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if strings.Join(a[i], ",") != strings.Join(b[i], ",") {
			return false
		}
	}
	return true
}

func fixtureGroupsDiff(got, want [][]string) string {
	g := map[string]bool{}
	for _, x := range got {
		g[strings.Join(x, ",")] = true
	}
	w := map[string]bool{}
	for _, x := range want {
		w[strings.Join(x, ",")] = true
	}
	var b strings.Builder
	fmt.Fprintf(&b, "%d groups, want %d;", len(got), len(want))
	n := 0
	for k := range g {
		if !w[k] && n < 5 {
			fmt.Fprintf(&b, " unexpected [%s]", k)
			n++
		}
	}
	n = 0
	for k := range w {
		if !g[k] && n < 5 {
			fmt.Fprintf(&b, " missing [%s]", k)
			n++
		}
	}
	return b.String()
}

func fixtureOccurrencesByTitle(t testing.TB, st *Store, m fixtureManifest) map[string]int {
	t.Helper()
	evs, err := st.ListRawEvents(context.Background(), nil)
	if err != nil {
		t.Fatalf("ListRawEvents: %v", err)
	}
	got := map[string]int{}
	for _, ce := range ExpandEventsInWindow(evs, time.Unix(m.WindowStartUnix, 0).UTC(), time.Unix(m.WindowEndUnix, 0).UTC(), 0) {
		got[strings.TrimSuffix(ce.Title, " (moved)")]++
	}
	return got
}
