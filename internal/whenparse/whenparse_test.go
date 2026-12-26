package whenparse

import (
	"strings"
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
		"Dec 24, 6pm": "2026-12-24 18:00", "24th of December": "2026-12-24 08:00", "2027-01-05 07:45": "2027-01-05 07:45", "24/12 9:00": "2026-12-24 09:00",
		"29.2.": "2028-02-29 08:00", "8 Uhr abends": "2026-09-16 20:00", "8 am Freitag": "2026-09-18 08:00",
		// After midnight, and midnight at the end of the day.
		"heute Nacht um 2": "2026-09-17 02:00", "tonight at 1": "2026-09-17 01:00", "tonight at 12": "2026-09-17 00:00", "heute Abend um 12": "2026-09-17 00:00", "tonight at 12:30": "2026-09-17 00:30",
		"tomorrow evening at 12": "2026-09-18 00:00", "heute Nacht": "2026-09-16 22:00", "tonight 1am": "2026-09-17 01:00", "tonight at 5": "2026-09-16 17:00", "samstag nacht 1:00": "2026-09-20 01:00",
		"Freitag 24 Uhr": "2026-09-19 00:00", "31.12. 24 Uhr": "2027-01-01 00:00", "heute 24 Uhr": "2026-09-17 00:00", "tonight at midnight": "2026-09-17 00:00", "Freitag 0 Uhr": "2026-09-18 00:00",
		"morgen Mittag um 1": "2026-09-17 13:00", "morgen mittag halb 2": "2026-09-17 13:30", "mittags halb 1": "2026-09-16 12:30", "halb 1 nachts": "2026-09-17 00:30",
		// "nachts" says which hour, "Samstag Nacht" which night.
		"morgen 3 Uhr nachts": "2026-09-17 03:00", "am 5.10. um 2 Uhr nachts": "2026-10-05 02:00", "morgen 0:30 Uhr nachts": "2026-09-17 00:30", "2 Uhr nachts": "2026-09-17 02:00", "12 Uhr nachts": "2026-09-17 00:00", "heute 2 Uhr nachts": "2026-09-17 02:00",
		"tomorrow 3:30": "2026-09-17 15:30", "morgen 3:30": "2026-09-17 03:30", "24.12. 2027": "2027-12-24 08:00", "10/20/2026 2pm": "2026-10-20 14:00",
		// "N Uhr" is the 24-hour form, a bare number a guess.
		"morgen 5 Uhr": "2026-09-17 05:00", "morgen 5:30 Uhr": "2026-09-17 05:30", "morgen um 5": "2026-09-17 17:00", "morgen um halb 7": "2026-09-17 18:30", "morgen um 7": "2026-09-17 07:00",
		"Freitagabend 20 Uhr": "2026-09-18 20:00", "Freitagabend": "2026-09-18 19:00", "Sonntagmorgen 9 Uhr": "2026-09-20 09:00", "this evening at 8": "2026-09-16 20:00", "this afternoon": "2026-09-16 15:00",
		"on the 5th at 3pm": "2026-10-05 15:00", "am 5. um 15 Uhr": "2026-10-05 15:00", "am 31.": "2026-10-31 08:00", "in fünf Tagen 15 Uhr": "2026-09-21 15:00", "in twelve days": "2026-09-28 08:00",
		"5.10 um 9 Uhr": "2026-10-05 09:00", "24.12 18 Uhr": "2026-12-24 18:00", "morgen 8.30": "2026-09-17 08:30", "übernächste Woche Montag 10 Uhr": "2026-09-28 10:00",
		"in 1,5 Stunden": "2026-09-16 11:50", "in 1 min": "2026-09-16 10:22", "so 15 Uhr": "2026-09-20 15:00", "do nächste Woche 9 Uhr": "2026-09-24 09:00", "Freitag, 18.9. 10 Uhr": "2026-09-18 10:00", "um 8 am Freitag": "2026-09-18 08:00", "FREITAG, 15:00": "2026-09-18 15:00",
	} {
		got, ok := ParseWhen(text, now)
		if !ok || got.Format(form) != want {
			t.Errorf("%q = %s %v, want %s", text, got.Format(form), ok, want)
		}
	}
	for _, text := range []string{"", " ", "3", "bald", "31.2.", "30.02.2026", "25 Uhr", "13pm", "10:75", "Kaffee morgen", "jeden Montag", "freitag samstag", "15-16 Uhr", "24.13.", "in 0 min", "Freitag 24.12.", "-", "um", "8 8 8", "so gegen 15 Uhr", "so um 3", "2h", "10/3", "1/10", "Montag bis Freitag", "3.5", "15.10", "in 1,5 Tagen", "jeden zweiten Montag"} {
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
		{"Dentist 10/20 at 2pm", "Dentist", "2026-10-20 14:00", "2026-10-20 15:00", false, Once},
		{"Dentist 10/20/26 2pm", "Dentist", "2026-10-20 14:00", "2026-10-20 15:00", false, Once},
		{"Treffen um 5 am Marktplatz am Freitag", "Treffen um 5 am Marktplatz", "2026-09-18 00:00", "2026-09-18 00:00", true, Once},
		{"Call friday 2:30-3:30", "Call", "2026-09-18 14:30", "2026-09-18 15:30", false, Once},
		{"Things to do friday", "Things to do", "2026-09-18 00:00", "2026-09-18 00:00", true, Once},
		{"The Daily Show friday 8pm", "The Daily Show", "2026-09-18 20:00", "2026-09-18 21:00", false, Once},
		{"Schicht Freitag von 6 bis 14", "Schicht", "2026-09-18 06:00", "2026-09-18 14:00", false, Once},
		{"Shift friday 6:00-14:00", "Shift", "2026-09-18 06:00", "2026-09-18 14:00", false, Once},
		{"Shift tomorrow 5:30-13:30", "Shift", "2026-09-17 05:30", "2026-09-17 13:30", false, Once},
		{"Workshop Freitag 5-18", "Workshop", "2026-09-18 05:00", "2026-09-18 18:00", false, Once},
		{"Kurs Samstag 6-12", "Kurs", "2026-09-19 06:00", "2026-09-19 12:00", false, Once},
		{"Party heute Abend 8-12", "Party", "2026-09-16 20:00", "2026-09-17 00:00", false, Once},
		{"Party heute Abend von 8 bis 12", "Party", "2026-09-16 20:00", "2026-09-17 00:00", false, Once},
		{"Party tonight from 8 to 12", "Party", "2026-09-16 20:00", "2026-09-17 00:00", false, Once},
		{"Party Freitagabend 8-12", "Party", "2026-09-18 20:00", "2026-09-19 00:00", false, Once},
		{"Party friday night 10-12", "Party", "2026-09-18 22:00", "2026-09-19 00:00", false, Once},
		{"Party friday evening 8-24", "Party", "2026-09-18 20:00", "2026-09-19 00:00", false, Once},
		{"Party friday 10pm-12", "Party", "2026-09-18 22:00", "2026-09-19 00:00", false, Once},
		{"Party Freitag 8-12 abends", "Party", "2026-09-18 20:00", "2026-09-19 00:00", false, Once},
		{"Meeting friday morning 9-12", "Meeting", "2026-09-18 09:00", "2026-09-18 12:00", false, Once},
		{"Work friday from 9 to 5", "Work", "2026-09-18 09:00", "2026-09-18 17:00", false, Once},
		{"Flight tomorrow 6:05", "Flight", "2026-09-17 06:05", "2026-09-17 07:05", false, Once},
		{"Kino Freitagabend 20 Uhr", "Kino", "2026-09-18 20:00", "2026-09-18 21:00", false, Once},
		{"Montagabend 19 Uhr Chor", "Chor", "2026-09-21 19:00", "2026-09-21 20:00", false, Once},
		{"Party Samstag Nacht um 1", "Party", "2026-09-20 01:00", "2026-09-20 02:00", false, Once},
		{"Lunch mittags um 1", "Lunch", "2026-09-16 13:00", "2026-09-16 14:00", false, Once},
		{"Kaffee so gegen 15 Uhr", "Kaffee so", "2026-09-16 15:00", "2026-09-16 16:00", false, Once},
		{"Things to do at 3pm", "Things to do", "2026-09-16 15:00", "2026-09-16 16:00", false, Once},
		{"Things to do tomorrow", "Things to do", "2026-09-17 00:00", "2026-09-17 00:00", true, Once},
		{"Coffee with Mo at 3", "Coffee with Mo", "2026-09-16 15:00", "2026-09-16 16:00", false, Once},
		{"Call Di at 9", "Call Di", "2026-09-17 09:00", "2026-09-17 10:00", false, Once},
		{"Enjoy the sun at 3pm", "Enjoy the sun", "2026-09-16 15:00", "2026-09-16 16:00", false, Once},
		{"Meeting on the 5th at 3pm", "Meeting", "2026-10-05 15:00", "2026-10-05 16:00", false, Once},
		{"Zahnarzt am 5. um 15 Uhr", "Zahnarzt", "2026-10-05 15:00", "2026-10-05 16:00", false, Once},
		{"Zahnarzt 5.10 um 9 Uhr", "Zahnarzt", "2026-10-05 09:00", "2026-10-05 10:00", false, Once},
		{"Call this evening at 8", "Call", "2026-09-16 20:00", "2026-09-16 21:00", false, Once},
		{"Miete monatlich am 1.", "Miete", "2026-10-01 00:00", "2026-10-01 00:00", true, Monthly},
		{"Look at 3 houses friday", "Look at 3 houses", "2026-09-18 00:00", "2026-09-18 00:00", true, Once},
		{"Dinner at 10 Downing Street tomorrow", "Dinner at 10 Downing Street", "2026-09-17 00:00", "2026-09-17 00:00", true, Once},
		{"Gate 7 am Hauptbahnhof morgen 15 Uhr", "Gate 7 am Hauptbahnhof", "2026-09-17 15:00", "2026-09-17 16:00", false, Once},
		{"August 15 Uhr anrufen", "August anrufen", "2026-09-16 15:00", "2026-09-16 16:00", false, Once},
		{"Treffen mit Jan 13 Uhr", "Treffen mit Jan", "2026-09-16 13:00", "2026-09-16 14:00", false, Once},
		{"Release 2.10.24 on friday", "Release 2.10.24", "2026-09-18 00:00", "2026-09-18 00:00", true, Once},
		{"Termin (morgen 15 Uhr)", "Termin", "2026-09-17 15:00", "2026-09-17 16:00", false, Once},
		{"Treffen morgen 15 Uhr im Büro", "Treffen im Büro", "2026-09-17 15:00", "2026-09-17 16:00", false, Once},
		{"Friday lunch with Bob at 12", "lunch with Bob", "2026-09-18 12:00", "2026-09-18 13:00", false, Once},
		{"Konzert morgen Abend 7-9", "Konzert", "2026-09-17 19:00", "2026-09-17 21:00", false, Once},
		{"Demo 14-24 Uhr", "Demo", "2026-09-16 14:00", "2026-09-17 00:00", false, Once},
		{"morgen 15 Uhr", "", "2026-09-17 15:00", "2026-09-17 16:00", false, Once},
	} {
		ev, ok := ParseEvent(c.text, now, time.Time{})
		if !ev.HasTime { // noon stands for the day
			ev.Start, ev.End = ev.Start.Add(-12*time.Hour), ev.End.Add(-12*time.Hour)
		}
		if !ok || ev.Title != c.title || ev.Start.Format(form) != c.start || ev.End.Format(form) != c.end || ev.HasTime == c.allDay || ev.Repeat != c.repeat {
			t.Errorf("%q = %q %s – %s all day %v repeat %d (%v)", c.text, ev.Title, ev.Start.Format(form), ev.End.Format(form), !ev.HasTime, ev.Repeat, ok)
		}
	}
	for _, text := range []string{"", "Kaffee mit Ali", "So machen wir das", "Do it", "We sat down", "Budget 2026", "Version 3.5", "Mr. May", "Marathon", "5 am Tag trinken", "Top 10", "a@monday.com", "Freitags-Runde planen", "Room 3-4",
		// Only half understood.
		"Urlaub vom 3. bis 10. August", "Urlaub 24.12. bis 31.12.", "Urlaub Montag bis Freitag", "Holiday Dec 24 - Jan 2", "Urlaub 24.12.-31.12. ab morgen", "Büro morgen bis 14 Uhr", "Büro zwischen 8 und 12 Uhr",
		"Gym every other Monday", "Sync every 2 weeks monday", "Jeden zweiten Montag Chor", "Mo-Fr 9 Uhr Stand-up", "every monday and wednesday 9am gym", "Report due last friday", "Montag Treffen Freitag",
		"Dentist 10/3/2026 2pm", "Meeting 10/3 9am", "Training Mo, Mi, Fr 18 Uhr", "Training Mo Mi 18 Uhr", "Kurs Do, Fr 9-17 Uhr", "Kurs So, Mo 10 Uhr", "Kurs Do, So 18 Uhr", "Gym mon, wed 6pm", "Gym Mon/Wed 6pm", "Montag/Mittwoch 9 Uhr Chor",
		"Konzert 5.10. 2000 Leute", "Oct 5 2000 people", "Sync alle 2 Wochen Montag 10 Uhr", "Bi-weekly sync monday", "Büro werktags 9 Uhr", "Treffen Mitte Oktober 10 Uhr", "yesterday 3pm", "Ostermontag 10 Uhr", "Mittwochabends Yoga 19 Uhr",
		"täglich außer Sonntag 9 Uhr", "Meeting 15:00 UTC", "Raum 2.10 um 10 Uhr", "Treffen um 5 am Bahnhof",
		// Numbers and words of their own.
		"Preis um 20 Prozent senken", "Gehalt um 5 % erhöhen", "Kinderbetreuung ab 6 Jahren", "Treffen Gleis 5 am Bahnhof", "Haus 3 am See mieten", "Was ich tue", "Tue Gutes und rede darüber", "Check in every so often", "Essen 2h", "Morning run"} {
		if ev, ok := ParseEvent(text, now, time.Time{}); ok {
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
		if ev, ok := ParseEvent(s, now, time.Time{}); ok && ev.End.Before(ev.Start) {
			t.Errorf("%q ends before it starts: %+v", s, ev)
		}
		ParseWhen(s, now)
	})
}

func TestTheDayGivenIsUsedWhenTheTextNamesNone(t *testing.T) {
	oct := time.Date(2026, 10, 5, 0, 0, 0, 0, now.Location())
	for text, want := range map[string]string{
		"Meeting 15 Uhr": "2026-10-05 15:00", "Meeting 9 Uhr": "2026-10-05 09:00", "Zahnarzt jährlich": "2026-10-05 12:00", "Chor montags 19 Uhr": "2026-10-05 19:00", "Chor dienstags 19 Uhr": "2026-10-06 19:00", "Backup 2 Uhr nachts": "2026-10-05 02:00", "Meeting morgen 9 Uhr": "2026-09-17 09:00",
	} {
		if ev, ok := ParseEvent(text, now, oct); !ok || ev.Start.Format(form) != want {
			t.Errorf("%q = %s (%v), want %s", text, ev.Start.Format(form), ok, want)
		}
	}
	// Today is no choice of its own: a time that has passed is tomorrow.
	if ev, _ := ParseEvent("Meeting 9 Uhr", now, now); ev.Start.Format(form) != "2026-09-17 09:00" || ev.HasDay || !ev.HasTime {
		t.Errorf("%+v", ev)
	}
}

func TestClocksThatChangeAtMidnight(t *testing.T) {
	loc, err := time.LoadLocation("America/Santiago")
	if err != nil {
		t.Skip(err)
	}
	wed := time.Date(2026, 9, 2, 10, 0, 0, 0, loc) // the 6th has no midnight
	for text, want := range map[string]string{"sunday 9am": "2026-09-06 09:00", "6.9.": "2026-09-06 08:00", "in 4 days": "2026-09-06 08:00"} {
		if got, ok := ParseWhen(text, wed); !ok || got.Format(form) != want {
			t.Errorf("%q = %s %v", text, got.Format(form), ok)
		}
	}
}

func TestNextTwoAtNight(t *testing.T) {
	late := time.Date(2026, 9, 16, 0, 30, 0, 0, time.UTC)
	if got, _ := ParseWhen("2 Uhr nachts", late); got.Format(form) != "2026-09-16 02:00" {
		t.Errorf("%v", got)
	}
}

func TestAfterMidnightTonightGoesOn(t *testing.T) {
	late := time.Date(2026, 9, 16, 1, 0, 0, 0, time.UTC)
	if got, _ := ParseWhen("heute Nacht um 3", late); got.Format(form) != "2026-09-16 03:00" {
		t.Errorf("%v", got)
	}
}

func TestLongTextIsQuick(t *testing.T) {
	from := time.Now()
	for _, s := range []string{strings.Repeat("am ", 90) + "montagx", strings.Repeat("on the ", 40) + "5 mayx", strings.Repeat("1 ", 149), strings.Repeat("am ", 9000)} {
		for range 10 {
			ParseEvent(s, now, time.Time{})
			ParseWhen(s, now)
		}
	}
	if d := time.Since(from); d > 4*time.Second { // about 0.1 s on a phone
		t.Errorf("took %v", d)
	}
}

func BenchmarkTitle(b *testing.B) {
	for range b.N {
		ParseEvent("Coffee with Ali and the others tomorrow at 3 in the office", now, time.Time{})
	}
}

func BenchmarkWorst(b *testing.B) {
	s := strings.Repeat("am ", 90) + "montagx"
	for range b.N {
		ParseEvent(s, now, time.Time{})
	}
}
