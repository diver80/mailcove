package nativeui

import (
	"strconv"
	"strings"
	"time"

	"github.com/diver80/mailcove/internal/backend"
)

// inviteWindow is the time an invitation's card and conflict check are about: the next
// occurrence of a series that began earlier, else the event's own start and end.
func inviteWindow(inv backend.CalendarEvent) (start, end string) {
	if inv.NextStart != "" && inv.NextEnd != "" {
		return inv.NextStart, inv.NextEnd
	}
	return inv.Start, inv.End
}

// sameInviteSeries reports whether ev is the invitation itself in a calendar: the same UID
// (a series' occurrences share it), or the same title, ignoring reply and forward prefixes such
// as "WG:" or "Fwd:", at the same time.
func sameInviteSeries(inv, ev backend.CalendarEvent, invStart, invEnd, st, et time.Time) bool {
	if inv.UID != "" && ev.UID == inv.UID {
		return true
	}
	it, et2 := stripSubjectPrefixes(inv.Title), stripSubjectPrefixes(ev.Title)
	return it != "" && strings.EqualFold(it, et2) && st.Equal(invStart) && et.Equal(invEnd)
}

// stripSubjectPrefixes removes leading reply/forward markers ("AW:", "WG:", "Re:", "Fwd:", …).
func stripSubjectPrefixes(title string) string {
	t := strings.TrimSpace(title)
	for {
		lower := strings.ToLower(t)
		cut := false
		for _, p := range []string{"re:", "aw:", "antw:", "wg:", "fw:", "fwd:", "wtr:", "sv:", "vs:", "tr:"} {
			if strings.HasPrefix(lower, p) {
				t = strings.TrimSpace(t[len(p):])
				cut = true
				break
			}
		}
		if !cut {
			return t
		}
	}
}

// recurrenceSummary describes an RRULE in a few words ("Weekly on Wed", "Every 2 weeks on Mon,
// Thu until 2027-03-31"), or "" for none. start gives the weekday or day of a rule naming none.
func recurrenceSummary(rrule string, start time.Time, lang string) string {
	raw := strings.TrimPrefix(strings.ToUpper(strings.TrimSpace(rrule)), "RRULE:")
	if raw == "" {
		return ""
	}
	parts := map[string]string{}
	for _, kv := range strings.Split(raw, ";") {
		if k, v, ok := strings.Cut(kv, "="); ok {
			parts[strings.TrimSpace(k)] = strings.TrimSpace(v)
		}
	}
	interval := 1
	if n, err := strconv.Atoi(parts["INTERVAL"]); err == nil && n > 1 {
		interval = n
	}
	de := lang != "en"
	var days []string
	for _, d := range strings.Split(parts["BYDAY"], ",") {
		d = strings.TrimLeft(strings.TrimSpace(d), "+-0123456789")
		if wd, ok := map[string]time.Weekday{"SU": time.Sunday, "MO": time.Monday, "TU": time.Tuesday, "WE": time.Wednesday, "TH": time.Thursday, "FR": time.Friday, "SA": time.Saturday}[d]; ok {
			days = append(days, shortWeekdayLang(wd, lang))
		}
	}
	if len(days) == 0 && !start.IsZero() && parts["FREQ"] == "WEEKLY" {
		days = []string{shortWeekdayLang(start.Weekday(), lang)}
	}
	var s string
	switch parts["FREQ"] {
	case "DAILY":
		s = pick(de, interval, "Täglich", "Alle %d Tage", "Daily", "Every %d days")
	case "WEEKLY":
		s = pick(de, interval, "Wöchentlich", "Alle %d Wochen", "Weekly", "Every %d weeks")
		if len(days) > 0 {
			if de {
				s += " (" + strings.Join(days, ", ") + ")"
			} else {
				s += " on " + strings.Join(days, ", ")
			}
		}
	case "MONTHLY":
		s = pick(de, interval, "Monatlich", "Alle %d Monate", "Monthly", "Every %d months")
	case "YEARLY":
		s = pick(de, interval, "Jährlich", "Alle %d Jahre", "Yearly", "Every %d years")
	default:
		if de {
			return "Wiederkehrend"
		}
		return "Recurring"
	}
	if n, err := strconv.Atoi(parts["COUNT"]); err == nil && n > 0 {
		if de {
			s += ", " + strconv.Itoa(n) + "×"
		} else {
			s += ", " + strconv.Itoa(n) + " times"
		}
	} else if u := parts["UNTIL"]; len(u) >= 8 {
		if t, err := time.ParseInLocation("20060102", u[:8], time.Local); err == nil {
			if de {
				s += " bis " + t.Format("02.01.2006")
			} else {
				s += " until " + t.Format("2006-01-02")
			}
		}
	}
	return s
}

func pick(de bool, interval int, deOne, deMany, enOne, enMany string) string {
	one, many := enOne, enMany
	if de {
		one, many = deOne, deMany
	}
	if interval > 1 {
		return strings.Replace(many, "%d", strconv.Itoa(interval), 1)
	}
	return one
}

// inviteDate is a day as the invitation card writes dates ("Mi, 09.12.2026" / "Wed, 2026-12-09").
func inviteDate(t time.Time, lang string) string {
	layout := "02.01.2006"
	if lang == "en" {
		layout = "2006-01-02"
	}
	if wd := shortWeekdayLang(t.Weekday(), lang); wd != "" {
		return wd + ", " + t.Format(layout)
	}
	return t.Format(layout)
}
