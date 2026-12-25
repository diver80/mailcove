package whenparse

import (
	"testing"
	"time"
)

// Wednesday, 10:20.
var now = time.Date(2026, 9, 16, 10, 20, 30, 0, time.FixedZone("CEST", 7200))

const form = "2006-01-02 15:04"

func TestParseWhen(t *testing.T) {
	for text, want := range map[string]string{
		"fri 3pm": "2026-09-18 15:00", "Fr 15 Uhr": "2026-09-18 15:00", "fr 3": "2026-09-18 15:00",
		"morgen 8:30": "2026-09-17 08:30", "morgen": "2026-09-17 08:00", "Morgen früh": "2026-09-17 08:00", "tomorrow morning": "2026-09-17 08:00",
		"morgen um 9": "2026-09-17 09:00", "tomorrow at 3": "2026-09-17 15:00", "tomorrow at 3:30": "2026-09-17 15:30", "morgen 03:30": "2026-09-17 03:30",
		"übermorgen abends": "2026-09-18 19:00", "day after tomorrow noon": "2026-09-18 12:00",
		"heute abend": "2026-09-16 19:00", "tonight at 8": "2026-09-16 20:00", "heute Abend um 8": "2026-09-16 20:00", "tonight": "2026-09-16 19:00",
		"heute 14 Uhr": "2026-09-16 14:00", "heute 9 Uhr": "2026-09-16 09:00", "Freitag Morgen": "2026-09-18 08:00",
		"15:00": "2026-09-16 15:00", "9:00": "2026-09-17 09:00", "3pm": "2026-09-16 15:00", "9 am": "2026-09-17 09:00", "12 am": "2026-09-17 00:00", "12pm": "2026-09-16 12:00",
		"midnight": "2026-09-17 00:00", "24 Uhr": "2026-09-17 00:00", "15.30 Uhr": "2026-09-16 15:30", "15 Uhr 30": "2026-09-16 15:30",
		"halb 4": "2026-09-16 15:30", "half past 3": "2026-09-16 15:30", "viertel vor 4": "2026-09-16 15:45", "quarter past 11": "2026-09-16 11:15",
		"in 2 Stunden": "2026-09-16 12:20", "in 30 min": "2026-09-16 10:50", "in an hour": "2026-09-16 11:20", "in einer halben Stunde": "2026-09-16 10:50",
		"in 3 Tagen": "2026-09-19 08:00", "in 2 weeks at 10": "2026-09-30 10:00", "in einer Woche": "2026-09-23 08:00", "in 5 months": "2027-02-16 08:00",
		"wednesday": "2026-09-23 08:00", "Mittwoch 9 Uhr": "2026-09-23 09:00", "Mittwoch 17 Uhr": "2026-09-16 17:00", "mi": "2026-09-23 08:00",
		"next week": "2026-09-21 08:00", "nächste Woche Dienstag 10 Uhr": "2026-09-22 10:00", "Do nächste Woche": "2026-09-24 08:00", "next friday": "2026-09-18 08:00",
		"next month": "2026-10-01 08:00", "Wochenende": "2026-09-19 08:00",
		"24.12.": "2026-12-24 08:00", "24.12. 18 Uhr": "2026-12-24 18:00", "am 1.2. um 9:15": "2027-02-01 09:15", "24.12.27": "2027-12-24 08:00", "3. Okt 11 Uhr": "2026-10-03 11:00",
		"Dec 24, 6pm": "2026-12-24 18:00", "24th of December": "2026-12-24 08:00", "2027-01-05 07:45": "2027-01-05 07:45", "10/3": "2026-10-03 08:00", "24/12 9:00": "2026-12-24 09:00",
		"29.2.": "2028-02-29 08:00", "8 Uhr abends": "2026-09-16 20:00", "8 am Freitag": "2026-09-18 08:00", "um 8 am Freitag": "2026-09-18 08:00", "FREITAG, 15:00": "2026-09-18 15:00",
	} {
		got, ok := ParseWhen(text, now)
		if !ok || got.Format(form) != want {
			t.Errorf("%q = %s %v, want %s", text, got.Format(form), ok, want)
		}
	}
	for _, text := range []string{"", " ", "3", "bald", "31.2.", "30.02.2026", "25 Uhr", "13pm", "10:75", "Kaffee morgen", "jeden Montag", "freitag samstag", "15-16 Uhr", "24.13.", "in 0 min", "Freitag 24.12.", "-", "um", "8 8 8"} {
		if got, ok := ParseWhen(text, now); ok {
			t.Errorf("%q must not be understood: %s", text, got.Format(form))
		}
	}
}

func TestParseEvent(t *testing.T) {
	for _, c := range []struct {
		text, title, start, end string
		allDay                  bool
		repeat                  Repeat
	}{
		{"Coffee with Ali tomorrow at 3", "Coffee with Ali", "2026-09-17 15:00", "2026-09-17 16:00", false, Once},
		{"Standup jeden Montag 9:30", "Standup", "2026-09-21 09:30", "2026-09-21 10:30", false, Weekly},
		{"Jeden Mittwoch 9:30 Standup", "Standup", "2026-09-23 09:30", "2026-09-23 10:30", false, Weekly},
		{"Zahnarzt am Freitag um 8 Uhr für 30 min", "Zahnarzt", "2026-09-18 08:00", "2026-09-18 08:30", false, Once},
		{"Workshop Do 9-17 Uhr", "Workshop", "2026-09-17 09:00", "2026-09-17 17:00", false, Once},
		{"Call from 9 to 5 on friday", "Call", "2026-09-18 09:00", "2026-09-18 17:00", false, Once},
		{"Lunch 11-1pm tomorrow", "Lunch", "2026-09-17 11:00", "2026-09-17 13:00", false, Once},
		{"Review 3-4pm", "Review", "2026-09-16 15:00", "2026-09-16 16:00", false, Once},
		{"Party samstag 22 bis 2 Uhr", "Party", "2026-09-19 22:00", "2026-09-20 02:00", false, Once},
		{"Planung 10:00–11:30 morgen, Raum 4", "Planung Raum 4", "2026-09-17 10:00", "2026-09-17 11:30", false, Once},
		{"Urlaub 24.12.", "Urlaub", "2026-12-24 00:00", "2026-12-24 00:00", true, Once},
		{"Geburtstag Oma 3. März jährlich", "Geburtstag Oma", "2027-03-03 00:00", "2027-03-03 00:00", true, Yearly},
		{"Tabletten täglich 7 Uhr", "Tabletten", "2026-09-17 07:00", "2026-09-17 08:00", false, Daily},
		{"Yoga montags 18 Uhr", "Yoga", "2026-09-21 18:00", "2026-09-21 19:00", false, Weekly},
		{"Anruf in 2 Stunden", "Anruf", "2026-09-16 12:20", "2026-09-16 13:20", false, Once},
		{"1:1 mit Bob morgen 14 Uhr", "1:1 mit Bob", "2026-09-17 14:00", "2026-09-17 15:00", false, Once},
		{"Demo at 4 today for 1.5 hours", "Demo", "2026-09-16 16:00", "2026-09-16 17:30", false, Once},
		// What is not a time stays in the title.
		{"Do the taxes tomorrow", "Do the taxes", "2026-09-17 00:00", "2026-09-17 00:00", true, Once},
		{"24/7 support call friday 10am", "24/7 support call", "2026-09-18 10:00", "2026-09-18 11:00", false, Once},
		{"Treffen mit 3 Leuten morgen", "Treffen mit 3 Leuten", "2026-09-17 00:00", "2026-09-17 00:00", true, Once},
		{"Morning run saturday 7am", "Morning run", "2026-09-19 07:00", "2026-09-19 08:00", false, Once},
		{"Release 2.10.4 am Freitag", "Release 2.10.4", "2026-09-18 00:00", "2026-09-18 00:00", true, Once},
		{"Mittagessen morgen 12 Uhr", "Mittagessen", "2026-09-17 12:00", "2026-09-17 13:00", false, Once},
		{"Sync https://x.org/2026-12-24 friday", "Sync https://x.org/2026-12-24", "2026-09-18 00:00", "2026-09-18 00:00", true, Once},
		{"morgen 15 Uhr", "", "2026-09-17 15:00", "2026-09-17 16:00", false, Once},
	} {
		ev, ok := ParseEvent(c.text, now)
		if !ok || ev.Title != c.title || ev.Start.Format(form) != c.start || ev.End.Format(form) != c.end || ev.AllDay != c.allDay || ev.Repeat != c.repeat {
			t.Errorf("%q = %q %s – %s all day %v repeat %d (%v)", c.text, ev.Title, ev.Start.Format(form), ev.End.Format(form), ev.AllDay, ev.Repeat, ok)
		}
	}
	for _, text := range []string{"", "Kaffee mit Ali", "So machen wir das", "Do it", "We sat down", "Budget 2026", "Version 3.5", "Mr. May", "Marathon", "5 am Tag trinken", "Top 10", "a@monday.com", "Freitags-Runde planen", "Room 3-4"} {
		if ev, ok := ParseEvent(text, now); ok {
			t.Errorf("%q must not be understood: %+v", text, ev)
		}
	}
}

func TestClockChange(t *testing.T) {
	loc, err := time.LoadLocation("Europe/Berlin")
	if err != nil {
		t.Skip(err)
	}
	// The night the clocks go forward, and in-hours across it.
	sat := time.Date(2026, 3, 28, 22, 0, 0, 0, loc)
	if got, ok := ParseWhen("morgen 8 Uhr", sat); !ok || got.Format(form) != "2026-03-29 08:00" {
		t.Errorf("morning after: %v", got)
	}
	if got, ok := ParseWhen("in 5 hours", sat); !ok || got.Sub(sat) != 5*time.Hour {
		t.Errorf("in 5 hours: %v", got)
	}
}

func FuzzParse(f *testing.F) {
	for _, s := range []string{"Coffee tomorrow at 3", "Übermorgen 15–16 Uhr", "\xff in 3 min", "24.12.", "\x01\x01 5"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		if ev, ok := ParseEvent(s, now); ok && ev.End.Before(ev.Start) {
			t.Errorf("%q ends before it starts: %+v", s, ev)
		}
		ParseWhen(s, now)
	})
}
