package mailengine

import (
	"context"
	"strings"
	"testing"
	"time"
)

// The form shows the occurrence that was clicked; saving it changes the series from its own first
// day on, not from that occurrence.
func TestEditingALaterOccurrenceKeepsTheSeriesStart(t *testing.T) {
	eng := newInviteTestEngine(t, "127.0.0.1:1")
	ctx := context.Background()
	first := time.Date(2026, 3, 2, 9, 0, 0, 0, time.Local) // before the clocks change
	se := StoredEvent{ID: "s1", CalendarID: LocalCalendarID, ExternalID: "s1", UID: "s1", Title: "Standup", RRule: "FREQ=WEEKLY;BYDAY=MO", IsRecurring: true,
		StartISO: first.Format(time.RFC3339), EndISO: first.Add(time.Hour).Format(time.RFC3339), ExDates: []string{first.AddDate(0, 0, 7).UTC().Format(time.RFC3339)}, StartUnix: first.Unix(), EndUnix: first.Add(time.Hour).Unix()}
	if err := eng.store.UpsertEvent(ctx, se); err != nil {
		t.Fatal(err)
	}
	occ := first.AddDate(0, 0, 35) // after it
	_, err := eng.rpcCalendarUpdate(ctx, map[string]any{"calendarId": LocalCalendarID, "eventId": "s1", "title": "Daily",
		"recurrenceId": occ.UTC().Format(time.RFC3339), "rrule": "FREQ=WEEKLY;BYDAY=MO",
		"start": occ.Add(30 * time.Minute).Format("2006-01-02T15:04"), "end": occ.Add(2 * time.Hour).Format("2006-01-02T15:04")})
	if err != nil {
		t.Fatal(err)
	}
	got, _ := eng.store.GetEvent(ctx, LocalCalendarID, "s1")
	want := first.Add(30 * time.Minute)
	if got.StartUnix != want.Unix() || got.EndUnix != first.Add(2*time.Hour).Unix() || got.Title != "Daily" {
		t.Fatalf("series starts %s and ends %s", got.StartISO, got.EndISO)
	}
	// The deleted second one stays deleted, and moved to Tuesday the series repeats on Tuesdays.
	if len(got.ExDates) != 1 || got.ExDates[0] != want.AddDate(0, 0, 7).UTC().Format(time.RFC3339) {
		t.Fatalf("deleted: %v", got.ExDates)
	}
	occ = want.AddDate(0, 0, 35)
	if _, err := eng.rpcCalendarUpdate(ctx, map[string]any{"calendarId": LocalCalendarID, "eventId": "s1", "recurrenceId": occ.UTC().Format(time.RFC3339),
		"start": occ.AddDate(0, 0, 1).Format("2006-01-02T15:04"), "end": occ.AddDate(0, 0, 1).Add(time.Hour).Format("2006-01-02T15:04")}); err != nil {
		t.Fatal(err)
	}
	got, _ = eng.store.GetEvent(ctx, LocalCalendarID, "s1")
	if got.StartUnix != want.AddDate(0, 0, 1).Unix() || got.RRule != "FREQ=WEEKLY;BYDAY=TU" {
		t.Fatalf("%s %s", got.StartISO, got.RRule)
	}
}

func TestMoveRuleDays(t *testing.T) {
	day := func(d int) time.Time { return time.Date(2026, 9, d, 9, 0, 0, 0, time.UTC) } // the 1st is a Tuesday
	for _, c := range []struct {
		rule     string
		from, to int
		want     string
	}{
		{"FREQ=WEEKLY;BYDAY=MO,SA;COUNT=3", 7, 9, "FREQ=WEEKLY;BYDAY=WE,MO;COUNT=3"},
		{"FREQ=WEEKLY;BYDAY=MO", 7, 7, "FREQ=WEEKLY;BYDAY=MO"},
		{"FREQ=MONTHLY;BYDAY=2TU", 8, 16, "FREQ=MONTHLY;BYDAY=3WE"},
		{"FREQ=MONTHLY;BYDAY=-1TU", 29, 30, "FREQ=MONTHLY;BYDAY=-1WE"},
		{"FREQ=MONTHLY;BYMONTHDAY=8", 8, 10, "FREQ=MONTHLY;BYMONTHDAY=10"},
		{"FREQ=MONTHLY;BYMONTHDAY=1,15", 1, 2, "FREQ=MONTHLY;BYMONTHDAY=1,15"},
		{"FREQ=WEEKLY", 1, 2, "FREQ=WEEKLY"},
		{"FREQ=MONTHLY;BYMONTHDAY=28,29,30;BYSETPOS=-1", 30, 29, "FREQ=MONTHLY;BYMONTHDAY=28,29;BYSETPOS=-1"},
		{"FREQ=MONTHLY;BYMONTHDAY=28,29,30;BYSETPOS=-1;COUNT=4", 30, 5, "FREQ=MONTHLY;BYMONTHDAY=5;COUNT=4"},
	} {
		if got := moveRuleDays(c.rule, day(c.from), day(c.to)); got != c.want {
			t.Errorf("%s from %d to %d: %s, want %s", c.rule, c.from, c.to, got, c.want)
		}
	}
}

func inZone(t *testing.T, name string) *time.Location {
	t.Helper()
	loc, err := time.LoadLocation(name)
	if err != nil {
		t.Skip(err)
	}
	return loc
}

// A series in a zone west (or east) of the user's, made all-day: it falls on the days they see.
func TestSeriesInAnotherZoneMadeAllDay(t *testing.T) {
	was := time.Local
	time.Local = inZone(t, "Europe/Berlin")
	defer func() { time.Local = was }()
	for _, c := range []struct {
		zone          string
		hour          int
		day, day2, by string // the first day, when moved a day later, and its rule
	}{
		{"America/New_York", 9, "2026-03-02", "2026-03-03", "MO"},
		{"America/New_York", 20, "2026-03-03", "2026-03-04", "TU"}, // already Tuesday in Berlin
		{"Asia/Tokyo", 4, "2026-03-01", "2026-03-02", "SU"},        // still Sunday in Berlin
	} {
		eng := newInviteTestEngine(t, "127.0.0.1:1")
		ctx := context.Background()
		first := time.Date(2026, 3, 2, c.hour, 0, 0, 0, inZone(t, c.zone)) // a Monday
		se := StoredEvent{ID: "s1", CalendarID: LocalCalendarID, ExternalID: "s1", UID: "s1", Title: "Standup", RRule: "FREQ=WEEKLY;BYDAY=MO", IsRecurring: true, StartTZ: c.zone,
			StartISO: first.Format(time.RFC3339), EndISO: first.Add(time.Hour).Format(time.RFC3339), StartUnix: first.Unix(), EndUnix: first.Add(time.Hour).Unix()}
		if err := eng.store.UpsertEvent(ctx, se); err != nil {
			t.Fatal(err)
		}
		occ := first.AddDate(0, 0, 7)
		local := occ.In(time.Local)
		day := time.Date(local.Year(), local.Month(), local.Day(), 0, 0, 0, 0, time.Local)
		if _, err := eng.rpcCalendarUpdate(ctx, map[string]any{"calendarId": LocalCalendarID, "eventId": "s1", "recurrenceId": occ.UTC().Format(time.RFC3339), "allDay": true,
			"start": day.Format(time.RFC3339), "end": day.AddDate(0, 0, 1).Format(time.RFC3339)}); err != nil {
			t.Fatal(err)
		}
		got, _ := eng.store.GetEvent(ctx, LocalCalendarID, "s1")
		if got.StartISO != c.day || got.EndISO != c.day2 || got.RRule != "FREQ=WEEKLY;BYDAY="+c.by {
			t.Errorf("%s %d: %s to %s, %s", c.zone, c.hour, got.StartISO, got.EndISO, got.RRule)
		}
	}
}

// Moving a series takes its changed occurrences and its end along.
func TestMovedSeriesKeepsItsChangedOccurrences(t *testing.T) {
	eng := newInviteTestEngine(t, "127.0.0.1:1")
	ctx := context.Background()
	first := time.Date(2026, 6, 1, 9, 0, 0, 0, time.Local)
	last := first.AddDate(0, 0, 21)
	se := StoredEvent{ID: "s1", CalendarID: LocalCalendarID, ExternalID: "s1", UID: "s1", Title: "Standup", RRule: "FREQ=WEEKLY;BYDAY=MO;UNTIL=" + last.UTC().Format("20060102T150405Z"), IsRecurring: true,
		StartISO: first.Format(time.RFC3339), EndISO: first.Add(time.Hour).Format(time.RFC3339), StartUnix: first.Unix(), EndUnix: first.Add(time.Hour).Unix()}
	ov := se
	at := first.AddDate(0, 0, 7)
	ov.ID, ov.ExternalID, ov.RRule, ov.IsRecurring, ov.Title, ov.RecurrenceID = "s1-1", "s1-1", "", false, "Verlegt", at.UTC().Format(time.RFC3339)
	at = at.Add(5 * time.Hour)
	ov.StartISO, ov.EndISO, ov.StartUnix, ov.EndUnix = at.Format(time.RFC3339), at.Add(time.Hour).Format(time.RFC3339), at.Unix(), at.Add(time.Hour).Unix()
	for _, ev := range []StoredEvent{se, ov} {
		if err := eng.store.UpsertEvent(ctx, ev); err != nil {
			t.Fatal(err)
		}
	}
	to := first.Add(30 * time.Minute)
	if _, err := eng.rpcCalendarUpdate(ctx, map[string]any{"calendarId": LocalCalendarID, "eventId": "s1", "recurrenceId": first.UTC().Format(time.RFC3339),
		"start": to.Format(time.RFC3339), "end": to.Add(time.Hour).Format(time.RFC3339)}); err != nil {
		t.Fatal(err)
	}
	evs, _ := eng.store.ListRawEvents(ctx, []string{LocalCalendarID})
	var got []string
	for _, ev := range ExpandEventsInWindow(evs, first.AddDate(0, 0, -1), first.AddDate(0, 2, 0), 0) {
		st, _ := parseStrictEventTime(ev.Start)
		got = append(got, st.In(time.Local).Format("0102 1504 ")+ev.Title)
	}
	if want := "0601 0930 Standup,0608 1400 Verlegt,0615 0930 Standup,0622 0930 Standup"; strings.Join(got, ",") != want {
		t.Fatalf("%v", got)
	}
}

func TestMoveUntilKeepsTheLastOccurrence(t *testing.T) {
	ber, ny := inZone(t, "Europe/Berlin"), inZone(t, "America/New_York")
	at := func(loc *time.Location, day, h int) time.Time { return time.Date(2026, 6, day, h, 0, 0, 0, loc) }
	for _, c := range []struct {
		until    string
		from, to time.Time
		was, is  bool
		want     string
	}{
		{"20260630", at(ber, 1, 0), at(ber, 1, 9), true, false, "20260630T070000Z"},
		{"20260630", at(ber, 1, 0), at(ber, 3, 0), true, true, "20260702"},
		{"20260630T235959Z", at(ber, 1, 9), at(ber, 1, 1), false, false, "20260629T230000Z"},
		{"20260630T235959Z", at(ber, 1, 9), at(ber, 1, 10), false, false, "20260630T235959Z"},
		{"20260630T235959Z", at(ber, 1, 9), at(ber, 1, 0), false, true, "20260630"},
		{"20260701T035959Z", at(ny, 1, 9), at(ny, 1, 0), false, true, "20260630"},
		{"20260630T130000Z", at(ny, 1, 9), at(ny, 1, 11), false, false, "20260630T150000Z"},
	} {
		if got := moveUntil("FREQ=DAILY;UNTIL="+c.until, c.from, c.to, c.was, c.is); got != "FREQ=DAILY;UNTIL="+c.want {
			t.Errorf("%s %s to %s: %s, want %s", c.until, c.from, c.to, got, c.want)
		}
	}
}
