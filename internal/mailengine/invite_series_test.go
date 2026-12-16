package mailengine

import (
	"strings"
	"testing"
	"time"
)

// An Outlook series invitation (Windows time zone, weekly) that began last week: the card
// shows the next meeting, not the first one, and carries the series UID.
func TestNextInviteOccurrenceOfOutlookSeries(t *testing.T) {
	raw := strings.Join([]string{
		"BEGIN:VCALENDAR", "METHOD:REQUEST", "VERSION:2.0",
		"BEGIN:VTIMEZONE", "TZID:W. Europe Standard Time",
		"BEGIN:STANDARD", "DTSTART:16010101T030000", "TZOFFSETFROM:+0200", "TZOFFSETTO:+0100", "RRULE:FREQ=YEARLY;BYDAY=-1SU;BYMONTH=10", "END:STANDARD",
		"BEGIN:DAYLIGHT", "DTSTART:16010101T020000", "TZOFFSETFROM:+0100", "TZOFFSETTO:+0200", "RRULE:FREQ=YEARLY;BYDAY=-1SU;BYMONTH=3", "END:DAYLIGHT",
		"END:VTIMEZONE",
		"BEGIN:VEVENT", "UID:040000008200E00074C5B7101A82E008-series", "SUMMARY:Jira <> ServiceNow",
		"DTSTART;TZID=W. Europe Standard Time:20261209T130000", "DTEND;TZID=W. Europe Standard Time:20261209T140000",
		"RRULE:FREQ=WEEKLY;BYDAY=WE", "EXDATE;TZID=W. Europe Standard Time:20261223T130000",
		"END:VEVENT", "END:VCALENDAR", ""}, "\r\n")
	evs, err := ParseICS(LocalCalendarID, "Persönlich", false, strings.NewReader(raw))
	if err != nil || len(evs) == 0 {
		t.Fatalf("parse: %v %d", err, len(evs))
	}
	if evs[0].UID == "" || storedEventToBridge(evs[0]).UID != evs[0].UID {
		t.Fatalf("UID not carried to the bridge event")
	}
	berlin, _ := time.LoadLocation("Europe/Berlin")
	check := func(now time.Time, wantStart string) {
		t.Helper()
		st, _ := nextInviteOccurrence(evs, now)
		if wantStart == "" {
			if st != "" {
				t.Fatalf("now %v: next = %q, want none", now, st)
			}
			return
		}
		got, err := time.Parse(time.RFC3339, st)
		if err != nil {
			t.Fatalf("now %v: next = %q: %v", now, st, err)
		}
		want, _ := time.ParseInLocation("2006-01-02 15:04", wantStart, berlin)
		if !got.Equal(want) {
			t.Fatalf("now %v: next = %v, want %v", now, got.In(berlin), want)
		}
	}
	check(time.Date(2026, 12, 16, 10, 0, 0, 0, berlin), "2026-12-16 13:00")
	// The excluded 23 Dec is skipped.
	check(time.Date(2026, 12, 17, 9, 0, 0, 0, berlin), "2026-12-30 13:00")
	// Before the series starts there is nothing to add.
	check(time.Date(2026, 12, 1, 9, 0, 0, 0, berlin), "")
}
