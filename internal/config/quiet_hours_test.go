package config

import (
	"testing"
	"time"
	_ "time/tzdata"
)

func TestQuietHoursActive(t *testing.T) {
	berlin, err := time.LoadLocation("Europe/Berlin")
	if err != nil {
		t.Fatal(err)
	}
	night := QuietHours{Enabled: true, Start: "22:00", End: "07:00"}
	weekend := QuietHours{Enabled: true, Start: "00:00", End: "00:00", Days: []int{0, 6}}
	friday := QuietHours{Enabled: true, Start: "22:00", End: "07:00", Days: []int{5}}
	lunch := QuietHours{Enabled: true, Start: "12:00", End: "13:30", Days: []int{1}}
	for _, tc := range []struct {
		name string
		q    QuietHours
		at   string // 2026-12-25 is a Friday
		want bool
	}{
		{"off", QuietHours{Start: "00:00", End: "00:00"}, "2026-12-25 03:00", false},
		{"defaults", QuietHours{Enabled: true}, "2026-12-25 23:00", true},
		{"unreadable times", QuietHours{Enabled: true, Start: "x", End: "25:00"}, "2026-12-25 12:00", false},
		{"before", night, "2026-12-25 21:59", false},
		{"start", night, "2026-12-25 22:00", true},
		{"after midnight", night, "2026-12-26 03:00", true},
		{"last minute", night, "2026-12-26 06:59", true},
		{"end", night, "2026-12-26 07:00", false},
		{"weekend starts", weekend, "2026-12-26 00:00", true},
		{"weekend ends", weekend, "2026-12-27 23:59", true},
		{"after the weekend", weekend, "2026-12-28 00:00", false},
		{"friday evening", friday, "2026-12-25 23:00", true},
		{"the night after friday", friday, "2026-12-26 05:00", true},
		{"the night before friday", friday, "2026-12-25 05:00", false},
		{"saturday evening", friday, "2026-12-26 23:00", false},
		{"same day", lunch, "2026-12-28 12:30", true},
		{"same day, over", lunch, "2026-12-28 13:30", false},
		{"other day", lunch, "2026-12-29 12:30", false},
		// Clocks go forward on 2026-03-29 at 2:00 and back on 2026-10-25 at 3:00.
		{"short night", night, "2026-03-29 06:59", true},
		{"short night, over", night, "2026-03-29 07:00", false},
		{"long night", night, "2026-10-25 06:59", true},
		{"long night, over", night, "2026-10-25 07:00", false},
	} {
		at, err := time.ParseInLocation("2006-01-02 15:04", tc.at, berlin)
		if err != nil {
			t.Fatal(err)
		}
		if got := tc.q.Active(at); got != tc.want {
			t.Errorf("%s (%s): %v", tc.name, tc.at, got)
		}
	}
	night.SkipAccounts = []string{"work"}
	at := time.Date(2026, 12, 25, 23, 0, 0, 0, berlin)
	if night.ActiveFor("work", at) || !night.ActiveFor("home", at) {
		t.Error("per account")
	}
}

func TestNormalizeQuietHours(t *testing.T) {
	in := Default()
	if in.App.QuietHours.Enabled {
		t.Error("quiet hours are off by default")
	}
	in.App.QuietHours = QuietHours{Enabled: true, Start: "9:5", End: "06:30", Days: []int{6, 0, 9, 6}, SkipAccounts: []string{" a ", "", "a"}}
	q := Normalize(in).App.QuietHours
	if q.Start != defaultQuietStart || q.End != "06:30" || len(q.Days) != 2 || q.Days[0] != 0 || len(q.SkipAccounts) != 1 {
		t.Errorf("%+v", q)
	}
	if in.App.QuietHours.Days[0] != 6 || in.App.QuietHours.SkipAccounts[0] != " a " {
		t.Error("changed the caller's lists")
	}
}
