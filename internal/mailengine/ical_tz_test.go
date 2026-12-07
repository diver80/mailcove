package mailengine

import (
	"strings"
	"testing"
	"time"
)

func TestWindowsTimezoneTableAllLoad(t *testing.T) {
	for win, iana := range windowsTimezoneToIANA {
		if _, err := time.LoadLocation(iana); err != nil {
			t.Errorf("windows alias %q -> %q failed to load: %v", win, iana, err)
		}
	}
}

func TestParseICSAUSEasternStandardTime(t *testing.T) {
	// Real-world Exchange/Teams invite in AUS Eastern Standard Time (AEDT = UTC+11 in December).
	// 21:00-22:00 Sydney on 2026-12-09 must resolve to 10:00-11:00 UTC (11:00-12:00 CET).
	ics := strings.Join([]string{
		"BEGIN:VCALENDAR",
		"METHOD:REQUEST",
		"PRODID:Microsoft Exchange Server 2010",
		"VERSION:2.0",
		"BEGIN:VTIMEZONE",
		"TZID:AUS Eastern Standard Time",
		"BEGIN:STANDARD",
		"DTSTART:16010101T030000",
		"TZOFFSETFROM:+1100",
		"TZOFFSETTO:+1000",
		"RRULE:FREQ=YEARLY;INTERVAL=1;BYDAY=1SU;BYMONTH=4",
		"END:STANDARD",
		"BEGIN:DAYLIGHT",
		"DTSTART:16010101T020000",
		"TZOFFSETFROM:+1000",
		"TZOFFSETTO:+1100",
		"RRULE:FREQ=YEARLY;INTERVAL=1;BYDAY=1SU;BYMONTH=10",
		"END:DAYLIGHT",
		"END:VTIMEZONE",
		"BEGIN:VEVENT",
		"UID:aus-test-1@example.org",
		"SUMMARY:Jira <> ServiceNow",
		"DTSTART;TZID=AUS Eastern Standard Time:20261209T210000",
		"DTEND;TZID=AUS Eastern Standard Time:20261209T220000",
		"END:VEVENT",
		"END:VCALENDAR",
		"",
	}, "\r\n")

	evs, err := ParseICS(LocalCalendarID, "Persönlich", false, strings.NewReader(ics))
	if err != nil {
		t.Fatalf("ParseICS: %v", err)
	}
	if len(evs) != 1 {
		t.Fatalf("got %d events, want 1", len(evs))
	}
	berlin, err := time.LoadLocation("Europe/Berlin")
	if err != nil {
		t.Fatalf("LoadLocation(Europe/Berlin): %v", err)
	}
	st, err := time.Parse(time.RFC3339, evs[0].StartISO)
	if err != nil {
		t.Fatalf("parse StartISO %q: %v", evs[0].StartISO, err)
	}
	et, err := time.Parse(time.RFC3339, evs[0].EndISO)
	if err != nil {
		t.Fatalf("parse EndISO %q: %v", evs[0].EndISO, err)
	}
	if got := st.UTC().Format("2006-01-02 15:04"); got != "2026-12-09 10:00" {
		t.Fatalf("start UTC = %q, want 2026-12-09 10:00 (StartISO=%q)", got, evs[0].StartISO)
	}
	if got := st.In(berlin).Format("2006-01-02 15:04"); got != "2026-12-09 11:00" {
		t.Fatalf("start Europe/Berlin = %q, want 2026-12-09 11:00", got)
	}
	if got := et.In(berlin).Format("2006-01-02 15:04"); got != "2026-12-09 12:00" {
		t.Fatalf("end Europe/Berlin = %q, want 2026-12-09 12:00", got)
	}
}

func TestParseICSCustomVTIMEZONEFallbackSummerAndWinter(t *testing.T) {
	// Custom TZID that does NOT exist in IANA or Windows alias tables: must use VTIMEZONE rules.
	makeICS := func(dtStart, dtEnd string) string {
		return strings.Join([]string{
			"BEGIN:VCALENDAR",
			"VERSION:2.0",
			"BEGIN:VTIMEZONE",
			"TZID:Customized Time Zone",
			"BEGIN:STANDARD",
			"DTSTART:16010101T030000",
			"TZOFFSETFROM:+1100",
			"TZOFFSETTO:+1000",
			"RRULE:FREQ=YEARLY;INTERVAL=1;BYDAY=1SU;BYMONTH=4",
			"END:STANDARD",
			"BEGIN:DAYLIGHT",
			"DTSTART:16010101T020000",
			"TZOFFSETFROM:+1000",
			"TZOFFSETTO:+1100",
			"RRULE:FREQ=YEARLY;INTERVAL=1;BYDAY=1SU;BYMONTH=10",
			"END:DAYLIGHT",
			"END:VTIMEZONE",
			"BEGIN:VEVENT",
			"UID:custom-vtz@example.org",
			"SUMMARY:Custom TZ Event",
			"DTSTART;TZID=Customized Time Zone:" + dtStart,
			"DTEND;TZID=Customized Time Zone:" + dtEnd,
			"END:VEVENT",
			"END:VCALENDAR",
			"",
		}, "\r\n")
	}

	// December: after 1st Sunday in October -> DAYLIGHT (+11:00) applies.
	evsDec, err := ParseICS(LocalCalendarID, "Persönlich", false, strings.NewReader(makeICS("20261209T210000", "20261209T220000")))
	if err != nil || len(evsDec) != 1 {
		t.Fatalf("Dec ParseICS: err=%v len=%d", err, len(evsDec))
	}
	stDec, err := time.Parse(time.RFC3339, evsDec[0].StartISO)
	if err != nil {
		t.Fatalf("Dec StartISO %q: %v", evsDec[0].StartISO, err)
	}
	if got := stDec.UTC().Format("2006-01-02 15:04"); got != "2026-12-09 10:00" {
		t.Fatalf("Dec custom VTIMEZONE UTC = %q, want 2026-12-09 10:00 (StartISO=%q)", got, evsDec[0].StartISO)
	}

	// July: after 1st Sunday in April -> STANDARD (+10:00) applies.
	evsJul, err := ParseICS(LocalCalendarID, "Persönlich", false, strings.NewReader(makeICS("20260708T210000", "20260708T220000")))
	if err != nil || len(evsJul) != 1 {
		t.Fatalf("Jul ParseICS: err=%v len=%d", err, len(evsJul))
	}
	stJul, err := time.Parse(time.RFC3339, evsJul[0].StartISO)
	if err != nil {
		t.Fatalf("Jul StartISO %q: %v", evsJul[0].StartISO, err)
	}
	if got := stJul.UTC().Format("2006-01-02 15:04"); got != "2026-07-08 11:00" {
		t.Fatalf("Jul custom VTIMEZONE UTC = %q, want 2026-07-08 11:00 (StartISO=%q)", got, evsJul[0].StartISO)
	}
}

func TestLoadTimezonePrefixesAndOffsets(t *testing.T) {
	loc, err := loadTimezone("/mozilla.org/20070129_1/Europe/Berlin")
	if err != nil || loc.String() != "Europe/Berlin" {
		t.Fatalf("mozilla prefix: loc=%v err=%v", loc, err)
	}
	loc2, err := loadTimezone(`"India Standard Time"`)
	if err != nil || loc2.String() != "Asia/Kolkata" {
		t.Fatalf("quoted Windows TZ: loc=%v err=%v", loc2, err)
	}
	loc3, err := loadTimezone("UTC+05:30")
	if err != nil {
		t.Fatalf("UTC+05:30: %v", err)
	}
	_, off := time.Date(2026, 12, 9, 12, 0, 0, 0, loc3).Zone()
	if off != 5*3600+30*60 {
		t.Fatalf("UTC+05:30 offset = %d, want %d", off, 5*3600+30*60)
	}
}
