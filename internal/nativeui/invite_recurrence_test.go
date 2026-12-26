package nativeui

import (
	"testing"
	"time"

	"github.com/diver80/mailcove/internal/backend"
)

func TestRecurrenceSummary(t *testing.T) {
	wed := time.Date(2026, 12, 9, 13, 0, 0, 0, time.Local)
	cases := []struct{ rule, lang, want string }{
		{"FREQ=WEEKLY;BYDAY=WE", "en", "Weekly on Wed"},
		{"RRULE:FREQ=WEEKLY", "en", "Weekly on Wed"},
		{"FREQ=WEEKLY;INTERVAL=2;BYDAY=MO,TH;UNTIL=20270331T235959Z", "en", "Every 2 weeks on Mon, Thu until 2027-03-31"},
		{"FREQ=DAILY;COUNT=5", "en", "Daily, 5 times"},
		{"FREQ=MONTHLY", "en", "Monthly"},
		{"", "en", ""},
	}
	for _, c := range cases {
		if got := recurrenceSummary(c.rule, wed, c.lang); got != c.want {
			t.Errorf("%q/%s = %q, want %q", c.rule, c.lang, got, c.want)
		}
	}
	if got := recurrenceSummary("FREQ=WEEKLY;BYDAY=WE", wed, "de"); got != "Wöchentlich (Mi)" {
		t.Errorf("de summary = %q", got)
	}
}

// A series invitation is checked against its next meeting, and neither its own occurrences
// (same UID) nor a forwarded "WG:" copy at the same time count as conflicts.
func TestInviteConflictsUseNextOccurrenceAndSkipOwnSeries(t *testing.T) {
	app := NewApp(Options{})
	at := func(d, hm string) string {
		tm, _ := time.ParseInLocation("2006-01-02 15:04", d+" "+hm, time.Local)
		return tm.Format(time.RFC3339)
	}
	inv := backend.CalendarEvent{
		ID: "inv", UID: "series-1", Title: "Jira <> ServiceNow",
		Start: at("2026-12-09", "13:00"), End: at("2026-12-09", "14:00"),
		RecurrenceRule: "FREQ=WEEKLY;BYDAY=WE",
		NextStart:      at("2026-12-16", "13:00"), NextEnd: at("2026-12-16", "14:00"),
	}
	app.events = []backend.CalendarEvent{
		{ID: "occ", UID: "series-1", Title: "Jira <> ServiceNow", Start: at("2026-12-16", "13:00"), End: at("2026-12-16", "14:00"), IsRecurring: true},
		{ID: "fwd", UID: "other", Title: "WG: Jira <> ServiceNow", Start: at("2026-12-16", "13:00"), End: at("2026-12-16", "14:00")},
		{ID: "old", Title: "Something on the first date", Start: at("2026-12-09", "13:00"), End: at("2026-12-09", "14:00")},
		{ID: "real", Title: "Steering", Start: at("2026-12-16", "13:30"), End: at("2026-12-16", "14:30")},
	}
	got := app.inviteConflicts(inv)
	if len(got) != 1 || got[0].ID != "real" {
		ids := []string{}
		for _, e := range got {
			ids = append(ids, e.ID)
		}
		t.Fatalf("conflicts = %v, want [real]", ids)
	}
}

func TestSeriesEndIsTheDayTheUserSees(t *testing.T) {
	was := eventZone
	defer func() { eventZone = was }()
	for zone, want := range map[string]string{"Europe/Berlin": "20260630T215959Z", "America/Los_Angeles": "20260701T065959Z", "Asia/Tokyo": "20260630T145959Z", "UTC": "20260630T235959Z"} {
		loc, err := time.LoadLocation(zone)
		if err != nil {
			t.Skip(err)
		}
		eventZone = func() *time.Location { return loc }
		if got := buildEventRRule(false, 1, "", "2026-06-30"); got != "FREQ=DAILY;UNTIL="+want {
			t.Errorf("%s: %s", zone, got)
		}
		for _, until := range []string{want, "20260630T235959Z", "20260630"} {
			if _, _, day := parseEventRRule("FREQ=DAILY;UNTIL=" + until); day != "2026-06-30" {
				t.Errorf("%s: %s shows as %s", zone, until, day)
			}
		}
	}
	if got := buildEventRRule(true, 1, "", "2026-06-30"); got != "FREQ=DAILY;UNTIL=20260630" {
		t.Error(got)
	}
}
