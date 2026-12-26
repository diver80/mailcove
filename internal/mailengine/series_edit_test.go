package mailengine

import (
	"context"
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
	} {
		if got := moveRuleDays(c.rule, day(c.from), day(c.to)); got != c.want {
			t.Errorf("%s from %d to %d: %s, want %s", c.rule, c.from, c.to, got, c.want)
		}
	}
}
