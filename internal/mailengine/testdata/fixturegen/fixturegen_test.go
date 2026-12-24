//go:build fixturegen

// This file is NOT compiled as part of the current tree (it lives under testdata/). The script
// scripts/make-db-fixture.sh copies it into internal/mailengine of an OLD release checked out in
// a temporary git worktree and runs it there with `go test -tags fixturegen`, so the database is
// created and filled by that release's own OpenStore and store APIs.
//
// It therefore must compile against every supported fixture tag (oldest: v0.8.0). Only use
// store APIs and struct fields that already existed in v0.8.0:
//   OpenStore, Close, UpsertFolder, UpsertMessage, UpdateMessageLocal, SetMessageSnooze,
//   UpsertCalendar, UpsertEvent, UpsertContact, UpsertFilter, EnqueueOutbox, SetICSRSVP,
//   ListMessages, ListSubscriptions, ListOutbox, ExpandEventsInWindow.
// Everything is synthetic and deterministic (no clock, no randomness), so re-running the
// generator on the same tag yields the same logical content.
//
// The manifest written next to the database lists what the upgrade test must still find after
// the current code has opened (= migrated) it; see TestUpgradeFromFixtures.

package mailengine

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/diver80/mailcove/internal/backend"
	"github.com/diver80/mailcove/internal/triage"
)

// fixtureRand is a tiny deterministic LCG (independent of math/rand's algorithm).
type fixtureRand struct{ s uint64 }

func (r *fixtureRand) next() uint64 {
	r.s = r.s*6364136223846793005 + 1442695040888963407
	return r.s >> 33
}
func (r *fixtureRand) intn(n int) int { return int(r.next() % uint64(n)) }

var fixtureVocab = strings.Fields(`project budget meeting review quarterly invoice schedule
	release planning design customer feedback report deadline coffee lunch travel hotel booking
	contract renewal server backup migration database update security patch holiday weekend
	garden recipe birthday family photo concert ticket football training doctor appointment
	library book delivery package order payment receipt insurance tax office printer network`)

// Known search words. Each is planted in a fixed subset of messages; the manifest records how
// many messages contain it so the upgraded FTS index can be checked.
const (
	fwBody     = "zephyrquartz"      // body of every 10th message
	fwSubject  = "marmaladeorbit"    // subject of a few threads
	fwUmlaut   = "überweisungsbeleg" // body, non-ASCII (unicode61 tokenizer)
	fwSender   = "kaleidoscopia"     // newsletter sender name/address
	fwTrashOny = "obsidianfjord"     // only in trashed messages (search includes trash)
)

type fixtureFolderSpec struct {
	account, path, typ string
	n                  int
}

func TestGenerateUpgradeFixture(t *testing.T) {
	out := os.Getenv("FIXTURE_OUT")
	tag := os.Getenv("FIXTURE_TAG")
	if out == "" || tag == "" {
		t.Skip("set FIXTURE_OUT and FIXTURE_TAG (run via scripts/make-db-fixture.sh)")
	}
	ctx := context.Background()
	_ = os.Remove(out)
	st, err := OpenStore(out)
	if err != nil {
		t.Fatalf("OpenStore: %v", err)
	}
	m := fixtureManifest{
		Tag:              tag,
		GeneratorVersion: 1,
		Counts:           map[string]int{},
		Search:           map[string]int{},
		Recurring:        map[string]fixtureRecurrence{},
		Subscriptions:    map[string]int{},
		ICSRSVP:          map[string]string{},
		FilterNames:      map[string][]string{},
		Description: "Synthetic MailCove store created by " + tag + "'s OpenStore: 2 accounts, 9 folders, " +
			"200 messages with bodies in threads (read/flagged mix, 6 snoozed until 2100, newsletters with " +
			"List-Unsubscribe), 3 calendars with single, all-day, multi-day and recurring events (RRULE COUNT/UNTIL, " +
			"EXDATE, RECURRENCE-ID override), 25 contacts, 6 filter rules, 4 outbox items (queued, failed, " +
			"scheduled), 2 ICS RSVP entries.",
	}

	// --- Folders ---
	folders := []fixtureFolderSpec{
		{"acc-work", "INBOX", "inbox", 80},
		{"acc-work", "Sent", "sent", 25},
		{"acc-work", "Archive", "archive", 20},
		{"acc-work", "Projects/Alpha", "", 10},
		{"acc-work", "Trash", "trash", 5},
		{"acc-home", "INBOX", "inbox", 40},
		{"acc-home", "Sent", "sent", 10},
		{"acc-home", "Archive", "archive", 5},
		{"acc-home", "Trash", "trash", 5},
	}
	for i, f := range folders {
		name := f.path
		if idx := strings.LastIndex(name, "/"); idx >= 0 {
			name = name[idx+1:]
		}
		var su []string
		if f.typ != "" && f.typ != "inbox" {
			su = []string{`\` + strings.ToUpper(f.typ[:1]) + f.typ[1:]}
		}
		if err := st.UpsertFolder(ctx, StoredFolder{
			ID: FolderID(f.account, f.path), AccountID: f.account, Name: name, Path: f.path,
			Delimiter: "/", Type: f.typ, SpecialUse: su, UIDValidity: uint32(1000 + i), UIDNext: uint32(f.n + 1),
		}); err != nil {
			t.Fatalf("UpsertFolder: %v", err)
		}
	}

	// --- Messages ---
	// Messages are generated per folder; threads are runs of consecutive messages inside one
	// folder linked via In-Reply-To/References (sizes cycle through threadSizes).
	rnd := &fixtureRand{s: 42}
	threadSizes := []int{1, 2, 3, 1, 4, 2, 1, 5, 1, 3}
	base := time.Date(2026, 1, 5, 8, 0, 0, 0, time.UTC)
	var msgs []StoredMessage
	var threads [][]string
	global := 0
	threadNo := 0
	for _, f := range folders {
		uid := uint32(1)
		left := f.n
		for left > 0 {
			size := threadSizes[threadNo%len(threadSizes)]
			if size > left {
				size = left
			}
			threadNo++
			topic := fmt.Sprintf("Topic %03d %s %s", threadNo, fixtureVocab[rnd.intn(len(fixtureVocab))], fixtureVocab[rnd.intn(len(fixtureVocab))])
			if threadNo%9 == 4 {
				topic += " " + fwSubject
			}
			var refs []string
			var group []string
			for k := 0; k < size; k++ {
				i := global
				global++
				left--
				// Stored like the sync does: Message-ID / In-Reply-To without brackets,
				// References as the raw header.
				msgID := fmt.Sprintf("m-%03d@fixture.mailcove.test", i)
				subj := topic
				if k > 0 {
					subj = "Re: " + topic
				}
				var body strings.Builder
				fmt.Fprintf(&body, "Hello,\n\nthis is synthetic fixture message %d.\n", i)
				for w := 0; w < 60+rnd.intn(60); w++ {
					body.WriteString(fixtureVocab[rnd.intn(len(fixtureVocab))])
					if w%12 == 11 {
						body.WriteString(".\n")
					} else {
						body.WriteString(" ")
					}
				}
				if i%10 == 3 {
					body.WriteString("\nReference code " + fwBody + " attached.\n")
				}
				if i%33 == 5 {
					body.WriteString("\nBitte den " + fwUmlaut + " prüfen.\n")
				}
				if f.typ == "trash" {
					body.WriteString("\nOld note " + fwTrashOny + ".\n")
				}
				from := fmt.Sprintf("Person %02d <person%02d@example.org>", i%17, i%17)
				hdrs := map[string]string{"X-Fixture": "1"}
				if f.typ == "sent" {
					from = "Me <me@" + strings.TrimPrefix(f.account, "acc-") + ".example.net>"
				}
				if f.account == "acc-home" && f.typ == "inbox" && i%4 == 1 {
					sender := []string{"Kaleidoscopia Digest <news@kaleidoscopia.example>", "Weekly Garden <letters@garden.example>", "Concert Club <club@concert.example>"}[i%3]
					from = sender
					hdrs["List-Unsubscribe"] = fmt.Sprintf("<https://unsub.example/u/%d>, <mailto:unsub-%d@unsub.example>", i, i)
					hdrs["List-Unsubscribe-Post"] = "List-Unsubscribe=One-Click"
				}
				sm := StoredMessage{
					ID:          MessageStoreID(f.account, f.path, uid),
					AccountID:   f.account,
					FolderID:    FolderID(f.account, f.path),
					FolderPath:  f.path,
					UID:         uid,
					MessageID:   msgID,
					Subject:     subj,
					From:        from,
					To:          []string{fmt.Sprintf("me@%s.example.net", strings.TrimPrefix(f.account, "acc-"))},
					DateUnix:    base.Add(time.Duration(i) * 97 * time.Minute).Unix(),
					Read:        i%3 != 0,
					Flagged:     i%7 == 0,
					Size:        int64(800 + body.Len()),
					BodyText:    body.String(),
					BodyFetched: true,
					Headers:     hdrs,
				}
				sm.DateISO = time.Unix(sm.DateUnix, 0).UTC().Format(time.RFC3339)
				if i%5 == 0 {
					sm.CC = []string{"team@example.org"}
				}
				if i%8 == 0 {
					sm.BodyHTML = "<p>" + strings.ReplaceAll(sm.BodyText, "\n", "<br>") + "</p>"
				}
				if i%20 == 7 {
					sm.Attachments = []backend.Attachment{{Name: fmt.Sprintf("report-%d.pdf", i), ContentType: "application/pdf", Size: 12345}}
				}
				if k > 0 {
					sm.InReplyTo = strings.Trim(refs[len(refs)-1], "<>")
					sm.References = strings.Join(refs, " ")
				}
				refs = append(refs, "<"+msgID+">")
				group = append(group, sm.ID)
				if err := st.UpsertMessage(ctx, sm); err != nil {
					t.Fatalf("UpsertMessage %d: %v", i, err)
				}
				msgs = append(msgs, sm)
				uid++
			}
			sort.Strings(group)
			threads = append(threads, group)
		}
	}
	// Flip a few flags through the local-update path as well (as the UI does).
	tru, fls := true, false
	for i := 1; i < len(msgs); i += 23 {
		if err := st.UpdateMessageLocal(ctx, msgs[i].ID, &fls, &tru); err != nil {
			t.Fatalf("UpdateMessageLocal: %v", err)
		}
		msgs[i].Read, msgs[i].Flagged = false, true
	}
	// Snoozes (pending until 2100).
	for i := 2; i < len(msgs) && len(m.SnoozedIDs) < 6; i += 31 {
		if err := st.SetMessageSnooze(ctx, msgs[i].ID, fixtureFarFuture); err != nil {
			t.Fatalf("SetMessageSnooze: %v", err)
		}
		m.SnoozedIDs = append(m.SnoozedIDs, msgs[i].ID)
	}
	sort.Strings(m.SnoozedIDs)

	for _, w := range []string{fwBody, fwSubject, fwUmlaut, fwSender, fwTrashOny} {
		n := 0
		for _, sm := range msgs {
			hay := strings.ToLower(sm.Subject + " " + sm.From + " " + strings.Join(sm.To, " ") + " " + sm.BodyText)
			if strings.Contains(hay, w) {
				n++
			}
		}
		m.Search[w] = n
	}
	// Cross-check with this version's own search.
	for w, want := range m.Search {
		_, total, err := st.ListMessages(ctx, MessageQuery{Query: w, Limit: 1000})
		if err != nil {
			t.Fatalf("ListMessages(%q): %v", w, err)
		}
		if total != want {
			t.Fatalf("old search %q = %d, want %d", w, total, want)
		}
	}
	sort.Slice(threads, func(i, j int) bool { return threads[i][0] < threads[j][0] })
	m.Threads = threads

	// --- Calendars & events ---
	for _, c := range []StoredCalendar{
		{ID: "team-local", Name: "Team", Source: "local", Color: "#9ece6a"},
		{ID: "holidays-ical", Name: "Holidays", Source: "ical", ReadOnly: true, Color: "#e0af68", ExternalID: "https://calendar.example/holidays.ics"},
	} {
		if err := st.UpsertCalendar(ctx, c); err != nil {
			t.Fatalf("UpsertCalendar: %v", err)
		}
	}
	ev := func(cal, uid, title string, start, end time.Time, allDay bool) StoredEvent {
		e := StoredEvent{
			ID: cal + "::" + uid, CalendarID: cal, ExternalID: uid, UID: uid, Title: title,
			StartUnix: start.Unix(), EndUnix: end.Unix(), AllDay: allDay, Status: "confirmed",
			Location: "Room " + title[:1], Description: "Fixture event " + title,
		}
		if allDay {
			e.StartISO, e.EndISO = start.Format("2006-01-02"), end.Format("2006-01-02")
		} else {
			e.StartISO, e.EndISO = start.Format(time.RFC3339), end.Format(time.RFC3339)
		}
		if cal == "holidays-ical" {
			e.ReadOnly = true
		}
		return e
	}
	d := func(mo time.Month, day, h, min int) time.Time {
		return time.Date(2026, mo, day, h, min, 0, 0, time.UTC)
	}
	var events []StoredEvent
	for i := 0; i < 8; i++ {
		s := d(2, 2+i*3, 9+i%5, 0)
		events = append(events, ev(LocalCalendarID, fmt.Sprintf("single-%d@fixture", i), fmt.Sprintf("Single %d", i), s, s.Add(time.Hour), false))
	}
	events = append(events,
		ev(LocalCalendarID, "allday-1@fixture", "All-day offsite", d(3, 10, 0, 0), d(3, 11, 0, 0), true),
		ev(LocalCalendarID, "allday-2@fixture", "All-day conference", d(3, 16, 0, 0), d(3, 19, 0, 0), true), // 3 days
		ev(LocalCalendarID, "allday-3@fixture", "All-day birthday", d(4, 1, 0, 0), d(4, 2, 0, 0), true),
	)
	weekly := ev(LocalCalendarID, "rec-weekly@fixture", "Weekly sync", d(2, 2, 10, 0), d(2, 2, 10, 30), false)
	weekly.RRule, weekly.IsRecurring = "FREQ=WEEKLY;COUNT=10", true
	daily := ev(LocalCalendarID, "rec-daily@fixture", "Daily standup", d(3, 2, 9, 0), d(3, 2, 9, 15), false)
	daily.RRule, daily.IsRecurring = "FREQ=DAILY;UNTIL=20260306T090000Z", true // 5 occurrences
	monthly := ev("team-local", "rec-monthly@fixture", "Monthly review", d(1, 15, 14, 0), d(1, 15, 15, 0), false)
	monthly.RRule, monthly.IsRecurring = "FREQ=MONTHLY;COUNT=6", true
	monthly.ExDates = []string{d(3, 15, 14, 0).Format(time.RFC3339)} // -> 5 occurrences
	series := ev("team-local", "rec-override@fixture", "Planning", d(2, 4, 13, 0), d(2, 4, 14, 0), false)
	series.RRule, series.IsRecurring = "FREQ=WEEKLY;COUNT=8", true
	override := ev("team-local", "rec-override@fixture", "Planning (moved)", d(2, 19, 15, 0), d(2, 19, 16, 0), false)
	override.ID = "team-local::rec-override@fixture::20260218T130000Z"
	override.RecurrenceID = d(2, 18, 13, 0).Format(time.RFC3339)
	override.IsRecurring = true
	yearlyAllDay := ev("holidays-ical", "rec-yearly@fixture", "Founders day", d(5, 4, 0, 0), d(5, 5, 0, 0), true)
	yearlyAllDay.RRule, yearlyAllDay.IsRecurring = "FREQ=YEARLY;COUNT=3", true
	events = append(events, weekly, daily, monthly, series, override, yearlyAllDay)
	for i := 0; i < 3; i++ {
		s := d(2, 10+i, 11, 0)
		events = append(events, ev("team-local", fmt.Sprintf("team-%d@fixture", i), fmt.Sprintf("Team %d", i), s, s.Add(90*time.Minute), false))
	}
	events = append(events,
		ev("holidays-ical", "hol-1@fixture", "Holiday one", d(1, 1, 0, 0), d(1, 2, 0, 0), true),
		ev("holidays-ical", "hol-2@fixture", "Holiday two", d(4, 3, 0, 0), d(4, 4, 0, 0), true),
	)
	for _, e := range events {
		if err := st.UpsertEvent(ctx, e); err != nil {
			t.Fatalf("UpsertEvent %s: %v", e.ID, err)
		}
	}
	m.WindowStartUnix = d(1, 1, 0, 0).Unix()
	m.WindowEndUnix = time.Date(2029, 1, 1, 0, 0, 0, 0, time.UTC).Unix()
	m.Recurring = map[string]fixtureRecurrence{
		weekly.ID:       {Title: weekly.Title, Occurrences: 10},
		daily.ID:        {Title: daily.Title, Occurrences: 5},
		monthly.ID:      {Title: monthly.Title, Occurrences: 5},
		series.ID:       {Title: series.Title, Occurrences: 8}, // 7 from the master + the moved override
		yearlyAllDay.ID: {Title: yearlyAllDay.Title, Occurrences: 3},
	}
	// Cross-check with this version's expander.
	{
		got := fixtureOccurrencesByTitle(t, st, m)
		for _, r := range m.Recurring {
			if got[r.Title] != r.Occurrences {
				t.Fatalf("old expander: %s has %d occurrences, want %d", r.Title, got[r.Title], r.Occurrences)
			}
		}
	}

	// --- Contacts ---
	for i := 0; i < 25; i++ {
		email := fmt.Sprintf("contact%02d@example.org", i)
		_, _, err := st.UpsertContact(ctx, backend.ContactUpsertRequest{
			AddressBookID: LocalAddressBookID,
			Mode:          "create",
			Contact: backend.ContactRecord{
				AddressBookID: LocalAddressBookID,
				DisplayName:   fmt.Sprintf("Contact %02d %s", i, fixtureVocab[i%len(fixtureVocab)]),
				FirstName:     fmt.Sprintf("First%02d", i),
				LastName:      fmt.Sprintf("Last%02d", i),
				Email:         email,
				Phone:         fmt.Sprintf("+49 30 5550%03d", i),
				Company:       []string{"Acme", "Globex", "Initech", ""}[i%4],
				Notes:         "fixture contact",
			},
		})
		if err != nil {
			t.Fatalf("UpsertContact: %v", err)
		}
		m.ContactEmails = append(m.ContactEmails, email)
	}

	// --- Filters ---
	type fspec struct {
		acc, name string
		enabled   bool
		cond      triage.NativeCondition
		act       backend.FilterActionSpec
	}
	for _, f := range []fspec{
		{"acc-work", "Invoices", true, triage.NativeCondition{Field: "subject", Op: "contains", Value: "invoice"}, backend.FilterActionSpec{Type: "moveToFolder", TargetFolderPath: "Archive"}},
		{"acc-work", "Alpha project", true, triage.NativeCondition{Field: "from", Op: "endsWith", Value: "@alpha.example"}, backend.FilterActionSpec{Type: "moveToFolder", TargetFolderPath: "Projects/Alpha"}},
		{"acc-work", "Noise", false, triage.NativeCondition{Field: "header", HeaderName: "x-mailer", Op: "contains", Value: "bulk"}, backend.FilterActionSpec{Type: "markRead"}},
		{"acc-work", "Spam words", true, triage.NativeCondition{Field: "body", Op: "contains", Value: "lottery"}, backend.FilterActionSpec{Type: "delete"}},
		{"acc-home", "Newsletters", true, triage.NativeCondition{Field: "from", Op: "contains", Value: fwSender}, backend.FilterActionSpec{Type: "moveToFolder", TargetFolderPath: "Archive"}},
		{"acc-home", "Garden", true, triage.NativeCondition{Field: "subject", Op: "contains", Value: "garden"}, backend.FilterActionSpec{Type: "markRead"}},
	} {
		if _, err := st.UpsertFilter(ctx, backend.FilterUpsertRequest{
			Mode: "create", AccountID: f.acc, Name: f.name, Enabled: f.enabled, MatchAll: false,
			Conditions: []triage.NativeCondition{f.cond}, Actions: []backend.FilterActionSpec{f.act},
		}); err != nil {
			t.Fatalf("UpsertFilter: %v", err)
		}
		m.FilterNames[f.acc] = append(m.FilterNames[f.acc], f.name)
	}

	// --- Outbox ---
	outbox := []OutboxItem{
		{ID: "ob-queued-1", AccountID: "acc-work", FromEmail: "me@work.example.net", Recipients: []string{"a@example.org"}, Subject: "Queued one", Status: "queued", CreatedAt: base.Unix(), NextRetryAt: base.Unix()},
		{ID: "ob-queued-2", AccountID: "acc-home", FromEmail: "me@home.example.net", Recipients: []string{"b@example.org", "c@example.org"}, Subject: "Queued two", Status: "queued", CreatedAt: base.Unix() + 60, NextRetryAt: base.Unix() + 60},
		{ID: "ob-failed", AccountID: "acc-work", FromEmail: "me@work.example.net", Recipients: []string{"d@example.org"}, Subject: "Failed one", Status: "failed", Attempts: 5, LastError: "550 mailbox unavailable", CreatedAt: base.Unix() + 120, NextRetryAt: base.Unix() + 3600},
		{ID: "ob-scheduled", AccountID: "acc-work", FromEmail: "me@work.example.net", Recipients: []string{"e@example.org"}, Subject: "Send later", Status: "queued", CreatedAt: base.Unix() + 180, NextRetryAt: base.Unix() + 180, ScheduledAt: fixtureFarFuture},
	}
	for _, it := range outbox {
		it.RawEML = []byte("From: " + it.FromEmail + "\r\nTo: " + strings.Join(it.Recipients, ", ") + "\r\nSubject: " + it.Subject + "\r\n\r\nBody of " + it.ID + "\r\n")
		if err := st.EnqueueOutbox(ctx, it); err != nil {
			t.Fatalf("EnqueueOutbox: %v", err)
		}
		sum := sha256.Sum256(it.RawEML)
		m.Outbox = append(m.Outbox, fixtureOutbox{ID: it.ID, Status: it.Status, Attempts: it.Attempts, LastError: it.LastError, ScheduledAt: it.ScheduledAt, Subject: it.Subject, RawSHA256: hex.EncodeToString(sum[:])})
	}
	if got, err := st.ListOutbox(ctx); err != nil || len(got) != len(outbox) {
		t.Fatalf("old ListOutbox = %d items, err %v", len(got), err)
	}

	// --- ICS RSVP (kv_meta) ---
	st.SetICSRSVP(ctx, "invite-1@fixture", "<inv-1@fixture.mailcove.test>", "accepted")
	st.SetICSRSVP(ctx, "invite-2@fixture", "", "declined")
	m.ICSRSVP["invite-1@fixture|<inv-1@fixture.mailcove.test>"] = "accepted"
	m.ICSRSVP["invite-2@fixture|"] = "declined"

	// --- Subscriptions (as this version groups them) ---
	for _, acc := range []string{"acc-work", "acc-home"} {
		subs, err := st.ListSubscriptions(ctx, acc)
		if err != nil {
			t.Fatalf("ListSubscriptions: %v", err)
		}
		m.Subscriptions[acc] = len(subs)
	}
	if m.Subscriptions["acc-home"] != 3 {
		t.Fatalf("old ListSubscriptions(acc-home) = %d, want 3", m.Subscriptions["acc-home"])
	}

	// --- Counts and digests from the database itself ---
	m.Counts = fixtureCounts(t, st.db)
	m.Counts["threads"] = len(threads)
	if m.Counts["messages"] != 200 || m.Counts["folders"] != 9 || m.Counts["contacts"] != 25 ||
		m.Counts["filters"] != 6 || m.Counts["outbox"] != 4 || m.Counts["snoozed"] != len(m.SnoozedIDs) {
		t.Fatalf("unexpected counts %+v", m.Counts)
	}
	m.FlagsDigest = fixtureDigest(t, st.db, fixtureFlagsQuery)
	m.ContentDigest = fixtureDigest(t, st.db, fixtureContentQuery)
	if got := fixtureThreadGroups(t, st.db); !fixtureSameGroups(got, threads) {
		t.Fatalf("old thread grouping differs from the generated threads: %s", fixtureGroupsDiff(got, threads))
	}

	// Make the single file self-contained and small.
	if _, err := st.db.Exec(`PRAGMA wal_checkpoint(TRUNCATE)`); err != nil {
		t.Fatalf("checkpoint: %v", err)
	}
	if _, err := st.db.Exec(`VACUUM`); err != nil {
		t.Fatalf("vacuum: %v", err)
	}
	if err := st.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	raw, _ := json.MarshalIndent(m, "", "  ")
	if err := os.WriteFile(strings.TrimSuffix(out, ".db")+".json", append(raw, '\n'), 0o644); err != nil {
		t.Fatal(err)
	}
	_ = os.Remove(out + "-wal")
	_ = os.Remove(out + "-shm")
}
